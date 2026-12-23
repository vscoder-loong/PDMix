package modelio

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/workbook"
)

func OpenGlossary(path string) (schema.Glossary, error) {
	source := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if strings.EqualFold(filepath.Ext(path), ".xlsx") {
		book, err := workbook.Open(path)
		if err != nil {
			return schema.Glossary{}, err
		}
		for _, sheet := range book.Sheets {
			if strings.EqualFold(sheet.Name, "Term") || sheet.Name == "术语" {
				return glossaryRows(source, sheet.Rows)
			}
		}
		if len(book.Sheets) > 0 {
			return glossaryRows(source, book.Sheets[0].Rows)
		}
		return schema.Glossary{}, fmt.Errorf("Excel 工作簿没有术语表")
	}
	file, err := os.Open(path)
	if err != nil {
		return schema.Glossary{}, err
	}
	defer file.Close()
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return schema.Glossary{}, err
	}
	if len(data) > limit {
		return schema.Glossary{}, fmt.Errorf("术语表超出 16 MB")
	}
	if strings.EqualFold(filepath.Ext(path), ".csv") {
		reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(string(data), "\ufeff")))
		reader.FieldsPerRecord = -1
		rows, err := reader.ReadAll()
		if err != nil {
			return schema.Glossary{}, err
		}
		return glossaryRows(source, rows)
	}
	var glossary schema.Glossary
	if err := json.Unmarshal(data, &glossary); err != nil {
		return glossary, fmt.Errorf("术语表无法解析：%w", err)
	}
	return glossary, glossary.Check()
}

func glossaryRows(name string, rows [][]string) (schema.Glossary, error) {
	terms := schema.Glossary{Name: name}
	indexes := map[string]int{}
	headings := map[string]string{"name": "name", "术语": "name", "名称": "name", "code": "code", "标识": "code",
		"comment": "description", "description": "description", "描述": "description", "备注": "description", "reference url": "url", "链接": "url",
		"synonyms": "synonyms", "同义词": "synonyms", "related terms": "related", "相关术语": "related", "category": "category", "类别": "category", "分类": "category"}
	if len(rows) == 0 {
		return terms, fmt.Errorf("术语表没有数据")
	}
	for pos, column := range rows[0] {
		if key := headings[strings.ToLower(strings.TrimSpace(column))]; key != "" {
			if _, exists := indexes[key]; exists {
				return terms, fmt.Errorf("术语表有重复的 %s 列", column)
			}
			indexes[key] = pos
		}
	}
	if _, ok := indexes["name"]; !ok {
		return terms, fmt.Errorf("首行需要 Name 或术语列")
	}
	for _, row := range rows[1:] {
		value := func(key string) string {
			i, ok := indexes[key]
			if !ok || i >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[i])
		}
		if name := value("name"); name != "" {
			terms.Terms = append(terms.Terms, schema.Term{Name: name, Code: value("code"), Category: value("category"),
				Description: value("description"), URL: value("url"), Synonyms: splitTerms(value("synonyms")), Related: splitTerms(value("related"))})
		}
	}
	return terms, terms.Check()
}

func splitTerms(value string) []string {
	var values []string
	for _, part := range strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == '，' || r == '\n' }) {
		if s := strings.TrimSpace(part); s != "" {
			values = append(values, s)
		}
	}
	return values
}

func GlossaryFromModel(m schema.Model) schema.Glossary {
	g := schema.Glossary{Name: m.Name + "术语表"}
	seen := map[string]bool{}
	add := func(name, category, definition string) {
		name = strings.TrimSpace(name)
		key := strings.ToLower(name)
		if name == "" || seen[key] || len(g.Terms) >= 10000 {
			return
		}
		seen[key] = true
		g.Terms = append(g.Terms, schema.Term{Name: name, Category: category, Description: definition})
	}
	if m.Graph != nil {
		for _, o := range m.Graph.Objects {
			if o.IsNavigatorObject() && !o.IsDiagram() {
				add(o.Name(), o.Class, o.Attributes["Comment"])
			}
		}
		return g
	}
	for _, t := range m.Tables {
		add(t.Name, "表", t.Comment)
		for _, c := range t.Columns {
			add(c.Name, "字段", c.Comment)
		}
	}
	for _, v := range m.Views {
		add(v.Name, "视图", v.Comment)
	}
	for _, d := range m.Domains {
		add(d.Name, "域", d.Comment)
	}
	return g
}
