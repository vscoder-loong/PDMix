package xmlmodel

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"regexp"
	"strings"
	"unicode/utf16"
)

const (
	maxBytes   = 32 << 20
	maxNodes   = 45000
	maxDepth   = 28
	xsdNS      = "http://www.w3.org/2001/XMLSchema"
	xdrNS      = "urn:schemas-microsoft-com:xml-data"
	datatypeNS = "urn:schemas-microsoft-com:datatypes"
	xmlNS      = "http://www.w3.org/XML/1998/namespace"
)

var qname = regexp.MustCompile("^[\\pL_][\\pL\\pN\\pM_.·-]*(?::[\\pL_][\\pL\\pN\\pM_.·-]*)?$")

type node struct {
	tag        string
	namespace  string
	attributes map[string]string
	bindings   map[string]string
	children   []*node
	text       string
	tail       string
}

func (n *node) local() string {
	_, name, prefixed := strings.Cut(n.tag, ":")
	if prefixed {
		return name
	}
	return n.tag
}

func qualified(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	return name.Space + ":" + name.Local
}

func readDefinition(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("XML 定义文件超过 32 MB")
	}
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	}
	if order != nil {
		if len(data)%2 != 0 {
			return nil, fmt.Errorf("UTF-16 XML 定义文件不完整")
		}
		words := make([]uint16, (len(data)-2)/2)
		for i := range words {
			words[i] = order.Uint16(data[2+2*i:])
		}
		return []byte(string(utf16.Decode(words))), nil
	}
	return bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), nil
}

func parseXML(data []byte) (*node, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(encoding string, input io.Reader) (io.Reader, error) {
		// readDefinition already decoded BOM-marked UTF-16.
		if strings.EqualFold(encoding, "utf-16") || strings.EqualFold(encoding, "utf-16le") || strings.EqualFold(encoding, "utf-16be") {
			return input, nil
		}
		return nil, fmt.Errorf("XML 定义的编码 %q 需要转换为 UTF-8", encoding)
	}
	var root *node
	var stack []*node
	count := 0
	for {
		t, err := d.RawToken()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.StartElement:
			count++
			if count > maxNodes || len(stack) > maxDepth {
				return nil, fmt.Errorf("XML 定义的元素数量或嵌套深度超出范围")
			}
			n := &node{tag: qualified(t.Name), attributes: make(map[string]string, len(t.Attr))}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("XML 定义包含多个根元素")
				}
				root = n
				n.bindings = map[string]string{"xml": xmlNS}
			} else {
				parent := stack[len(stack)-1]
				n.bindings = parent.bindings
				parent.children = append(parent.children, n)
			}
			copied := len(stack) == 0
			for _, a := range t.Attr {
				name := qualified(a.Name)
				if _, ok := n.attributes[name]; ok {
					return nil, fmt.Errorf("XML 属性 %s 重复", name)
				}
				n.attributes[name] = a.Value
				if a.Name.Space == "xmlns" || name == "xmlns" {
					if !copied {
						n.bindings = maps.Clone(n.bindings)
						copied = true
					}
					prefix := a.Name.Local
					if name == "xmlns" {
						prefix = ""
					}
					n.bindings[prefix] = a.Value
				}
			}
			n.namespace = n.bindings[t.Name.Space]
			if t.Name.Space != "" && n.namespace == "" {
				return nil, fmt.Errorf("XML 前缀 %q 未声明", t.Name.Space)
			}
			for _, attr := range t.Attr {
				if prefix := attr.Name.Space; prefix != "" && prefix != "xmlns" && n.bindings[prefix] == "" {
					return nil, fmt.Errorf("XML 属性前缀 %q 未声明", prefix)
				}
			}
			stack = append(stack, n)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].tag != qualified(t.Name) {
				return nil, fmt.Errorf("XML 元素未正确闭合")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 {
				if strings.TrimSpace(string(t)) != "" {
					return nil, fmt.Errorf("XML 根元素以外存在文本")
				}
				continue
			}
			n := stack[len(stack)-1]
			if len(n.children) == 0 {
				n.text += string(t)
			} else {
				n.children[len(n.children)-1].tail += string(t)
			}
		case xml.Directive:
			return nil, fmt.Errorf("请将 DTD 声明单独保存为 .dtd")
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, fmt.Errorf("XML 定义缺少完整根元素")
	}
	return root, nil
}
