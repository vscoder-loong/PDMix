package uml

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type classifierSpec struct {
	class, collection, stereotype string
}

var classifiers = map[string]classifierSpec{
	"Model": {"Package", "Packages", ""}, "Package": {"Package", "Packages", ""},
	"Class": {"Class", "Classes", ""}, "AssociationClass": {"Class", "Classes", ""},
	"Interface": {"Interface", "Interfaces", ""}, "DataType": {"Class", "Classes", "DataType"},
	"Enumeration": {"Class", "Classes", "Enum"}, "PrimitiveType": {"Class", "Classes", "PrimitiveType"},
	"Stereotype": {"Class", "Classes", "Stereotype"}, "Actor": {"Actor", "Actors", ""},
	"UseCase": {"UseCase", "UseCases", ""}, "Component": {"Component", "Components", ""},
	"Node": {"Node", "Nodes", ""}, "Device": {"Node", "Nodes", "Device"},
	"ExecutionEnvironment":  {"Node", "Nodes", "ExecutionEnvironment"},
	"Artifact":              {"FileObject", "Files", "Artifact"},
	"InstanceSpecification": {"UMLObject", "Model.Objects", ""},
}

var visibility = map[string]string{"public": "+", "protected": "#", "private": "-", "package": "*"}
var directions = map[string]string{"in": "I", "out": "O", "inout": "IO"}
var aggregation = map[string]string{"none": "N", "shared": "A", "composite": "C"}

type graphReader struct {
	model         schema.Model
	xmlIDs        map[string]*element
	xmlOwners     map[*element]*element
	objectIndexes map[*element]int
	roles         map[*element]bool
	conditions    map[*element]bool
	memberEnds    []string
	parents       map[int]int
	rejected      map[string]int
	notes         map[string]bool
	relationships []relationship
	types         []typeReference
}

type relationship struct {
	node   *element
	parent int
	owner  *element
}

type typeReference struct {
	index   int
	source  *element
	nameKey string
	role    string
}

func toModel(root *element, name, format, version string, diagrams []diagramHint, notices []string) (schema.Model, error) {
	m, err := schema.NewGraph(first(root.attrs["name"], name), "oom")
	if err != nil {
		return schema.Model{}, err
	}
	m.Source.Format, m.Source.Version = format, version
	r := graphReader{model: m, xmlIDs: map[string]*element{}, xmlOwners: map[*element]*element{}, objectIndexes: map[*element]int{},
		roles: map[*element]bool{}, conditions: map[*element]bool{}, parents: map[int]int{}, rejected: map[string]int{}, notes: map[string]bool{}}
	for _, note := range notices {
		r.notes[note] = true
	}
	if err := r.index(root); err != nil {
		return schema.Model{}, err
	}
	for _, id := range r.memberEnds {
		if node := r.xmlIDs[localID(id)]; node != nil {
			r.roles[node] = true
		}
	}
	r.objectIndexes[root] = 0
	m.Graph.Objects[0].Attributes["Comment"] = comment(root)
	copyAttribute(m.Graph.Objects[0].Attributes, "UML.XMIID", root.attrs["xmi:id"])
	r.walk(root, 0, nil)
	for _, link := range r.relationships {
		r.addRelationship(link)
	}
	for _, entry := range r.types {
		r.addType(entry)
	}
	for _, class := range slices.Sorted(maps.Keys(r.rejected)) {
		r.notes[fmt.Sprintf("未转换 %d 个 %s 对象", r.rejected[class], class)] = true
	}
	r.model.Source.Warnings = slices.Sorted(maps.Keys(r.notes))
	r.model.Normalize()
	if err := r.model.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	r.makeDiagrams(diagrams)
	return r.model, r.model.CheckShape()
}

func (r *graphReader) index(node *element) error {
	if id := node.attrs["xmi:id"]; id != "" {
		if r.xmlIDs[id] != nil {
			return fmt.Errorf("模型含有重复标识 %q", id)
		}
		r.xmlIDs[id] = node
	}
	for _, child := range node.children {
		if child.tag == "ownedAttribute" {
			r.xmlOwners[child] = node
		}
		if err := r.index(child); err != nil {
			return err
		}
	}
	if node.kind() == "Association" || node.kind() == "AssociationClass" {
		r.memberEnds = append(r.memberEnds, node.values("memberEnd")...)
	}
	return nil
}

