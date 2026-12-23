package uml

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type graphWriter struct {
	root     *element
	nodes    map[string]*element
	types    map[string]*element
	objects  map[string]schema.Object
	rejected map[string]int
	notes    map[string]bool
}

// Write serializes the UML model and reports objects without an XMI mapping.
func Write(m schema.Model) (string, []string, error) {
	if m.Graph == nil || m.Graph.Kind != "oom" {
		return "", nil, fmt.Errorf("请选择面向对象模型")
	}
	if err := m.CheckShape(); err != nil {
		return "", nil, err
	}
	g := m.Graph
	document := newElement("xmi:XMI", "", "")
	document.set("xmi:version", "2.1")
	document.set("xmlns:xmi", xmiNamespace)
	document.set("xmlns:uml", umlNamespace)
	root := document.add("uml:Model", "", objectXMLID(*g.Object(g.RootID)))
	root.set("name", m.Name)
	writeComment(root, g.Object(g.RootID).Attributes["Comment"])
	w := graphWriter{root: root, nodes: map[string]*element{g.RootID: root}, types: map[string]*element{},
		objects: map[string]schema.Object{}, rejected: map[string]int{}, notes: map[string]bool{}}
	children := make(map[string][]schema.Object, len(g.Objects))
	associationClasses := map[string]schema.Object{}
	for _, object := range g.Objects {
		w.objects[object.ID] = object
		children[object.ParentID] = append(children[object.ParentID], object)
		if object.Class == "Association" && object.Link("AssociationClass") != "" {
			associationClasses[object.Link("AssociationClass")] = object
		}
	}
	var walk func(string)
	walk = func(id string) {
		for _, object := range children[id] {
			if !object.IsNavigatorObject() || object.IsDiagram() || isRelationship(object.Class) {
				continue
			}
			parent := w.nodes[object.ParentID]
			kind, tag := objectMapping(object, w.objects[object.ParentID])
			if _, ok := associationClasses[object.ID]; ok && kind == "Class" {
				kind = "AssociationClass"
			}
			if kind == "" || parent == nil {
				w.rejected[object.Class]++
			} else {
				node := parent.add(tag, kind, objectXMLID(object))
				w.nodes[object.ID] = node
				w.writeProperties(node, object)
			}
			walk(object.ID)
		}
	}
	walk(g.RootID)
	for _, object := range g.Objects {
		if refID := object.Link("AssociationClass"); refID != "" && object.Class == "Association" {
			if node := w.nodes[refID]; node != nil && node.kind() == "AssociationClass" {
				w.writeAssociation(node, object)
				continue
			}
		}
		if isRelationship(object.Class) {
			w.writeRelationship(object)
		} else if node := w.nodes[object.ID]; node != nil {
			w.writeTypeInformation(node, object)
		}
	}
	for _, class := range slices.Sorted(maps.Keys(w.rejected)) {
		w.notes[fmt.Sprintf("%d 个 %s 对象未导出", w.rejected[class], class)] = true
	}
	value, err := encodeXML(document)
	return value, slices.Sorted(maps.Keys(w.notes)), err
}

func stableXMLID(value string) string {
	sum := sha256.Sum256([]byte(value))
	return "_" + hex.EncodeToString(sum[:16])
}

func objectXMLID(o schema.Object) string {
	return stableXMLID("object:" + first(o.Attributes["ObjectID"], o.ID))
}

