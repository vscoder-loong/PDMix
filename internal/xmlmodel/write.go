package xmlmodel

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type xmlWriter struct {
	format   string
	prefix   string
	children map[string][]schema.Object
	objects  map[string]schema.Object
}

func writeXML(g *schema.Graph, format string) (string, error) {
	root := *g.Object(g.RootID)
	tag := root.Attributes[xmlTag]
	if tag == "" {
		tag = "xs:schema"
		if format == "xdr" {
			tag = "Schema"
		}
	}
	w := xmlWriter{format: format, children: childrenByParent(g), objects: map[string]schema.Object{}}
	if prefix, _, found := strings.Cut(tag, ":"); found {
		w.prefix = prefix + ":"
	}
	for _, o := range g.Objects {
		w.objects[o.ID] = o
	}
	n, err := w.build(root, "schema", false)
	if err != nil {
		return "", err
	}
	n.tag = tag
	if root.Attributes[xmlTag] == "" {
		if format == "xsd" {
			n.attributes["xmlns:xs"] = xsdNS
		} else {
			n.attributes["xmlns"] = xdrNS
			n.attributes["xmlns:dt"] = datatypeNS
		}
		for _, o := range w.children[root.ID] {
			if o.Class != "XmlNamespace" || o.Attributes["Uri"] == "" {
				continue
			}
			name := "xmlns"
			if prefix := o.Attributes["Prefix"]; prefix != "" {
				name += ":" + prefix
			}
			n.attributes[name] = o.Attributes["Uri"]
		}
	}
	return serialize(n)
}

func (w xmlWriter) tag(o schema.Object, root bool) string {
	if w.format == "xdr" {
		if tag := o.Attributes[xmlTag]; tag != "" {
			return tag
		}
		switch o.Class {
		case "Element":
			if root {
				return w.prefix + "ElementType"
			}
			return w.prefix + "element"
		case "Attribute":
			if root {
				return w.prefix + "AttributeType"
			}
			return w.prefix + "attribute"
		case "GroupParticle":
			return w.prefix + "group"
		case "Documentation":
			return w.prefix + "description"
		}
	} else {
		if o.Class == "GroupParticle" {
			kind := o.Attributes["GroupParticle.GroupType"]
			if kind == "" {
				kind = "sequence"
			}
			if tag := o.Attributes[xmlTag]; tag != "" {
				if prefix, _, found := strings.Cut(tag, ":"); found {
					return prefix + ":" + kind
				}
				return kind
			}
			return w.prefix + kind
		}
		if tag := o.Attributes[xmlTag]; tag != "" {
			return tag
		}
		for tag, class := range xsdClasses {
			if o.Class == class {
				return w.prefix + tag
			}
		}
	}
	return ""
}

func (w xmlWriter) attributes(o schema.Object, tag string) (map[string]string, error) {
	attrs := map[string]string{}
	if data := o.Attributes[xmlAttrs]; data != "" {
		if err := json.Unmarshal([]byte(data), &attrs); err != nil || attrs == nil {
			return nil, fmt.Errorf("对象 %s 的 XML 属性无效", o.Name())
		}
	}
	root := o.Class == "Model"
	for key := range xmlAttributeNames {
		if w.format == "xsd" && (key == "required" || key == "order") || w.format == "xdr" && key == "use" {
			continue
		}
		property := xmlProperty(key, o.Class)
		value, exists := o.Attributes[property]
		if !exists || o.Class == "SchemaExtension" || key == "name" && !hasXMLName(o.Class) {
			continue
		}
		if o.Attributes[xmlTag] == "" {
			if (key == "fixed" && strings.HasSuffix(o.Class, "Facet") || key == "mixed" || key == "abstract" || key == "nillable") && value == "0" {
				continue
			}
			if w.format == "xdr" && key == "order" {
				value = xdrOrder(value)
			}
		}
		if w.format == "xsd" && (key == "type" || key == "base" || key == "itemType") && builtinXSD[value] && o.Attributes[xmlTag] == "" {
			value = w.prefix + value
		}
		if value != "" || key == "value" || key == "default" || key == "fixed" {
			attrs[key] = value
		}
	}
	if w.format == "xdr" {
		if root && o.Attributes["SchemaName"] != "" {
			attrs["name"] = o.Attributes["SchemaName"]
		}
		if tag == "attribute" || tag == "element" {
			delete(attrs, "name")
			if attrs["type"] == "" {
				attrs["type"] = o.Attributes["ReferenceName"]
				delete(attrs, "ref")
			}
		}
		if dataType, exists := o.Attributes["XDRDataType"]; exists {
			prefix := "dt"
			if old := o.Attributes["XDRDataTypeAttribute"]; old != "" {
				delete(attrs, old)
				prefix, _, _ = strings.Cut(old, ":")
			} else {
				attrs["xmlns:dt"] = datatypeNS
			}
			if dataType != "" {
				attrs[prefix+":type"] = dataType
			}
		}
	}
	if w.format == "xsd" && attrs["ref"] != "" {
		delete(attrs, "name")
	}
	for key, role := range map[string]string{"ref": "Reference", "type": "Type", "base": "BaseType", "itemType": "ItemType", "substitutionGroup": "SubstitutionGroup"} {
		target := w.objects[o.Link(role)]
		if target.ID == "" || target.Class == "Shortcut" {
			continue
		}
		if prefix, _, found := strings.Cut(attrs[key], ":"); found {
			attrs[key] = prefix + ":" + target.Code()
		} else {
			attrs[key] = target.Code()
		}
	}
	return attrs, nil
}

