// Package wordrqm exchanges editable requirement models with Word DOCX documents.
package wordrqm

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const wordNS = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
const partLimit = 32 << 20

type words struct {
	Properties struct {
		Style struct {
			Val string `xml:"val,attr"`
		} `xml:"pStyle"`
		Outline *struct {
			Val int `xml:"val,attr"`
		} `xml:"outlineLvl"`
	} `xml:"pPr"`
	Text     string
	Bookmark string
}

func (p *words) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	var content strings.Builder
	for {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch e := token.(type) {
		case xml.EndElement:
			if e.Name == start.Name {
				p.Text = strings.TrimSpace(content.String())
				return nil
			}
		case xml.StartElement:
			switch e.Name.Local {
			case "pPr":
				if err := d.DecodeElement(&p.Properties, &e); err != nil {
					return err
				}
			case "bookmarkStart":
				for _, a := range e.Attr {
					if a.Name.Local == "name" && strings.HasPrefix(a.Value, "SSREQ_") {
						p.Bookmark = a.Value
					}
				}
			case "t":
				var text string
				if err := d.DecodeElement(&text, &e); err != nil {
					return err
				}
				content.WriteString(text)
			case "tab":
				content.WriteRune('\t')
			case "br", "cr":
				content.WriteRune('\n')
			}
		}
	}
}

type wordTable struct {
	Rows []struct {
		Cells []struct {
			Text []words `xml:"p"`
		} `xml:"tc"`
	} `xml:"tr"`
}

type requirement struct {
	Title, Code, Description, Key string
	Level                         int
}

type entry struct {
	paragraph *words
	table     *wordTable
}

type docx struct {
	root *zip.ReadCloser
}

func (f docx) eachPart(name string, decode func(*xml.Decoder) error) error {
	for _, part := range f.root.File {
		if part.Name != name {
			continue
		}
		if part.UncompressedSize64 > partLimit {
			return fmt.Errorf("Word 文档的 %s 超过 32 MB", name)
		}
		r, err := part.Open()
		if err != nil {
			return err
		}
		defer r.Close()
		return decode(xml.NewDecoder(io.LimitReader(r, partLimit+1)))
	}
	return os.ErrNotExist
}

var headingStyle = regexp.MustCompile(`(?i)^(?:heading|标题)[ _-]*([1-9])$`)

func (f docx) headingStyles() (map[string]int, error) {
	levels := map[string]int{}
	err := f.eachPart("word/styles.xml", func(d *xml.Decoder) error {
		for {
			t, err := d.Token()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			element, ok := t.(xml.StartElement)
			if !ok || element.Name.Local != "style" {
				continue
			}
			var style struct {
				ID   string `xml:"styleId,attr"`
				Name struct {
					Val string `xml:"val,attr"`
				} `xml:"name"`
				Outline *struct {
					Val int `xml:"val,attr"`
				} `xml:"pPr>outlineLvl"`
			}
			if err := d.DecodeElement(&style, &element); err != nil {
				return err
			}
			if style.Outline != nil && style.Outline.Val >= 0 && style.Outline.Val <= 8 {
				levels[style.ID] = style.Outline.Val + 1
			} else if m := headingStyle.FindStringSubmatch(style.Name.Val); len(m) > 1 {
				levels[style.ID], _ = strconv.Atoi(m[1])
			}
		}
	})
	if err == os.ErrNotExist {
		err = nil
	}
	return levels, err
}

func (f docx) entries() ([]entry, error) {
	var items []entry
	err := f.eachPart("word/document.xml", func(d *xml.Decoder) error {
		body := false
		for {
			t, err := d.Token()
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			switch e := t.(type) {
			case xml.StartElement:
				if e.Name.Space != wordNS && e.Name.Space != "http://purl.oclc.org/ooxml/wordprocessingml/main" {
					continue
				}
				switch {
				case e.Name.Local == "body":
					body = true
				case body && e.Name.Local == "tbl":
					table := new(wordTable)
					if err := d.DecodeElement(table, &e); err != nil {
						return err
					}
					items = append(items, entry{table: table})
				case body && e.Name.Local == "p":
					p := new(words)
					if err := d.DecodeElement(p, &e); err != nil {
						return err
					}
					items = append(items, entry{paragraph: p})
				}
			case xml.EndElement:
				if e.Name.Local == "body" {
					body = false
				}
			}
		}
	})
	return items, err
}

func rowsFromWord(path string, mode string) ([]requirement, error) {
	if mode == "" {
		mode = "both"
	}
	if mode != "both" && mode != "headings" && mode != "tables" {
		return nil, fmt.Errorf("选择标题、表格或同时导入")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("无法打开 Word DOCX：%w", err)
	}
	defer archive.Close()
	f := docx{root: archive}
	levels, err := f.headingStyles()
	if err != nil {
		return nil, err
	}
	entries, err := f.entries()
	if err != nil {
		return nil, err
	}
	var requirements []requirement
	var level int
	headingIndex := -1
	for _, entry := range entries {
		if entry.paragraph != nil && mode != "tables" {
			p := entry.paragraph
			style := p.Properties.Style.Val
			current := levels[style]
			if p.Properties.Outline != nil && p.Properties.Outline.Val >= 0 && p.Properties.Outline.Val <= 8 {
				current = p.Properties.Outline.Val + 1
			} else if current == 0 {
				if m := headingStyle.FindStringSubmatch(style); len(m) > 1 {
					current, _ = strconv.Atoi(m[1])
				}
			}
			if current > 0 && p.Text != "" {
				if current > level+1 {
					return nil, fmt.Errorf("标题 %q 的层级从 %d 跳到 %d", p.Text, level, current)
				}
				level = current
				req := requirement{Title: p.Text, Level: level, Key: p.Bookmark}
				requirements = append(requirements, req)
				headingIndex = len(requirements) - 1
			} else if p.Text != "" && headingIndex >= 0 {
				r := &requirements[headingIndex]
				if r.Description != "" {
					r.Description += "\n"
				}
				r.Description += p.Text
			}
		} else if entry.table != nil && mode != "headings" {
			rows, err := tableRows(entry.table, level)
			if err != nil {
				return nil, err
			}
			requirements = append(requirements, rows...)
		}
	}
	if len(requirements) == 0 {
		return nil, fmt.Errorf("Word 文档中没有可导入的标题或需求表")
	}
	if len(requirements) > 35000 {
		return nil, fmt.Errorf("Word 文档中的需求超过 35000 条")
	}
	return requirements, nil
}