func objectMapping(o, parent schema.Object) (string, string) {
	packaged := "packagedElement"
	if parent.Class == "Class" || parent.Class == "Interface" || parent.Class == "Component" || parent.Class == "Node" {
		packaged = "nestedClassifier"
	}
	switch o.Class {
	case "Package", "Class", "Interface", "UseCase", "Actor", "Component", "Node":
		class := o.Class
		switch o.Attributes["Stereotype"] {
		case "Enum":
			class = "Enumeration"
		case "DataType", "PrimitiveType", "Stereotype", "Device", "ExecutionEnvironment":
			class = o.Attributes["Stereotype"]
		}
		return class, packaged
	case "UMLObject":
		return "InstanceSpecification", "packagedElement"
	case "FileObject":
		if o.Attributes["Stereotype"] == "Artifact" {
			return "Artifact", "packagedElement"
		}
	case "Attribute", "Part", "Port":
		if o.Class == "Port" {
			return "Port", "ownedAttribute"
		}
		if parent.Attributes["Stereotype"] == "Enum" {
			return "EnumerationLiteral", "ownedLiteral"
		}
		return "Property", "ownedAttribute"
	case "Operation":
		return "Operation", "ownedOperation"
	case "Parameter":
		if parent.Class == "Operation" {
			return "Parameter", "ownedParameter"
		}
	}
	return "", ""
}

func writeComment(node *element, comment string) {
	if comment != "" {
		doc := node.add("ownedComment", "Comment", node.attrs["xmi:id"]+"_comment")
		doc.set("annotatedElement", node.attrs["xmi:id"])
		doc.add("body", "", "").text = comment
	}
}

func writeMetadata(node *element, o schema.Object) {
	name, code, stereotype := o.Attributes["Name"], o.Attributes["Code"], o.Attributes["Stereotype"]
	if name == node.attrs["name"] && code == name && stereotype == "" && o.Attributes["Throws"] == "" {
		return
	}
	ext := node.add("xmi:Extension", "", "")
	ext.set("extender", "Schema Studio")
	meta := ext.add("schemaStudio", "", "")
	meta.set("name", name)
	meta.set("code", code)
	meta.set("stereotype", stereotype)
	meta.set("Throws", o.Attributes["Throws"])
}

func (w *graphWriter) writeProperties(node *element, o schema.Object) {
	node.set("name", first(o.Attributes["Code"], o.Attributes["Name"]))
	node.set("visibility", valueFor(visibility, o.Attributes["Visibility"]))
	writeComment(node, o.Attributes["Comment"])
	writeMetadata(node, o)
	attrs := o.Attributes
	switch node.kind() {
	case "Class", "AssociationClass", "Component", "Interface", "DataType", "Enumeration", "PrimitiveType":
		node.set("isAbstract", xmlBool(first(attrs["Classifier.Abstract"], attrs["Abstract"])))
	case "Operation":
		node.set("isAbstract", xmlBool(first(attrs["Operation.Abstract"], attrs["Abstract"])))
		node.set("isStatic", xmlBool(first(attrs["Operation.Static"], attrs["Static"])))
		node.set("isQuery", xmlBool(first(attrs["Operation.Readonly"], attrs["Readonly"])))
		node.set("isLeaf", xmlBool(attrs["Final"]))
		for _, condition := range []struct{ tag, key string }{
			{"bodyCondition", "TemplateBody"}, {"precondition", "PreCondition"}, {"postcondition", "PostCondition"},
		} {
			if value := attrs[condition.key]; value != "" {
				id := node.attrs["xmi:id"] + "_" + condition.tag
				rule := node.add("ownedRule", "Constraint", id)
				rule.set("constrainedElement", node.attrs["xmi:id"])
				rule.add("specification", "LiteralString", id+"_spec").set("value", value)
				ref := node.add(condition.tag, "", "")
				ref.set("xmi:idref", id)
			}
		}
	case "Parameter":
		node.set("direction", valueFor(directions, attrs["ParameterType"]))
		w.writeBounds(node, attrs["Multiplicity"])
		writeDefault(node, attrs["DefaultValue"])
	case "Property", "Port":
		node.set("isStatic", xmlBool(first(attrs["Attribute.Static"], attrs["Static"])))
		node.set("isDerived", xmlBool(attrs["Derived"]))
		node.set("isReadOnly", xmlBool(first(attrs["Attribute.Readonly"], attrs["Readonly"])))
		node.set("isOrdered", attrs["UML.Ordered"])
		node.set("isUnique", attrs["UML.Unique"])
		node.set("aggregation", attrs["UML.Aggregation"])
		if o.Class == "Part" {
			node.set("aggregation", "composite")
		}
		if o.Class == "Port" {
			node.set("isService", xmlBool(attrs["Service"]))
			node.set("isBehavior", xmlBool(attrs["Behaviour"]))
		}
		w.writeBounds(node, attrs["Multiplicity"])
		writeDefault(node, attrs["DefaultValue"])
	}
}

