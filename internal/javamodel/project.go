package javamodel

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// Generate stages an Eclipse Java project before publishing its new directory.
func Generate(model schema.Model, directory string) ([]string, error) {
	if model.Graph == nil || model.Graph.Kind != "oom" {
		return nil, fmt.Errorf("Eclipse 项目需要面向对象模型")
	}
	if err := model.CheckShape(); err != nil {
		return nil, err
	}
	target, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("项目目录已经存在：%s", target)
	}
	g := model.Graph
	byID := map[string]schema.Object{}
	children := map[string][]schema.Object{}
	edges := map[string][]schema.Object{}
	for _, o := range g.Objects {
		byID[o.ID] = o
		children[o.ParentID] = append(children[o.ParentID], o)
		if o.Class == "Realization" || o.Class == "Generalization" {
			edges[o.Link("Object2")] = append(edges[o.Link("Object2")], o)
		}
	}
	files := projectFiles(filepath.Base(target))
	paths := map[string]bool{}
	var warnings []string
	for _, o := range g.Objects {
		if o.Class != "Class" && o.Class != "Interface" {
			continue
		}
		if byID[o.ParentID].Class == "Class" || byID[o.ParentID].Class == "Interface" {
			warnings = append(warnings, "暂未生成内部类型 "+o.Code())
			continue
		}
		if slices.Contains([]string{"PrimitiveType", "DataType", "Enumeration"}, o.Attributes["Stereotype"]) {
			warnings = append(warnings, "暂未生成 "+o.Attributes["Stereotype"]+" "+o.Code())
			continue
		}
		p, err := packageName(o, byID)
		if err != nil {
			return nil, err
		}
		if !javaIdentifier(o.Code()) {
			return nil, fmt.Errorf("类型 %q 的代码不是可用的 Java 标识符", o.Code())
		}
		path := filepath.Join("src", strings.ReplaceAll(p, ".", string(filepath.Separator)), o.Code()+".java")
		if paths[strings.ToLower(path)] {
			return nil, fmt.Errorf("类型 %s 对应的 Java 文件路径重复", qualified(p, o.Code()))
		}
		paths[strings.ToLower(path)] = true
		parents := classParents(o, p, edges[o.ID], byID)
		source, err := writeType(o, p, children, parents)
		if err != nil {
			return nil, err
		}
		files[path] = source
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("模型中没有可生成的 Java 类或接口")
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".schema-studio-eclipse-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	for path, data := range files {
		destination := filepath.Join(stage, path)
		if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(destination, []byte(data), 0644); err != nil {
			return nil, err
		}
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		return nil, fmt.Errorf("项目目录已存在或不可用：%s", target)
	}
	if err := os.Rename(stage, target); err != nil {
		return nil, err
	}
	return warnings, nil
}

func projectFiles(name string) map[string]string {
	var escaped strings.Builder
	_ = xml.EscapeText(&escaped, []byte(name))
	return map[string]string{
		".project": fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<projectDescription>
  <name>%s</name>
  <buildSpec><buildCommand><name>org.eclipse.jdt.core.javabuilder</name><arguments/></buildCommand></buildSpec>
  <natures><nature>org.eclipse.jdt.core.javanature</nature></natures>
</projectDescription>
`, escaped.String()),
		".classpath": `<?xml version="1.0" encoding="UTF-8"?>
<classpath>
  <classpathentry kind="src" path="src"/>
  <classpathentry kind="con" path="org.eclipse.jdt.launching.JRE_CONTAINER/org.eclipse.jdt.internal.debug.ui.launcher.StandardVMType/JavaSE-17"/>
  <classpathentry kind="output" path="bin"/>
</classpath>
`,
		".settings/org.eclipse.jdt.core.prefs":       "eclipse.preferences.version=1\norg.eclipse.jdt.core.compiler.compliance=17\norg.eclipse.jdt.core.compiler.source=17\norg.eclipse.jdt.core.compiler.codegen.targetPlatform=17\n",
		".settings/org.eclipse.core.resources.prefs": "eclipse.preferences.version=1\nencoding/<project>=UTF-8\n",
		"build.xml": fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<project name="%s" default="compile">
  <target name="compile">
    <mkdir dir="bin"/>
    <javac srcdir="src" destdir="bin" release="17" encoding="UTF-8" includeantruntime="false"/>
  </target>
  <target name="jar" depends="compile">
    <jar destfile="project.jar" basedir="bin"/>
  </target>
</project>
`, escaped.String()),
	}
}

