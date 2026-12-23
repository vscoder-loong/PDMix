import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.sql.Connection;
import java.sql.DatabaseMetaData;
import java.sql.DriverManager;
import java.sql.ResultSet;
import java.sql.ResultSetMetaData;
import java.sql.Statement;
import java.text.Normalizer;
import java.util.ArrayList;
import java.util.Base64;
import java.util.List;
import java.util.Locale;
import java.util.Properties;

public class SchemaStudioJDBC {
    private static final BufferedReader input = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));

    private static String read() throws Exception {
        String line = input.readLine();
        if (line == null) throw new IllegalArgumentException("Incomplete request");
        return new String(Base64.getDecoder().decode(line), StandardCharsets.UTF_8);
    }

    private static void emit(String type, String... values) {
        StringBuilder line = new StringBuilder(type);
        for (String value : values) {
            line.append('\t');
            if (value == null) line.append('-');
            else line.append(Base64.getEncoder().encodeToString(value.getBytes(StandardCharsets.UTF_8)));
        }
        System.out.println(line);
    }

    private static void rows(String type, ResultSet result, String... columns) throws Exception {
        try (result) {
            while (result.next()) {
                String[] values = new String[columns.length];
                for (int i = 0; i < columns.length; ++i) values[i] = result.getString(columns[i]);
                emit(type, values);
            }
        }
    }

    private record Relation(String catalog, String schema, String name) {}

    private static void reverse(Connection connection, String scope) throws Exception {
        DatabaseMetaData metadata = connection.getMetaData();
        String product = metadata.getDatabaseProductName();
        String lower = product.toLowerCase(Locale.ROOT);
        boolean mysql = lower.contains("mysql") || lower.contains("mariadb");
        String catalog = connection.getCatalog();
        String schema = mysql ? null : connection.getSchema();
        if (!scope.isEmpty()) {
            if (mysql) catalog = scope;
            else schema = scope;
        }
        if (mysql && (catalog == null || catalog.isBlank())) throw new IllegalArgumentException("Choose a MySQL database in the URL or scope");
        emit("product", product, metadata.getDatabaseProductVersion(), catalog, schema);
        List<Relation> tables = new ArrayList<>();
        try (ResultSet result = metadata.getTables(catalog, schema, "%", new String[]{"TABLE", "BASE TABLE", "VIEW"})) {
            while (result.next()) {
                String kind = result.getString("TABLE_TYPE");
                String owner = result.getString("TABLE_SCHEM");
                String name = result.getString("TABLE_NAME");
                if (schema != null && !schema.equals(owner)) continue;
                if ("VIEW".equalsIgnoreCase(kind)) {
                    emit("viewName", owner, name);
                    continue;
                }
                tables.add(new Relation(result.getString("TABLE_CAT"), owner, name));
                emit("table", owner, name, result.getString("REMARKS"));
            }
        }
        String escape = metadata.getSearchStringEscape();
        for (Relation table : tables) {
            String pattern = table.name();
            if (escape != null && !escape.isEmpty()) {
                pattern = pattern.replace(escape, escape + escape).replace("%", escape + "%").replace("_", escape + "_");
            }
            rows("column", metadata.getColumns(table.catalog(), table.schema(), pattern, "%"), "TABLE_SCHEM", "TABLE_NAME",
                "COLUMN_NAME", "TYPE_NAME", "DATA_TYPE", "COLUMN_SIZE", "DECIMAL_DIGITS", "NULLABLE", "COLUMN_DEF", "IS_AUTOINCREMENT", "REMARKS");
            rows("primary", metadata.getPrimaryKeys(table.catalog(), table.schema(), table.name()), "TABLE_SCHEM", "TABLE_NAME",
                "COLUMN_NAME", "KEY_SEQ", "PK_NAME");
            rows("foreign", metadata.getImportedKeys(table.catalog(), table.schema(), table.name()), "FKTABLE_SCHEM", "FKTABLE_NAME",
                "FK_NAME", "FKCOLUMN_NAME", "PKTABLE_SCHEM", "PKTABLE_NAME", "PKCOLUMN_NAME", "KEY_SEQ", "UPDATE_RULE", "DELETE_RULE");
            rows("index", metadata.getIndexInfo(table.catalog(), table.schema(), table.name(), false, true), "TABLE_SCHEM", "TABLE_NAME",
                "INDEX_NAME", "COLUMN_NAME", "ORDINAL_POSITION", "NON_UNIQUE", "ASC_OR_DESC");
        }
        if (mysql || lower.contains("postgresql")) {
            String resolvedSchema = mysql ? catalog : schema;
            if (resolvedSchema != null) {
                try (var query = connection.prepareStatement("SELECT table_schema, table_name, view_definition FROM information_schema.views WHERE table_schema = ?")) {
                    query.setString(1, resolvedSchema);
                    rows("view", query.executeQuery(), "table_schema", "table_name", "view_definition");
                }
            }
        }
    }

    private static void execute(Connection connection, String sql, boolean write) throws Exception {
        if (sql.isBlank()) throw new IllegalArgumentException("SQL is required");
        connection.setAutoCommit(false);
        try (Statement statement = connection.createStatement()) {
            statement.setQueryTimeout(30);
            if (write) {
                boolean hasRows = statement.execute(sql);
                emit("affected", Long.toString(hasRows ? 0 : statement.getLargeUpdateCount()));
                connection.commit();
                return;
            }
            statement.setMaxRows(1001);
            try (ResultSet result = statement.executeQuery(sql)) {
                ResultSetMetaData metadata = result.getMetaData();
                String[] values = new String[metadata.getColumnCount()];
                for (int i = 0; i < values.length; ++i) values[i] = metadata.getColumnLabel(i + 1);
                emit("headers", values);
                for (int n = 0; result.next(); n++) {
                    if (n == 1000) { emit("truncated"); break; }
                    for (int i = 0; i < values.length; ++i) {
                        String value = result.getString(i + 1);
                        values[i] = value != null && value.length() > 8192 ? value.substring(0, 8192) + "…" : value;
                    }
                    emit("row", values);
                }
            }
            connection.rollback();
        } catch (Exception failure) {
            connection.rollback();
            throw failure;
        }
    }

    private static int skipMySQLQuote(String script, int offset, char quote, boolean escape) {
        for (int index = offset + 1; index < script.length(); index++) {
            char current = script.charAt(index);
            if (current == '\\' && escape) {
                index++;
            } else if (current == quote) {
                if (index + 1 == script.length() || script.charAt(index + 1) != quote) return index + 1;
                index++;
            }
        }
        throw new IllegalArgumentException("SQL 脚本含有未闭合的引号或标识符");
    }

    private static List<String> mySQLStatements(String script, String sqlMode) {
        List<String> modes = List.of(sqlMode.split(","));
        boolean backslashEscape = !modes.contains("NO_BACKSLASH_ESCAPES");
        boolean ansiQuotes = modes.contains("ANSI_QUOTES");
        if (script.startsWith("\uFEFF")) script = script.substring(1);
        List<String> statements = new ArrayList<>();
        String delimiter = ";";
        boolean hasCode = false;
        int start = 0;
        for (int offset = 0; offset < script.length();) {
            if (!hasCode && (offset == 0 || script.charAt(offset - 1) == '\n')) {
                int lineEnd = script.indexOf('\n', offset);
                if (lineEnd < 0) lineEnd = script.length();
                int word = offset;
                while (word < lineEnd && Character.isWhitespace(script.charAt(word))) word++;
                int end = word + "DELIMITER".length();
                if (end <= lineEnd && script.regionMatches(true, word, "DELIMITER", 0, "DELIMITER".length())
                    && (end == lineEnd || Character.isWhitespace(script.charAt(end)))) {
                    delimiter = script.substring(end, lineEnd).strip();
                    if (delimiter.isEmpty() || delimiter.chars().anyMatch(c -> Character.isWhitespace(c)
                        || c == '\\' || c == '\'' || c == '"' || c == '`')) {
                        throw new IllegalArgumentException("DELIMITER 需要一个分隔符");
                    }
                    offset = start = Math.min(lineEnd + 1, script.length());
                    continue;
                }
            }
            char current = script.charAt(offset);
            if (script.startsWith(delimiter, offset)) {
                if (hasCode) statements.add(script.substring(start, offset).strip());
                hasCode = false;
                start = offset += delimiter.length();
            } else if (script.startsWith("/*", offset)) {
                int end = script.indexOf("*/", offset + 2);
                if (end < 0) throw new IllegalArgumentException("SQL 脚本含有未闭合的注释");
                if (script.startsWith("/*!", offset) || script.startsWith("/*M!", offset)) hasCode = true;
                offset = end + 2;
            } else if (current == '#' || (script.startsWith("--", offset)
                && (offset + 2 == script.length() || script.charAt(offset + 2) <= ' '))) {
                int end = script.indexOf('\n', offset);
                offset = end < 0 ? script.length() : end + 1;
            } else if (current == '\'' || current == '"' || current == '`') {
                hasCode = true;
                boolean escape = backslashEscape && (current == '\'' || (current == '"' && !ansiQuotes));
                offset = skipMySQLQuote(script, offset, current, escape);
            } else {
                if (!Character.isWhitespace(current)) hasCode = true;
                offset++;
            }
        }
        if (hasCode) statements.add(script.substring(start).strip());
        if (statements.isEmpty()) throw new IllegalArgumentException("请输入要执行的 SQL");
        return statements;
    }

    private static void executeMySQLScript(Connection connection, String sql) throws Exception {
        connection.setAutoCommit(false);
        try (Statement statement = connection.createStatement()) {
            statement.setQueryTimeout(30);
            String sqlMode;
            try (ResultSet result = statement.executeQuery("SELECT @@SESSION.sql_mode")) {
                result.next();
                sqlMode = result.getString(1);
            }
            List<String> statements = mySQLStatements(sql, sqlMode);
            long affected = 0;
            for (int index = 0; index < statements.size(); index++) {
                try {
                    // Send one server statement at a time. DELIMITER belongs to the client script.
                    boolean hasRows = statement.execute(statements.get(index));
                    while (true) {
                        if (!hasRows) {
                            long count = statement.getLargeUpdateCount();
                            if (count < 0) break;
                            affected += count;
                        }
                        hasRows = statement.getMoreResults();
                    }
                } catch (Exception failure) {
                    throw new IllegalArgumentException("第 " + (index + 1) + " 条 SQL 执行失败：" + failure.getMessage(), failure);
                }
            }
            connection.commit();
            emit("affected", Long.toString(affected));
        } catch (Exception failure) {
            try {
                connection.rollback();
            } catch (Exception rollbackFailure) {
                failure.addSuppressed(rollbackFailure);
            }
            throw failure;
        }
    }

    private static String exportText(String value, String characterCase, boolean noAccent) {
        if (value == null) return null;
        if (noAccent) {
            value = Normalizer.normalize(value, Normalizer.Form.NFD).replaceAll("\\p{InCombiningDiacriticalMarks}", "");
        }
        if (characterCase.equals("upper")) return value.toUpperCase(Locale.ROOT);
        if (characterCase.equals("lower")) return value.toLowerCase(Locale.ROOT);
        return value;
    }

    private static void export(Connection connection, String sql, String characterCase, boolean noAccent) throws Exception {
        if (sql.isBlank()) throw new IllegalArgumentException("SQL is required");
        connection.setAutoCommit(false);
        try (Statement statement = connection.createStatement()) {
            statement.setQueryTimeout(30);
            try (ResultSet result = statement.executeQuery(sql)) {
                ResultSetMetaData metadata = result.getMetaData();
                String[] values = new String[metadata.getColumnCount()];
                for (int i = 0; i < values.length; ++i) values[i] = exportText(metadata.getColumnLabel(i + 1), characterCase, noAccent);
                emit("headers", values);
                while (result.next()) {
                    for (int i = 0; i < values.length; ++i) values[i] = exportText(result.getString(i + 1), characterCase, noAccent);
                    emit("row", values);
                }
            }
            connection.rollback();
        } catch (Exception failure) {
            connection.rollback();
            throw failure;
        }
    }

    public static void main(String[] args) throws Exception {
        String mode = read(), url = read(), user = read(), password = read(), scope = read(), driver = read();
        try {
            if (!driver.isEmpty()) Class.forName(driver);
            Properties properties = new Properties();
            if (!user.isEmpty()) properties.setProperty("user", user);
            if (!password.isEmpty()) properties.setProperty("password", password);
            boolean readOnly = mode.equals("query") || mode.equals("export");
            // SQLite's JDBC driver sets its read-only open mode during connection setup.
            if (readOnly && url.startsWith("jdbc:sqlite:")) properties.setProperty("open_mode", "1");
            DriverManager.setLoginTimeout(12);
            try (Connection connection = DriverManager.getConnection(url, properties)) {
                if (readOnly && !connection.isReadOnly()) connection.setReadOnly(true);
                if (mode.equals("reverse")) reverse(connection, scope);
                else if (mode.equals("export")) export(connection, read(), read(), Boolean.parseBoolean(read()));
                else if (mode.equals("execute") && (url.startsWith("jdbc:mysql:") || url.startsWith("jdbc:mariadb:"))) {
                    executeMySQLScript(connection, read());
                }
                else execute(connection, read(), mode.equals("execute"));
            }
        } catch (Exception failure) {
            String message = failure.getMessage() == null ? failure.getClass().getSimpleName() : failure.getMessage();
            if (!password.isEmpty()) message = message.replace(password, "[password]");
            if (!url.isEmpty()) message = message.replace(url, "[JDBC URL]");
            emit("error", message);
        }
    }
}