func valueFor(options map[string]string, value string) string {
	for name, native := range options {
		if native == value {
			return name
		}
	}
	return ""
}

func xmlBool(s string) string {
	switch pdBool(s) {
	case "1":
		return "true"
	case "0":
		return "false"
	}
	return ""
}

func (w *graphWriter) writeBounds(node *element, value string) {
	lower, upper, ok := parseBounds(value)
	if !ok {
		w.notes["无法导出的 UML 多重性 "+value] = true
		return
	}
	if lower != "" {
		id := node.attrs["xmi:id"]
		node.add("lowerValue", "LiteralInteger", id+"_lower").set("value", lower)
		node.add("upperValue", "LiteralUnlimitedNatural", id+"_upper").set("value", upper)
	}
}

func writeDefault(node *element, value string) {
	if value != "" {
		node.add("defaultValue", "LiteralString", node.attrs["xmi:id"]+"_value").set("value", value)
	}
}

func (w *graphWriter) writeTypeInformation(node *element, o schema.Object) {
	switch node.kind() {
	case "Property", "Parameter", "Port":
		nameKey := "DataType"
		if o.Class == "Parameter" && o.Attributes["Parameter.DataType"] != "" {
			nameKey = "Parameter.DataType"
		}
		w.setType(node, o, nameKey, first(o.Link("ObjectDataType"), o.Link("DataTypeObject")))
	case "Operation":
		id := first(o.Link("ObjectReturnType"), o.Link("ReturnTypeObject"))
		if o.Attributes["ReturnType"] == "" && id == "" && o.Attributes["UML.ReturnMultiplicity"] == "" {
			return
		}
		ret := node.add("ownedParameter", "Parameter", node.attrs["xmi:id"]+"_return")
		ret.set("direction", "return")
		w.setType(ret, o, "ReturnType", id)
		bounds := o.Attributes["UML.ReturnMultiplicity"]
		if bounds == "" && o.Attributes["Array"] == "1" {
			bounds = "0..*"
		}
		w.writeBounds(ret, bounds)
	case "InstanceSpecification":
		if target := w.nodes[o.Link("InstantiationClass")]; target != nil {
			node.set("classifier", target.attrs["xmi:id"])
		}
	}
}

func (w *graphWriter) setType(node *element, o schema.Object, nameKey, target string) {
	if value := w.nodes[target]; value != nil {
		node.set("type", value.attrs["xmi:id"])
		return
	}
	name := o.Attributes[nameKey]
	if href := o.Attributes["UML."+nameKey+"Href"]; href != "" {
		_, fragment, _ := strings.Cut(href, "#")
		if name == fragment {
			kind := first(o.Attributes["UML."+nameKey+"HrefKind"], "PrimitiveType")
			node.add("type", kind, "").set("href", href)
			return
		}
	}
	if name != "" {
		primitive := w.types[name]
		if primitive == nil {
			primitive = w.root.add("packagedElement", "PrimitiveType", stableXMLID("type:"+name))
			primitive.set("name", name)
			w.types[name] = primitive
		}
		node.set("type", primitive.attrs["xmi:id"])
	}
}

func isRelationship(class string) bool {
	switch class {
	case "Association", "UseCaseAssociation", "Generalization", "Realization", "Dependency", "RequireLink":
		return true
	}
	return false
}

