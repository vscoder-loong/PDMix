// Package visio imports native BPM and EAM objects from Visio XML drawings.
package visio

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const (
	vdxNamespace  = "http://schemas.microsoft.com/visio/2003/core"
	vsdxNamespace = "http://schemas.microsoft.com/office/visio/2012/main"
	partLimit     = 16 << 20
	totalLimit    = 64 << 20
	maxPages      = 250
)

type drawing struct {
	XMLName xml.Name
	Pages   []page   `xml:"Pages>Page"`
	Masters []master `xml:"Masters>Master"`
}

type master struct {
	ID    string `xml:"ID,attr"`
	Name  string `xml:"Name,attr"`
	NameU string `xml:"NameU,attr"`
}

type page struct {
	ID      string `xml:"ID,attr"`
	Name    string `xml:"Name,attr"`
	NameU   string `xml:"NameU,attr"`
	Back    string `xml:"Background,attr"`
	Rel     string
	Sheet   pageSheet `xml:"PageSheet"`
	Content pageContents
}

type pageSheet struct {
	Cells  []cell  `xml:"Cell"`
	Height float64 `xml:"PageProps>PageHeight"`
}

type pageContents struct {
	XMLName  xml.Name
	Shapes   []shape   `xml:"Shapes>Shape"`
	Connects []connect `xml:"Connects>Connect"`
}

type cell struct {
	Name  string `xml:"N,attr"`
	Value string `xml:"V,attr"`
}

type transform struct {
	PinX    float64 `xml:"PinX"`
	PinY    float64 `xml:"PinY"`
	LocPinX float64 `xml:"LocPinX"`
	LocPinY float64 `xml:"LocPinY"`
	Width   float64 `xml:"Width"`
	Height  float64 `xml:"Height"`
}

type shape struct {
	ID         string      `xml:"ID,attr"`
	Name       string      `xml:"Name,attr"`
	NameU      string      `xml:"NameU,attr"`
	Type       string      `xml:"Type,attr"`
	Master     string      `xml:"Master,attr"`
	Text       textContent `xml:"Text"`
	Cells      []cell      `xml:"Cell"`
	XForm      *transform  `xml:"XForm"`
	Children   []shape     `xml:"Shapes>Shape"`
	Properties []property  `xml:"Prop"`
	Sections   []section   `xml:"Section"`
}

type property struct {
	Name  string `xml:"NameU,attr"`
	Label string `xml:"Label"`
	Value string `xml:"Value"`
}

type section struct {
	Name string `xml:"N,attr"`
	Rows []struct {
		Name  string `xml:"N,attr"`
		Cells []cell `xml:"Cell"`
	} `xml:"Row"`
}

type connect struct {
	From     string `xml:"FromSheet,attr"`
	To       string `xml:"ToSheet,attr"`
	FromCell string `xml:"FromCell,attr"`
	FromPart string `xml:"FromPart,attr"`
}

type textContent string

func (t *textContent) UnmarshalXML(d *xml.Decoder, _ xml.StartElement) error {
	var b strings.Builder
	depth := 1
	for depth > 0 {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch token := token.(type) {
		case xml.StartElement:
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			b.Write(token)
		}
	}
	*t = textContent(strings.TrimSpace(b.String()))
	return nil
}

