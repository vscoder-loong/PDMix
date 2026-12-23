// Package sqlmodel converts physical models to and from database schemas.
package sqlmodel

import (
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type Options struct {
	ObjectIDs           []string `json:"objectIDs,omitempty"`
	IncludeDependencies bool     `json:"includeDependencies"`
	SkipIndexes         bool     `json:"skipIndexes"`
	SkipReferences      bool     `json:"skipReferences"`
	SkipComments        bool     `json:"skipComments"`
	SkipAdvanced        bool     `json:"skipAdvanced"`
}

func DDL(m schema.Model, dialect string) (string, error) {
	return Generate(m, dialect, Options{})
}

func supportedDialect(dialect string) bool {
	switch dialect {
	case "postgres", "mysql", "sqlite", "oracle", "sqlserver", "ansi", "hana", "dameng":
		return true
	}
	return false
}

func Generate(m schema.Model, dialect string, options Options) (string, error) {
	if dialect == "" {
		dialect = m.Dialect
	}
	if !supportedDialect(dialect) {
		return "", fmt.Errorf("未知的 SQL 方言 %q", dialect)
	}
	// Keeping the alternative references here lets selected-object exports retain
	// the nullable uniqueness semantics even when the foreign keys are omitted.
	allReferences := m.References
	if options.ObjectIDs != nil {
		var err error
		m, err = selectForDDL(m, options)
		if err != nil {
			return "", err
		}
	}
	if options.SkipReferences {
		m.References = nil
	}
	objects := SQLObjects(m)
	if options.SkipAdvanced {
		objects = nil
	}
	if len(m.Tables) == 0 && len(m.Views) == 0 && len(objects) == 0 {
		return "", fmt.Errorf("请选择要生成的数据库对象")
	}
	for _, issue := range m.Validate() {
		if issue.Severity == "error" {
			return "", fmt.Errorf("%s", issue.Message)
		}
	}
	q := func(raw string) string { return quoteIdentifier(raw, dialect) }
	tableName := func(t schema.Table) string {
		if t.Owner == "" || dialect == "sqlite" {
			return q(t.Code)
		}
		return q(t.Owner) + "." + q(t.Code)
	}
	action := func(kind, value string) (string, error) {
		if value == "" || value == "NO ACTION" {
			return "", nil
		}
		if dialect == "oracle" {
			if value == "RESTRICT" {
				return "", nil
			}
			if kind == "UPDATE" || value == "SET DEFAULT" {
				return "", fmt.Errorf("Oracle 不支持 ON %s %s", kind, value)
			}
		}
		if (dialect == "sqlserver" || dialect == "dameng") && value == "RESTRICT" {
			return "", nil
		}
		if dialect == "mysql" && value == "SET DEFAULT" {
			return "", fmt.Errorf("MySQL/InnoDB 不支持 ON %s SET DEFAULT", kind)
		}
		return " ON " + kind + " " + value, nil
	}

	var out strings.Builder
	if dialect == "dameng" {
		out.WriteString(damengDDLHeader + "\n\n")
	}
	if err := appendAdvancedSQL(&out, m, objects, dialect, 0); err != nil {
		return "", err
	}
	var alter, indexes, comments, alternativeTriggers []string
	filteredUnique := false
	indexNames := map[string]bool{}
	sqliteTables := map[string]bool{}
	alternativeGroups := make(map[string][][]schema.Reference)
	for _, group := range schema.AlternativeReferences(m.References) {
		alternativeGroups[group[0].Child] = append(alternativeGroups[group[0].Child], group)
	}
	for _, t := range m.Tables {
		constraints := map[string]bool{}
		if t.PrimaryKeyName != "" {
			constraints[objectKey("", t.PrimaryKeyName, dialect == "dameng")] = true
		}
		if dialect == "sqlite" {
			key := strings.ToLower(t.Code)
			if sqliteTables[key] {
				return "", fmt.Errorf("SQLite 不使用模型中的所有者，同名表 %q 无法区分", t.Code)
			}
			sqliteTables[key] = true
		}
		var definitions []string
		inlinePK := false
		columns := map[string]string{}
		for _, raw := range t.Columns {
			c := m.EffectiveColumn(raw)
			columns[c.ID] = q(c.Code)
			dataType := strings.TrimSpace(c.Type)
			if dataType == "" {
				if dialect == "sqlite" {
					dataType = "BLOB"
				} else {
					return "", fmt.Errorf("字段 %s.%s 缺少数据类型", t.Label(), c.Code)
				}
			}
			if !singleFragment(dataType, dialect) || (c.Default != "" && !singleFragment(c.Default, dialect)) {
				return "", fmt.Errorf("字段 %s.%s 的数据类型或默认值包含无法导出的 SQL", t.Label(), c.Code)
			}
			dataType = convertType(dataType, dialect)
			identity := ""
			if c.SequenceID != "" && (c.Default == "" || dialect == "dameng") {
				sequence := m.PhysicalObject(c.SequenceID)
				name := qualifiedName(advancedOwner(m, *sequence), sequence.Code(), dialect)
				switch dialect {
				case "postgres":
					c.Default = "nextval(" + literal(name, dialect) + ")"
				case "oracle", "dameng":
					c.Default = name + ".NEXTVAL"
				case "sqlserver":
					c.Default = "NEXT VALUE FOR " + name
				default:
					return "", fmt.Errorf("%s 不支持字段 %s.%s 的序列默认值", dialect, t.Label(), c.Code)
				}
				c.Identity = false
			}
			if c.Identity {
				switch dialect {
				case "mysql":
					identity = " AUTO_INCREMENT"
				case "sqlserver":
					identity = " IDENTITY(1,1)"
				case "dameng":
					clause := c.IdentityClause
					if clause == "" {
						clause = "IDENTITY(1,1)"
					}
					if !damengIdentity.MatchString(clause) {
						return "", fmt.Errorf("字段 %s.%s 的达梦自增定义无效", t.Label(), c.Code)
					}
					identity = " " + clause
				case "sqlite":
					switch base, _, _ := dataTypeWidth(dataType); base {
					case "int", "integer", "smallint", "bigint", "tinyint", "mediumint", "int2", "int4", "int8", "int unsigned", "bigint unsigned", "serial", "smallserial", "bigserial":
						dataType = "INTEGER"
					}
					if strings.EqualFold(dataType, "INTEGER") && slices.Equal(t.PrimaryKey, []string{c.ID}) {
						identity = " PRIMARY KEY AUTOINCREMENT"
						inlinePK = true
					} else {
						return "", fmt.Errorf("SQLite 自增字段 %s.%s 必须是 INTEGER 单字段主键", t.Code, c.Code)
					}
				default:
					serial := strings.HasSuffix(strings.ToLower(dataType), "serial")
					if dialect != "postgres" || !serial {
						identity = " GENERATED BY DEFAULT AS IDENTITY"
					}
				}
			}
			line := columns[c.ID] + " " + dataType + identity
			if (c.Required || slices.Contains(t.PrimaryKey, c.ID)) && !(dialect == "sqlite" && inlinePK && c.Identity) &&
				!(dialect == "dameng" && c.DefaultOnNull && c.Default != "") {
				line += " NOT NULL"
			}
			if c.Default != "" {
				if c.Identity {
					return "", fmt.Errorf("字段 %s.%s 同时配置了自增和默认值", t.Label(), c.Code)
				}
				line += " DEFAULT "
				if dialect == "dameng" && c.DefaultOnNull {
					line += "ON NULL "
				}
				line += c.Default
			}
			if d := m.Domain(c.DomainID); d != nil && d.Check != "" {
				check, err := domainCheck(d.Check, columns[c.ID])
				if err != nil {
					return "", fmt.Errorf("域 %s：%w", d.Code, err)
				}
				line += " CHECK (" + check + ")"
			}
			if c.Comment != "" && !options.SkipComments {
				lit := literal(c.Comment, dialect)
				switch dialect {
				case "mysql":
					line += " COMMENT " + lit
				case "postgres", "oracle", "hana", "dameng":
					comments = append(comments, "COMMENT ON COLUMN "+tableName(t)+"."+columns[c.ID]+" IS "+lit+";")
				}
			}
			definitions = append(definitions, line)
		}
		if len(t.PrimaryKey) > 0 && !inlinePK {
			parts := make([]string, 0, len(t.PrimaryKey))
			for _, id := range t.PrimaryKey {
				parts = append(parts, columns[id])
			}
			prefix := ""
			if t.PrimaryKeyName != "" {
				prefix = "CONSTRAINT " + q(t.PrimaryKeyName) + " "
			}
			if dialect == "dameng" {
				switch t.PrimaryKeyClustering {
				case "CLUSTER", "NOT CLUSTER":
					prefix += t.PrimaryKeyClustering + " "
				case "":
				default:
					return "", fmt.Errorf("表 %s 的达梦主键聚集选项无效", t.Label())
				}
			}
			definitions = append(definitions, prefix+"PRIMARY KEY ("+strings.Join(parts, ", ")+")")
		}
		for _, candidate := range t.Keys {
			constraints[objectKey("", candidate.Code, dialect == "dameng")] = true
			parts := make([]string, 0, len(candidate.ColumnIDs))
			for _, id := range candidate.ColumnIDs {
				parts = append(parts, columns[id])
			}
			if dialect == "sqlserver" && nullableReferenceKey(m, t, candidate, allReferences) {
				for _, ref := range m.References {
					if ref.Parent == t.ID && slices.EqualFunc(candidate.ColumnIDs, ref.Pairs, func(id string, pair schema.Pair) bool {
						return id == pair.Parent
					}) {
						return "", fmt.Errorf("SQL Server 可空唯一索引 %s 不能直接作为外键 %s 的目标键", candidate.Code, ref.Code)
					}
				}
				indexNames[t.ID+"\x00"+strings.ToLower(candidate.Code)] = true
				filteredUnique = true
				predicates := make([]string, len(parts))
				for i, part := range parts {
					predicates[i] = part + " IS NOT NULL"
				}
				indexes = append(indexes, fmt.Sprintf("CREATE UNIQUE INDEX %s ON %s (%s) WHERE %s;",
					q(candidate.Code), tableName(t), strings.Join(parts, ", "), strings.Join(predicates, " AND ")))
				continue
			}
			definitions = append(definitions, "CONSTRAINT "+q(candidate.Code)+" UNIQUE ("+strings.Join(parts, ", ")+")")
		}
		for _, fk := range m.References {
			if fk.Child != t.ID {
				continue
			}
			code := objectKey("", fk.Code, dialect == "dameng")
			if constraints[code] {
				return "", fmt.Errorf("表 %s 的约束名称 %q 重复", t.Label(), fk.Code)
			}
			constraints[code] = true
			p := m.Table(fk.Parent)
			from, to := []string{}, []string{}
			for _, pair := range fk.Pairs {
				from = append(from, columns[pair.Child])
				to = append(to, q(p.Column(pair.Parent).Code))
			}
			del, err := action("DELETE", fk.OnDelete)
			if err != nil {
				return "", fmt.Errorf("外键 %s：%w", fk.Code, err)
			}
			upd, err := action("UPDATE", fk.OnUpdate)
			if err != nil {
				return "", fmt.Errorf("外键 %s：%w", fk.Code, err)
			}
			line := fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) REFERENCES %s (%s)%s%s",
				q(fk.Code), strings.Join(from, ", "), tableName(*p), strings.Join(to, ", "), del, upd)
			if dialect == "sqlite" {
				definitions = append(definitions, line)
			} else {
				alter = append(alter, "ALTER TABLE "+tableName(t)+" ADD "+line+";")
			}
		}
		groups := alternativeGroups[t.ID]
		if dialect == "mysql" && len(groups) > 0 {
			checks, err := mysqlAlternativeTriggers(m, t, groups)
			if err != nil {
				return "", err
			}
			alternativeTriggers = append(alternativeTriggers, checks...)
		} else {
			for _, group := range groups {
				definitions = append(definitions, "CHECK ("+alternativeReferenceCondition(group, columns)+")")
			}
		}
		tail := ""
		if t.Comment != "" && !options.SkipComments {
			lit := literal(t.Comment, dialect)
			switch dialect {
			case "mysql":
				tail = " COMMENT = " + lit
			case "postgres", "oracle", "hana", "dameng":
				comments = append(comments, "COMMENT ON TABLE "+tableName(t)+" IS "+lit+";")
			}
		}
		physical, err := physicalTail(t.PhysicalOptions, dialect, t.Label())
		if err != nil {
			return "", err
		}
		tail += physical
		modifier := ""
		if dialect == "dameng" {
			switch t.SQLModifier {
			case "EXTERNAL", "GLOBAL TEMPORARY", "HUGE":
				modifier = t.SQLModifier + " "
			case "":
			default:
				return "", fmt.Errorf("表 %s 的达梦表类型无效", t.Label())
			}
		}
		if m.DBMS != nil && m.DBMS.Dialect == dialect && m.DBMSValue("Script/Objects/Table/Create") != "" {
			owner := ""
			if t.Owner != "" {
				owner = q(t.Owner) + "."
			}
			pkey := make([]string, 0, len(t.PrimaryKey))
			for _, id := range t.PrimaryKey {
				pkey = append(pkey, columns[id])
			}
			stmt, err := xdbCreate(m.DBMSValue("Script/Objects/Table/Create"), map[string]string{
				"TABLE": q(t.Code), "QUALIFIER": owner, "OWNER": strings.TrimSuffix(owner, "."),
				"TABLDEFN": strings.Join(definitions, ",\n    "), "PKEYCOLUMNS": strings.Join(pkey, ", "),
				"OPTIONS": strings.TrimSpace(tail), "TEMPORARY": modifier,
			})
			if err != nil {
				return "", fmt.Errorf("XDB %s 的建表命令：%w", m.DBMS.Name, err)
			}
			out.WriteString(stmt + ";\n\n")
		} else {
			fmt.Fprintf(&out, "CREATE %sTABLE %s (\n    %s\n)%s;\n\n", modifier, tableName(t), strings.Join(definitions, ",\n    "), tail)
		}
		if options.SkipIndexes {
			continue
		}
		for _, idx := range t.Indexes {
			if duplicateConstraintIndex(t, idx) {
				continue
			}
			parts := make([]string, 0, len(idx.Terms))
			for _, term := range idx.Terms {
				part := columns[term.ColumnID]
				if term.Descending {
					part += " DESC"
				}
				parts = append(parts, part)
			}
			scope := ""
			switch dialect {
			case "mysql", "sqlserver":
				scope = t.ID
			case "postgres", "oracle", "ansi", "hana", "dameng":
				scope = t.Owner
			}
			key := objectKey(scope, idx.Code, dialect == "dameng")
			if indexNames[key] {
				return "", fmt.Errorf("目标数据库中索引名称 %q 重复", idx.Code)
			}
			indexNames[key] = true
			prefix := ""
			if idx.Unique {
				prefix = "UNIQUE "
			}
			if dialect == "dameng" {
				var err error
				prefix, err = damengIndexPrefix(idx)
				if err != nil {
					return "", err
				}
			}
			indexName := q(idx.Code)
			if dialect == "oracle" && t.Owner != "" {
				indexName = q(t.Owner) + "." + indexName
			}
			physical, err := physicalTail(idx.PhysicalOptions, dialect, idx.Code)
			if err != nil {
				return "", err
			}
			indexes = append(indexes, fmt.Sprintf("CREATE %sINDEX %s ON %s (%s)%s;",
				prefix, indexName, tableName(t), strings.Join(parts, ", "), physical))
		}
	}
	for _, group := range [][]string{indexes, alter, comments} {
		if len(group) > 0 {
			out.WriteString(strings.Join(group, "\n"))
			out.WriteString("\n\n")
		}
	}
	if err := appendAdvancedSQL(&out, m, objects, dialect, 1); err != nil {
		return "", err
	}
	views, err := sortedViews(m)
	if err != nil {
		return "", err
	}
	for _, view := range views {
		if dialect == "sqlite" {
			key := strings.ToLower(view.Code)
			if sqliteTables[key] {
				return "", fmt.Errorf("SQLite 中表或视图名称 %q 重复", view.Code)
			}
			sqliteTables[key] = true
		}
		statement, err := createView(view, dialect)
		if err != nil {
			return "", err
		}
		if dialect == "sqlserver" {
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "GO\n\n") {
				out.WriteString("GO\n\n")
			}
		}
		out.WriteString(statement)
		out.WriteString("\n\n")
		if dialect == "dameng" && !options.SkipComments {
			name := qualifiedName(view.Owner, view.Code, dialect)
			if view.Comment != "" {
				fmt.Fprintf(&out, "COMMENT ON VIEW %s IS %s;\n", name, literal(view.Comment, dialect))
			}
			for _, column := range view.Columns {
				if column.Comment != "" {
					fmt.Fprintf(&out, "COMMENT ON COLUMN %s.%s IS %s;\n", name, q(column.Code), literal(column.Comment, dialect))
				}
			}
		}
		if dialect == "sqlserver" {
			out.WriteString("GO\n\n")
		}
	}
	if err := appendAdvancedSQL(&out, m, objects, dialect, 2); err != nil {
		return "", err
	}
	for _, trigger := range alternativeTriggers {
		appendMySQLRoutine(&out, trigger)
	}
	sql := strings.TrimSpace(out.String()) + "\n"
	if filteredUnique {
		sql = "SET ANSI_NULLS ON;\nSET ANSI_PADDING ON;\nSET ANSI_WARNINGS ON;\nSET ARITHABORT ON;\n" +
			"SET CONCAT_NULL_YIELDS_NULL ON;\nSET QUOTED_IDENTIFIER ON;\nSET NUMERIC_ROUNDABORT OFF;\n\n" + sql
	}
	return sql, nil
}

