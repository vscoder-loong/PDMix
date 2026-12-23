package vbscript

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type modelClass string
type collection []*modelObject

type modelObject struct {
	class    modelClass
	name     *string
	code     *string
	comment  *string
	column   *schema.Column
	advanced *schema.Object
	short    bool
	lists    map[string]collection
}

func bindModel(model *schema.Model) *modelObject {
	model.Packages = slices.Clone(model.Packages)
	model.Tables = slices.Clone(model.Tables)
	model.Views = slices.Clone(model.Views)
	model.PhysicalObjects = slices.Clone(model.PhysicalObjects)

	root := &modelObject{class: "Model", name: &model.Name, lists: make(map[string]collection)}
	folders := map[string]*modelObject{"": root}
	for i := range model.Packages {
		p := &model.Packages[i]
		folders[p.ID] = &modelObject{class: "Package", name: &p.Name, code: &p.Code,
			comment: &p.Comment, lists: make(map[string]collection)}
	}
	for _, p := range model.Packages {
		folders[p.ParentID].add("packages", folders[p.ID])
	}
	for i := range model.Tables {
		t := &model.Tables[i]
		t.Columns = slices.Clone(t.Columns)
		obj := &modelObject{class: "Table", name: &t.Name, code: &t.Code, comment: &t.Comment,
			lists: map[string]collection{"columns": bindColumns(t.Columns)}}
		folders[t.PackageID].add("tables", obj)
	}
	for i := range model.Views {
		v := &model.Views[i]
		v.Columns = slices.Clone(v.Columns)
		obj := &modelObject{class: "View", name: &v.Name, code: &v.Code, comment: &v.Comment,
			lists: map[string]collection{"columns": bindColumns(v.Columns)}}
		folders[v.PackageID].add("views", obj)
	}
	for i := range model.PhysicalObjects {
		o := &model.PhysicalObjects[i]
		folder := folders[o.ParentID]
		switch {
		case o.Class == "Sequence" && o.Collection == "Sequences":
			o.Attributes = maps.Clone(o.Attributes)
			folder.add("sequences", &modelObject{class: "Sequence", advanced: o})
		case o.Class == "Shortcut":
			if class, ok := shortcutClass[o.Collection]; ok {
				folder.add(strings.ToLower(o.Collection), &modelObject{class: class, advanced: o, short: true})
			}
		}
	}
	return root
}

var shortcutClass = map[string]modelClass{"Tables": "Table", "Views": "View", "Packages": "Package", "Sequences": "Sequence"}

func bindColumns(columns []schema.Column) collection {
	result := make(collection, 0, len(columns))
	for i := range columns {
		c := &columns[i]
		result = append(result, &modelObject{class: "Column", name: &c.Name, code: &c.Code, comment: &c.Comment, column: c})
	}
	return result
}

func (o *modelObject) add(name string, child *modelObject) {
	if o != nil {
		o.lists[name] = append(o.lists[name], child)
	}
}

func (o *modelObject) textSlot(name string) *string {
	switch name {
	case "name":
		return o.name
	case "code":
		return o.code
	case "comment":
		return o.comment
	case "datatype", "type":
		if o.column != nil {
			return &o.column.Type
		}
	}
	return nil
}

var advancedProperties = map[string]string{"name": "Name", "code": "Code", "comment": "Comment"}

func (o *modelObject) get(model schema.Model, name string) (any, error) {
	if o == nil {
		return nil, fmt.Errorf("对象为 Nothing")
	}
	switch name {
	case "isshortcut":
		return o.short, nil
	case "classname":
		return string(o.class), nil
	case "tables", "views", "packages", "sequences":
		if o.class == "Model" || o.class == "Package" {
			return o.lists[name], nil
		}
	case "columns":
		if o.class == "Table" || o.class == "View" {
			return o.lists[name], nil
		}
	case "datatype", "type":
		if o.column != nil {
			return model.EffectiveColumn(*o.column).Type, nil
		}
	}
	if slot := o.textSlot(name); slot != nil {
		return *slot, nil
	}
	if o.advanced != nil {
		if key, ok := advancedProperties[name]; ok {
			return o.advanced.Attributes[key], nil
		}
	}
	return nil, fmt.Errorf("%s 没有属性 %q", o.class, name)
}

func (o *modelObject) set(model schema.Model, name, value string, validate bool) (string, bool, error) {
	slot := o.textSlot(name)
	key := ""
	if o.advanced != nil && !o.short {
		key = advancedProperties[name]
	}
	if slot == nil && key == "" {
		if _, err := o.get(model, name); err != nil {
			return "", false, err
		}
		return "", false, fmt.Errorf("%s 的属性 %q 为只读", o.class, name)
	}
	var old string
	if slot != nil {
		old = *slot
	} else {
		old = o.advanced.Attributes[key]
	}
	if old == value || (name == "datatype" && value == model.EffectiveColumn(*o.column).Type) {
		return old, false, nil
	}
	if validate && (name == "name" || name == "code") && strings.TrimSpace(value) == "" {
		return "", false, fmt.Errorf("%s 的 %s 不能为空", o.class, name)
	}
	if validate && name == "code" && strings.ContainsFunc(value, unicode.IsControl) {
		return "", false, fmt.Errorf("%s 的代码不能包含控制字符", o.class)
	}
	if slot != nil {
		*slot = value
	} else {
		if o.advanced.Attributes == nil {
			o.advanced.Attributes = make(map[string]string)
		}
		o.advanced.Attributes[key] = value
	}
	return old, true, nil
}
