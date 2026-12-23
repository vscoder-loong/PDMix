package javamodel

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const javaKey = "Java.Key"

// Reverse imports a Java directory, or refreshes its declarations in an existing OOM.
func Reverse(directory, jdk string, current *schema.Model) (schema.Model, error) {
	dir, err := filepath.Abs(directory)
	if err != nil {
		return schema.Model{}, err
	}
	if current != nil && (current.Graph == nil || current.Graph.Kind != "oom") {
		return schema.Model{}, fmt.Errorf("Java 源码只能更新面向对象模型")
	}
	fresh, err := freshModel(dir, jdk)
	if err != nil {
		return schema.Model{}, err
	}
	fresh.Graph.Objects[0].Attributes["Java.SourceDirectory"] = dir
	if current == nil {
		if err := fresh.Apply(schema.Edit{Operation: "layout"}); err != nil {
			return schema.Model{}, err
		}
		return fresh, nil
	}
	return mergeDeclarations(*current, fresh)
}

func freshModel(directory, jdk string) (schema.Model, error) {
	rows, err := parse(directory, jdk)
	if err != nil {
		return schema.Model{}, err
	}
	fresh, err := fromDeclarations(filepath.Base(directory), rows)
	if err != nil {
		return schema.Model{}, err
	}
	fresh.Graph.Objects[0].Attributes["Java.SourceDirectory"] = directory
	return fresh, nil
}

type modelBuilder struct {
	model   schema.Model
	byKey   map[string]int
	pending []inheritance
}

type inheritance struct {
	classIndex  int
	packageName string
	extended    string
	implemented string
	imports     string
}

func fromDeclarations(name string, rows []declaration) (schema.Model, error) {
	m, err := schema.NewGraph(name, "oom")
	if err != nil {
		return m, err
	}
	m.Graph.Target, m.Source.Format, m.Source.Target = "Java", "Java 源码", "Java"
	b := modelBuilder{model: m, byKey: map[string]int{}}
	var owner, member int
	parameterIndex := 0
	methodBase := ""
	for _, record := range rows {
		v := record.values
		// Include parameter types in an operation's identity, preserving overloads.
		if record.kind != "parameter" && methodBase != "" {
			o := &b.model.Graph.Objects[member]
			o.Attributes[javaKey] = methodBase + ")"
			methodBase = ""
		}
		switch record.kind {
		case "type":
			parent := b.addPackage(v[0])
			class := "Class"
			if v[2] == "INTERFACE" {
				class = "Interface"
			}
			key := "type:" + qualified(v[0], v[1])
			if _, exists := b.byKey[key]; exists {
				return m, fmt.Errorf("源码目录中存在重复类型 %s", qualified(v[0], v[1]))
			}
			owner = b.append(key, class, parent, class+"es", v[1], map[string]string{
				"Java.Annotations": v[4], "Java.TypeParameters": v[5], "Java.Extends": v[6],
				"Java.Implements": v[7], "Java.Imports": v[8], "Java.SourceFile": v[9], "Java.Permits": v[10],
			})
			o := &b.model.Graph.Objects[owner]
			if class == "Interface" {
				o.Collection = "Interfaces"
			}
			addModifiers(o, v[3])
			b.pending = append(b.pending, inheritance{owner, v[0], v[6], v[7], v[8]})
		case "field":
			p := b.model.Graph.Objects[owner]
			i := b.append(p.Attributes[javaKey]+"/field:"+v[0], "Attribute", p.ID, "Attributes", v[0],
				map[string]string{"DataType": v[1], "Java.Annotations": v[3], "InitialValue": v[4]})
			addModifiers(&b.model.Graph.Objects[i], v[2])
		case "method":
			p := b.model.Graph.Objects[owner]
			n := v[0]
			if n == "<init>" {
				n = p.Code()
			}
			methodBase = p.Attributes[javaKey] + "/method:" + v[0] + "("
			parameterIndex = 0
			member = b.append("", "Operation", p.ID, "Operations", n, map[string]string{
				"Java.Name": v[0], "ReturnType": v[1], "Java.Annotations": v[3], "Java.TypeParameters": v[4],
				"Java.Throws": v[5], "TemplateBody": v[6],
			})
			addModifiers(&b.model.Graph.Objects[member], v[2])
		case "parameter":
			p := b.model.Graph.Objects[member]
			if parameterIndex > 0 {
				methodBase += ","
			}
			methodBase += v[1]
			// The final method identity is supplied after all parameters are read.
			b.append("", "Parameter", p.ID, "Parameters", v[0], map[string]string{
				"DataType": v[1], "Parameter.DataType": v[1], "Java.Modifiers": v[2], "Java.Annotations": v[3], "ParameterType": "I",
			})
			parameterIndex++
		case "warning":
			b.model.Source.Warnings = append(b.model.Source.Warnings, "Java 源码含暂未建模的声明："+v[0])
		}
	}
	if methodBase != "" {
		b.model.Graph.Objects[member].Attributes[javaKey] = methodBase + ")"
	}
	if len(b.pending) == 0 {
		return m, fmt.Errorf("未找到可建模的顶层 Java 类或接口")
	}
	g := b.model.Graph
	operations := map[string]string{}
	for _, o := range g.Objects {
		if o.Class == "Operation" {
			operations[o.ID] = o.Attributes[javaKey]
		}
	}
	for i, o := range g.Objects {
		if o.Class == "Parameter" {
			g.Objects[i].Attributes[javaKey] = operations[o.ParentID] + "/param:" + o.Code()
		}
	}
	for _, entry := range b.pending {
		b.addInheritance(entry)
	}
	return b.model, b.model.CheckShape()
}