func (r *graphReader) ref(node *element) schema.ObjectReference {
	if index, ok := r.objectIndexes[node]; ok {
		obj := r.model.Graph.Objects[index]
		return schema.ObjectReference{Class: obj.Class, ID: obj.ID}
	}
	return schema.ObjectReference{}
}

func (r *graphReader) append(node *element, parent int, class, collection string) int {
	name := node.attrs["name"]
	attrs := map[string]string{
		"Name": name, "Code": name, "ObjectID": strings.ToUpper(schema.NewID()),
	}
	copyAttribute(attrs, "Comment", comment(node))
	copyAttribute(attrs, "UML.XMIID", node.attrs["xmi:id"])
	if ext := node.child("Extension"); ext != nil {
		if meta := ext.child("schemaStudio"); meta != nil && ext.attrs["extender"] == "Schema Studio" {
			copyAttribute(attrs, "Name", meta.attrs["name"])
			copyAttribute(attrs, "Code", meta.attrs["code"])
			copyAttribute(attrs, "Stereotype", meta.attrs["stereotype"])
			for _, key := range []string{"TemplateBody", "PreCondition", "PostCondition", "Throws"} {
				copyAttribute(attrs, key, meta.attrs[key])
			}
		}
	}
	copyAttribute(attrs, "Stereotype", node.attrs["stereotype"])
	copyAttribute(attrs, "Visibility", visibility[node.attrs["visibility"]])
	objects := r.model.Graph.Objects
	index := len(objects)
	r.model.Graph.Objects = append(objects, schema.Object{
		ID: schema.NewID(), Class: class, ParentID: objects[parent].ID,
		Collection: collection, Attributes: attrs,
	})
	r.objectIndexes[node] = index
	r.parents[index] = parent
	return index
}

func (r *graphReader) walk(node *element, parent int, owner *element) {
	for _, child := range node.children {
		kind := child.kind()
		switch kind {
		case "Association", "Generalization", "InterfaceRealization", "Realization", "Dependency", "Usage", "Include", "Extend":
			r.relationships = append(r.relationships, relationship{child, parent, owner})
		case "Operation", "Parameter", "Property", "Port", "EnumerationLiteral":
			r.addMember(child, parent, node)
		default:
			if def, ok := classifiers[kind]; ok {
				index := r.addClassifier(child, parent, def)
				if kind == "AssociationClass" {
					r.relationships = append(r.relationships, relationship{child, parent, owner})
				}
				r.walk(child, index, child)
			} else if !r.conditions[child] && (child.tag == "packagedElement" || child.tag == "nestedClassifier" || child.tag == "ownedBehavior" ||
				child.tag == "ownedRule" || child.tag == "profileApplication") {
				r.rejected[first(kind, child.tag)]++
			}
		}
	}
}

func (r *graphReader) addClassifier(node *element, parent int, def classifierSpec) int {
	parentClass := r.model.Graph.Objects[parent].Class
	if parentClass == "Class" || parentClass == "Interface" {
		if def.class == "Class" || def.class == "Interface" {
			def.collection = "Inner" + def.collection
		}
	}
	index := r.append(node, parent, def.class, def.collection)
	attrs := r.model.Graph.Objects[index].Attributes
	copyAttribute(attrs, "Classifier.Abstract", pdBool(node.attrs["isAbstract"]))
	copyAttribute(attrs, "Stereotype", def.stereotype)
	if def.class == "UMLObject" {
		r.types = append(r.types, typeReference{index, node, "", "InstantiationClass"})
	}
	return index
}

