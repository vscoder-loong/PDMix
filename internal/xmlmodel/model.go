// Package xmlmodel exchanges XSD, DTD and XDR definitions with XML models.
package xmlmodel

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

var targets = map[string]string{
	"xsd": "XML Schema Definition 1.0",
	"dtd": "Document Type Definition 1.0",
	"xdr": "XML-Data Reduced 1.0",
}

func New(name, format string) (schema.Model, error) {
	m, err := schema.NewGraph(name, "xsm")
	if err != nil {
		return schema.Model{}, err
	}
	if format == "" {
		format = "xsd"
	}
	if targets[format] == "" {
		return schema.Model{}, fmt.Errorf("未知的 XML 定义格式 %q", format)
	}
	m.Graph.Target = targets[format]
	languageID := map[string]string{
		"xsd": "35C78E17-809A-4234-A469-846E88A581E9",
		"dtd": "90310E42-214E-4024-AF2C-93E200C7A0DB",
		"xdr": "93ADC5C4-4375-4CF3-9E62-4B0A7B99A4F9",
	}[format]
	classID := "40249E0F-D7DA-41DC-8056-6199DCA3A7D8"
	code := strings.TrimSuffix(m.Graph.Target, " 1.0")
	shortcut := addObject(m.Graph, "Shortcut", "SchemaLanguage", m.Graph.RootID, map[string]string{
		"Name": m.Graph.Target, "Code": code, "TargetID": languageID, "TargetClassID": classID, "GenerationType": "0",
	})
	modelID := addObject(m.Graph, "TargetModel", "TargetModels", m.Graph.RootID, map[string]string{
		"Name": m.Graph.Target, "Code": code, "TargetModelID": languageID, "TargetModelClassID": classID,
		"TargetModelURL": "file:///%_XMLLANG%/" + format + ".xsl",
	})
	m.Graph.Object(modelID).References = map[string][]schema.ObjectReference{"SessionShortcuts": {{Class: "Shortcut", ID: shortcut}}}
	return m, nil
}

const (
	xmlTag   = "SchemaXMLTag"
	xmlAttrs = "SchemaXMLAttributes"
	xmlText  = "SchemaXMLText"
	xmlTail  = "SchemaXMLTail"
	xmlOrder = "SchemaXMLOrder"
)

func Open(path string) (schema.Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.Model{}, err
	}
	defer file.Close()
	ext := filepath.Ext(path)
	m, err := Read(file, strings.TrimSuffix(filepath.Base(path), ext), strings.ToLower(strings.TrimPrefix(ext, ".")))
	if err != nil {
		return schema.Model{}, fmt.Errorf("%s：%w", filepath.Base(path), err)
	}
	return m, nil
}

func Read(r io.Reader, name, format string) (schema.Model, error) {
	format = strings.ToLower(format)
	if targets[format] == "" {
		return schema.Model{}, fmt.Errorf("请选择 XSD、DTD 或 XDR 定义文件")
	}
	data, err := readDefinition(r)
	if err != nil {
		return schema.Model{}, err
	}
	m, err := New(name, format)
	if err != nil {
		return schema.Model{}, err
	}
	m.Source.Format, m.Source.Target = strings.ToUpper(format), targets[format]
	if format == "dtd" {
		err = readDTD(m.Graph, string(data))
	} else {
		err = readXML(m.Graph, data, format)
	}
	if err != nil {
		return schema.Model{}, err
	}
	return m, m.CheckShape()
}

func Write(m schema.Model, format string) (string, error) {
	if m.Graph == nil || m.Graph.Kind != "xsm" {
		return "", fmt.Errorf("请打开 XML 模型")
	}
	if err := m.CheckShape(); err != nil {
		return "", err
	}
	format = strings.ToLower(format)
	if format == "" {
		format = "xsd"
		for key, target := range targets {
			if strings.EqualFold(target, m.Graph.Target) {
				format = key
			}
		}
	}
	if targets[format] == "" {
		return "", fmt.Errorf("未知的 XML 定义格式 %q", format)
	}
	for key, target := range targets {
		if key != format && strings.EqualFold(target, m.Graph.Target) {
			return "", fmt.Errorf("当前模型使用 %s，无法直接生成 %s", target, strings.ToUpper(format))
		}
	}
	if format == "dtd" {
		return writeDTD(m.Graph)
	}
	return writeXML(m.Graph, format)
}