func (b *modelBuilder) addPackage(path string) string {
	parent := b.model.Graph.RootID
	if path == "" {
		return parent
	}
	prefix := ""
	for _, part := range strings.Split(path, ".") {
		prefix = qualified(prefix, part)
		key := "package:" + prefix
		index, found := b.byKey[key]
		if !found {
			index = b.append(key, "Package", parent, "Packages", part, nil)
		}
		parent = b.model.Graph.Objects[index].ID
	}
	return parent
}

func (b *modelBuilder) append(key, class, parent, collection, name string, attrs map[string]string) int {
	attrs = maps.Clone(attrs)
	if attrs == nil {
		attrs = map[string]string{}
	}
	id := schema.NewID()
	attrs["Name"], attrs["Code"], attrs["ObjectID"], attrs[javaKey] = name, name, strings.ToUpper(id), key
	index := len(b.model.Graph.Objects)
	b.model.Graph.Objects = append(b.model.Graph.Objects, schema.Object{
		ID: id, Class: class, ParentID: parent, Collection: collection, Attributes: attrs,
	})
	if key != "" {
		b.byKey[key] = index
	}
	return index
}

func addModifiers(o *schema.Object, value string) {
	o.Attributes["Java.Modifiers"] = value
	for _, modifier := range strings.Fields(value) {
		switch modifier {
		case "public":
			o.Attributes["Visibility"] = "+"
		case "protected":
			o.Attributes["Visibility"] = "#"
		case "private":
			o.Attributes["Visibility"] = "-"
		case "static", "abstract":
			prefix := o.Class
			if o.Class == "Class" || o.Class == "Interface" {
				prefix = "Classifier"
			}
			o.Attributes[prefix+"."+strings.ToUpper(modifier[:1])+modifier[1:]] = "1"
		case "final":
			o.Attributes["Final"] = "1"
		}
	}
	if o.Attributes["Visibility"] == "" {
		o.Attributes["Visibility"] = "*"
	}
}