func nullableReferenceKey(m schema.Model, table schema.Table, key schema.Key, references []schema.Reference) bool {
	for _, ref := range references {
		if ref.Child == table.ID && (ref.AlternativeGroup != "" || ref.Cardinality == "0..1" || ref.Cardinality == "1..1") &&
			slices.EqualFunc(key.ColumnIDs, ref.Pairs, func(id string, pair schema.Pair) bool { return id == pair.Child }) {
			return slices.ContainsFunc(key.ColumnIDs, func(id string) bool {
				return !m.EffectiveColumn(*table.Column(id)).Required && !slices.Contains(table.PrimaryKey, id)
			})
		}
	}
	return false
}

func alternativeReferenceCondition(group []schema.Reference, columns map[string]string) string {
	terms := make([]string, 0, len(group))
	for _, ref := range group {
		present := make([]string, 0, len(ref.Pairs))
		absent := make([]string, 0, len(ref.Pairs))
		for _, pair := range ref.Pairs {
			present = append(present, columns[pair.Child]+" IS NOT NULL")
			absent = append(absent, columns[pair.Child]+" IS NULL")
		}
		// A partially filled composite key counts as two selections and fails the check.
		terms = append(terms, "CASE WHEN "+strings.Join(present, " AND ")+" THEN 1 WHEN "+strings.Join(absent, " AND ")+" THEN 0 ELSE 2 END")
	}
	comparison := " <= 1"
	if group[0].AlternativeRequired {
		comparison = " = 1"
	}
	return strings.Join(terms, " + ") + comparison
}

