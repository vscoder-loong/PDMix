package pdm

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type MappingOptions struct {
	ID             string          `json:"id"`
	Columns        []ColumnMapping `json:"columns"`
	SourceTableIDs []string        `json:"sourceTableIDs"`
	TargetTableID  string          `json:"targetTableID"`
	SourceTableID  string          `json:"sourceTableID"`
	Name           string          `json:"name"`
	Code           string          `json:"code"`
	Query          string          `json:"query"`
	Criteria       string          `json:"criteria"`
	JoinExpression string          `json:"joinExpression"`
	GroupBy        string          `json:"groupBy"`
}

type ColumnMapping struct {
	TargetColumnID  string   `json:"targetColumnID"`
	SourceColumnID  string   `json:"sourceColumnID"`
	SourceColumnIDs []string `json:"sourceColumnIDs"`
	Expression      string   `json:"expression"`
}

// CreateTableMapping adds a PowerDesigner compatible table and column mapping
// to a target PDM while preserving shortcuts to the selected source PDM.
func CreateTableMapping(source, target schema.Model, options MappingOptions) (schema.Model, error) {
	if source.Graph != nil || target.Graph != nil {
		return schema.Model{}, fmt.Errorf("表映射只支持物理数据模型")
	}
	if err := source.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	if err := target.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	if len(source.Tables) == 0 || len(target.Tables) == 0 {
		return schema.Model{}, fmt.Errorf("源模型和目标模型都需要至少一张表")
	}
	targetTable := target.Table(options.TargetTableID)
	if targetTable == nil {
		return schema.Model{}, fmt.Errorf("请选择有效的源表和目标表")
	}
	sourceTableIDs := slices.Clone(options.SourceTableIDs)
	if len(sourceTableIDs) == 0 && strings.TrimSpace(options.SourceTableID) != "" {
		sourceTableIDs = []string{options.SourceTableID}
	}
	if len(sourceTableIDs) == 0 {
		return schema.Model{}, fmt.Errorf("至少选择一张源表")
	}
	sourceTables := make([]schema.Table, 0, len(sourceTableIDs))
	sourceTableByID := make(map[string]schema.Table, len(sourceTableIDs))
	for _, tableID := range sourceTableIDs {
		table := source.Table(tableID)
		if table == nil {
			return schema.Model{}, fmt.Errorf("请选择有效的源表和目标表")
		}
		if _, exists := sourceTableByID[table.ID]; exists {
			return schema.Model{}, fmt.Errorf("源表 %s 被重复选择", table.Code)
		}
		sourceTableByID[table.ID] = *table
		sourceTables = append(sourceTables, *table)
	}
	if len(options.Columns) == 0 {
		return schema.Model{}, fmt.Errorf("至少添加一组源字段和目标字段映射")
	}
	columns := make([]resolvedMappingColumn, 0, len(options.Columns))
	targetColumns := map[string]bool{}
	for _, mapping := range options.Columns {
		targetColumn := targetTable.Column(mapping.TargetColumnID)
		if targetColumn == nil {
			return schema.Model{}, fmt.Errorf("字段映射引用了不属于目标表的字段")
		}
		if targetColumns[targetColumn.ID] {
			return schema.Model{}, fmt.Errorf("目标字段 %s 被重复映射", targetColumn.Code)
		}
		targetColumns[targetColumn.ID] = true
		sourceColumnIDs := slices.Clone(mapping.SourceColumnIDs)
		if len(sourceColumnIDs) == 0 && strings.TrimSpace(mapping.SourceColumnID) != "" {
			sourceColumnIDs = []string{mapping.SourceColumnID}
		}
		if len(sourceColumnIDs) == 0 {
			return schema.Model{}, fmt.Errorf("字段映射至少需要一个源字段")
		}
		sourceColumns := make([]schema.Column, 0, len(sourceColumnIDs))
		seenSourceColumns := map[string]bool{}
		for _, sourceColumnID := range sourceColumnIDs {
			var sourceColumn *schema.Column
			for _, sourceTable := range sourceTables {
				if column := sourceTable.Column(sourceColumnID); column != nil {
					sourceColumn = column
					break
				}
			}
			if sourceColumn == nil {
				return schema.Model{}, fmt.Errorf("字段映射引用了不属于所选源表的字段")
			}
			if seenSourceColumns[sourceColumn.ID] {
				return schema.Model{}, fmt.Errorf("源字段 %s 被重复映射", sourceColumn.Code)
			}
			seenSourceColumns[sourceColumn.ID] = true
			sourceColumns = append(sourceColumns, *sourceColumn)
		}
		columns = append(columns, resolvedMappingColumn{sources: sourceColumns, target: *targetColumn, expression: strings.TrimSpace(mapping.Expression)})
	}

	next := target
	next.PhysicalObjects = slices.Clone(target.PhysicalObjects)
	sourceModelID := source.PowerDesignerID("model")
	dataSource, hasDataSource := findMappingDataSource(next.PhysicalObjects, source.DocumentID)
	if !hasDataSource {
		dataSource = schema.Object{ID: schema.NewID(), Class: "DataSource", Collection: "DataSources",
			Attributes: map[string]string{"Name": source.Name, "Code": mappingObjectCode("source_" + source.Name + "_" + source.DocumentID),
				"SourceDocumentID": source.DocumentID, "SourceModelID": sourceModelID}}
		next.PhysicalObjects = append(next.PhysicalObjects, dataSource)
	}

	tableShortcuts := map[string]schema.Object{}
	for _, sourceTable := range sourceTables {
		tableTargetID := source.PowerDesignerID("t:" + sourceTable.ID)
		tableShortcut, hasTableShortcut := findMappingShortcut(next.PhysicalObjects, dataSource.ID, "Tables", tableTargetID)
		if !hasTableShortcut {
			tableShortcut = schema.Object{ID: schema.NewID(), Class: "Shortcut", ParentID: dataSource.ID, Collection: "Tables",
				Attributes: map[string]string{"Name": sourceTable.Name, "Code": sourceTable.Code,
					"TargetID": tableTargetID, "TargetClassID": schema.PDMTableClass}}
			next.PhysicalObjects = append(next.PhysicalObjects, tableShortcut)
		}
		tableShortcuts[sourceTable.ID] = tableShortcut
	}
	columnShortcuts := map[string]schema.Object{}
	for _, mapping := range columns {
		for _, sourceColumn := range mapping.sources {
			table := sourceTableForColumn(sourceTables, sourceColumn.ID)
			tableShortcut := tableShortcuts[table.ID]
			targetID := source.PowerDesignerID("c:" + sourceColumn.ID)
			shortcut, hasShortcut := findMappingShortcut(next.PhysicalObjects, tableShortcut.ID, "Columns", targetID)
			if !hasShortcut {
				shortcut = schema.Object{ID: schema.NewID(), Class: "Shortcut", ParentID: tableShortcut.ID, Collection: "Columns",
					Attributes: map[string]string{"Name": sourceColumn.Name, "Code": sourceColumn.Code, "TargetID": targetID}}
				next.PhysicalObjects = append(next.PhysicalObjects, shortcut)
			}
			columnShortcuts[sourceColumn.ID] = shortcut
		}
	}

	targetModel, hasTargetModel := findMappingTargetModel(next.PhysicalObjects, sourceModelID)
	if !hasTargetModel {
		targetModel = schema.Object{ID: schema.NewID(), Class: "TargetModel", Collection: "TargetModels",
			Attributes: map[string]string{"Name": source.Name, "Code": source.Name,
				"TargetModelID": sourceModelID, "TargetModelClassID": schema.PDMModelClass}}
		next.PhysicalObjects = append(next.PhysicalObjects, targetModel)
	}
	if targetModel.References == nil {
		targetModel.References = map[string][]schema.ObjectReference{}
	} else {
		targetModel.References = maps.Clone(targetModel.References)
	}
	shortcuts := slices.Clone(targetModel.References["SessionShortcuts"])
	for _, sourceTable := range sourceTables {
		tableShortcut := tableShortcuts[sourceTable.ID]
		if slices.ContainsFunc(shortcuts, func(reference schema.ObjectReference) bool { return reference.ID == tableShortcut.ID }) {
			continue
		}
		shortcuts = append(shortcuts, schema.ObjectReference{Class: "Shortcut", ID: tableShortcut.ID})
	}
	targetModel.References["SessionShortcuts"] = shortcuts
	for index := range next.PhysicalObjects {
		if next.PhysicalObjects[index].ID == targetModel.ID {
			next.PhysicalObjects[index] = targetModel
			break
		}
	}

	code := strings.TrimSpace(options.Code)
	if code == "" {
		code = mappingObjectCode("map_" + sourceTables[0].Code + "_to_" + targetTable.Code)
	}
	if !schemaIdentifier(code) {
		return schema.Model{}, fmt.Errorf("请输入有效的表映射标识")
	}
	for _, object := range next.PhysicalObjects {
		if object.ID != options.ID && object.ParentID == targetTable.ID && object.Collection == "Mappings" &&
			strings.EqualFold(object.Code(), code) {
			return schema.Model{}, fmt.Errorf("目标表已经存在名为 %s 的映射", code)
		}
	}
	name := strings.TrimSpace(options.Name)
	if name == "" {
		name = targetTable.Name + " 映射"
	}
	var mappingObject schema.Object
	var existingColumnMappings map[string]schema.Object
	if options.ID != "" {
		mappingIndex := slices.IndexFunc(next.PhysicalObjects, func(object schema.Object) bool {
			return object.ID == options.ID && object.Class == "TableMapping" && object.ParentID == targetTable.ID
		})
		if mappingIndex < 0 {
			return schema.Model{}, fmt.Errorf("找不到目标表中的映射对象")
		}
		mappingObject = next.PhysicalObjects[mappingIndex]
		mappingObject.Attributes = maps.Clone(mappingObject.Attributes)
		mappingObject.References = maps.Clone(mappingObject.References)
		existingColumnMappings = map[string]schema.Object{}
		for _, object := range next.PhysicalObjects {
			if object.Class == "ColumnMapping" && object.ParentID == mappingObject.ID {
				existingColumnMappings[firstMappingTarget(object)] = object
			}
		}
	} else {
		mappingObject = schema.Object{ID: schema.NewID(), Class: "TableMapping", ParentID: targetTable.ID,
			Collection: "Mappings", Attributes: map[string]string{}, References: map[string][]schema.ObjectReference{}}
	}
	if mappingObject.Attributes == nil {
		mappingObject.Attributes = map[string]string{}
	}
	mappingObject.Attributes["Name"] = name
	mappingObject.Attributes["Code"] = code
	if mappingObject.References == nil {
		mappingObject.References = map[string][]schema.ObjectReference{}
	}
	mappingObject.References["Sources"] = nil
	for _, sourceTable := range sourceTables {
		tableShortcut := tableShortcuts[sourceTable.ID]
		mappingObject.References["Sources"] = append(mappingObject.References["Sources"],
			schema.ObjectReference{Class: "Shortcut", ID: tableShortcut.ID})
	}
	for _, attribute := range []struct{ key, value string }{
		{"Query", options.Query}, {"Criteria", options.Criteria}, {"JoinExpression", options.JoinExpression}, {"GroupBy", options.GroupBy},
	} {
		if value := strings.TrimSpace(attribute.value); value != "" {
			mappingObject.Attributes[attribute.key] = value
		} else {
			delete(mappingObject.Attributes, attribute.key)
		}
	}
	if options.ID == "" {
		next.PhysicalObjects = append(next.PhysicalObjects, mappingObject)
	} else {
		for index := range next.PhysicalObjects {
			if next.PhysicalObjects[index].ID == mappingObject.ID {
				next.PhysicalObjects[index] = mappingObject
				break
			}
		}
		next.PhysicalObjects = slices.DeleteFunc(next.PhysicalObjects, func(object schema.Object) bool {
			return object.Class == "ColumnMapping" && object.ParentID == mappingObject.ID
		})
	}
	for _, mapping := range columns {
		columnMapping := existingColumnMappings[mapping.target.ID]
		if columnMapping.ID == "" {
			columnMapping = schema.Object{ID: schema.NewID(), Class: "ColumnMapping", ParentID: mappingObject.ID,
				Collection: "ColumnMappings", Attributes: map[string]string{}, References: map[string][]schema.ObjectReference{}}
		} else {
			columnMapping.Attributes = maps.Clone(columnMapping.Attributes)
			columnMapping.References = maps.Clone(columnMapping.References)
		}
		if columnMapping.Attributes == nil {
			columnMapping.Attributes = map[string]string{}
		}
		if columnMapping.References == nil {
			columnMapping.References = map[string][]schema.ObjectReference{}
		}
		columnMapping.ParentID = mappingObject.ID
		columnMapping.Collection = "ColumnMappings"
		columnMapping.Attributes["Name"] = mapping.target.Name
		columnMapping.Attributes["Code"] = mapping.target.Code
		if mapping.expression == "" {
			delete(columnMapping.Attributes, "Expression")
		} else {
			columnMapping.Attributes["Expression"] = mapping.expression
		}
		columnMapping.References["TargetObject"] = []schema.ObjectReference{{Class: "Column", ID: mapping.target.ID}}
		columnMapping.References["SourceColumns"] = nil
		for _, sourceColumn := range mapping.sources {
			columnMapping.References["SourceColumns"] = append(columnMapping.References["SourceColumns"],
				schema.ObjectReference{Class: "Shortcut", ID: columnShortcuts[sourceColumn.ID].ID})
		}
		next.PhysicalObjects = append(next.PhysicalObjects, columnMapping)
	}
	next.Normalize()
	return next, next.CheckShape()
}

