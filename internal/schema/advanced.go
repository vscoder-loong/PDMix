package schema

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

func (m Model) PhysicalObject(id string) *Object {
	for i := range m.PhysicalObjects {
		if m.PhysicalObjects[i].ID == id {
			return &m.PhysicalObjects[i]
		}
	}
	return nil
}

func (m Model) checkAdvanced(ids map[string]bool) error {
	if len(m.PhysicalObjects) > 100000 {
		return fmt.Errorf("高级物理对象数量超过上限")
	}
	advanced := make(map[string]string, len(m.PhysicalObjects))
	for _, object := range m.PhysicalObjects {
		if object.ID == "" || ids[object.ID] || !xmlName.MatchString(object.Class) || !xmlName.MatchString(object.Collection) {
			return fmt.Errorf("高级物理对象 %q 的标识、类型或集合无效", object.Name())
		}
		ids[object.ID] = true
		advanced[object.ID] = object.ParentID
		for name := range object.Attributes {
			if !xmlName.MatchString(name) {
				return fmt.Errorf("高级物理对象 %q 的属性名无效", object.Name())
			}
		}
		for role, refs := range object.References {
			if !xmlName.MatchString(role) {
				return fmt.Errorf("高级物理对象 %q 的链接集合无效", object.Name())
			}
			for _, ref := range refs {
				if ref.ID == "" || !xmlName.MatchString(ref.Class) {
					return fmt.Errorf("高级物理对象 %q 的链接无效", object.Name())
				}
			}
		}
	}
	for _, object := range m.PhysicalObjects {
		for id, depth := object.ParentID, 0; id != ""; id, depth = advanced[id], depth+1 {
			if !ids[id] || id == object.ID || depth > 32 {
				return fmt.Errorf("高级物理对象 %q 的父级无效或循环", object.Name())
			}
		}
	}
	return nil
}

func (m *Model) editAdvanced(edit Edit) error {
	m.PhysicalObjects = slices.Clone(m.PhysicalObjects)
	if edit.Operation == "deleteAdvancedObject" {
		object := m.PhysicalObject(edit.ID)
		if object == nil {
			return fmt.Errorf("请选择要移除的物理对象")
		}
		removed := map[string]bool{object.ID: true}
		if object.isFactMeasure() {
			for _, child := range m.PhysicalObjects {
				if child.ParentID == object.ID && child.Class == "MeasureRestriction" {
					removed[child.ID] = true
				}
			}
		}
		if object.Class == "CubeDimensionAssociation" {
			for i := range m.PhysicalObjects {
				cube := &m.PhysicalObjects[i]
				if cube.Class == "Cube" {
					m.setCubeAssociation(cube.ID, object.ID, false)
				}
			}
		}
		for _, other := range m.PhysicalObjects {
			if removed[other.ID] {
				continue
			}
			if removed[other.ParentID] || slices.ContainsFunc(slices.Collect(maps.Values(other.References)), func(refs []ObjectReference) bool {
				return slices.ContainsFunc(refs, func(ref ObjectReference) bool { return removed[ref.ID] })
			}) {
				return fmt.Errorf("对象 %s 仍被 %s 使用", object.Name(), other.Name())
			}
		}
		for _, table := range m.Tables {
			for _, column := range table.Columns {
				if column.SequenceID == object.ID || ((object.Class == "User" || object.Class == "Role") && table.Owner == object.Code()) {
					return fmt.Errorf("对象 %s 仍被表 %s 使用", object.Name(), table.Label())
				}
			}
		}
		for _, view := range m.Views {
			if object.Class == "User" && view.Owner == object.Code() {
				return fmt.Errorf("对象 %s 仍被视图 %s 使用", object.Name(), view.Label())
			}
		}
		m.PhysicalObjects = slices.DeleteFunc(m.PhysicalObjects, func(o Object) bool { return removed[o.ID] })
		return nil
	}
	if edit.Object == nil {
		return fmt.Errorf("请选择物理对象类型")
	}
	object := *edit.Object
	object.Attributes = maps.Clone(object.Attributes)
	object.References = cloneObjectReferences(object.References)
	if object.Attributes == nil {
		object.Attributes = map[string]string{}
	}
	if !identifier(object.Attributes["Code"]) {
		return fmt.Errorf("请输入有效的物理对象标识")
	}
	if object.ID == "" {
		object.ID = NewID()
	}
	if existing := m.PhysicalObject(object.ID); existing != nil && existing.Class != object.Class {
		return fmt.Errorf("现有物理对象的类型保持固定")
	}
	if object.Attributes["ObjectID"] == "" {
		object.Attributes["ObjectID"] = strings.ToUpper(NewID())
	}
	if object.Attributes["Name"] == "" {
		object.Attributes["Name"] = object.Attributes["Code"]
	}
	previousCubeID := m.cubeForAssociation(object.ID)
	cubeID := edit.CubeID
	if object.Class == "CubeDimensionAssociation" {
		if cubeID == "" {
			cubeID = previousCubeID
		}
		if cubeID == "" {
			return fmt.Errorf("Cube 维度关联需要选择所属多维数据集")
		}
		if err := m.validateCubeAssociation(object, cubeID); err != nil {
			return err
		}
	} else if cubeID != "" {
		return fmt.Errorf("Cube 只能指定给 Cube 维度关联")
	}
	if object.Class == "DimensionHierarchy" {
		if err := m.validateDimensionHierarchy(object); err != nil {
			return err
		}
	}
	if edit.MeasureRestrictions != nil && !object.isFactMeasure() {
		return fmt.Errorf("限制条件只能与事实度量一起保存")
	}
	for i, other := range m.PhysicalObjects {
		if other.ID == object.ID {
			m.PhysicalObjects[i] = object
			if object.Class == "CubeDimensionAssociation" {
				if previousCubeID != "" && previousCubeID != cubeID {
					m.setCubeAssociation(previousCubeID, object.ID, false)
				}
				m.setCubeAssociation(cubeID, object.ID, true)
			}
			return m.replaceMeasureRestrictions(object, edit.MeasureRestrictions)
		}
		if other.ParentID == object.ParentID && other.Class == object.Class && strings.EqualFold(other.Code(), object.Code()) &&
			object.Class != "Procedure" && object.Class != "Function" {
			return fmt.Errorf("物理对象 %q 已存在", object.Code())
		}
	}
	m.PhysicalObjects = append(m.PhysicalObjects, object)
	if object.Class == "CubeDimensionAssociation" {
		m.setCubeAssociation(cubeID, object.ID, true)
	}
	return m.replaceMeasureRestrictions(object, edit.MeasureRestrictions)
}