// MySQL 5.7 accepts CHECK syntax without enforcing it. Validate the final row
// before every insert or update, after any existing user triggers.
func mysqlAlternativeTriggers(m schema.Model, table schema.Table, groups [][]schema.Reference) ([]string, error) {
	columns := make(map[string]string, len(table.Columns))
	for _, column := range table.Columns {
		columns[column.ID] = "NEW." + quoteIdentifier(column.Code, "mysql")
	}
	var conditions []string
	for _, group := range groups {
		groupColumns := make(map[string]bool)
		for _, ref := range group {
			for _, pair := range ref.Pairs {
				groupColumns[pair.Child] = true
			}
		}
		// InnoDB's cascaded changes do not invoke triggers. Reject actions that
		// can invalidate a group's selection without running the row check.
		for _, ref := range m.References {
			if ref.Child != table.ID || !slices.ContainsFunc(ref.Pairs, func(pair schema.Pair) bool {
				return groupColumns[pair.Child]
			}) {
				continue
			}
			setsNull := ref.OnDelete == "SET NULL" || ref.OnUpdate == "SET NULL"
			member := ref.AlternativeGroup == group[0].AlternativeGroup
			if setsNull && (!member || group[0].AlternativeRequired) {
				return nil, fmt.Errorf("MySQL 外键 %s 的 SET NULL 可能破坏可选目标外键组的约束", ref.Code)
			}
			if ref.OnUpdate == "CASCADE" {
				parent := m.Table(ref.Parent)
				if slices.ContainsFunc(ref.Pairs, func(pair schema.Pair) bool {
					return groupColumns[pair.Child] && !m.EffectiveColumn(*parent.Column(pair.Parent)).Required &&
						!slices.Contains(parent.PrimaryKey, pair.Parent)
				}) {
					return nil, fmt.Errorf("MySQL 外键 %s 的级联更新可能使可选目标外键组的字段为空", ref.Code)
				}
			}
		}
		conditions = append(conditions, "("+alternativeReferenceCondition(group, columns)+")")
	}
	hash := sha256.Sum256([]byte(table.Owner + "\x00" + table.Code))
	tableName := qualifiedName(table.Owner, table.Code, "mysql")
	var statements []string
	for _, event := range []string{"INSERT", "UPDATE"} {
		code := fmt.Sprintf("ss_alt_%x_%s", hash[:8], strings.ToLower(event))
		for n := 2; slices.ContainsFunc(m.PhysicalObjects, func(o schema.Object) bool {
			return o.Class == "Trigger" && strings.EqualFold(o.Code(), code) &&
				strings.EqualFold(advancedOwner(m, o), table.Owner)
		}); n++ {
			code = fmt.Sprintf("ss_alt_%x_%s_%d", hash[:8], strings.ToLower(event), n)
		}
		statements = append(statements, fmt.Sprintf(
			"CREATE TRIGGER %s BEFORE %s ON %s FOR EACH ROW\nBEGIN\n    IF NOT (%s) THEN\n        SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT = 'Invalid alternative reference selection';\n    END IF;\nEND;",
			qualifiedName(table.Owner, code, "mysql"), event, tableName, strings.Join(conditions, " AND ")))
	}
	return statements, nil
}

