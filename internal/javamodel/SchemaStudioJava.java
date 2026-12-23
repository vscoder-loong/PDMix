import com.sun.source.tree.*;
import com.sun.source.util.JavacTask;
import com.sun.source.util.SourcePositions;
import com.sun.source.util.Trees;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.nio.file.Path;
import java.util.*;
import java.util.stream.Collectors;
import javax.lang.model.element.Modifier;
import javax.tools.*;

// Parse declarations with javac without compiling or running project sources.
class SchemaStudioJava {
    static void emit(String kind, Object... fields) {
        StringBuilder row = new StringBuilder(kind);
        for (Object field : fields) {
            String value = field == null ? "" : field.toString();
            row.append('\t').append(Base64.getEncoder().encodeToString(value.getBytes(StandardCharsets.UTF_8)));
        }
        System.out.println(row);
    }

    static String joined(List<?> items) {
        return items.stream().map(Object::toString).collect(Collectors.joining(", "));
    }

    static String modifiers(ModifiersTree modifiers) {
        return modifiers.getFlags().stream().map(Modifier::toString).collect(Collectors.joining(" "));
    }

    static String annotations(ModifiersTree modifiers) {
        return modifiers.getAnnotations().stream().map(Object::toString).collect(Collectors.joining("\n"));
    }

    static void readUnit(Trees trees, CompilationUnitTree unit) throws IOException {
        CharSequence source = unit.getSourceFile().getCharContent(true);
        SourcePositions positions = trees.getSourcePositions();
        String imports = unit.getImports().stream().map(i -> i.toString().strip()).collect(Collectors.joining("\n"));
        for (Tree declaration : unit.getTypeDecls()) {
            if (!(declaration instanceof ClassTree type)) continue;
            String kind = declaration.getKind().name();
            if (!kind.equals("CLASS") && !kind.equals("INTERFACE")) {
                emit("warning", Path.of(unit.getSourceFile().toUri()).getFileName() + " · " + type.getSimpleName() + " (" + kind + ")");
                continue;
            }
            emit("type", unit.getPackageName(), type.getSimpleName(), kind, modifiers(type.getModifiers()),
                 annotations(type.getModifiers()), joined(type.getTypeParameters()), type.getExtendsClause(),
                 joined(type.getImplementsClause()), imports, Path.of(unit.getSourceFile().toUri()),
                 joined(type.getPermitsClause()));
            for (Tree member : type.getMembers()) {
                if (member instanceof VariableTree field) {
                    emit("field", field.getName(), field.getType(), modifiers(field.getModifiers()),
                         annotations(field.getModifiers()), snippet(source, positions, unit, field.getInitializer()));
                } else if (member instanceof MethodTree method) {
                    emit("method", method.getName(), method.getReturnType(), modifiers(method.getModifiers()),
                         annotations(method.getModifiers()), joined(method.getTypeParameters()),
                         joined(method.getThrows()), snippet(source, positions, unit, method.getBody()));
                    for (VariableTree parameter : method.getParameters()) {
                        String typeName = parameter.getType().toString();
                        if (parameter.toString().contains("...") && typeName.endsWith("[]")) {
                            typeName = typeName.substring(0, typeName.length()-2) + "...";
                        }
                        emit("parameter", parameter.getName(), typeName, modifiers(parameter.getModifiers()),
                             annotations(parameter.getModifiers()));
                    }
                    if (method.getReceiverParameter() != null) emit("warning", type.getSimpleName() + " · explicit receiver parameter");
                } else if (member.getKind() != Tree.Kind.EMPTY_STATEMENT) {
                    emit("warning", type.getSimpleName() + " · " + member.getKind());
                }
            }
        }
    }

    static String snippet(CharSequence source, SourcePositions positions, CompilationUnitTree unit, Tree tree) {
        if (tree == null) return "";
        long start = positions.getStartPosition(unit, tree);
        long end = positions.getEndPosition(unit, tree);
        return start >= 0 && end >= start && end <= source.length()
            ? source.subSequence((int) start, (int) end).toString() : tree.toString();
    }

    public static void main(String[] args) throws Exception {
        var decoder = Base64.getDecoder();
        var files = new ArrayList<Path>();
        try (var stdin = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8))) {
            for (String line; (line = stdin.readLine()) != null; ) {
                files.add(Path.of(new String(decoder.decode(line), StandardCharsets.UTF_8)));
            }
        }
        JavaCompiler compiler = ToolProvider.getSystemJavaCompiler();
        var diagnostics = new DiagnosticCollector<JavaFileObject>();
        try (var manager = compiler.getStandardFileManager(diagnostics, Locale.ROOT, StandardCharsets.UTF_8)) {
            var task = (JavacTask) compiler.getTask(null, manager, diagnostics,
                List.of("-proc:none"), null, manager.getJavaFileObjectsFromPaths(files));
            var units = task.parse();
            for (var issue : diagnostics.getDiagnostics()) {
                if (issue.getKind() != Diagnostic.Kind.ERROR) continue;
                emit("error", issue.getSource().getName() + ":" + issue.getLineNumber() + " · " + issue.getMessage(Locale.ROOT));
            }
            if (diagnostics.getDiagnostics().stream().anyMatch(d -> d.getKind() == Diagnostic.Kind.ERROR)) return;
            Trees trees = Trees.instance(task);
            for (CompilationUnitTree unit : units) readUnit(trees, unit);
        }
    }
}