func (m *Model) replaceMeasureRestrictions(measure Object, rows *[]Object) error {
	if rows == nil {
		return nil
	}
	if len(*rows) > 256 {
		return fmt.Errorf("限制条件过多")
	}
	existing := make(map[string]Object)
	for _, object := range m.PhysicalObjects {
		if object.ParentID == measure.ID && object.Class == "MeasureRestriction" {
			existing[object.ID] = object
		}
	}
	m.PhysicalObjects = slices.DeleteFunc(m.PhysicalObjects, func(object Object) bool {
		return existing[object.ID].ID != ""
	})
	for _, condition := range *rows {
		if condition.Class != "MeasureRestriction" || (condition.ParentID != "" && condition.ParentID != measure.ID) {
			return fmt.Errorf("限制条件必须属于当前度量")
		}
		condition.ParentID, condition.Collection = measure.ID, "Restrictions"
		condition.Attributes = maps.Clone(condition.Attributes)
		if condition.Attributes == nil {
			condition.Attributes = map[string]string{}
		}
		condition.References = cloneObjectReferences(condition.References)
		if condition.ID == "" {
			condition.ID = NewID()
		}
		if condition.Attributes["ObjectID"] == "" {
			condition.Attributes["ObjectID"] = existing[condition.ID].Attributes["ObjectID"]
			if condition.Attributes["ObjectID"] == "" {
				condition.Attributes["ObjectID"] = strings.ToUpper(NewID())
			}
		}
		m.PhysicalObjects = append(m.PhysicalObjects, condition)
		delete(existing, condition.ID)
	}
	for _, object := range m.PhysicalObjects {
		for _, references := range object.References {
			for _, reference := range references {
				if existing[reference.ID].ID != "" {
					return fmt.Errorf("限制条件仍被 %s 使用", object.Name())
				}
			}
		}
	}
	return nil
}

func (m Model) checkWarehouseMeasureEdit(previous Model, edit Edit) error {
	object := edit.Object
	if edit.Operation == "deleteAdvancedObject" {
		object = previous.PhysicalObject(edit.ID)
	}
	if object == nil {
		return nil
	}
	switch object.Class {
	case "FactMeasure", "Measure", "FactAttribute", "MeasureRestriction", "Fact",
		"DimensionAttribute", "Dimension", "Cube", "CubeDimensionAssociation":
	default:
		return nil
	}
	issues := m.validateWarehouseMeasures()
	if len(issues) == 0 {
		return nil
	}
	prior := make(map[Issue]bool)
	for _, issue := range previous.validateWarehouseMeasures() {
		prior[issue] = true
	}
	for _, issue := range issues {
		if issue.ObjectID == object.ID || !prior[issue] {
			return fmt.Errorf("%s", issue.Message)
		}
	}
	return nil
}

func cloneObjectReferences(references map[string][]ObjectReference) map[string][]ObjectReference {
	if references == nil {
		return nil
	}
	cloned := make(map[string][]ObjectReference, len(references))
	for role, values := range references {
		cloned[role] = slices.Clone(values)
	}
	return cloned
}

