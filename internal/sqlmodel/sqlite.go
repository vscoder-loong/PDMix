package sqlmodel

/*
#cgo LDFLAGS: -lsqlite3
#include <sqlite3.h>
#include <stdlib.h>
*/
import "C"

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unsafe"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type catalog struct {
	db *C.sqlite3
}

func FromSQLite(path string) (schema.Model, error) {
	stat, err := os.Stat(path)
	if err != nil {
		return schema.Model{}, err
	}
	if !stat.Mode().IsRegular() {
		return schema.Model{}, fmt.Errorf("请选择一个 SQLite 数据库文件")
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))
	var db *C.sqlite3
	status := C.sqlite3_open_v2(cpath, &db, C.SQLITE_OPEN_READONLY|C.SQLITE_OPEN_PRIVATECACHE, nil)
	if db != nil {
		defer C.sqlite3_close(db)
	}
	if status != C.SQLITE_OK {
		return schema.Model{}, fmt.Errorf("无法只读打开 SQLite：%s", C.GoString(C.sqlite3_errstr(status)))
	}
	C.sqlite3_busy_timeout(db, 1200)
	return (catalog{db: db}).read(name)
}

func (c catalog) query(query string, args ...string) ([][]string, error) {
	sql := C.CString(query)
	defer C.free(unsafe.Pointer(sql))
	var stmt *C.sqlite3_stmt
	if C.sqlite3_prepare_v2(c.db, sql, -1, &stmt, nil) != C.SQLITE_OK {
		return nil, fmt.Errorf("无法读取 SQLite 元数据：%s", C.GoString(C.sqlite3_errmsg(c.db)))
	}
	defer C.sqlite3_finalize(stmt)
	for i, arg := range args {
		param := C.CString(arg)
		defer C.free(unsafe.Pointer(param))
		if C.sqlite3_bind_text(stmt, C.int(i+1), param, C.int(len(arg)), nil) != C.SQLITE_OK {
			return nil, fmt.Errorf("无法绑定 SQLite 元数据参数")
		}
	}
	colCount := int(C.sqlite3_column_count(stmt))
	var rows [][]string
	for status := C.sqlite3_step(stmt); status != C.SQLITE_DONE; status = C.sqlite3_step(stmt) {
		if status != C.SQLITE_ROW {
			return nil, fmt.Errorf("无法读取 SQLite 元数据：%s", C.GoString(C.sqlite3_errmsg(c.db)))
		}
		row := make([]string, colCount)
		for i := range row {
			col := C.int(i)
			p := C.sqlite3_column_text(stmt, col)
			if p != nil {
				row[i] = C.GoStringN((*C.char)(unsafe.Pointer(p)), C.sqlite3_column_bytes(stmt, col))
			}
		}
		rows = append(rows, row)
		if len(rows) > 10000 {
			return nil, fmt.Errorf("SQLite 对象数量超过打开上限")
		}
	}
	return rows, nil
}

func (c catalog) read(name string) (schema.Model, error) {
	if _, err := c.query("BEGIN"); err != nil {
		return schema.Model{}, err
	}
	defer c.query("ROLLBACK")
	return c.readInTransaction(name)
}

func (c catalog) readInTransaction(name string) (schema.Model, error) {
	m := schema.New(name, "sqlite")
	m.Source.Format = "SQLite"
	if _, err := c.query("PRAGMA trusted_schema = OFF"); err != nil {
		return m, err
	}
	tables, err := c.query(`SELECT l.name, s.sql, l.wr, l.strict
		FROM pragma_table_list AS l
		JOIN sqlite_schema AS s ON s.name = l.name
		WHERE l.schema = 'main' AND l.type = 'table' AND l.name NOT GLOB 'sqlite_*'
		ORDER BY l.name`)
	if err != nil {
		return m, err
	}
	for _, row := range tables {
		t := schema.Table{ID: schema.NewID(), Code: row[0], Name: row[0]}
		if row[2] == "1" || row[3] == "1" || strings.Contains(strings.ToUpper(row[1]), "CHECK") {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("表 %s 的高级 SQLite 表选项或 CHECK 约束需复核", t.Code))
		}
		columns, err := c.query(`SELECT name, type, "notnull", dflt_value, pk, hidden
			FROM pragma_table_xinfo(?, 'main') ORDER BY cid`, t.Code)
		if err != nil {
			return m, err
		}
		keys := map[int]string{}
		keyOrder := []int{}
		for _, col := range columns {
			if col[5] != "0" {
				m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("表 %s 的计算字段 %s 需单独迁移", t.Code, col[0]))
				continue
			}
			field := schema.Column{
				ID: schema.NewID(), Code: col[0], Name: col[0], Type: col[1],
				Required: col[2] == "1", Default: col[3],
			}
			if order, _ := strconv.Atoi(col[4]); order > 0 {
				keys[order] = field.ID
				keyOrder = append(keyOrder, order)
				field.Identity = strings.EqualFold(field.Type, "INTEGER") &&
					strings.Contains(strings.ToUpper(row[1]), "AUTOINCREMENT")
			}
			t.Columns = append(t.Columns, field)
		}
		slices.Sort(keyOrder)
		for _, order := range keyOrder {
			t.PrimaryKey = append(t.PrimaryKey, keys[order])
		}
		if err := c.readIndexes(&m, &t); err != nil {
			return m, err
		}
		m.Tables = append(m.Tables, t)
	}
	for _, t := range m.Tables {
		if err := c.readReferences(&m, t); err != nil {
			return m, err
		}
	}
	views, err := c.query(`SELECT name, sql FROM sqlite_schema WHERE type = 'view' ORDER BY name`)
	if err != nil {
		return m, err
	}
	for _, row := range views {
		model, err := Parse(row[1], row[0])
		if err != nil || len(model.Views) != 1 {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("视图 %s 缺少可解析的定义", row[0]))
			continue
		}
		view := model.Views[0]
		columns, err := c.query(`SELECT name, type FROM pragma_table_xinfo(?, 'main') ORDER BY cid`, view.Code)
		if err != nil {
			// A database can contain a view whose source has since been removed.
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("视图 %s 的列元数据无法读取：%v", view.Code, err))
		}
		for _, col := range columns {
			view.Columns = append(view.Columns, schema.Column{ID: schema.NewID(), Name: col[0], Code: col[0], Type: col[1]})
		}
		m.Views = append(m.Views, view)
	}
	linkViewDependencies(&m)
	triggers, err := c.query(`SELECT name, tbl_name, sql FROM sqlite_schema WHERE type = 'trigger' ORDER BY name`)
	if err != nil {
		return m, err
	}
	for _, row := range triggers {
		parentID := ""
		for _, t := range m.Tables {
			if t.Code == row[1] {
				parentID = t.ID
				break
			}
		}
		if parentID == "" {
			for _, v := range m.Views {
				if v.Code == row[1] {
					parentID = v.ID
					break
				}
			}
		}
		if parentID == "" || row[2] == "" {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("触发器 %s 的目标或定义无法读取", row[0]))
			continue
		}
		m.PhysicalObjects = append(m.PhysicalObjects, schema.Object{ID: schema.NewID(), Class: "Trigger", Collection: "Triggers",
			ParentID: parentID, Attributes: map[string]string{"Code": row[0], "Name": row[0], "Trigger.Text": row[2], "SQL.Dialect": "sqlite"}})
	}
	other, err := c.query(`SELECT name FROM pragma_table_list WHERE schema = 'main' AND type = 'virtual' ORDER BY name`)
	if err != nil {
		return m, err
	}
	for _, row := range other {
		m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("跳过 SQLite 虚拟表 %s", row[0]))
	}
	m.Layout()
	m.Normalize()
	return m, m.CheckShape()
}

