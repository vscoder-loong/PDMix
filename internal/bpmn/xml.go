package bpmn

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"strings"
)

const (
	bpmnNS = "http://www.omg.org/spec/BPMN/20100524/MODEL"
	diNS   = "http://www.omg.org/spec/BPMN/20100524/DI"
	dcNS   = "http://www.omg.org/spec/DD/20100524/DC"
	ddNS   = "http://www.omg.org/spec/DD/20100524/DI"
)

type attribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type element struct {
	Tag   string
	NS    string
	Attrs []attribute
	Text  string
	Tail  string
	Nodes []*element
}

func (e *element) local() string {
	_, name, hasPrefix := strings.Cut(e.Tag, ":")
	if hasPrefix {
		return name
	}
	return e.Tag
}

func (e *element) attr(name string) string {
	for _, a := range e.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

func (e *element) set(name, value string) {
	for i := range e.Attrs {
		if e.Attrs[i].Name == name {
			if value == "" {
				e.Attrs = append(e.Attrs[:i], e.Attrs[i+1:]...)
			} else {
				e.Attrs[i].Value = value
			}
			return
		}
	}
	if value != "" {
		e.Attrs = append(e.Attrs, attribute{name, value})
	}
}

func qname(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	return name.Space + ":" + name.Local
}

func parse(r io.Reader) (*element, error) {
	d := xml.NewDecoder(r)
	d.CharsetReader = func(encoding string, _ io.Reader) (io.Reader, error) {
		return nil, fmt.Errorf("BPMN 文件编码 %q 需要转换为 UTF-8", encoding)
	}
	var root *element
	type frame struct {
		node     *element
		bindings map[string]string
	}
	var stack []frame
	count := 0
	for {
		token, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("无法解析 BPMN XML：%w", err)
		}
		switch part := token.(type) {
		case xml.StartElement:
			count++
			if count > 75000 || len(stack) >= 30 {
				return nil, fmt.Errorf("BPMN 文件的元素数量或嵌套深度超出范围")
			}
			ns := map[string]string{"xml": "http://www.w3.org/XML/1998/namespace"}
			if len(stack) > 0 {
				ns = maps.Clone(stack[len(stack)-1].bindings)
			}
			node := &element{Tag: qname(part.Name)}
			names := map[string]bool{}
			for _, attr := range part.Attr {
				key := qname(attr.Name)
				if names[key] {
					return nil, fmt.Errorf("BPMN 元素 %s 存在重复属性 %s", node.Tag, key)
				}
				names[key] = true
				if attr.Name.Space == "xmlns" {
					ns[attr.Name.Local] = attr.Value
				}
				if attr.Name.Space == "" && attr.Name.Local == "xmlns" {
					ns[""] = attr.Value
				}
				node.Attrs = append(node.Attrs, attribute{key, attr.Value})
			}
			node.NS = ns[part.Name.Space]
			if node.NS == "" && part.Name.Space != "" {
				return nil, fmt.Errorf("BPMN XML 命名空间 %s 未声明", part.Name.Space)
			}
			if len(stack) != 0 {
				parent := stack[len(stack)-1].node
				parent.Nodes = append(parent.Nodes, node)
			} else if root != nil {
				return nil, fmt.Errorf("BPMN XML 含有多个根元素")
			} else {
				root = node
			}
			stack = append(stack, frame{node, ns})
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].node.Tag != qname(part.Name) {
				return nil, fmt.Errorf("BPMN XML 元素未闭合")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) != 0 {
				node := stack[len(stack)-1].node
				if n := len(node.Nodes); n > 0 {
					node.Nodes[n-1].Tail += string(part)
				} else {
					node.Text += string(part)
				}
			} else if strings.TrimSpace(string(part)) != "" {
				return nil, fmt.Errorf("BPMN XML 根元素以外含有文本")
			}
		case xml.Directive:
			return nil, fmt.Errorf("BPMN XML 不接受 DTD 声明")
		}
	}
	if len(stack) != 0 || root == nil || root.local() != "definitions" || root.NS != bpmnNS {
		return nil, fmt.Errorf("请选择 BPMN 2.0 definitions 文档")
	}
	return root, nil
}

func serialize(root *element) (string, error) {
	var doc bytes.Buffer
	doc.WriteString(xml.Header)
	enc := xml.NewEncoder(&doc)
	var encode func(*element) error
	encode = func(node *element) error {
		if !validQualifiedName(node.Tag) {
			return fmt.Errorf("BPMN 元素名称 %q 无效", node.Tag)
		}
		start := xml.StartElement{Name: xml.Name{Local: node.Tag}}
		seen := map[string]bool{}
		for _, a := range node.Attrs {
			if !validQualifiedName(a.Name) || seen[a.Name] {
				return fmt.Errorf("BPMN 元素 %s 的属性 %q 无效或重复", node.Tag, a.Name)
			}
			seen[a.Name] = true
			start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: a.Name}, Value: a.Value})
		}
		if err := enc.EncodeToken(start); err != nil {
			return err
		}
		if node.Text != "" {
			if err := enc.EncodeToken(xml.CharData(node.Text)); err != nil {
				return err
			}
		}
		for _, child := range node.Nodes {
			if err := encode(child); err != nil {
				return err
			}
			if child.Tail != "" {
				if err := enc.EncodeToken(xml.CharData(child.Tail)); err != nil {
					return err
				}
			}
		}
		return enc.EncodeToken(start.End())
	}
	if err := encode(root); err != nil {
		return "", err
	}
	if err := enc.Flush(); err != nil {
		return "", err
	}
	doc.WriteByte('\n')
	return doc.String(), nil
}

func validQualifiedName(name string) bool {
	prefix, local, ok := strings.Cut(name, ":")
	return xmlID.MatchString(prefix) && (!ok || xmlID.MatchString(local))
}
