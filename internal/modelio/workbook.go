package modelio

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/workbook"
)

type WorkbookMapping struct {
	Sheet     int            `json:"sheet"`
	Header    int            `json:"header"`
	Object    string         `json:"object"`
	Columns   map[string]int `json:"columns"`
	TableID   string         `json:"tableID"`
	DiagramID string         `json:"diagramID"`
}

func ImportWorkbook(m schema.Model, sheet workbook.Sheet, mapping WorkbookMapping) (schema.Model, error) {
	if m.Graph != nil {
		return schema.Model{}, fmt.Errorf("此导入向导使用物理数据模型")
	}
	if mapping.Header < 0 || mapping.Header >= len(sheet.Rows) {
		return schema.Model{}, fmt.Errorf("请选择表头所在行")
	}
	width := len(sheet.Rows[mapping.Header])
	if width == 0 {
		return schema.Model{}, fmt.Errorf("所选表头没有列")
	}
	for name, index := range mapping.Columns {
		if index < 0 || index >= width {
			return schema.Model{}, fmt.Errorf("属性 %q 的源列无效", name)
		}
	}
	rowAt := func(row []string, property string) string {
		if index, ok := mapping.Columns[property]; ok && index < len(row) {
			return row[index]
		}
		return ""
	}
	if _, ok := mapping.Columns["code"]; !ok {
		return schema.Model{}, fmt.Errorf("请为标识选择来源列")
	}
	_, useOwner := mapping.Columns["owner"]
	tablesByCode := make(map[string][]int, len(m.Tables))
	for i, table := range m.Tables {
		code := strings.ToLower(table.Code)
		tablesByCode[code] = append(tablesByCode[code], i)
	}
	m.Tables = slices.Clone(m.Tables)
	m.Diagrams = slices.Clone(m.Diagrams)
	for i := range m.Diagrams {
		m.Diagrams[i].Symbols = slices.Clone(m.Diagrams[i].Symbols)
		m.Diagrams[i].ReferenceIDs = slices.Clone(m.Diagrams[i].ReferenceIDs)
	}
	touched := map[string]bool{}
	// Copy columns only for affected tables while keeping edits atomic.
	columnsByTable := map[int]map[string]bool{}
	for line, row := range sheet.Rows[mapping.Header+1:] {
		if !slices.ContainsFunc(row, func(s string) bool { return strings.TrimSpace(s) != "" }) {
			continue
		}
		line += mapping.Header + 2
		code := strings.TrimSpace(rowAt(row, "code"))
		name, comment := rowAt(row, "name"), rowAt(row, "comment")
		if code == "" {
			return schema.Model{}, fmt.Errorf("工作表第 %d 条记录缺少标识", line)
		}
		owner := strings.TrimSpace(rowAt(row, "owner"))
		switch mapping.Object {
		case "table":
			if slices.ContainsFunc(tablesByCode[strings.ToLower(code)], func(i int) bool { return strings.EqualFold(m.Tables[i].Owner, owner) }) {
				return schema.Model{}, fmt.Errorf("工作表第 %d 条记录重复定义表 %q", line, code)
			}
			t := schema.Table{ID: schema.NewID(), Code: code, Name: name, Owner: owner, Comment: comment}
			// Apply adds the symbol to the selected diagram and places the table.
			if err := m.Apply(schema.Edit{Operation: "table", Table: &t, DiagramID: mapping.DiagramID}); err != nil {
				return schema.Model{}, fmt.Errorf("工作表第 %d 条记录：%w", line, err)
			}
			key := strings.ToLower(code)
			tablesByCode[key] = append(tablesByCode[key], len(m.Tables)-1)
		case "column":
			var index int
			if mapping.TableID != "" {
				index = slices.IndexFunc(m.Tables, func(t schema.Table) bool { return t.ID == mapping.TableID })
			} else {
				table := strings.ToLower(strings.TrimSpace(rowAt(row, "table")))
				candidates := tablesByCode[table]
				if useOwner {
					candidates = slices.DeleteFunc(slices.Clone(candidates), func(i int) bool { return !strings.EqualFold(m.Tables[i].Owner, owner) })
				}
				if len(candidates) != 1 {
					return schema.Model{}, fmt.Errorf("工作表第 %d 条记录需要指定唯一的目标表", line)
				}
				index = candidates[0]
			}
			if index < 0 {
				return schema.Model{}, fmt.Errorf("找不到目标表")
			}
			table := &m.Tables[index]
			dataType := strings.TrimSpace(rowAt(row, "type"))
			if dataType == "" {
				return schema.Model{}, fmt.Errorf("工作表第 %d 条记录缺少数据类型", line)
			}
			if columnsByTable[index] == nil {
				table.Columns = slices.Clone(table.Columns)
				table.PrimaryKey = slices.Clone(table.PrimaryKey)
				known := make(map[string]bool, len(table.Columns))
				for _, column := range table.Columns {
					known[strings.ToLower(column.Code)] = true
				}
				columnsByTable[index] = known
			}
			key := strings.ToLower(code)
			if columnsByTable[index][key] {
				return schema.Model{}, fmt.Errorf("工作表第 %d 条记录与 %s 中的字段 %q 重复", line, table.Label(), code)
			}
			required, err := workbookBool(rowAt(row, "required"))
			if err != nil {
				return schema.Model{}, fmt.Errorf("工作表第 %d 条记录的非空值：%w", line, err)
			}
			pk, err := workbookBool(rowAt(row, "primary"))
			if err != nil {
				return schema.Model{}, fmt.Errorf("工作表第 %d 条记录的主键值：%w", line, err)
			}
			column := schema.Column{ID: schema.NewID(), Code: code, Name: name, Type: dataType, Comment: comment,
				Default: rowAt(row, "default"), Required: required || pk}
			if pk {
				table.PrimaryKey = append(table.PrimaryKey, column.ID)
			}
			table.Columns = append(table.Columns, column)
			columnsByTable[index][key] = true
			touched[table.ID] = true
		default:
			return schema.Model{}, fmt.Errorf("请选择要导入的表或字段")
		}
	}
	if mapping.Object == "table" {
		for _, table := range m.Tables {
			if strings.ContainsAny(table.Code+table.Owner, "\r\n\x00") {
				return schema.Model{}, fmt.Errorf("表 %q 的标识无效", table.Label())
			}
		}
	}
	for _, issue := range m.Validate() {
		if issue.Severity == "error" && touched[issue.ObjectID] {
			return schema.Model{}, fmt.Errorf("%s", issue.Message)
		}
	}
	m.Normalize()
	return m, m.CheckShape()
}

func workbookBool(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "no", "否":
		return false, nil
	case "yes", "是":
		return true, nil
	default:
		flag, err := strconv.ParseBool(strings.TrimSpace(value))
		if err != nil {
			return false, fmt.Errorf("值 %q 需要 TRUE、FALSE、是、否、1 或 0", value)
		}
		return flag, nil
	}
}