func (m Model) cubeForAssociation(associationID string) string {
	for _, object := range m.PhysicalObjects {
		if object.Class == "Cube" && slices.ContainsFunc(object.References["Associations"], func(reference ObjectReference) bool {
			return reference.ID == associationID
		}) {
			return object.ID
		}
	}
	return ""
}

func (m *Model) setCubeAssociation(cubeID, associationID string, linked bool) {
	for i := range m.PhysicalObjects {
		cube := &m.PhysicalObjects[i]
		if cube.ID != cubeID || cube.Class != "Cube" {
			continue
		}
		cube.References = cloneObjectReferences(cube.References)
		if cube.References == nil {
			cube.References = map[string][]ObjectReference{}
		}
		associations := slices.DeleteFunc(slices.Clone(cube.References["Associations"]), func(reference ObjectReference) bool {
			return reference.ID == associationID
		})
		if linked {
			associations = append(associations, ObjectReference{Class: "CubeDimensionAssociation", ID: associationID})
		}
		if len(associations) == 0 {
			delete(cube.References, "Associations")
		} else {
			cube.References["Associations"] = associations
		}
		return
	}
}

func (m Model) validateCubeAssociation(association Object, cubeID string) error {
	cube := m.PhysicalObject(cubeID)
	if cube == nil || cube.Class != "Cube" {
		return fmt.Errorf("Cube 维度关联需要选择有效的多维数据集")
	}
	dimension := m.PhysicalObject(association.Link("Object1"))
	if dimension == nil || dimension.Class != "Dimension" {
		return fmt.Errorf("Cube 维度关联需要选择有效的维度")
	}
	fact := m.PhysicalObject(association.Link("Object2"))
	if fact == nil || fact.Class != "Fact" || cube.Link("Fact") != fact.ID {
		return fmt.Errorf("Cube 维度关联的事实必须与所选多维数据集一致")
	}
	hierarchy := m.PhysicalObject(association.Link("Hierarchy"))
	if hierarchy == nil || hierarchy.Class != "DimensionHierarchy" || hierarchy.ParentID != dimension.ID {
		return fmt.Errorf("Cube 维度关联需要选择所选维度下的层级")
	}
	if len(fact.References["SourceTables"]) != 1 {
		return fmt.Errorf("Cube 维度关联的事实需要且只能映射到一个来源表或视图")
	}
	var sourceReference *Reference
	for i := range m.References {
		if m.References[i].ID == association.Link("SourceReference") {
			sourceReference = &m.References[i]
			break
		}
	}
	if sourceReference == nil || sourceReference.Child != fact.References["SourceTables"][0].ID {
		return fmt.Errorf("Cube 维度关联的来源外键必须从所选事实来源出发")
	}
	for _, source := range dimension.References["SourceTables"] {
		if source.ID == sourceReference.Parent {
			return nil
		}
	}
	return fmt.Errorf("Cube 维度关联的来源外键目标不属于所选维度")
}

func (m Model) validateDimensionHierarchy(hierarchy Object) error {
	dimension := m.PhysicalObject(hierarchy.ParentID)
	if dimension == nil || dimension.Class != "Dimension" {
		return fmt.Errorf("维度层级必须属于一个维度")
	}
	seen := make(map[string]bool, len(hierarchy.References["Attributes"]))
	for _, reference := range hierarchy.References["Attributes"] {
		attribute := m.PhysicalObject(reference.ID)
		if reference.Class != "DimensionAttribute" || attribute == nil ||
			attribute.Class != "DimensionAttribute" || attribute.ParentID != dimension.ID || seen[reference.ID] {
			return fmt.Errorf("维度层级只能包含所属维度的不同属性")
		}
		seen[reference.ID] = true
	}
	return nil
}

func (m Model) validateDimensionHierarchies() []Issue {
	var issues []Issue
	for _, object := range m.PhysicalObjects {
		if object.Class != "DimensionHierarchy" {
			continue
		}
		if err := m.validateDimensionHierarchy(object); err != nil {
			issues = append(issues, Issue{"error", err.Error(), object.ID})
		}
	}
	return issues
}

func (m Model) validateCubeAssociations() []Issue {
	var issues []Issue
	for _, cube := range m.PhysicalObjects {
		if cube.Class != "Cube" {
			continue
		}
		for _, reference := range cube.References["Associations"] {
			association := m.PhysicalObject(reference.ID)
			if association == nil || association.Class != "CubeDimensionAssociation" {
				issues = append(issues, Issue{"error", "多维数据集引用了无效的维度关联", cube.ID})
				continue
			}
			if err := m.validateCubeAssociation(*association, cube.ID); err != nil {
				issues = append(issues, Issue{"error", err.Error(), association.ID})
			}
		}
	}
	return issues
}