func addObject(g *schema.Graph, class, collection, parent string, attrs map[string]string) string {
	id := schema.NewID()
	attrs["ObjectID"] = strings.ToUpper(id)
	g.Objects = append(g.Objects, schema.Object{ID: id, Class: class, Collection: collection, ParentID: parent, Attributes: attrs})
	return id
}

func childrenByParent(g *schema.Graph) map[string][]schema.Object {
	children := make(map[string][]schema.Object, len(g.Objects)/2)
	for _, o := range g.Objects {
		if o.Collection != "Symbols" && !o.IsDiagram() {
			children[o.ParentID] = append(children[o.ParentID], o)
		}
	}
	return children
}

var xsdClasses = map[string]string{
	"attributeGroup": "AttributeGroup", "group": "Group", "simpleType": "SimpleType",
	"complexType": "ComplexType", "element": "Element", "attribute": "Attribute",
	"restriction": "Restriction", "extension": "Extension", "complexContent": "ComplexContent",
	"simpleContent": "SimpleContent", "sequence": "GroupParticle", "choice": "GroupParticle", "all": "GroupParticle",
	"any": "Any", "anyAttribute": "AnyAttribute", "list": "SimpleTypeList", "union": "SimpleTypeUnion",
	"key": "Key", "keyref": "KeyRef", "unique": "Unique", "selector": "Selector", "field": "Field",
	"annotation": "Annotation", "documentation": "Documentation", "appinfo": "AppInfo",
	"notation": "Notation", "import": "Import", "include": "Include", "redefine": "Redefine",
	"enumeration": "EnumerationFacet", "pattern": "PatternFacet", "whiteSpace": "WhitespaceFacet",
	"length": "LengthFacet", "minLength": "MinLengthFacet", "maxLength": "MaxLengthFacet",
	"minInclusive": "MinInclusiveFacet", "maxInclusive": "MaxInclusiveFacet",
	"minExclusive": "MinExclusiveFacet", "maxExclusive": "MaxExclusiveFacet",
	"totalDigits": "TotalDigitFacet", "fractionDigits": "FractionDigitsFacet",
}

var xdrClasses = map[string]string{
	"ElementType": "Element", "AttributeType": "Attribute", "element": "Element",
	"attribute": "Attribute", "group": "GroupParticle", "datatype": "DataType", "description": "Documentation",
}

func localClass(n *node, format string) string {
	if format == "xsd" && n.namespace == xsdNS && xsdClasses[n.local()] != "" {
		return xsdClasses[n.local()]
	}
	if format == "xdr" && n.namespace == xdrNS && xdrClasses[n.local()] != "" {
		return xdrClasses[n.local()]
	}
	return "SchemaExtension"
}

var xmlAttributeNames = map[string]string{
	"name": "Code", "type": "TypeName", "ref": "ReferenceName", "base": "BaseTypeName",
	"minOccurs": "MinOccurs", "maxOccurs": "MaxOccurs", "use": "Use", "id": "ID",
	"targetNamespace": "Model.TargetNamespace", "elementFormDefault": "ElementFormDefault",
	"attributeFormDefault": "AttributeFormDefault", "blockDefault": "BlockDefault", "finalDefault": "FinalDefault",
	"form": "Form", "version": "Version", "schemaLocation": "SchemaLocation", "namespace": "Namespace",
	"public": "PublicURI", "system": "SystemURI", "abstract": "Abstract", "mixed": "Mixed",
	"nillable": "Nillable", "final": "Final", "block": "Block", "substitutionGroup": "SubstitutionGroupName",
	"default": "DefaultValue", "fixed": "Fixed", "processContents": "ProcessContents", "value": "Facet.Value",
	"itemType": "ItemTypeName", "memberTypes": "MemberTypeNames", "xpath": "XPath",
	"refer": "Refer", "source": "Source", "xml:lang": "Language",
	"content": "ContentType", "model": "ModelType", "order": "GroupParticle.GroupType", "required": "Use",
}