func (r *graphReader) addMember(node *element, parent int, owner *element) {
	if node.attrs["xmi:idref"] != "" || node.tag == "ownedEnd" || r.roles[node] || len(node.values("association")) != 0 {
		return
	}
	kind := node.kind()
	switch kind {
	case "Operation":
		index := r.append(node, parent, "Operation", "Operations")
		attrs := r.model.Graph.Objects[index].Attributes
		copyAttribute(attrs, "Operation.Abstract", pdBool(node.attrs["isAbstract"]))
		copyAttribute(attrs, "Operation.Static", pdBool(node.attrs["isStatic"]))
		copyAttribute(attrs, "Operation.Readonly", pdBool(node.attrs["isQuery"]))
		copyAttribute(attrs, "Final", pdBool(node.attrs["isLeaf"]))
		for _, condition := range []struct{ tag, key string }{
			{"bodyCondition", "TemplateBody"}, {"precondition", "PreCondition"}, {"postcondition", "PostCondition"},
		} {
			child := node.child(condition.tag)
			if child == nil {
				child = r.xmlIDs[localID(node.attrs[condition.tag])]
			}
			if child == nil {
				continue
			}
			if referenced := r.xmlIDs[localID(first(child.attrs["xmi:idref"], child.attrs["href"]))]; referenced != nil {
				child = referenced
			}
			if spec := child.child("specification"); spec != nil {
				body := spec.child("body")
				value := spec.attrs["value"]
				if body != nil {
					value = first(value, body.text)
				}
				copyAttribute(attrs, condition.key, value)
				r.conditions[child] = true
			}
		}
		r.walk(node, index, owner)
	case "Parameter":
		if node.attrs["direction"] == "return" {
			r.types = append(r.types, typeReference{parent, node, "ReturnType", "ObjectReturnType"})
			attrs := r.model.Graph.Objects[parent].Attributes
			copyAttribute(attrs, "UML.ReturnMultiplicity", multiplicity(node))
			if bound(node, "upper") == "*" {
				attrs["Array"] = "1"
			}
			return
		}
		index := r.append(node, parent, "Parameter", "Parameters")
		attrs := r.model.Graph.Objects[index].Attributes
		attrs["ParameterType"] = first(directions[node.attrs["direction"]], "I")
		copyAttribute(attrs, "DefaultValue", defaultValue(node))
		copyAttribute(attrs, "Multiplicity", multiplicity(node))
		r.types = append(r.types, typeReference{index, node, "Parameter.DataType", "ObjectDataType"})
	case "Property", "Port", "EnumerationLiteral":
		class, collection := "Attribute", "Attributes"
		if kind == "Port" {
			class, collection = "Port", "Ports"
		} else if node.attrs["aggregation"] == "composite" {
			class, collection = "Part", "Parts"
		}
		index := r.append(node, parent, class, collection)
		attrs := r.model.Graph.Objects[index].Attributes
		copyAttribute(attrs, "Multiplicity", multiplicity(node))
		copyAttribute(attrs, "DefaultValue", defaultValue(node))
		copyAttribute(attrs, "Attribute.Static", pdBool(node.attrs["isStatic"]))
		copyAttribute(attrs, "Derived", pdBool(node.attrs["isDerived"]))
		copyAttribute(attrs, "Attribute.Readonly", pdBool(node.attrs["isReadOnly"]))
		copyAttribute(attrs, "UML.Ordered", node.attrs["isOrdered"])
		copyAttribute(attrs, "UML.Unique", node.attrs["isUnique"])
		copyAttribute(attrs, "UML.Aggregation", node.attrs["aggregation"])
		if kind == "Port" {
			copyAttribute(attrs, "Service", pdBool(node.attrs["isService"]))
			copyAttribute(attrs, "Behaviour", pdBool(node.attrs["isBehavior"]))
		}
		r.types = append(r.types, typeReference{index, node, "DataType", "ObjectDataType"})
	}
}

func copyAttribute(attrs map[string]string, key, value string) {
	if value != "" {
		attrs[key] = value
	}
}

func pdBool(s string) string {
	switch s {
	case "true", "1":
		return "1"
	case "false", "0":
		return "0"
	}
	return ""
}

func comment(node *element) string {
	var parts []string
	for _, child := range node.children {
		if child.tag == "ownedComment" {
			body := child.attrs["body"]
			if text := child.child("body"); text != nil {
				body = first(body, text.text)
			}
			if body != "" {
				parts = append(parts, body)
			}
		}
	}
	return strings.Join(parts, "\n\n")
}

func localID(ref string) string {
	if strings.HasPrefix(ref, "#") {
		return ref[1:]
	}
	if strings.ContainsAny(ref, "/:#") {
		return ""
	}
	return ref
}