func (b *modelBuilder) addInheritance(entry inheritance) {
	g := b.model.Graph
	child := g.Objects[entry.classIndex]
	baseNames := append(splitTypes(entry.extended), splitTypes(entry.implemented)...)
	for _, base := range baseNames {
		name, _, _ := strings.Cut(base, "<")
		name = strings.TrimSpace(name)
		candidates := []string{name, qualified(entry.packageName, name)}
		for _, line := range strings.Split(entry.imports, "\n") {
			target := strings.TrimSuffix(strings.TrimPrefix(line, "import "), ";")
			if strings.HasSuffix(target, "."+name) {
				candidates = append(candidates, target)
			}
		}
		for _, candidate := range candidates {
			index, ok := b.byKey["type:"+candidate]
			if !ok {
				continue
			}
			parent := g.Objects[index]
			class := "Generalization"
			if parent.Class == "Interface" && child.Class == "Class" {
				class = "Realization"
			}
			key := child.Attributes[javaKey] + "/" + class + ":" + parent.Attributes[javaKey]
			i := b.append(key, class, child.ParentID, class+"s", child.Code()+" → "+parent.Code(), nil)
			g.Objects[i].References = map[string][]schema.ObjectReference{
				"Object1": {{Class: parent.Class, ID: parent.ID}}, "Object2": {{Class: child.Class, ID: child.ID}},
			}
			break
		}
	}
}

func splitTypes(value string) []string {
	var values []string
	start, depth := 0, 0
	for i, r := range value {
		switch r {
		case '<':
			depth++
		case '>':
			depth--
		case ',':
			if depth == 0 {
				values = append(values, strings.TrimSpace(value[start:i]))
				start = i + 1
			}
		}
	}
	if tail := strings.TrimSpace(value[start:]); tail != "" {
		values = append(values, tail)
	}
	return values
}

func qualified(parent, name string) string {
	if parent == "" {
		return name
	}
	return parent + "." + name
}