func xmlProperty(key, class string) string {
	switch {
	case key == "namespace" && class == "Import":
		return "Import.Namespace"
	case key == "abstract" && class == "ComplexType":
		return "ComplexType.Abstract"
	case key == "default" && class == "Attribute":
		return "Attribute.DefaultValue"
	case key == "default" && class == "Element":
		return "Element.DefaultValue"
	case key == "fixed" && (class == "Element" || class == "Attribute"):
		return "FixedValue"
	case key == "value" && class == "WhitespaceFacet":
		return "WhitespaceFacet.Value"
	default:
		return xmlAttributeNames[key]
	}
}

func attributesFromXML(n *node, class, format string, order int) map[string]string {
	attrs := map[string]string{xmlTag: n.tag, xmlOrder: strconv.Itoa(order)}
	extras := map[string]string{}
	for key, value := range n.attributes {
		property := xmlProperty(key, class)
		if class == "SchemaExtension" || property == "" || format == "xsd" && (key == "order" || key == "required") ||
			format == "xdr" && key == "use" {
			extras[key] = value
			continue
		}
		attrs[property] = value
	}
	if name := attrs["Code"]; name != "" {
		attrs["Name"] = name
	} else if ref := attrs["ReferenceName"]; ref != "" {
		attrs["Name"] = ref
	} else if format == "xdr" && (n.local() == "attribute" || n.local() == "element") {
		attrs["Name"] = attrs["TypeName"]
	} else if class != "Model" {
		attrs["Name"] = n.local()
	}
	if class == "GroupParticle" && format == "xsd" {
		attrs["GroupParticle.GroupType"] = n.local()
	}
	if class == "Documentation" || class == "AppInfo" {
		attrs["AnnotationItem.Content"] = n.text
	} else if strings.TrimSpace(n.text) != "" {
		attrs[xmlText] = n.text
	}
	if strings.TrimSpace(n.tail) != "" || len(n.children) > 0 && class == "SchemaExtension" {
		attrs[xmlTail] = n.tail
	}
	if len(extras) > 0 {
		data, _ := json.Marshal(extras)
		attrs[xmlAttrs] = string(data)
	}
	return attrs
}

func collectionFor(class, parent string) string {
	switch class {
	case "Import", "Include", "Redefine":
		return "Externals"
	case "Annotation":
		if parent == "Model" {
			return "Externals"
		}
		return "Annotation"
	case "Documentation", "AppInfo":
		return "Annotation.Items"
	case "ComplexContent", "SimpleContent":
		return "Type.Content"
	case "Restriction", "Extension", "SimpleTypeList", "SimpleTypeUnion":
		return "Derivation"
	case "GroupParticle", "Group":
		switch parent {
		case "Element":
			return "Group"
		case "ComplexType":
			return "ComplexType.Group"
		case "Group":
			return "GroupParticle"
		}
	case "Attribute", "AttributeGroup":
		switch parent {
		case "ComplexType":
			return "ComplexType.Attributes"
		case "Element":
			return "Element.Attributes"
		case "AttributeGroup":
			return "Attributes"
		}
	case "AnyAttribute":
		if parent == "Element" || parent == "ComplexType" {
			return parent + ".AnyAttribute"
		}
	case "SimpleType", "ComplexType":
		switch parent {
		case "Element":
			return "Element.EmbeddedType"
		case "Attribute":
			return "EmbeddedType"
		case "Restriction":
			return "Restriction.EmbeddedType"
		case "SimpleTypeList":
			return "SimpleTypeList.EmbeddedType"
		case "SimpleTypeUnion":
			return "EmbeddedTypes"
		}
	case "Key", "KeyRef", "Unique":
		return "Constraints"
	case "Selector":
		return "Selector"
	case "Field":
		return "Fields"
	}
	if parent == "Model" {
		return "Model.Items"
	}
	if parent == "GroupParticle" {
		return "GroupParticle.Items"
	}
	if strings.HasSuffix(class, "Facet") {
		return "Facets"
	}
	return "SchemaItems"
}