func javaIdentifier(name string) bool {
	if name == "" || strings.Contains(javaKeywords, " "+name+" ") {
		return false
	}
	for i, r := range name {
		if r != '_' && r != '$' && !unicode.IsLetter(r) && !(i > 0 && unicode.IsDigit(r)) {
			return false
		}
	}
	return true
}

const javaKeywords = " abstract assert boolean break byte case catch char class const continue default do double else enum extends final finally float for goto if implements import instanceof int interface long native new package private protected public return short static strictfp super switch synchronized this throw throws transient try void volatile while true false null _ record var yield permits sealed "

func packageName(o schema.Object, byID map[string]schema.Object) (string, error) {
	var parts []string
	for p := byID[o.ParentID]; p.ID != "" && p.Class != "Model"; p = byID[p.ParentID] {
		if p.Class != "Package" {
			continue
		}
		for _, part := range strings.Split(p.Code(), ".") {
			if !javaIdentifier(part) {
				return "", fmt.Errorf("包 %q 的代码不能作为 Java 包名", p.Code())
			}
		}
		parts = append(parts, p.Code())
	}
	slices.Reverse(parts)
	return strings.Join(parts, "."), nil
}

type parents struct{ extends, implements string }

func classParents(o schema.Object, p string, links []schema.Object, byID map[string]schema.Object) parents {
	if _, imported := o.Attributes["Java.Extends"]; imported {
		// The source retains qualified external and parameterized type names.
		if o.Class == "Interface" {
			return parents{extends: o.Attributes["Java.Implements"]}
		}
		return parents{o.Attributes["Java.Extends"], o.Attributes["Java.Implements"]}
	}
	var extended, implemented []string
	for _, link := range links {
		base := byID[link.Link("Object1")]
		if base.ID == "" {
			continue
		}
		path, _ := packageName(base, byID)
		name := base.Code()
		if path != p {
			name = qualified(path, name)
		}
		if link.Class == "Realization" && o.Class != "Interface" {
			implemented = append(implemented, name)
		} else {
			extended = append(extended, name)
		}
	}
	return parents{strings.Join(extended, ", "), strings.Join(implemented, ", ")}
}

func writeType(o schema.Object, pkg string, children map[string][]schema.Object, base parents) (string, error) {
	var out strings.Builder
	if pkg != "" {
		fmt.Fprintf(&out, "package %s;\n\n", pkg)
	}
	if imports := o.Attributes["Java.Imports"]; imports != "" {
		out.WriteString(imports + "\n\n")
	}
	word := strings.ToLower(o.Class)
	fmt.Fprintf(&out, "%s%s%s %s%s", annotation(o, ""), modifiers(o, "Classifier"), word, o.Code(), typeParameters(o))
	if base.extends != "" {
		out.WriteString(" extends " + base.extends)
	}
	if base.implements != "" {
		out.WriteString(" implements " + base.implements)
	}
	if permits := o.Attributes["Java.Permits"]; permits != "" {
		out.WriteString(" permits " + permits)
	}
	out.WriteString(" {\n")
	for _, child := range children[o.ID] {
		switch child.Class {
		case "Attribute":
			if !javaIdentifier(child.Code()) {
				return "", fmt.Errorf("%s 的字段代码 %q 不是 Java 标识符", o.Code(), child.Code())
			}
			dataType := propertyType(child, "DataType", "Object")
			initial := child.Attributes["InitialValue"]
			if initial == "" && child.Attributes["DefaultValue"] != "" {
				initial = child.Attributes["DefaultValue"]
				if dataType == "String" {
					initial = strconv.Quote(initial)
				}
			}
			if initial == "" && (child.Attributes["Final"] == "1" || o.Class == "Interface") && child.Attributes[javaKey] == "" {
				initial = zeroValue(dataType)
			}
			if initial != "" {
				initial = " = " + initial
			}
			fmt.Fprintf(&out, "%s    %s%s %s%s;\n", annotation(child, "    "), modifiers(child, "Attribute"), dataType, child.Code(), initial)
		case "Operation":
			if err := writeMethod(&out, o, child, children[child.ID]); err != nil {
				return "", err
			}
		}
	}
	out.WriteString("}\n")
	return out.String(), nil
}

