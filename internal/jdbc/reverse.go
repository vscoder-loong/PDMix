package jdbc

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/sqlmodel"
)

func Reverse(c Connection) (schema.Model, error) {
	data, err := run(c, "reverse", "")
	if err != nil {
		return schema.Model{}, err
	}
	if len(data) == 0 || data[0].kind != "product" || len(data[0].fields) != 4 {
		return schema.Model{}, fmt.Errorf("JDBC 未返回数据库产品信息")
	}
	product := data[0].fields
	dialect := "ansi"
	lower := strings.ToLower(product[0])
	switch {
	case strings.Contains(lower, "postgres"):
		dialect = "postgres"
	case strings.Contains(lower, "mysql"), strings.Contains(lower, "maria"):
		dialect = "mysql"
	case strings.Contains(lower, "oracle"):
		dialect = "oracle"
	case strings.Contains(lower, "sql server"):
		dialect = "sqlserver"
	case strings.Contains(lower, "sqlite"):
		dialect = "sqlite"
	case strings.Contains(lower, "hana"):
		dialect = "hana"
	}
	name := product[2]
	if name == "" {
		name = product[3]
	}
	if name == "" {
		name = product[0]
	}
	m := schema.New(name, dialect)
	m.Source.Format, m.Source.Target, m.Source.Version = "JDBC", product[0], product[1]
	tableKey := func(owner, code string) string { return owner + "\x00" + code }
	tables := map[string]int{}
	for _, row := range data[1:] {
		f := row.fields
		if row.kind == "table" && len(f) == 3 {
			key := tableKey(f[0], f[1])
			if _, exists := tables[key]; exists {
				return m, fmt.Errorf("JDBC 返回重复的表 %s", f[1])
			}
			tables[key] = len(m.Tables)
			m.Tables = append(m.Tables, schema.Table{ID: schema.NewID(), Code: f[1], Name: f[1], Owner: f[0], Comment: f[2]})
		}
	}
	table := func(owner, code string) *schema.Table {
		if i, found := tables[tableKey(owner, code)]; found {
			return &m.Tables[i]
		}
		return nil
	}
	columns := map[string]map[string]string{}
	for _, row := range data[1:] {
		f := row.fields
		if row.kind != "column" || len(f) != 11 {
			continue
		}
		t := table(f[0], f[1])
		if t == nil {
			continue
		}
		field := schema.Column{ID: schema.NewID(), Name: f[2], Code: f[2], Type: columnType(f), Required: f[7] == "0",
			Default: columnDefault(dialect, f, row.nulls[8]), Identity: f[9] == "YES", Comment: f[10]}
		if columns[t.ID] == nil {
			columns[t.ID] = map[string]string{}
		}
		if columns[t.ID][field.Code] != "" {
			continue
		}
		columns[t.ID][field.Code] = field.ID
		t.Columns = append(t.Columns, field)
	}
	type orderedValue[T any] struct {
		sequence int
		value    T
	}
	primary := map[string][]orderedValue[string]{}
	type index struct {
		unique bool
		terms  []orderedValue[schema.IndexTerm]
	}
	indexes := map[string]map[string]*index{}
	type foreign struct {
		ref   schema.Reference
		pairs []orderedValue[schema.Pair]
	}
	fks := map[string]*foreign{}
	fkOrder := []string{}
	views := map[string]schema.View{}
	viewOrder := []string{}
	for _, row := range data[1:] {
		f := row.fields
		switch row.kind {
		case "primary":
			if len(f) != 5 {
				continue
			}
			if t := table(f[0], f[1]); t != nil && columns[t.ID][f[2]] != "" {
				t.PrimaryKeyName = f[4]
				seq, _ := strconv.Atoi(f[3])
				primary[t.ID] = append(primary[t.ID], orderedValue[string]{seq, columns[t.ID][f[2]]})
			}
		case "index":
			if len(f) != 7 || f[2] == "" {
				continue
			}
			t := table(f[0], f[1])
			if t == nil || f[2] == t.PrimaryKeyName || columns[t.ID][f[3]] == "" {
				continue
			}
			if indexes[t.ID] == nil {
				indexes[t.ID] = map[string]*index{}
			}
			item := indexes[t.ID][f[2]]
			if item == nil {
				item = &index{unique: f[5] == "0" || strings.EqualFold(f[5], "false")}
				indexes[t.ID][f[2]] = item
			}
			seq, _ := strconv.Atoi(f[4])
			item.terms = append(item.terms, orderedValue[schema.IndexTerm]{seq, schema.IndexTerm{ColumnID: columns[t.ID][f[3]], Descending: f[6] == "D"}})
		case "foreign":
			if len(f) != 10 {
				continue
			}
			child, parent := table(f[0], f[1]), table(f[4], f[5])
			if child == nil || parent == nil {
				if child != nil {
					m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("外键 %s 的目标表 %s 位于所选范围之外", f[2], f[5]))
				}
				continue
			}
			key := child.ID + "\x00" + parent.ID + "\x00" + f[2]
			if fks[key] == nil {
				code := f[2]
				if code == "" {
					code = child.Code + "_" + parent.Code + "_FK"
				}
				fks[key] = &foreign{ref: schema.Reference{ID: schema.NewID(), Code: code, Child: child.ID, Parent: parent.ID,
					OnUpdate: rule(f[8]), OnDelete: rule(f[9])}}
				fkOrder = append(fkOrder, key)
			}
			from, to := columns[child.ID][f[3]], columns[parent.ID][f[6]]
			if from != "" && to != "" {
				seq, _ := strconv.Atoi(f[7])
				fks[key].pairs = append(fks[key].pairs, orderedValue[schema.Pair]{seq, schema.Pair{Child: from, Parent: to}})
			}
		case "viewName":
			if len(f) == 2 {
				key := tableKey(f[0], f[1])
				views[key] = schema.View{ID: schema.NewID(), Code: f[1], Name: f[1], Owner: f[0]}
				viewOrder = append(viewOrder, key)
			}
		case "view":
			if len(f) == 3 {
				owner := f[0]
				if dialect == "mysql" {
					owner = ""
				}
				key := tableKey(owner, f[1])
				if view, exists := views[key]; exists {
					view.Query = strings.TrimSuffix(strings.TrimSpace(f[2]), ";")
					views[key] = view
				}
			}
		}
	}
	for i := range m.Tables {
		t := &m.Tables[i]
		ordered := primary[t.ID]
		slices.SortFunc(ordered, func(a, b orderedValue[string]) int { return a.sequence - b.sequence })
		for _, field := range ordered {
			t.PrimaryKey = append(t.PrimaryKey, field.value)
		}
		keys := make([]string, 0, len(indexes[t.ID]))
		for name := range indexes[t.ID] {
			keys = append(keys, name)
		}
		slices.Sort(keys)
		for _, name := range keys {
			info := indexes[t.ID][name]
			ix := schema.Index{ID: schema.NewID(), Code: name, Unique: info.unique}
			slices.SortFunc(info.terms, func(a, b orderedValue[schema.IndexTerm]) int { return a.sequence - b.sequence })
			for _, term := range info.terms {
				ix.Terms = append(ix.Terms, term.value)
			}
			if !ix.Unique || !slices.Equal(schema.IndexColumns(ix), t.PrimaryKey) {
				t.Indexes = append(t.Indexes, ix)
			}
		}
	}
	for _, key := range fkOrder {
		item := fks[key]
		slices.SortFunc(item.pairs, func(a, b orderedValue[schema.Pair]) int { return a.sequence - b.sequence })
		for _, pair := range item.pairs {
			item.ref.Pairs = append(item.ref.Pairs, pair.value)
		}
		if len(item.ref.Pairs) > 0 {
			m.References = append(m.References, item.ref)
		}
	}
	for _, key := range viewOrder {
		view := views[key]
		if view.Query == "" {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("视图 %s 的查询定义不可用", view.Label()))
			continue
		}
		m.Views = append(m.Views, view)
	}
	sqlmodel.SyncViewDependencies(&m)
	m.Layout()
	m.Normalize()
	return m, m.CheckShape()
}

func rule(value string) string {
	switch value {
	case "0":
		return "CASCADE"
	case "1":
		return "RESTRICT"
	case "2":
		return "SET NULL"
	case "4":
		return "SET DEFAULT"
	default:
		return "NO ACTION"
	}
}

func columnType(f []string) string {
	name := f[3]
	if strings.Contains(name, "(") {
		return name
	}
	size, _ := strconv.Atoi(f[5])
	scale, _ := strconv.Atoi(f[6])
	switch f[4] {
	case "1", "12", "-15", "-9", "-2", "-3":
		if size > 0 && size < 1<<28 {
			return fmt.Sprintf("%s(%d)", name, size)
		}
	case "2", "3":
		if size > 0 && size <= 1000 && scale >= 0 {
			return fmt.Sprintf("%s(%d,%d)", name, size, scale)
		}
	}
	return name
}

func columnDefault(dialect string, fields []string, absent bool) string {
	value := fields[8]
	if dialect != "mysql" || absent {
		return value
	}
	switch fields[4] {
	case "1", "12", "-1", "-15", "-9", "-16":
		if !strings.HasPrefix(value, "'") {
			return "'" + strings.ReplaceAll(value, "'", "''") + "'"
		}
	}
	return value
}