func (r *graphReader) lookup(node *element, role string) schema.ObjectReference {
	values := node.values(role)
	if len(values) > 1 {
		r.notes["部分关系包含多个 "+role+" 端点，已采用第一个"] = true
	}
	if len(values) > 0 {
		return r.ref(r.xmlIDs[localID(values[0])])
	}
	return schema.ObjectReference{}
}

func (r *graphReader) addType(entry typeReference) {
	role := "type"
	if entry.role == "InstantiationClass" {
		role = "classifier"
	}
	values := entry.source.values(role)
	if len(values) == 0 {
		return
	}
	obj := &r.model.Graph.Objects[entry.index]
	if ref := r.lookup(entry.source, role); ref.ID != "" {
		r.link(entry.index, entry.role, ref)
		if entry.nameKey != "" {
			obj.Attributes[entry.nameKey] = r.xmlIDs[localID(values[0])].attrs["name"]
		}
		return
	}
	path, target, hasFragment := strings.Cut(values[0], "#")
	label := first(target, values[0])
	if entry.nameKey != "" {
		obj.Attributes[entry.nameKey] = label
		if hasFragment && path != "" {
			obj.Attributes["UML."+entry.nameKey+"Href"] = values[0]
			if child := entry.source.child("type"); child != nil {
				copyAttribute(obj.Attributes, "UML."+entry.nameKey+"HrefKind", child.kind())
			}
			if !strings.HasPrefix(path, "pathmap://UML_LIBRARIES/") {
				r.notes["外部类型引用已保留原位置："+path] = true
			}
		} else {
			r.notes["未解析的数据类型引用："+label] = true
		}
	} else {
		r.notes["未找到实例的分类器："+label] = true
	}
}

func (r *graphReader) link(index int, role string, ref schema.ObjectReference) {
	obj := &r.model.Graph.Objects[index]
	if obj.References == nil {
		obj.References = map[string][]schema.ObjectReference{}
	}
	obj.References[role] = append(obj.References[role], ref)
}

func bound(node *element, name string) string {
	value := node.attrs[name]
	if child := node.child(name + "Value"); child != nil {
		value = first(child.attrs["value"], strings.TrimSpace(child.text), "0")
	}
	if value == "-1" {
		return "*"
	}
	return value
}

func multiplicity(node *element) string {
	lower, upper := bound(node, "lower"), bound(node, "upper")
	if lower == "" && upper == "" {
		return ""
	}
	lower, upper = first(lower, "1"), first(upper, "1")
	if lower == upper {
		return lower
	}
	return lower + ".." + upper
}

func defaultValue(node *element) string {
	if child := node.child("defaultValue"); child != nil {
		if body := child.child("body"); body != nil {
			return first(child.attrs["value"], body.text)
		}
		return first(child.attrs["value"], child.attrs["body"], child.text)
	}
	return node.attrs["default"]
}