func writeMethod(out *strings.Builder, owner, method schema.Object, children []schema.Object) error {
	name := method.Code()
	constructor := method.Attributes["Java.Name"] == "<init>" || strings.EqualFold(method.Attributes["Stereotype"], "Constructor")
	returnType := propertyType(method, "ReturnType", "void") + " "
	if constructor {
		name, returnType = owner.Code(), ""
	}
	if !javaIdentifier(name) {
		return fmt.Errorf("%s 的方法 %q 不是 Java 标识符", owner.Code(), name)
	}
	var params []string
	for _, child := range children {
		if child.Class == "Parameter" {
			if !javaIdentifier(child.Code()) {
				return fmt.Errorf("%s.%s 的参数 %q 不是 Java 标识符", owner.Code(), name, child.Code())
			}
			parts := strings.ReplaceAll(child.Attributes["Java.Annotations"], "\n", " ")
			params = append(params, strings.TrimSpace(parts+" "+child.Attributes["Java.Modifiers"]+" "+
				propertyType(child, "DataType", "Object")+" "+child.Code()))
		}
	}
	generics := typeParameters(method)
	if generics != "" {
		generics += " "
	}
	flags := modifiers(method, "Operation")
	if method.Attributes[javaKey] == "" && method.Attributes["Visibility"] == "" {
		flags = "public " + flags
	}
	fmt.Fprintf(out, "%s    %s%s%s%s(%s)", annotation(method, "    "), flags, generics, returnType, name, strings.Join(params, ", "))
	if throws := method.Attributes["Java.Throws"]; throws != "" {
		out.WriteString(" throws " + throws)
	}
	body := strings.TrimSpace(method.Attributes["TemplateBody"])
	switch {
	case strings.Contains(flags, "abstract ") || strings.Contains(flags, "native "):
		out.WriteString(";\n")
	case owner.Class == "Interface" && !strings.Contains(flags, "static ") && !strings.Contains(flags, "default ") && !strings.Contains(flags, "private "):
		out.WriteString(";\n")
	case strings.HasPrefix(body, "{") && strings.HasSuffix(body, "}"):
		out.WriteString(" " + body + "\n")
	case body != "":
		out.WriteString(" {\n        " + body + "\n    }\n")
	case returnType == "" || returnType == "void ":
		out.WriteString(" {}\n")
	default:
		out.WriteString(" { throw new UnsupportedOperationException(); }\n")
	}
	return nil
}

func modifiers(o schema.Object, prefix string) string {
	var values []string
	if v := map[string]string{"+": "public", "#": "protected", "-": "private"}[o.Attributes["Visibility"]]; v != "" {
		values = append(values, v)
	}
	for _, v := range strings.Fields(o.Attributes["Java.Modifiers"]) {
		if !slices.Contains([]string{"public", "protected", "private", "abstract", "static", "final"}, v) {
			values = append(values, v)
		}
	}
	for _, flag := range []string{"Abstract", "Static", "Final"} {
		if o.Attributes[prefix+"."+flag] == "1" || o.Attributes[flag] == "1" {
			values = append(values, strings.ToLower(flag))
		}
	}
	if len(values) == 0 {
		return ""
	}
	return strings.Join(values, " ") + " "
}

func annotation(o schema.Object, spacing string) string {
	if value := o.Attributes["Java.Annotations"]; value != "" {
		return spacing + strings.ReplaceAll(value, "\n", "\n"+spacing) + "\n"
	}
	return ""
}

func typeParameters(o schema.Object) string {
	if value := o.Attributes["Java.TypeParameters"]; value != "" {
		return "<" + value + ">"
	}
	return ""
}

func propertyType(o schema.Object, key, defaultType string) string {
	value := strings.TrimSpace(o.Attributes[key])
	if key == "DataType" && strings.TrimSpace(o.Attributes["Parameter.DataType"]) != "" {
		value = strings.TrimSpace(o.Attributes["Parameter.DataType"])
	}
	if value == "" {
		return defaultType
	}
	if o.Attributes["Array"] == "1" && !strings.HasSuffix(value, "]") && !strings.HasSuffix(value, "...") {
		value += "[]"
	}
	return value
}

func zeroValue(t string) string {
	switch t {
	case "byte", "short", "int", "long", "float", "double", "char":
		return "0"
	case "boolean":
		return "false"
	default:
		return "null"
	}
}