func hasXMLName(class string) bool {
	switch class {
	case "Element", "ComplexType", "SimpleType", "Attribute", "AttributeGroup", "Group", "Notation", "Key", "KeyRef", "Unique":
		return true
	default:
		return false
	}
}

var builtinXSD = map[string]bool{
	"anyType": true, "anySimpleType": true, "string": true, "boolean": true, "decimal": true,
	"float": true, "double": true, "duration": true, "dateTime": true, "time": true, "date": true,
	"gYearMonth": true, "gYear": true, "gMonthDay": true, "gDay": true, "gMonth": true,
	"hexBinary": true, "base64Binary": true, "anyURI": true, "QName": true, "NOTATION": true,
	"normalizedString": true, "token": true, "language": true, "NMTOKEN": true,
	"NMTOKENS": true, "Name": true, "NCName": true, "ID": true, "IDREF": true, "IDREFS": true,
	"ENTITY": true, "ENTITIES": true, "integer": true, "nonPositiveInteger": true,
	"negativeInteger": true, "long": true, "int": true, "short": true, "byte": true,
	"nonNegativeInteger": true, "unsignedLong": true, "unsignedInt": true, "unsignedShort": true,
	"unsignedByte": true, "positiveInteger": true,
}

func xdrOrder(value string) string {
	switch value {
	case "sequence":
		return "seq"
	case "choice":
		return "one"
	case "all":
		return "many"
	}
	return value
}

func (w xmlWriter) build(o schema.Object, tag string, rootItem bool) (*node, error) {
	n := &node{tag: w.prefix + tag, text: o.Attributes[xmlText], tail: o.Attributes[xmlTail]}
	if o.Class != "Model" {
		n.tag = w.tag(o, rootItem)
	}
	var err error
	n.attributes, err = w.attributes(o, n.local())
	if err != nil {
		return nil, err
	}
	if o.Class == "Documentation" || o.Class == "AppInfo" {
		n.text = o.Attributes["AnnotationItem.Content"]
	}
	objects := slices.Clone(w.children[o.ID])
	slices.SortStableFunc(objects, func(a, b schema.Object) int {
		if w.format == "xdr" || o.Class == "GroupParticle" {
			return 0
		}
		if o.Class == "Model" {
			return min(2, xsdRank(a)) - min(2, xsdRank(b))
		}
		return xsdRank(a) - xsdRank(b)
	})
	if o.Attributes[xmlTag] != "" {
		slices.SortStableFunc(objects, func(a, b schema.Object) int {
			left, _ := strconv.Atoi(a.Attributes[xmlOrder])
			right, _ := strconv.Atoi(b.Attributes[xmlOrder])
			if left == 0 {
				left = maxNodes + xsdRank(a)
			}
			if right == 0 {
				right = maxNodes + xsdRank(b)
			}
			return left - right
		})
	}
	var implicit, content, derivation *node
	hasDerivation := slices.ContainsFunc(objects, func(child schema.Object) bool {
		return child.Class == "Extension" || child.Class == "Restriction"
	})
	for _, child := range objects {
		if w.tag(child, o.Class == "Model") == "" {
			continue
		}
		c, err := w.build(child, "", o.Class == "Model")
		if err != nil {
			return nil, err
		}
		if w.format == "xsd" {
			switch child.Class {
			case "ComplexContent", "SimpleContent":
				if o.Attributes[xmlTag] == "" && len(c.children) == 0 && !hasDerivation {
					continue
				}
				content = c
			case "Extension", "Restriction":
				derivation = c
				if content != nil && o.Class == "ComplexType" {
					content.children = append(content.children, c)
					continue
				}
			case "ComplexType":
				if o.Class == "Element" {
					implicit = c
				}
			case "GroupParticle":
				if o.Class == "Group" && o.Attributes[xmlTag] == "" &&
					(c.attributes["minOccurs"] != "" || c.attributes["maxOccurs"] != "") && c.local() != "all" {
					c = &node{tag: c.tag, children: []*node{c}}
				}
			}
			if o.Class == "ComplexType" && derivation != nil && isTypeMember(child) {
				derivation.children = append(derivation.children, c)
				continue
			}
			if o.Class == "Element" && isTypeMember(child) {
				if implicit == nil {
					implicit = &node{tag: w.prefix + "complexType"}
					n.children = append(n.children, implicit)
				}
				target := implicit
				for _, section := range implicit.children {
					if section.local() == "complexContent" || section.local() == "simpleContent" {
						for _, base := range section.children {
							if base.local() == "extension" || base.local() == "restriction" {
								target = base
							}
						}
					}
				}
				target.children = append(target.children, c)
				continue
			}
		}
		n.children = append(n.children, c)
	}
	if w.format == "xsd" && (o.Class == "Documentation" || o.Class == "AppInfo") && o.Attributes[xmlTag] == "" {
		n.text = strings.TrimSpace(n.text)
	}
	if w.format == "xsd" && o.Attributes[xmlTag] == "" && o.Attributes["Comment"] != "" && !containsAnnotation(n) &&
		(o.Class == "Model" || o.Class == "Element" || o.Class == "Attribute" || o.Class == "ComplexType" || o.Class == "SimpleType") {
		annotation := &node{tag: w.prefix + "annotation", children: []*node{{tag: w.prefix + "documentation", text: o.Attributes["Comment"]}}}
		n.children = append([]*node{annotation}, n.children...)
	}
	return n, nil
}