func tableRows(t *wordTable, headingLevel int) ([]requirement, error) {
	if len(t.Rows) < 2 {
		return nil, nil
	}
	columns := map[string]int{}
	text := func(paragraphs []words) string {
		lines := make([]string, len(paragraphs))
		for i, p := range paragraphs {
			lines[i] = p.Text
		}
		return strings.TrimSpace(strings.Join(lines, "\n"))
	}
	for i, cell := range t.Rows[0].Cells {
		name := strings.ToLower(text(cell.Text))
		switch name {
		case "title", "requirement", "name", "需求", "标题", "需求名称":
			columns["title"] = i
		case "code", "id", "标识", "编号":
			columns["code"] = i
		case "description", "text", "描述", "说明":
			columns["description"] = i
		case "level", "层级":
			columns["level"] = i
		}
	}
	if _, ok := columns["title"]; !ok {
		return nil, nil
	}
	var result []requirement
	for _, row := range t.Rows[1:] {
		value := func(name string) []words {
			if i, ok := columns[name]; ok && i < len(row.Cells) {
				return row.Cells[i].Text
			}
			return nil
		}
		title := value("title")
		name := text(title)
		if name == "" {
			continue
		}
		req := requirement{Title: name, Code: text(value("code")), Description: text(value("description")), Level: min(headingLevel+1, 9)}
		if len(title) > 0 {
			req.Key = title[0].Bookmark
		}
		if col := text(value("level")); col != "" {
			level, err := strconv.Atoi(col)
			if err != nil || level < 1 || level > 9 {
				return nil, fmt.Errorf("需求 %q 的层级 %q 无效", name, col)
			}
			req.Level = level
		}
		result = append(result, req)
	}
	return result, nil
}

func Open(path, mode string) (schema.Model, error) {
	requirements, err := rowsFromWord(path, mode)
	if err != nil {
		return schema.Model{}, err
	}
	model, err := schema.NewGraph(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), "rqm")
	if err != nil {
		return schema.Model{}, err
	}
	model.Source.Format = "Word DOCX"
	var ancestors []string
	bookmarks := map[string]bool{}
	for i, row := range requirements {
		if row.Key != "" {
			if bookmarks[row.Key] {
				return schema.Model{}, fmt.Errorf("Word 中有重复的需求书签")
			}
			bookmarks[row.Key] = true
		}
		if row.Level > len(ancestors)+1 {
			return schema.Model{}, fmt.Errorf("需求 %q 的父级不存在", row.Title)
		}
		ancestors = ancestors[:row.Level-1]
		parent := model.Graph.RootID
		if len(ancestors) > 0 {
			parent = ancestors[len(ancestors)-1]
		}
		id := schema.NewID()
		code := row.Code
		if code == "" {
			code = fmt.Sprintf("REQ_%04d", i+1)
		}
		model.Graph.Objects = append(model.Graph.Objects, schema.Object{ID: id, Class: "Requirement", Collection: "Requirements", ParentID: parent,
			Attributes: map[string]string{"Requirement.Title": row.Title, "Description": row.Description, "Code": code, "ObjectID": strings.ToUpper(id), "WordBookmark": row.Key}})
		ancestors = append(ancestors, id)
	}
	return model, model.CheckShape()
}

func Sync(model schema.Model, file, mode string) (schema.Model, error) {
	if model.Graph == nil || model.Graph.Kind != "rqm" {
		return schema.Model{}, fmt.Errorf("请选择需求模型")
	}
	rows, err := rowsFromWord(file, mode)
	if err != nil {
		return schema.Model{}, err
	}
	fromDocument := map[string]requirement{}
	for _, row := range rows {
		if row.Key == "" {
			continue
		}
		if _, exists := fromDocument[row.Key]; exists {
			return schema.Model{}, fmt.Errorf("Word 中有重复的需求书签")
		}
		fromDocument[row.Key] = row
	}
	graph := *model.Graph
	graph.Objects = slices.Clone(graph.Objects)
	changes := 0
	for i, o := range graph.Objects {
		if o.Class != "Requirement" {
			continue
		}
		row, ok := fromDocument[bookmark(o)]
		if !ok {
			continue
		}
		properties := map[string]string{}
		for key, value := range o.Attributes {
			properties[key] = value
		}
		properties["Requirement.Title"] = row.Title
		if old := properties["Description"]; old != row.Description {
			plain, convertErr := descriptionText(old)
			if convertErr != nil || plain != row.Description {
				properties["Description"] = row.Description
			}
		}
		if _, exists := properties["Name"]; exists {
			properties["Name"] = row.Title
		}
		if row.Code != "" {
			properties["Code"] = row.Code
		}
		graph.Objects[i].Attributes = properties
		changes++
	}
	if changes == 0 {
		return schema.Model{}, fmt.Errorf("Word 文档中没有匹配的需求书签。请从同一个需求模型导出带书签的 DOCX。")
	}
	model.Graph = &graph
	return model, model.CheckShape()
}