func (r *graphReader) addRelationship(link relationship) {
	node, kind := link.node, link.node.kind()
	var a, b schema.ObjectReference
	var ends []*element
	class, collection, stereotype := kind, kind+"s", ""
	switch kind {
	case "Association", "AssociationClass":
		ends = r.associationEnds(node)
		if len(ends) != 2 {
			r.rejected[kind]++
			return
		}
		a, b = r.lookup(ends[0], "type"), r.lookup(ends[1], "type")
		class, collection = "Association", "Associations"
		if a.Class == "UseCase" || a.Class == "Actor" || b.Class == "UseCase" || b.Class == "Actor" {
			class, collection = "UseCaseAssociation", "UseCaseAssociations"
		}
	case "Generalization":
		a, b = r.lookup(node, "general"), r.ref(link.owner)
	case "InterfaceRealization", "Realization":
		a, b = r.lookup(node, "contract"), r.lookup(node, "implementingClassifier")
		if a.ID == "" {
			a = r.lookup(node, "supplier")
		}
		if b.ID == "" {
			b = r.lookup(node, "client")
		}
		if b.ID == "" {
			b = r.ref(link.owner)
		}
		class, collection = "Realization", "Realizations"
	case "Include", "Extend":
		role := "addition"
		if kind == "Extend" {
			role = "extendedCase"
		}
		a, b = r.lookup(node, role), r.ref(link.owner)
		class, collection, stereotype = "Dependency", "Dependencies", strings.ToLower(kind)
	case "Dependency", "Usage":
		a, b = r.lookup(node, "supplier"), r.lookup(node, "client")
		class, collection = "Dependency", "Dependencies"
		if kind == "Usage" {
			stereotype = "usage"
		}
	}
	if a.ID == "" || b.ID == "" {
		r.notes[fmt.Sprintf("%s %q 缺少可解析的端点", kind, first(node.attrs["name"], node.attrs["xmi:id"]))] = true
		return
	}
	parent := link.parent
	if link.owner != nil && classifiers[link.owner.kind()].class != "Package" {
		objects := r.model.Graph.Objects
		if ownerIndex, ok := r.objectIndexes[link.owner]; ok && ownerIndex == parent {
			// The original generalization is a child of its UML classifier.
			// PowerDesigner owns the relationship in the enclosing package or class.
			parent = r.parents[parent]
		}
		if objects[parent].Class == "Class" || objects[parent].Class == "Interface" {
			collection = "Inner" + collection
		}
	}
	classIndex := r.objectIndexes[node]
	classRef := r.ref(node)
	index := r.append(node, parent, class, collection)
	if classRef.ID != "" && kind == "AssociationClass" {
		r.objectIndexes[node] = classIndex
		delete(r.model.Graph.Objects[index].Attributes, "UML.XMIID")
		r.link(index, "AssociationClass", classRef)
	}
	r.link(index, "Object1", a)
	r.link(index, "Object2", b)
	attrs := r.model.Graph.Objects[index].Attributes
	copyAttribute(attrs, "Stereotype", stereotype)
	if len(ends) == 2 {
		r.readRole(attrs, "A", "B", node, ends[0])
		r.readRole(attrs, "B", "A", node, ends[1])
		if owner := r.ref(r.xmlOwners[ends[0]]); owner.ID != "" {
			r.link(index, "RoleAOwner", owner)
		}
		if owner := r.ref(r.xmlOwners[ends[1]]); owner.ID != "" {
			r.link(index, "RoleBOwner", owner)
		}
	}
}

func (r *graphReader) associationEnds(node *element) []*element {
	ends := []*element{}
	for _, id := range node.values("memberEnd") {
		end := r.xmlIDs[localID(id)]
		if end == nil {
			return nil
		}
		ends = append(ends, end)
	}
	if len(ends) != 0 {
		return ends
	}
	for _, child := range node.children {
		if child.tag == "ownedEnd" && child.attrs["xmi:idref"] == "" {
			ends = append(ends, child)
		}
	}
	return ends
}

func (r *graphReader) readRole(attrs map[string]string, side, opposite string, node, role *element) {
	prefix := "Role" + side
	copyAttribute(attrs, prefix+"Name", role.attrs["name"])
	copyAttribute(attrs, prefix+"Visibility", visibility[role.attrs["visibility"]])
	copyAttribute(attrs, prefix+"Multiplicity", multiplicity(role))
	copyAttribute(attrs, prefix+"InitialValue", defaultValue(role))
	copyAttribute(attrs, "Role"+opposite+"Indicator", aggregation[role.attrs["aggregation"]])
	if pdBool(role.attrs["isOrdered"]) == "1" {
		attrs[prefix+"Ordering"] = "O"
	} else if pdBool(role.attrs["isOrdered"]) == "0" {
		attrs[prefix+"Ordering"] = "U"
	}
	if role.attrs["isReadOnly"] == "true" {
		attrs[prefix+"Changeability"] = "F"
	}
	navigable := slices.Contains(node.values("navigableOwnedEnd"), role.attrs["xmi:id"]) || role.tag == "ownedAttribute"
	if role.attrs["isNavigable"] != "" {
		navigable = role.attrs["isNavigable"] == "true"
	}
	attrs[prefix+"Navigability"] = "0"
	if navigable {
		attrs[prefix+"Navigability"] = "1"
	}
}

type diagramHint struct {
	name, class, collection string
	nodes                   map[*element]schema.Point
}

