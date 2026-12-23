package uml

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const (
	xmiNamespace = "http://schema.omg.org/spec/XMI/2.1"
	umlNamespace = "http://www.eclipse.org/uml2/2.1.0/UML"
	fileLimit    = 64 << 20
)

type element struct {
	tag       string
	namespace string
	attrs     map[string]string
	children  []*element
	text      string
}

func (e *element) kind() string {
	if name := e.attrs["xmi:type"]; name != "" {
		return name[strings.LastIndexByte(name, ':')+1:]
	}
	if umlSpace(e.namespace) {
		return e.tag
	}
	return inferredTypes[e.tag]
}

var inferredTypes = map[string]string{
	"ownedAttribute": "Property", "ownedEnd": "Property", "ownedOperation": "Operation",
	"ownedParameter": "Parameter", "ownedLiteral": "EnumerationLiteral",
	"generalization": "Generalization", "interfaceRealization": "InterfaceRealization",
	"include": "Include", "extend": "Extend",
}

func (e *element) child(tag string) *element {
	for _, child := range e.children {
		if child.tag == tag {
			return child
		}
	}
	return nil
}

func (e *element) values(role string) []string {
	values := strings.Fields(e.attrs[role])
	for _, child := range e.children {
		if child.tag == role {
			if value := first(child.attrs["xmi:idref"], child.attrs["href"]); value != "" {
				values = append(values, value)
			}
		}
	}
	return values
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func umlSpace(space string) bool {
	return strings.HasPrefix(space, "http://www.eclipse.org/uml2/") && strings.HasSuffix(space, "/UML") ||
		strings.HasPrefix(space, "http://www.omg.org/spec/UML/") ||
		strings.HasPrefix(space, "http://schema.omg.org/spec/UML/") || space == "http://www.omg.org/UML" ||
		space == "http://www.omg.org/spec/UML"
}

func xmiSpace(space string) bool {
	return space == "http://www.omg.org/XMI" || space == "http://www.omg.org/spec/XMI" ||
		strings.HasPrefix(space, "http://www.omg.org/spec/XMI/") || strings.HasPrefix(space, "http://schema.omg.org/spec/XMI/")
}

func readXML(data []byte) (*element, error) {
	dec := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	var root *element
	stack := []*element{}
	count := 0
	for {
		token, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("无法读取 XMI XML：%w", err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			count++
			if count > 250000 || len(stack) >= 128 {
				return nil, fmt.Errorf("XMI 的元素过多或嵌套过深")
			}
			node := &element{tag: token.Name.Local, namespace: token.Name.Space, attrs: make(map[string]string, len(token.Attr))}
			for _, attr := range token.Attr {
				if attr.Name.Space == "" {
					node.attrs[attr.Name.Local] = attr.Value
				} else if xmiSpace(attr.Name.Space) {
					node.attrs["xmi:"+attr.Name.Local] = attr.Value
				}
			}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, node)
			} else {
				if root != nil {
					return nil, fmt.Errorf("XMI 包含多个根元素")
				}
				root = node
			}
			stack = append(stack, node)
		case xml.CharData:
			if len(stack) > 0 {
				node := stack[len(stack)-1]
				node.text += string(token)
			} else if len(bytes.TrimSpace(token)) > 0 {
				return nil, fmt.Errorf("XMI 根元素外有文本")
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
	if root == nil {
		return nil, fmt.Errorf("XMI 文件为空")
	}
	return root, nil
}

func readFile(path string) ([]byte, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, fileLimit+1))
	if err == nil && len(data) > fileLimit {
		err = fmt.Errorf("模型文件超过 64 MB")
	}
	return data, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), err
}

func Open(path string) (schema.Model, error) {
	data, name, err := readFile(path)
	if err != nil {
		return schema.Model{}, err
	}
	return Read(data, name)
}

func Read(data []byte, name string) (schema.Model, error) {
	if len(data) > fileLimit {
		return schema.Model{}, fmt.Errorf("XMI 文件超过 64 MB")
	}
	root, err := readXML(data)
	if err != nil {
		return schema.Model{}, err
	}
	version := strings.TrimSpace(root.attrs["xmi:version"])
	if version != "" && !strings.HasPrefix(version, "2.") {
		// Newer OMG XMI namespaces identify their revision by publication date.
		revision, dateErr := strconv.Atoi(version)
		if dateErr != nil || len(version) != 8 || revision < 20060101 {
			return schema.Model{}, fmt.Errorf("需要 UML 2.x 的 XMI 文件，当前版本为 %s", version)
		}
	}
	var models []*element
	if xmiSpace(root.namespace) && root.tag == "XMI" {
		for _, child := range root.children {
			if child.kind() == "Model" || child.kind() == "Package" {
				models = append(models, child)
			}
		}
	} else if root.kind() == "Model" || root.kind() == "Package" {
		models = append(models, root)
	}
	var model *element
	switch len(models) {
	case 0:
		return schema.Model{}, fmt.Errorf("XMI 中找不到 UML 2.x 模型或包")
	case 1:
		model = models[0]
	default:
		model = &element{tag: "Model", attrs: map[string]string{"name": name}, children: models}
	}
	return toModel(model, name, "UML XMI", first(version, "2.x"), nil, nil)
}

func newElement(tag, kind, id string) *element {
	node := &element{tag: tag, attrs: map[string]string{}}
	node.set("xmi:id", id)
	if kind != "" {
		node.set("xmi:type", "uml:"+kind)
	}
	return node
}

func (e *element) set(key, value string) {
	if value != "" {
		e.attrs[key] = value
	}
}

func (e *element) add(tag, kind, id string) *element {
	node := newElement(tag, kind, id)
	e.children = append(e.children, node)
	return node
}

func encodeXML(root *element) (string, error) {
	var data bytes.Buffer
	data.WriteString(xml.Header)
	enc := xml.NewEncoder(&data)
	enc.Indent("", "  ")
	var write func(*element) error
	write = func(node *element) error {
		tag := xml.StartElement{Name: xml.Name{Local: node.tag}}
		for _, key := range slices.Sorted(maps.Keys(node.attrs)) {
			tag.Attr = append(tag.Attr, xml.Attr{Name: xml.Name{Local: key}, Value: node.attrs[key]})
		}
		if err := enc.EncodeToken(tag); err != nil {
			return err
		}
		if node.text != "" {
			if err := enc.EncodeToken(xml.CharData(node.text)); err != nil {
				return err
			}
		}
		for _, child := range node.children {
			if err := write(child); err != nil {
				return err
			}
		}
		return enc.EncodeToken(tag.End())
	}
	if err := write(root); err != nil {
		return "", err
	}
	if err := enc.Flush(); err != nil {
		return "", err
	}
	return data.String() + "\n", nil
}