func (w *graphWriter) writeRelationship(o schema.Object) {
	a, b := w.nodes[o.Link("Object1")], w.nodes[o.Link("Object2")]
	if a == nil || b == nil {
		w.rejected[o.Class]++
		return
	}
	id := objectXMLID(o)
	supplier, client := a.attrs["xmi:id"], b.attrs["xmi:id"]
	parent := w.nodes[o.ParentID]
	if parent == nil {
		parent = w.root
	}
	var node *element
	switch o.Class {
	case "Association", "UseCaseAssociation":
		node = parent.add("packagedElement", "Association", id)
		w.writeAssociation(node, o)
	case "Generalization":
		node = b.add("generalization", "Generalization", id)
		node.set("general", supplier)
	case "Realization":
		if a.kind() == "Interface" && (b.kind() == "Class" || b.kind() == "Component" || b.kind() == "AssociationClass") {
			node = b.add("interfaceRealization", "InterfaceRealization", id)
			node.set("contract", supplier)
			node.set("implementingClassifier", client)
		} else {
			node = parent.add("packagedElement", "Realization", id)
		}
		node.set("client", client)
		node.set("supplier", supplier)
	case "Dependency", "RequireLink":
		stereotype := strings.ToLower(o.Attributes["Stereotype"])
		if a.kind() == "UseCase" && b.kind() == "UseCase" && (stereotype == "include" || stereotype == "extend") {
			if stereotype == "include" {
				node = b.add("include", "Include", id)
				node.set("addition", supplier)
			} else {
				node = b.add("extend", "Extend", id)
				node.set("extendedCase", supplier)
			}
		} else {
			kind := "Dependency"
			if stereotype == "usage" || o.Class == "RequireLink" {
				kind = "Usage"
			}
			node = parent.add("packagedElement", kind, id)
			node.set("client", client)
			node.set("supplier", supplier)
		}
	}
	if node.kind() != "Generalization" {
		node.set("name", first(o.Attributes["Code"], o.Attributes["Name"]))
	}
	writeComment(node, o.Attributes["Comment"])
	writeMetadata(node, o)
}

func (w *graphWriter) writeAssociation(node *element, o schema.Object) {
	a, b := w.nodes[o.Link("Object1")], w.nodes[o.Link("Object2")]
	if a == nil || b == nil {
		w.rejected[o.Class]++
		return
	}
	var ends, navigable []string
	for i, end := range []*element{a, b} {
		side, opposite := "A", "B"
		if i == 1 {
			side, opposite = "B", "A"
		}
		prefix := "Role" + side
		id := node.attrs["xmi:id"] + "_end" + side
		container, tag := node, "ownedEnd"
		if owner := w.nodes[o.Link(prefix+"Owner")]; owner != nil {
			container, tag = owner, "ownedAttribute"
		}
		role := container.add(tag, "Property", id)
		role.set("name", o.Attributes[prefix+"Name"])
		role.set("type", end.attrs["xmi:id"])
		role.set("association", node.attrs["xmi:id"])
		role.set("visibility", valueFor(visibility, o.Attributes[prefix+"Visibility"]))
		role.set("aggregation", valueFor(aggregation, o.Attributes["Role"+opposite+"Indicator"]))
		w.writeBounds(role, o.Attributes[prefix+"Multiplicity"])
		writeDefault(role, o.Attributes[prefix+"InitialValue"])
		if o.Attributes[prefix+"Ordering"] == "O" {
			role.set("isOrdered", "true")
		} else if o.Attributes[prefix+"Ordering"] == "U" {
			role.set("isOrdered", "false")
		}
		if change := o.Attributes[prefix+"Changeability"]; change != "" && change != "C" {
			role.set("isReadOnly", "true")
		}
		ends = append(ends, id)
		if tag == "ownedEnd" && first(o.Attributes[prefix+"Navigability"], "1") == "1" {
			navigable = append(navigable, id)
		}
	}
	node.set("memberEnd", strings.Join(ends, " "))
	node.set("navigableOwnedEnd", strings.Join(navigable, " "))
}