func (r *graphReader) makeDiagrams(hints []diagramHint) {
	g := r.model.Graph
	if len(hints) > 0 {
		for i, hint := range hints {
			positions := map[string]schema.Point{}
			for node, position := range hint.nodes {
				if ref := r.ref(node); ref.ID != "" {
					positions[ref.ID] = position
				}
			}
			r.addDiagram(hint.name, hint.class, hint.collection, i == 0, func(o schema.Object) bool {
				_, ok := positions[o.ID]
				return ok
			}, positions)
		}
		return
	}
	kind := func(o schema.Object) string {
		switch o.Class {
		case "Actor", "UseCase":
			return "UseCase"
		case "Node", "FileObject":
			return "Deployment"
		case "UMLObject":
			return "Object"
		case "Package", "Class", "Interface", "Component":
			if o.Attributes["Stereotype"] != "PrimitiveType" {
				return "Class"
			}
		}
		return ""
	}
	r.addDiagram("类图", "ClassDiagram", "ClassDiagrams", true, func(o schema.Object) bool {
		return kind(o) == "Class"
	}, nil)
	for _, entry := range []struct{ name, key string }{{"用例图", "UseCase"}, {"部署图", "Deployment"}, {"对象图", "Object"}} {
		if slices.ContainsFunc(g.Objects, func(o schema.Object) bool { return kind(o) == entry.key }) {
			r.addDiagram(entry.name, entry.key+"Diagram", entry.key+"Diagrams", false, func(o schema.Object) bool {
				return kind(o) == entry.key
			}, nil)
		}
	}
}

func (r *graphReader) addDiagram(name, class, collection string, firstDiagram bool, include func(schema.Object) bool, positions map[string]schema.Point) {
	g := r.model.Graph
	diagram := schema.Object{ID: schema.NewID(), Class: class, ParentID: g.RootID, Collection: collection,
		Attributes: map[string]string{"Name": name, "Code": name, "ObjectID": strings.ToUpper(schema.NewID())}}
	if firstDiagram {
		diagram.ID = g.Objects[1].ID
		g.Objects[1] = diagram
		g.Objects[0].References["DefaultDiagram"] = []schema.ObjectReference{{ID: diagram.ID, Class: class}}
		r.model.Diagram = name
	} else {
		g.Objects = append(g.Objects, diagram)
	}
	canvas := g.Canvas(diagram.ID)
	symbols := map[string]schema.Object{}
	for _, obj := range g.Objects {
		if include(obj) {
			symbols[obj.ID] = obj
		}
	}
	canvas.Tables = slices.DeleteFunc(canvas.Tables, func(table schema.Table) bool { return symbols[table.ID].ID == "" })
	shown := map[string]bool{}
	for _, t := range canvas.Tables {
		shown[t.ID] = true
	}
	for _, o := range g.Objects {
		if symbols[o.ID].ID != "" && !shown[o.ID] {
			canvas.Tables = append(canvas.Tables, schema.Table{ID: o.ID})
		}
	}
	canvas.Layout()
	for _, card := range canvas.Tables {
		position := card.Position
		if supplied, ok := positions[card.ID]; ok {
			position = supplied
		}
		o := symbols[card.ID]
		x, y := position.X*50, position.Y*50
		g.Objects = append(g.Objects, schema.Object{ID: schema.NewID(), Class: o.Class + "Symbol", ParentID: diagram.ID,
			Collection: "Symbols", Attributes: map[string]string{
				"Rect": fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", x, y, x+50*schema.CardWidth, y+6200),
			}, References: map[string][]schema.ObjectReference{"Object": {{Class: o.Class, ID: o.ID}}}})
	}
}

func parseBounds(value string) (string, string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "", true
	}
	lower, upper, rangeBound := strings.Cut(value, "..")
	if !rangeBound {
		upper = lower
		if lower == "*" || lower == "n" {
			lower = "0"
		}
	}
	if upper == "n" || upper == "-1" {
		upper = "*"
	}
	lo, err := strconv.Atoi(lower)
	if err != nil || lo < 0 {
		return "", "", false
	}
	if upper != "*" {
		hi, err := strconv.Atoi(upper)
		if err != nil || hi < lo {
			return "", "", false
		}
	}
	return lower, upper, true
}