func quoteIdentifier(raw, dialect string) string {
	open, close := `"`, `"`
	switch dialect {
	case "mysql":
		open, close = "`", "`"
	case "sqlserver":
		open, close = "[", "]"
	}
	return open + strings.ReplaceAll(raw, close, close+close) + close
}

func duplicateConstraintIndex(t schema.Table, ix schema.Index) bool {
	if ix.KeyID == "primary" && strings.EqualFold(ix.Code, t.PrimaryKeyName) {
		return true
	}
	return slices.ContainsFunc(t.Keys, func(k schema.Key) bool {
		return ix.KeyID == k.ID && strings.EqualFold(ix.Code, k.Code)
	})
}

func domainCheck(expression, name string) (string, error) {
	ts, _, err := tokenize(expression)
	if err != nil || len(ts) != 1 || !singleFragment(expression, "ansi") {
		return "", fmt.Errorf("检查条件需要单条表达式")
	}
	var out strings.Builder
	start := 0
	for _, t := range ts[0] {
		if t.is("VALUE") {
			out.WriteString(expression[start:t.start])
			out.WriteString(name)
			start = t.end
		}
	}
	out.WriteString(expression[start:])
	return out.String(), nil
}

func createView(v schema.View, dialect string) (string, error) {
	tokens, err := viewTokens(v, dialect == "dameng")
	if err != nil {
		return "", err
	}
	kind := "VIEW"
	if v.Materialized {
		switch dialect {
		case "postgres", "oracle", "dameng":
			kind = "MATERIALIZED VIEW"
		default:
			return "", fmt.Errorf("%s 方言不支持该物化视图 %s", dialect, v.Label())
		}
	}
	q := func(raw string) string { return quoteIdentifier(raw, dialect) }
	name := q(v.Code)
	if v.Owner != "" && dialect != "sqlite" {
		name = q(v.Owner) + "." + name
	}
	if len(v.ColumnAliases) > 0 {
		aliases := make([]string, 0, len(v.ColumnAliases))
		for _, alias := range v.ColumnAliases {
			aliases = append(aliases, q(alias))
		}
		name += " (" + strings.Join(aliases, ", ") + ")"
	}
	if v.Materialized && dialect == "dameng" {
		tail, err := physicalTail(v.PhysicalOptions, dialect, v.Label())
		if err != nil {
			return "", err
		}
		name += tail
	}
	query := strings.TrimSpace(v.Query[:tokens[len(tokens)-1].end])
	return "CREATE " + kind + " " + name + " AS\n" + query + ";", nil
}