func mergeDeclarations(current, fresh schema.Model) (schema.Model, error) {
	raw, err := json.Marshal(current)
	if err != nil {
		return current, err
	}
	m, err := schema.Decode(raw)
	if err != nil {
		return current, err
	}
	g := m.Graph
	next := fresh.Graph
	directory := next.Objects[0].Attributes["Java.SourceDirectory"]
	root := g.Object(g.RootID)
	sameScope := root.Attributes["Java.SourceDirectory"] == directory
	root.Attributes["Java.SourceDirectory"] = directory
	g.Target = "Java"
	known := declarationKeys(*g)
	oldByKey := make(map[string]schema.Object, len(known))
	for _, o := range g.Objects {
		if key := known[o.ID]; key != "" {
			if _, duplicate := oldByKey[key]; duplicate {
				return current, fmt.Errorf("面向对象模型中存在重复 Java 声明 %s", key)
			}
			oldByKey[key] = o
		}
	}
	idMap := map[string]string{next.RootID: g.RootID, next.DefaultDiagram(): g.DefaultDiagram()}
	use := map[string]bool{}
	for _, o := range next.Objects[2:] {
		if prior := oldByKey[o.Attributes[javaKey]]; prior.ID != "" {
			idMap[o.ID] = prior.ID
			use[prior.ID] = true
		}
	}
	removed := map[string]bool{}
	for _, o := range g.Objects {
		if sameScope && !use[o.ID] && o.Class != "Package" && o.Attributes[javaKey] != "" {
			removed[o.ID] = true
		}
	}
	// Parent ordering is not guaranteed for native PowerDesigner documents.
	for _, o := range g.Objects {
		parent := o.ParentID
		for parent != "" && parent != g.RootID {
			if removed[parent] {
				removed[o.ID] = true
				break
			}
			prior := g.Object(parent)
			if prior == nil {
				break
			}
			parent = prior.ParentID
		}
	}
	position := make(map[string]int, len(g.Objects))
	for i, o := range g.Objects {
		position[o.ID] = i
	}
	var newTypes []schema.Object
	for _, imported := range next.Objects[2:] {
		if id := idMap[imported.ParentID]; id != "" {
			imported.ParentID = id
		}
		for _, refs := range imported.References {
			for i := range refs {
				if id := idMap[refs[i].ID]; id != "" {
					refs[i].ID = id
				}
			}
		}
		if id := idMap[imported.ID]; id != "" {
			prior := &g.Objects[position[id]]
			mergeObject(prior, imported)
		} else {
			g.Objects = append(g.Objects, imported)
			if imported.Class == "Class" || imported.Class == "Interface" {
				newTypes = append(newTypes, imported)
			}
		}
	}
	g.Objects = slices.DeleteFunc(g.Objects, func(o schema.Object) bool {
		return removed[o.ID] || (o.Collection == "Symbols" && removed[o.Link("Object")])
	})
	for i := range g.Objects {
		o := &g.Objects[i]
		for name, refs := range o.References {
			o.References[name] = slices.DeleteFunc(refs, func(ref schema.ObjectReference) bool { return removed[ref.ID] })
		}
	}
	m.Source.Warnings = append(slices.DeleteFunc(m.Source.Warnings, func(s string) bool {
		return strings.HasPrefix(s, "Java 源码含暂未建模")
	}), fresh.Source.Warnings...)
	if !slices.ContainsFunc(g.Objects, func(o schema.Object) bool { return o.Collection == "Symbols" }) {
		if err := m.Apply(schema.Edit{Operation: "layout"}); err != nil {
			return current, err
		}
	} else if len(newTypes) > 0 {
		diagram := g.DefaultDiagram()
		canvas := g.Canvas(diagram)
		y := 0.0
		for _, card := range canvas.Tables {
			y = max(y, card.Position.Y+350)
		}
		for i, o := range newTypes {
			x := float64(i%5) * 330
			top := y + float64(i/5)*350
			g.Objects = append(g.Objects, schema.Object{
				ID: schema.NewID(), Class: o.Class + "Symbol", ParentID: diagram, Collection: "Symbols",
				Attributes: map[string]string{"Rect": fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", x*50, top*50, (x+254)*50, (top+124)*50)},
				References: map[string][]schema.ObjectReference{"Object": {{ID: o.ID, Class: o.Class}}},
			})
		}
	}
	return m, m.CheckShape()
}

func mergeObject(old *schema.Object, in schema.Object) {
	for key := range old.Attributes {
		switch key {
		case "Visibility", "DataType", "Parameter.DataType", "ReturnType", "InitialValue", "TemplateBody", "Final",
			"Operation.Abstract", "Operation.Static", "Attribute.Static", "Classifier.Abstract":
			delete(old.Attributes, key)
		default:
			if strings.HasPrefix(key, "Java.") {
				delete(old.Attributes, key)
			}
		}
	}
	for key, value := range in.Attributes {
		if key != "ObjectID" && key != "Name" && key != "Code" {
			old.Attributes[key] = value
		}
	}
	if len(in.References) != 0 {
		if old.References == nil {
			old.References = map[string][]schema.ObjectReference{}
		}
		maps.Copy(old.References, in.References)
	}
}

func declarationKeys(g schema.Graph) map[string]string {
	byID := map[string]schema.Object{}
	children := map[string][]schema.Object{}
	keys := map[string]string{}
	for _, o := range g.Objects {
		byID[o.ID] = o
		children[o.ParentID] = append(children[o.ParentID], o)
	}
	var key func(schema.Object) string
	key = func(o schema.Object) string {
		if value := keys[o.ID]; value != "" {
			return value
		}
		value := o.Attributes[javaKey]
		if value == "" {
			switch o.Class {
			case "Package":
				value = "package:" + qualified(strings.TrimPrefix(key(byID[o.ParentID]), "package:"), o.Code())
			case "Class", "Interface":
				if p := byID[o.ParentID]; p.Class == "Model" || p.Class == "Package" {
					value = "type:" + qualified(strings.TrimPrefix(key(p), "package:"), o.Code())
				}
			case "Attribute", "Operation", "Parameter":
				value = memberKey(o, key(byID[o.ParentID]), children[o.ID])
			}
		}
		if value != "" {
			keys[o.ID] = value
		}
		return value
	}
	for _, o := range g.Objects {
		key(o)
	}
	return keys
}

func memberKey(o schema.Object, parent string, children []schema.Object) string {
	if parent == "" {
		return ""
	}
	switch o.Class {
	case "Attribute":
		return parent + "/field:" + o.Code()
	case "Parameter":
		return parent + "/param:" + o.Code()
	}
	var types []string
	for _, child := range children {
		if child.Class == "Parameter" {
			types = append(types, child.Attributes["DataType"])
		}
	}
	name := o.Code()
	if o.Attributes["Stereotype"] == "Constructor" {
		name = "<init>"
	}
	return parent + "/method:" + name + "(" + strings.Join(types, ",") + ")"
}