func (p *page) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	type metadata struct {
		ID           string    `xml:"ID,attr"`
		Name         string    `xml:"Name,attr"`
		NameU        string    `xml:"NameU,attr"`
		Back         string    `xml:"Background,attr"`
		Sheet        pageSheet `xml:"PageSheet"`
		Relationship struct {
			ID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"Rel"`
		Shapes   []shape   `xml:"Shapes>Shape"`
		Connects []connect `xml:"Connects>Connect"`
	}
	var m metadata
	if err := d.DecodeElement(&m, &start); err != nil {
		return err
	}
	*p = page{ID: m.ID, Name: m.Name, NameU: m.NameU, Sheet: m.Sheet, Back: m.Back, Rel: m.Relationship.ID,
		Content: pageContents{Shapes: m.Shapes, Connects: m.Connects}}
	return nil
}

func Open(filename, mode string) (schema.Model, error) {
	var draw drawing
	ext := strings.ToLower(filepath.Ext(filename))
	var err error
	switch ext {
	case ".vdx":
		var f *os.File
		f, err = os.Open(filename)
		if err == nil {
			defer f.Close()
			err = decode(f, &draw)
			if err == nil && (draw.XMLName.Local != "VisioDocument" || draw.XMLName.Space != vdxNamespace) {
				err = fmt.Errorf("请选择 Visio 2003 XML 绘图 (.vdx)")
			}
		}
	case ".vsdx":
		draw, err = openVSDX(filename)
	default:
		err = fmt.Errorf("请选择 .vsdx 或 .vdx Visio 绘图")
	}
	if err != nil {
		return schema.Model{}, err
	}
	return importDrawing(draw, strings.TrimSuffix(filepath.Base(filename), filepath.Ext(filename)), strings.ToUpper(ext[1:]), mode)
}

func decode(r io.Reader, out any) error {
	data, err := io.ReadAll(io.LimitReader(r, partLimit+1))
	if err != nil {
		return err
	}
	if len(data) > partLimit {
		return fmt.Errorf("Visio XML 部件超过 16 MB")
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(data, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(data, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	}
	if order != nil {
		if len(data)%2 != 0 {
			return fmt.Errorf("Visio UTF-16 XML 部件不完整")
		}
		words := make([]uint16, (len(data)-2)/2)
		for i := range words {
			words[i] = order.Uint16(data[2+2*i:])
		}
		data = []byte(string(utf16.Decode(words)))
	}
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(encoding string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(encoding) {
		case "us-ascii":
			return input, nil
		case "utf-16", "utf-16le", "utf-16be":
			if order != nil {
				return input, nil
			}
		}
		return nil, fmt.Errorf("Visio XML 编码 %q 需要转换为 UTF-8", encoding)
	}
	if err := d.Decode(out); err != nil {
		return fmt.Errorf("读取 Visio XML：%w", err)
	}
	for {
		token, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		text, ok := token.(xml.CharData)
		if _, extraRoot := token.(xml.StartElement); extraRoot || ok && strings.TrimSpace(string(text)) != "" {
			return fmt.Errorf("Visio XML 根元素之后存在额外数据")
		}
	}
}

type packageReader struct {
	files map[string]*zip.File
	total uint64
}

func (p *packageReader) read(name string, out any) error {
	part := p.files[name]
	if part == nil {
		return fmt.Errorf("Visio 文档缺少 %s", name)
	}
	if part.UncompressedSize64 > partLimit || p.total+part.UncompressedSize64 > totalLimit {
		return fmt.Errorf("Visio 文档的 XML 部件超出大小限制")
	}
	p.total += part.UncompressedSize64
	reader, err := part.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	return decode(reader, out)
}

func openVSDX(filename string) (drawing, error) {
	file, err := zip.OpenReader(filename)
	if err != nil {
		return drawing{}, fmt.Errorf("读取 VSDX 绘图：%w", err)
	}
	defer file.Close()
	p := packageReader{files: map[string]*zip.File{}}
	for _, part := range file.File {
		if p.files[part.Name] != nil {
			return drawing{}, fmt.Errorf("VSDX 包含重复的 XML 部件 %s", part.Name)
		}
		p.files[part.Name] = part
	}
	index := "visio/pages/pages.xml"
	var pages struct {
		XMLName xml.Name
		Items   []page `xml:"Page"`
	}
	if err := p.read(index, &pages); err != nil {
		return drawing{}, err
	}
	if pages.XMLName.Local != "Pages" || pages.XMLName.Space != vsdxNamespace || len(pages.Items) > maxPages {
		return drawing{}, fmt.Errorf("VSDX 页列表无效或页数超出范围")
	}
	partNames, err := p.relationships(index)
	if err != nil {
		return drawing{}, err
	}
	draw := drawing{Pages: pages.Items}
	for i := range draw.Pages {
		current := &draw.Pages[i]
		if err := p.read(partNames[current.Rel], &current.Content); err != nil {
			return drawing{}, fmt.Errorf("Visio 页 %s：%w", current.Name, err)
		}
		if current.Content.XMLName.Local != "PageContents" || current.Content.XMLName.Space != vsdxNamespace {
			return drawing{}, fmt.Errorf("Visio 页 %s 内容格式无效", current.Name)
		}
	}
	if p.files["visio/masters/masters.xml"] != nil {
		var index struct {
			Items []master `xml:"Master"`
		}
		if err := p.read("visio/masters/masters.xml", &index); err != nil {
			return drawing{}, err
		}
		draw.Masters = index.Items
	}
	return draw, nil
}

func (p *packageReader) relationships(source string) (map[string]string, error) {
	var rel struct {
		XMLName xml.Name
		Items   []struct {
			ID     string `xml:"Id,attr"`
			Type   string `xml:"Type,attr"`
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
		} `xml:"Relationship"`
	}
	if err := p.read(path.Join(path.Dir(source), "_rels", path.Base(source)+".rels"), &rel); err != nil {
		return nil, err
	}
	if rel.XMLName.Local != "Relationships" || rel.XMLName.Space != "http://schemas.openxmlformats.org/package/2006/relationships" {
		return nil, fmt.Errorf("VSDX 页关联格式无效")
	}
	out := map[string]string{}
	for _, item := range rel.Items {
		if item.Mode == "External" || !strings.HasSuffix(item.Type, "/page") {
			continue
		}
		target, err := url.Parse(item.Target)
		if err != nil || target.IsAbs() || target.Host != "" || target.Path == "" || target.RawQuery != "" ||
			target.Fragment != "" || strings.ContainsRune(target.Path, '\\') {
			return nil, fmt.Errorf("VSDX 页关联 %q 无效", item.Target)
		}
		name := path.Join(path.Dir(source), target.Path)
		if strings.HasPrefix(target.Path, "/") {
			name = strings.TrimPrefix(path.Clean(target.Path), "/")
		}
		if name == ".." || strings.HasPrefix(name, "../") || item.ID == "" || out[item.ID] != "" {
			return nil, fmt.Errorf("VSDX 页关联 %q 无效", item.Target)
		}
		out[item.ID] = name
	}
	return out, nil
}