func selectForDDL(m schema.Model, options Options) (schema.Model, error) {
	m.Views = slices.Clone(m.Views)
	for i := range m.Views {
		m.Views[i].Dependencies = slices.Clone(m.Views[i].Dependencies)
	}
	linkViewDependencies(&m)
	selected := map[string]bool{}
	pending := slices.Clone(options.ObjectIDs)
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if selected[id] {
			continue
		}
		v, table, object := m.View(id), m.Table(id), m.PhysicalObject(id)
		if v == nil && table == nil && object == nil {
			return schema.Model{}, fmt.Errorf("找不到要生成的对象 %q", id)
		}
		selected[id] = true
		if options.IncludeDependencies && v != nil {
			pending = append(pending, v.Dependencies...)
		}
		if table != nil {
			for _, column := range table.Columns {
				if column.SequenceID != "" {
					pending = append(pending, column.SequenceID)
				}
			}
		}
		if options.IncludeDependencies && object != nil {
			if object.ParentID != "" && (m.Table(object.ParentID) != nil || m.View(object.ParentID) != nil) {
				pending = append(pending, object.ParentID)
			}
			for _, name := range []string{"TargetObject", "Table", "Owner"} {
				if id := object.Link(name); id != "" && (m.Table(id) != nil || m.View(id) != nil || m.PhysicalObject(id) != nil) {
					pending = append(pending, id)
				}
			}
		}
		if options.IncludeDependencies && !options.SkipReferences {
			for _, r := range m.References {
				if r.Child == id {
					pending = append(pending, r.Parent)
				}
			}
		}
	}
	m.Tables = slices.DeleteFunc(slices.Clone(m.Tables), func(t schema.Table) bool { return !selected[t.ID] })
	m.Views = slices.DeleteFunc(m.Views, func(v schema.View) bool { return !selected[v.ID] })
	m.PhysicalObjects = slices.DeleteFunc(slices.Clone(m.PhysicalObjects), func(o schema.Object) bool { return !selected[o.ID] })
	for i := range m.Views {
		m.Views[i].Dependencies = slices.DeleteFunc(m.Views[i].Dependencies, func(id string) bool { return !selected[id] })
	}
	incompleteGroups := map[string]bool{}
	for _, group := range schema.AlternativeReferences(m.References) {
		if slices.ContainsFunc(group, func(ref schema.Reference) bool { return !selected[ref.Parent] }) {
			for _, ref := range group {
				incompleteGroups[ref.ID] = true
			}
		}
	}
	m.References = slices.DeleteFunc(slices.Clone(m.References), func(r schema.Reference) bool {
		return !selected[r.Child] || !selected[r.Parent] || incompleteGroups[r.ID]
	})
	return m, nil
}

