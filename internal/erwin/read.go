// Package erwin imports standard ERwin XML into editable data models.
package erwin

import (
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type Options struct {
	Kinds      []string `json:"kinds"`
	MergeItems bool     `json:"mergeItems"`
	Dialect    string   `json:"dialect"`
}

type element struct {
	XMLName  xml.Name
	ID       string     `xml:"id,attr"`
	Name     string     `xml:"name,attr"`
	Version  string     `xml:"FileVersion,attr"`
	Text     string     `xml:",chardata"`
	Children []*element `xml:",any"`
}

func (e *element) tag() string {
	return e.XMLName.Local
}

func (e *element) child(tag string) *element {
	if e != nil {
		for _, child := range e.Children {
			if child.tag() == tag {
				return child
			}
		}
	}
	return nil
}

func (e *element) props() *element {
	if e == nil {
		return nil
	}
	return e.child(e.tag() + "Props")
}

func (e *element) value(tags ...string) string {
	for _, tag := range tags {
		if p := e.child(tag); p != nil {
			if value := strings.TrimSpace(p.Text); value != "" {
				return value
			}
		}
	}
	return ""
}

func (e *element) label() string {
	return first(e.props().value("Name"), e.Name)
}

func (e *element) key() string {
	return ref(first(e.ID, e.props().value("Long_Id")))
}

func (e *element) group(tag string) []*element {
	var out []*element
	if e == nil {
		return out
	}
	for _, child := range e.Children {
		switch child.tag() {
		case tag:
			out = append(out, child)
		case tag + "_Groups", tag + "s":
			for _, item := range child.Children {
				if item.tag() == tag {
					out = append(out, item)
				}
			}
		}
	}
	return out
}

func (e *element) refList(tags ...string) []string {
	for _, tag := range tags {
		if child := e.child(tag + "_Array"); child != nil {
			var out []string
			for _, member := range child.Children {
				if key := ref(member.Text); key != "" {
					out = append(out, key)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	return nil
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func ref(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "{") {
		return strings.TrimSuffix(strings.ToUpper(value), "+00000000")
	}
	return value
}

func yes(value string) bool {
	switch strings.ToLower(value) {
	case "true", "1", "-1", "yes", "not_null", "not null":
		return true
	}
	return false
}

func parse(path string) (*element, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const limit = 64 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("ERwin 文件超过 64 MB")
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
			return nil, fmt.Errorf("ERwin UTF-16 XML 不完整")
		}
		words := make([]uint16, (len(data)-2)/2)
		for i := range words {
			words[i] = order.Uint16(data[2+i*2:])
		}
		data = []byte(string(utf16.Decode(words)))
	}
	decoder := xml.NewDecoder(bytes.NewReader(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})))
	decoder.CharsetReader = func(name string, input io.Reader) (io.Reader, error) {
		if order != nil && strings.HasPrefix(strings.ToLower(name), "utf-16") {
			return input, nil
		}
		return nil, fmt.Errorf("暂不支持 ERwin XML 编码 %s", name)
	}
	var root element
	if err := decoder.Decode(&root); err != nil {
		if strings.EqualFold(filepath.Ext(path), ".erx") {
			return nil, fmt.Errorf("无法读取 ERX：请选择 ERwin 导出的标准 XML 文件。%w", err)
		}
		return nil, fmt.Errorf("无法读取 ERwin XML：%w", err)
	}
	if !strings.EqualFold(root.tag(), "erwin") {
		return nil, fmt.Errorf("请选择 ERwin 导出的标准 XML")
	}
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		switch item := token.(type) {
		case xml.Comment, xml.ProcInst:
			continue
		case xml.CharData:
			if strings.TrimSpace(string(item)) == "" {
				continue
			}
		}
		return nil, fmt.Errorf("ERwin XML 根元素后有多余或无效的内容")
	}
	return &root, nil
}

func Open(path string, options Options) ([]schema.Model, error) {
	root, err := parse(path)
	if err != nil {
		return nil, err
	}
	documents := root.group("Model")
	if len(documents) != 1 {
		return nil, fmt.Errorf("ERwin 文件需要包含一个标准 Model")
	}
	document := documents[0]
	name := first(document.label(), strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	logical, physical := modelLayers(document)
	kinds := options.Kinds
	if len(kinds) == 1 && kinds[0] == "all" {
		kinds = nil
		if logical {
			kinds = []string{"cdm", "ldm"}
		}
		if physical {
			kinds = append(kinds, "pdm")
		}
	}
	if len(kinds) == 0 {
		if physical {
			kinds = []string{"pdm"}
		} else {
			kinds = []string{"ldm"}
		}
	}
	var models []schema.Model
	seen := map[string]bool{}
	for _, kind := range kinds {
		if seen[kind] {
			continue
		}
		seen[kind] = true
		if kind != "cdm" && kind != "ldm" && kind != "pdm" {
			return nil, fmt.Errorf("ERwin 目标类型 %q 无效", kind)
		}
		if kind == "pdm" && !physical || kind != "pdm" && !logical {
			return nil, fmt.Errorf("%s 不包含生成 %s 所需的模型层", name, strings.ToUpper(kind))
		}
		r := newImporter(name, root.Version, document, kind, options.Dialect)
		model, err := r.convert(options.MergeItems)
		if err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return models, nil
}

func modelLayers(m *element) (logical, physical bool) {
	switch strings.ToLower(first(m.child("ModelEnvProps").value("Model_Type"), m.props().value("Type", "Model_Type"))) {
	case "1", "logical", "logical_only":
		return true, false
	case "2", "physical", "physical_only":
		return false, true
	default:
		return true, true
	}
}

func position(e *element) (schema.Point, bool) {
	parts := strings.Fields(e.props().value("Location_Rectangle"))
	if len(parts) < 4 {
		return schema.Point{}, false
	}
	x, xErr := strconv.Atoi(parts[0])
	y, yErr := strconv.Atoi(parts[1])
	return schema.Point{X: float64(x) * 1.5, Y: float64(y) * 1.5}, xErr == nil && yErr == nil
}