func xsdRank(o schema.Object) int {
	switch o.Class {
	case "Annotation":
		return 0
	case "Import", "Include", "Redefine":
		return 1
	case "ComplexContent", "SimpleContent":
		return 2
	case "Extension", "Restriction":
		return 3
	case "SimpleType", "ComplexType", "Group", "GroupParticle", "Any", "Selector":
		return 4
	case "Attribute", "AttributeGroup":
		return 6
	case "AnyAttribute":
		return 7
	case "Key", "KeyRef", "Unique":
		return 8
	default:
		return 5
	}
}

func isTypeMember(o schema.Object) bool {
	return slices.Contains([]string{"Group", "GroupParticle", "Attribute", "AttributeGroup", "AnyAttribute"}, o.Class)
}

func containsAnnotation(n *node) bool {
	return slices.ContainsFunc(n.children, func(child *node) bool { return child.local() == "annotation" })
}

func serialize(root *node) (string, error) {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	encoder := xml.NewEncoder(&b)
	var emit func(*node, int, bool) error
	emit = func(n *node, depth int, indent bool) error {
		if !qname.MatchString(n.tag) {
			return fmt.Errorf("XML 元素名 %q 无效", n.tag)
		}
		start := xml.StartElement{Name: xml.Name{Local: n.tag}}
		for _, attr := range slices.Sorted(maps.Keys(n.attributes)) {
			if !qname.MatchString(attr) {
				return fmt.Errorf("XML 属性名 %q 无效", attr)
			}
			start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: attr}, Value: n.attributes[attr]})
		}
		if err := encoder.EncodeToken(start); err != nil {
			return err
		}
		if n.text != "" {
			if err := encoder.EncodeToken(xml.CharData(n.text)); err != nil {
				return err
			}
		}
		block := indent && n.text == "" && n.local() != "documentation" && n.local() != "appinfo" &&
			!slices.ContainsFunc(n.children, func(c *node) bool { return c.tail != "" })
		for _, child := range n.children {
			if block {
				if err := encoder.EncodeToken(xml.CharData("\n" + strings.Repeat("  ", depth+1))); err != nil {
					return err
				}
			}
			if err := emit(child, depth+1, block); err != nil {
				return err
			}
			if child.tail != "" {
				if err := encoder.EncodeToken(xml.CharData(child.tail)); err != nil {
					return err
				}
			}
		}
		if block && len(n.children) > 0 {
			if err := encoder.EncodeToken(xml.CharData("\n" + strings.Repeat("  ", depth))); err != nil {
				return err
			}
		}
		return encoder.EncodeToken(start.End())
	}
	if err := emit(root, 0, true); err != nil {
		return "", err
	}
	if err := encoder.Flush(); err != nil {
		return "", err
	}
	b.WriteByte('\n')
	return b.String(), nil
}