func (c catalog) readIndexes(m *schema.Model, t *schema.Table) error {
	indexes, err := c.query(`SELECT name, "unique", origin, partial
		FROM pragma_index_list(?, 'main') WHERE origin <> 'pk' ORDER BY seq`, t.Code)
	if err != nil {
		return err
	}
	for _, row := range indexes {
		if row[3] == "1" {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("跳过部分索引 %s", row[0]))
			continue
		}
		name := row[0]
		if row[2] == "u" {
			name = strings.Replace(name, "sqlite_autoindex_", "uq_", 1)
		}
		index := schema.Index{ID: schema.NewID(), Code: name, Unique: row[1] == "1"}
		terms, err := c.query(`SELECT name, "desc", coll
			FROM pragma_index_xinfo(?, 'main') WHERE "key" = 1 ORDER BY seqno`, row[0])
		if err != nil {
			return err
		}
		for _, term := range terms {
			column := byCode(*t, term[0])
			if column == nil {
				break
			}
			if term[2] != "" && term[2] != "BINARY" {
				m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("索引 %s 的排序规则 %s 需复核", index.Code, term[2]))
			}
			index.Terms = append(index.Terms, schema.IndexTerm{ColumnID: column.ID, Descending: term[1] == "1"})
		}
		if len(index.Terms) == len(terms) && len(terms) > 0 {
			if row[2] == "u" {
				t.Keys = append(t.Keys, schema.Key{ID: index.ID, Code: name, ColumnIDs: schema.IndexColumns(index)})
			} else {
				t.Indexes = append(t.Indexes, index)
			}
		} else {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("跳过表达式索引 %s", row[0]))
		}
	}
	return nil
}

func (c catalog) readReferences(m *schema.Model, child schema.Table) error {
	rows, err := c.query(`SELECT id, seq, "table", "from", "to", on_update, on_delete
		FROM pragma_foreign_key_list(?, 'main') ORDER BY id, seq`, child.Code)
	if err != nil {
		return err
	}
	var ref *schema.Reference
	last := ""
	for _, row := range rows {
		if row[0] != last {
			last, ref = row[0], nil
			parentIndex := slices.IndexFunc(m.Tables, func(t schema.Table) bool { return strings.EqualFold(t.Code, row[2]) })
			if parentIndex < 0 {
				m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("%s 的外键引用了缺失的表 %s", child.Code, row[2]))
				continue
			}
			m.References = append(m.References, schema.Reference{
				ID: schema.NewID(), Code: "fk_" + child.Code + "_" + row[0],
				Child: child.ID, Parent: m.Tables[parentIndex].ID,
				OnUpdate: row[5], OnDelete: row[6], Cardinality: "0..*",
			})
			ref = &m.References[len(m.References)-1]
		}
		if ref == nil {
			continue
		}
		pair := schema.Pair{}
		parent := m.Table(ref.Parent)
		if column := byCode(child, row[3]); column != nil {
			pair.Child = column.ID
		}
		if column := byCode(*parent, row[4]); column != nil {
			pair.Parent = column.ID
		} else if row[4] == "" {
			i, _ := strconv.Atoi(row[1])
			if i >= 0 && i < len(parent.PrimaryKey) {
				pair.Parent = parent.PrimaryKey[i]
			}
		}
		ref.Pairs = append(ref.Pairs, pair)
	}
	return nil
}

func byCode(t schema.Table, code string) *schema.Column {
	for i := range t.Columns {
		if strings.EqualFold(t.Columns[i].Code, code) {
			return &t.Columns[i]
		}
	}
	return nil
}