type resolvedMappingColumn struct {
	sources    []schema.Column
	target     schema.Column
	expression string
}

func sourceTableForColumn(tables []schema.Table, columnID string) schema.Table {
	for _, table := range tables {
		if table.Column(columnID) != nil {
			return table
		}
	}
	return schema.Table{}
}

func firstMappingTarget(object schema.Object) string {
	return object.Link("TargetObject")
}

func findMappingDataSource(objects []schema.Object, sourceID string) (schema.Object, bool) {
	for _, object := range objects {
		if object.Class == "DataSource" && object.Attributes["SourceDocumentID"] == sourceID {
			return object, true
		}
	}
	return schema.Object{}, false
}

func findMappingShortcut(objects []schema.Object, parent, collection, targetID string) (schema.Object, bool) {
	for _, object := range objects {
		if object.Class == "Shortcut" && object.ParentID == parent && object.Collection == collection &&
			object.Attributes["TargetID"] == targetID {
			return object, true
		}
	}
	return schema.Object{}, false
}

func findMappingTargetModel(objects []schema.Object, sourceModelID string) (schema.Object, bool) {
	for _, object := range objects {
		if object.Class == "TargetModel" && object.Attributes["TargetModelID"] == sourceModelID {
			return object, true
		}
	}
	return schema.Object{}, false
}

func mappingObjectCode(value string) string {
	var builder strings.Builder
	underscore := false
	for _, character := range value {
		valid := character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '_'
		if valid {
			builder.WriteRune(character)
			underscore = character == '_'
		} else if !underscore {
			builder.WriteByte('_')
			underscore = true
		}
	}
	code := strings.Trim(builder.String(), "_")
	if code == "" {
		return "pdm_mapping"
	}
	if code[0] >= '0' && code[0] <= '9' {
		return "pdm_" + code
	}
	return code
}

func schemaIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for index, character := range value {
		valid := character == '_' || character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || index > 0 && character >= '0' && character <= '9'
		if !valid {
			return false
		}
	}
	return true
}