type schemaEntry struct {
	index int
	node  *node
}

func readXML(g *schema.Graph, data []byte, format string) error {
	root, err := parseXML(data)
	if err != nil {
		return err
	}
	if format == "xsd" && (root.namespace != xsdNS || root.local() != "schema") ||
		format == "xdr" && (root.namespace != xdrNS || root.local() != "Schema") {
		return fmt.Errorf("根元素与 %s 定义格式不匹配", strings.ToUpper(format))
	}
	for key, value := range attributesFromXML(root, "Model", format, 0) {
		if key != "Name" && key != "Code" {
			g.Objects[0].Attributes[key] = value
		}
	}
	// XDR carries an optional schema name independently of the document title.
	if format == "xdr" && root.attributes["name"] != "" {
		g.Objects[0].Attributes["SchemaName"] = root.attributes["name"]
	}
	var entries []schemaEntry
	var walk func(*node, string, string)
	walk = func(n *node, parent, class string) {
		for order, child := range n.children {
			childClass := localClass(child, format)
			attrs := attributesFromXML(child, childClass, format, order+1)
			if format == "xdr" {
				for key, value := range child.attributes {
					prefix, local, qualified := strings.Cut(key, ":")
					if qualified && local == "type" && child.bindings[prefix] == datatypeNS {
						attrs["XDRDataType"] = value
						attrs["XDRDataTypeAttribute"] = key
					}
				}
			}
			entries = append(entries, schemaEntry{len(g.Objects), child})
			id := addObject(g, childClass, collectionFor(childClass, class), parent, attrs)
			walk(child, id, childClass)
		}
	}
	walk(root, g.RootID, "Model")
	linkXML(g, root, entries, format)
	return nil
}

func linkXML(g *schema.Graph, root *node, entries []schemaEntry, format string) {
	type definition struct{ class, name string }
	globals := map[definition]schema.ObjectReference{}
	for _, entry := range entries {
		o := g.Objects[entry.index]
		if o.ParentID != g.RootID || o.Attributes["Code"] == "" {
			continue
		}
		globals[definition{o.Class, o.Code()}] = schema.ObjectReference{ID: o.ID, Class: o.Class}
	}
	targetNS := root.attributes["targetNamespace"]
	for _, entry := range entries {
		o := &g.Objects[entry.index]
		link := func(key, role string, classes ...string) {
			name := entry.node.attributes[key]
			if name == "" {
				return
			}
			prefix, local, prefixed := strings.Cut(name, ":")
			if !prefixed {
				prefix, local = "", name
			}
			if format == "xsd" && entry.node.bindings[prefix] != targetNS {
				return
			}
			for _, class := range classes {
				if target := globals[definition{class, local}]; target.ID != "" {
					if o.References == nil {
						o.References = map[string][]schema.ObjectReference{}
					}
					o.References[role] = []schema.ObjectReference{target}
					return
				}
			}
		}
		if format == "xdr" && (entry.node.local() == "element" || entry.node.local() == "attribute") {
			link("type", "Type", o.Class)
			continue
		}
		link("type", "Type", "SimpleType", "ComplexType")
		link("ref", "Reference", o.Class)
		link("base", "BaseType", "SimpleType", "ComplexType")
		link("itemType", "ItemType", "SimpleType")
		link("substitutionGroup", "SubstitutionGroup", "Element")
	}
}