func literal(value, dialect string) string {
	if dialect == "mysql" {
		value = strings.ReplaceAll(value, "\\", "\\\\")
	}
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func convertType(value, dialect string) string {
	typeName := strings.ToLower(strings.TrimSpace(value))
	base, suffix, _ := strings.Cut(typeName, "(")
	base = strings.TrimSpace(base)
	if suffix != "" {
		suffix = value[strings.Index(value, "("):]
	}
	switch dialect {
	case "postgres":
		if base == "varchar2" || base == "nvarchar2" {
			return "VARCHAR" + suffix
		}
		if base == "number" {
			return "NUMERIC" + suffix
		}
	case "sqlite":
		switch base {
		case "serial", "bigserial", "smallserial":
			return "INTEGER"
		case "varchar2", "nvarchar2", "nchar", "nvarchar":
			return "TEXT"
		case "number":
			return "NUMERIC" + suffix
		}
	case "oracle":
		switch base {
		case "varchar":
			if suffix == "" {
				suffix = "(255)"
			}
			return "VARCHAR2" + suffix
		case "bigint", "bigserial":
			return "NUMBER(19)"
		case "boolean", "bool":
			return "NUMBER(1)"
		case "text":
			return "CLOB"
		}
	case "mysql":
		switch base {
		case "varchar2", "nvarchar2":
			return "VARCHAR" + suffix
		case "bytea":
			return "BLOB"
		case "bigserial":
			return "BIGINT"
		case "serial", "smallserial":
			return "INT"
		}
	}
	return value
}

// Exports preserve a single type/default fragment, including quoted strings
// and function calls. Statement boundaries and comments are rejected.
func singleFragment(s, dialect string) bool {
	var quote rune
	var depth int
	var skip bool
	for i, c := range s {
		if skip {
			skip = false
			continue
		}
		if c == 0 || c == '\n' || c == '\r' {
			return false
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			} else if c == '\\' && dialect == "mysql" {
				skip = true
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(':
			depth++
		case ')':
			if depth == 0 {
				return false
			}
			depth--
		case ';':
			return false
		case '#':
			if dialect != "dameng" {
				return false
			}
		case '-', '/':
			if strings.HasPrefix(s[i:], "--") || strings.HasPrefix(s[i:], "/*") {
				return false
			}
		default:
			if unicode.IsControl(c) && c != '\t' {
				return false
			}
		}
	}
	return quote == 0 && depth == 0 && !skip
}
