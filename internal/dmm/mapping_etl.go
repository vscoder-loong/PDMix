package dmm

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// MappingETLOptions controls conversion of PDM table mappings into DMM tasks.
type MappingETLOptions struct {
	Name string `json:"name"`
}

type mappedETLSource struct {
	model schema.Model
	table schema.Table
}

type mappedETLColumn struct {
	target     schema.Column
	sources    []schema.Column
	expression string
}

type mappedETLTable struct {
	target    schema.Table
	sources   []mappedETLSource
	columns   []mappedETLColumn
	query     string
	criteria  string
	join      string
	groupBy   string
	mapObject schema.Object
}

var mappedSourceNamePattern = regexp.MustCompile(`(?i)\b(?:from|join)\s+([A-Za-z0-9_.$\[\]"` + "`" + `]+)`)

// ConvertMappingsToETL builds an editable DMM from the table mappings saved in
// a target PDM. Source models may contain the mapped tables directly or expose
// them through PowerDesigner object IDs recorded by the PDM reader.
func ConvertMappingsToETL(sources []schema.Model, target schema.Model, options MappingETLOptions) (schema.Model, error) {
	if len(sources) == 0 || target.Graph != nil {
		return schema.Model{}, fmt.Errorf("请选择源和目标物理数据模型")
	}
	if err := target.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	for _, source := range sources {
		if source.Graph != nil {
			return schema.Model{}, fmt.Errorf("数据映射转换只支持物理数据模型")
		}
		if err := source.CheckShape(); err != nil {
			return schema.Model{}, err
		}
	}
	mappings, err := readETLMappings(sources, target)
	if err != nil {
		return schema.Model{}, err
	}
	if len(mappings) == 0 {
		return schema.Model{}, fmt.Errorf("目标物理数据模型没有可转换的表映射")
	}

	name := strings.TrimSpace(options.Name)
	if name == "" {
		name = target.Name + " ETL"
	}
	model, err := schema.NewGraph(name, "dmm")
	if err != nil {
		return schema.Model{}, err
	}
	model.Graph.Target = "Data Movement Model"
	model.Graph.Header = map[string]string{"DMM": "1", "Transformation": "1"}
	model.Source = schema.Source{Format: "PDM 映射转 ETL", Target: "Data Movement Model", Warnings: []string{}}
	root := model.Graph.RootID
	transformationDiagram := addETLObject(&model, "DataTransformationDiagram", "DataTransformationDiagrams", root, "数据转换图", "TransformationDiagram_1")
	controlDiagram := addETLObject(&model, "TransformationControlFlowDiagram", "TransformationControlFlowDiagrams", root, "转换控制流图", "ControlFlowDiagram_1")

	databaseIDs := map[string]string{}
	databaseFor := func(source schema.Model, role string) string {
		key := source.DocumentID + "\x00" + role
		if id := databaseIDs[key]; id != "" {
			return id
		}
		object := addETLObject(&model, "Database", "Databases", root, source.Name, uniqueETLCode(model, role+"_"+source.Name))
		object.Attributes["Role"] = role
		object.Attributes["SourceDocumentID"] = source.DocumentID
		object.Attributes["SourceModelName"] = source.Name
		databaseIDs[key] = object.ID
		return object.ID
	}
	sourceDatabaseIDs := make([]string, 0, len(sources))
	for _, source := range sources {
		sourceDatabaseIDs = append(sourceDatabaseIDs, databaseFor(source, "source"))
	}
	targetDatabaseID := databaseFor(target, "target")
	movementDiagramID := model.Graph.DefaultDiagram()
	for index, databaseID := range sourceDatabaseIDs {
		_ = model.Graph.SetGraphPosition(databaseID, movementDiagramID, schema.Point{X: float64(index) * 360, Y: 0})
	}
	_ = model.Graph.SetGraphPosition(targetDatabaseID, movementDiagramID, schema.Point{X: float64(len(sourceDatabaseIDs)) * 360, Y: 0})

	processes := make([]schema.Object, 0, len(mappings))
	for index, mapping := range mappings {
		processCode := uniqueETLCode(model, "etl_"+mapping.target.Code)
		process := addETLObject(&model, "TransformationProcess", "TransformationProcesses", root,
			"转换 "+mapping.target.Name, processCode)
		process.Attributes["ProcessType"] = "ETL"
		process.Attributes["SourceObjectID"] = mapping.sources[0].table.ID
		process.Attributes["TargetObjectID"] = mapping.target.ID
		process.Attributes["TargetModelID"] = target.DocumentID
		process = setETLReference(process, "TargetDatabase", "Database", targetDatabaseID)
		seenDatabases := map[string]bool{}
		for _, source := range mapping.sources {
			databaseID := databaseFor(source.model, "source")
			if !seenDatabases[databaseID] {
				process.References["SourceDatabase"] = append(process.References["SourceDatabase"], schema.ObjectReference{Class: "Database", ID: databaseID})
				seenDatabases[databaseID] = true
			}
		}
		model.Graph.Objects[len(model.Graph.Objects)-1] = process
		_ = model.Graph.SetGraphPosition(process.ID, movementDiagramID, schema.Point{X: float64(index)*360 + 180, Y: 220})

		task := addETLObject(&model, "DataTransformationTask", "DataTransformationTasks", process.ID,
			mapping.target.Name+" 转换任务", uniqueETLCode(model, "task_"+mapping.target.Code))
		task.Attributes["TaskType"] = "ETL"
		task.Attributes["ExecutionMode"] = "serial"
		task = setETLReference(task, "Process", process.Class, process.ID)
		model.Graph.Objects[len(model.Graph.Objects)-1] = task

		inputs := make([]schema.Object, 0, len(mapping.sources))
		for _, source := range mapping.sources {
			input := addETLObject(&model, "DataInput", "DataInputs", task.ID, source.table.Name,
				uniqueETLCode(model, "input_"+source.table.Code))
			input.Attributes["SourceObjectID"] = source.table.ID
			input.Attributes["SourceModelID"] = source.model.DocumentID
			input.Attributes["SourceTableCode"] = source.table.Code
			input.Attributes["SourceTableOwner"] = source.table.Owner
			input = setETLReference(input, "Database", "Database", databaseFor(source.model, "source"))
			model.Graph.Objects[len(model.Graph.Objects)-1] = input
			inputs = append(inputs, input)
		}
		output := addETLObject(&model, "DataOutput", "DataOutputs", task.ID, mapping.target.Name,
			uniqueETLCode(model, "output_"+mapping.target.Code))
		output.Attributes["TargetObjectID"] = mapping.target.ID
		output.Attributes["TargetObjectCode"] = mapping.target.Code
		output.Attributes["TargetObjectType"] = "Table"
		output = setETLReference(output, "Database", "Database", targetDatabaseID)
		model.Graph.Objects[len(model.Graph.Objects)-1] = output

		stages := make([]schema.Object, 0, 3)
		if len(inputs) > 1 {
			join := addETLObject(&model, "DataJoin", "DataJoins", task.ID,
				mapping.target.Name+" 数据连接", uniqueETLCode(model, "join_"+mapping.target.Code))
			join.Attributes["JoinExpression"] = mapping.join
			join.Attributes["Criteria"] = mapping.criteria
			join = setETLReference(join, "Task", task.Class, task.ID)
			model.Graph.Objects[len(model.Graph.Objects)-1] = join
			stages = append(stages, join)
		}
		if mapping.query != "" {
			query := addETLObject(&model, "DataQueryExecution", "DataQueryExecutions", task.ID,
				mapping.target.Name+" 查询", uniqueETLCode(model, "query_"+mapping.target.Code))
			query.Attributes["ActionType"] = "Data Query Execution"
			query.Attributes["Script"] = mapping.query
			query.Attributes["ExecutionMode"] = "serial"
			query = setETLReference(query, "Task", task.Class, task.ID)
			model.Graph.Objects[len(model.Graph.Objects)-1] = query
			stages = append(stages, query)
		}
		needsCalculator := mapping.criteria != "" || hasColumnExpression(mapping.columns)
		if needsCalculator {
			calculator := addETLObject(&model, "DataCalculator", "DataCalculators", task.ID,
				mapping.target.Name+" 数据计算", uniqueETLCode(model, "calculate_"+mapping.target.Code))
			calculator.Attributes["WhereClause"] = mapping.criteria
			calculator.Attributes["Query"] = mapping.query
			calculator = setETLReference(calculator, "Task", task.Class, task.ID)
			model.Graph.Objects[len(model.Graph.Objects)-1] = calculator
			stages = append(stages, calculator)
		}
		if mapping.groupBy != "" {
			aggregation := addETLObject(&model, "DataAggregation", "DataAggregations", task.ID,
				mapping.target.Name+" 数据聚合", uniqueETLCode(model, "aggregate_"+mapping.target.Code))
			aggregation.Attributes["GroupBy"] = mapping.groupBy
			aggregation = setETLReference(aggregation, "Task", task.Class, task.ID)
			model.Graph.Objects[len(model.Graph.Objects)-1] = aggregation
			stages = append(stages, aggregation)
		}
		mappingParentID := task.ID
		for _, stage := range stages {
			if stage.Class == "DataCalculator" {
				mappingParentID = stage.ID
				break
			}
			if stage.Class == "DataQueryExecution" {
				mappingParentID = stage.ID
			}
		}
		for _, column := range mapping.columns {
			mapped := addETLObject(&model, "DataStructureColumn", "DataStructureColumns", mappingParentID,
				column.target.Name, uniqueETLCode(model, "map_"+mapping.target.Code+"_"+column.target.Code))
			mapped.Attributes["DataType"] = column.target.Type
			mapped.Attributes["TargetColumnID"] = column.target.ID
			mapped.Attributes["TargetColumnCode"] = column.target.Code
			mapped.Attributes["Transformation"] = column.expression
			for _, sourceColumn := range column.sources {
				mapped.References["SourceColumns"] = append(mapped.References["SourceColumns"], schema.ObjectReference{Class: "Column", ID: sourceColumn.ID})
				mapped.Attributes["SourceColumnCode"] = appendETLCode(mapped.Attributes["SourceColumnCode"], sourceColumn.Code)
			}
			mapped = setETLReference(mapped, "Task", task.Class, task.ID)
			model.Graph.Objects[len(model.Graph.Objects)-1] = mapped
		}
		first := schema.Object{}
		if len(stages) > 0 {
			first = stages[0]
		}
		for sourceIndex, input := range inputs {
			next := output
			if first.ID != "" {
				next = first
			}
			addETLFlow(&model, task, input, next, "input", fmt.Sprintf("flow_%s_input_%d", mapping.target.Code, sourceIndex+1))
		}
		for stageIndex, stage := range stages {
			next := output
			if stageIndex+1 < len(stages) {
				next = stages[stageIndex+1]
			}
			addETLFlow(&model, task, stage, next, "transform", fmt.Sprintf("flow_%s_stage_%d", mapping.target.Code, stageIndex+1))
		}
		if len(stages) == 0 {
			addETLFlow(&model, task, inputs[0], output, "direct", "flow_"+mapping.target.Code+"_direct")
		}
		_ = model.Graph.SetGraphPosition(process.ID, transformationDiagram.ID, schema.Point{X: float64(index%3) * 420, Y: float64(index/3) * 280})
		_ = model.Graph.SetGraphPosition(inputs[0].ID, transformationDiagram.ID, schema.Point{X: float64(index%3) * 420, Y: float64(index/3)*280 + 120})
		_ = model.Graph.SetGraphPosition(output.ID, transformationDiagram.ID, schema.Point{X: float64(index%3)*420 + 260, Y: float64(index/3)*280 + 120})
		for stageIndex, stage := range stages {
			_ = model.Graph.SetGraphPosition(stage.ID, transformationDiagram.ID, schema.Point{X: float64(index%3)*420 + float64(stageIndex+1)*120, Y: float64(index/3)*280 + 80})
		}
		processes = append(processes, process)
	}

	addETLControlFlow(&model, controlDiagram.ID, processes)
	model.Normalize()
	return model, model.CheckShape()
}

func readETLMappings(sources []schema.Model, target schema.Model) ([]mappedETLTable, error) {
	objects := make(map[string]schema.Object, len(target.PhysicalObjects))
	for _, object := range target.PhysicalObjects {
		objects[object.ID] = object
	}
	var result []mappedETLTable
	for _, table := range target.Tables {
		for _, object := range target.PhysicalObjects {
			if object.ParentID != table.ID || object.Collection != "Mappings" || !isPDMTableMapping(object.Class) {
				continue
			}
			mapping := mappedETLTable{target: table, mapObject: object,
				query:    firstETLAttribute(object, "Query", "SQLQuery", "Expression", "ComputedExpression"),
				criteria: firstETLAttribute(object, "Criteria", "Where", "WhereClause"),
				join:     firstETLAttribute(object, "JoinExpression", "JoinCriteria"),
				groupBy:  firstETLAttribute(object, "GroupBy", "GroupByClause"),
			}
			mapping.sources = resolveETLSourceTables(sources, object, objects)
			if len(mapping.sources) == 0 {
				mapping.sources = resolveETLQuerySources(sources, mapping.query)
			}
			if len(mapping.sources) == 0 {
				return nil, fmt.Errorf("目标表 %s 的映射缺少可解析的源表", table.Code)
			}
			mapping.columns = readETLColumnMappings(sources, table, object, target.PhysicalObjects)
			if len(mapping.columns) == 0 {
				mapping.columns = matchETLColumns(mapping.sources, table)
			}
			if len(mapping.columns) == 0 {
				return nil, fmt.Errorf("目标表 %s 的映射缺少可转换的列映射", table.Code)
			}
			result = append(result, mapping)
		}
	}
	slices.SortFunc(result, func(left, right mappedETLTable) int {
		return strings.Compare(strings.ToLower(left.target.Code), strings.ToLower(right.target.Code))
	})
	return result, nil
}

func isPDMTableMapping(class string) bool {
	switch strings.ToLower(class) {
	case "mapping", "tablemapping", "externaltablemapping":
		return true
	default:
		return false
	}
}

func resolveETLSourceTables(models []schema.Model, mapping schema.Object, objects map[string]schema.Object) []mappedETLSource {
	seen := map[string]bool{}
	var sources []mappedETLSource
	for role, refs := range mapping.References {
		lowerRole := strings.ToLower(role)
		if !strings.Contains(lowerRole, "source") && !strings.Contains(lowerRole, "table") {
			continue
		}
		for _, ref := range refs {
			if !strings.EqualFold(ref.Class, "Table") && !strings.EqualFold(ref.Class, "Shortcut") {
				continue
			}
			object, hasObject := objects[ref.ID]
			if hasObject && strings.EqualFold(object.Class, "Shortcut") {
				targetID := firstETLAttribute(object, "TargetID", "TargetObjectID")
				targetCode := firstETLAttribute(object, "Code", "Name")
				if source, found := resolveETLTable(models, targetID, ""); found && !seen[source.table.ID] {
					seen[source.table.ID] = true
					sources = append(sources, source)
				} else if source, found := resolveETLTable(models, "", targetCode); found && !seen[source.table.ID] {
					seen[source.table.ID] = true
					sources = append(sources, source)
				}
				continue
			}
			if source, found := resolveETLTable(models, ref.ID, ""); found && !seen[source.table.ID] {
				seen[source.table.ID] = true
				sources = append(sources, source)
			}
		}
	}
	return sources
}

func resolveETLTable(models []schema.Model, id, code string) (mappedETLSource, bool) {
	for _, model := range models {
		for _, table := range model.Tables {
			if id != "" && (table.ID == id || sameETLObjectID(model.Source.ObjectIDs["t:"+table.ID], id)) {
				return mappedETLSource{model, table}, true
			}
			if code != "" && (strings.EqualFold(table.Code, code) || strings.EqualFold(table.Name, code)) {
				return mappedETLSource{model, table}, true
			}
		}
	}
	return mappedETLSource{}, false
}

func resolveETLQuerySources(models []schema.Model, query string) []mappedETLSource {
	seen := map[string]bool{}
	var result []mappedETLSource
	for _, match := range mappedSourceNamePattern.FindAllStringSubmatch(query, -1) {
		parts := strings.Split(strings.Trim(match[1], "`\"[]"), ".")
		name := strings.Trim(parts[len(parts)-1], "`\"[]")
		if source, found := resolveETLTable(models, "", name); found && !seen[source.table.ID] {
			seen[source.table.ID] = true
			result = append(result, source)
		}
	}
	return result
}

func readETLColumnMappings(models []schema.Model, target schema.Table, mapping schema.Object, objects []schema.Object) []mappedETLColumn {
	byID := make(map[string]schema.Object, len(objects))
	for _, object := range objects {
		byID[object.ID] = object
	}
	var result []mappedETLColumn
	for _, object := range objects {
		if !strings.EqualFold(object.Class, "ColumnMapping") {
			continue
		}
		mapped := mappedETLColumn{expression: firstETLAttribute(object, "Expression", "ComputedExpression", "Query", "FormulaExpression")}
		if object.ParentID != mapping.ID {
			targetColumn := target.Column(object.ParentID)
			if targetColumn == nil {
				continue
			}
			mapped.target = *targetColumn
		} else if targetColumnID := firstETLReference(object, "TargetObject", "Target", "Column"); targetColumnID != "" {
			targetColumn := target.Column(targetColumnID)
			if targetColumn == nil {
				continue
			}
			mapped.target = *targetColumn
		} else if code := firstETLAttribute(object, "TargetColumnCode", "TargetCode", "Code"); code != "" {
			for _, column := range target.Columns {
				if strings.EqualFold(column.Code, code) || strings.EqualFold(column.Name, code) {
					mapped.target = column
					break
				}
			}
		}
		if mapped.target.ID == "" {
			continue
		}
		for role, refs := range object.References {
			if !strings.Contains(strings.ToLower(role), "source") && !strings.Contains(strings.ToLower(role), "column") {
				continue
			}
			for _, ref := range refs {
				if !strings.Contains(strings.ToLower(ref.Class), "column") && !strings.EqualFold(ref.Class, "Shortcut") {
					continue
				}
				columnID := ref.ID
				if shortcut, ok := byID[ref.ID]; ok && strings.EqualFold(shortcut.Class, "Shortcut") {
					columnID = firstETLAttribute(shortcut, "TargetID", "TargetObjectID")
				}
				if sourceColumn, found := resolveETLSourceColumn(models, columnID); found {
					mapped.sources = append(mapped.sources, sourceColumn)
				}
			}
		}
		if mapped.expression == "" {
			mapped.expression = firstETLAttribute(byID[object.ParentID], "Expression", "ComputedExpression")
		}
		result = append(result, mapped)
	}
	return result
}

func resolveETLSourceColumn(models []schema.Model, id string) (schema.Column, bool) {
	for _, model := range models {
		for _, table := range model.Tables {
			for _, column := range table.Columns {
				if id != "" && (column.ID == id || sameETLObjectID(model.Source.ObjectIDs["c:"+column.ID], id)) {
					return column, true
				}
			}
		}
	}
	return schema.Column{}, false
}

func sameETLObjectID(left, right string) bool {
	return strings.EqualFold(strings.Trim(strings.TrimSpace(left), "{}"), strings.Trim(strings.TrimSpace(right), "{}"))
}

func matchETLColumns(sources []mappedETLSource, target schema.Table) []mappedETLColumn {
	var result []mappedETLColumn
	for _, targetColumn := range target.Columns {
		mapped := mappedETLColumn{target: targetColumn}
		for _, source := range sources {
			for _, sourceColumn := range source.table.Columns {
				if strings.EqualFold(sourceColumn.Code, targetColumn.Code) || strings.EqualFold(sourceColumn.Name, targetColumn.Name) {
					mapped.sources = append(mapped.sources, sourceColumn)
				}
			}
		}
		if len(mapped.sources) > 0 {
			result = append(result, mapped)
		}
	}
	return result
}

func hasColumnExpression(columns []mappedETLColumn) bool {
	for _, column := range columns {
		if column.expression != "" {
			return true
		}
	}
	return false
}

func firstETLAttribute(object schema.Object, keys ...string) string {
	for _, key := range keys {
		if value := strings.TrimSpace(object.Attributes[key]); value != "" {
			return value
		}
	}
	return ""
}

func firstETLReference(object schema.Object, keys ...string) string {
	for _, key := range keys {
		if id := object.Link(key); id != "" {
			return id
		}
	}
	return ""
}

func addETLObject(model *schema.Model, class, collection, parent, name, code string) schema.Object {
	object := schema.Object{ID: schema.NewID(), Class: class, ParentID: parent, Collection: collection,
		Attributes: map[string]string{"Name": name, "Code": code, "ObjectID": strings.ToUpper(schema.NewID())},
		References: map[string][]schema.ObjectReference{}}
	model.Graph.Objects = append(model.Graph.Objects, object)
	return object
}

func uniqueETLCode(model schema.Model, base string) string {
	base = strings.Map(func(character rune) rune {
		if character == ' ' || character == '/' || character == '\\' || character == ':' || character == '.' {
			return '_'
		}
		return character
	}, base)
	used := map[string]bool{}
	for _, object := range model.Graph.Objects {
		used[strings.ToLower(object.Code())] = true
	}
	if base == "" {
		base = "ETLObject"
	}
	code := base
	for suffix := 2; used[strings.ToLower(code)]; suffix++ {
		code = fmt.Sprintf("%s_%d", base, suffix)
	}
	return code
}

func setETLReference(object schema.Object, role, class, id string) schema.Object {
	if id != "" {
		object.References[role] = []schema.ObjectReference{{Class: class, ID: id}}
	}
	return object
}

func appendETLCode(current, value string) string {
	if current == "" {
		return value
	}
	return current + ", " + value
}

func addETLFlow(model *schema.Model, task, source, target schema.Object, kind, code string) {
	flow := addETLObject(model, "DataFlow", "DataFlows", task.ID, source.Name()+" → "+target.Name(), uniqueETLCode(*model, code))
	flow.Attributes["FlowType"] = kind
	flow.References["Object1"] = []schema.ObjectReference{{Class: source.Class, ID: source.ID}}
	flow.References["Object2"] = []schema.ObjectReference{{Class: target.Class, ID: target.ID}}
	flow.References["TransformationTask"] = []schema.ObjectReference{{Class: task.Class, ID: task.ID}}
	model.Graph.Objects[len(model.Graph.Objects)-1] = flow
}

func addETLControlFlow(model *schema.Model, diagram string, processes []schema.Object) {
	root := model.Graph.RootID
	start := addETLObject(model, "TransformationStart", "TransformationStarts", root, "转换开始", uniqueETLCode(*model, "transformation_start"))
	start.Attributes["Result"] = "Success"
	end := addETLObject(model, "TransformationEnd", "TransformationEnds", root, "转换结束", uniqueETLCode(*model, "transformation_end"))
	end.Attributes["Result"] = "Success"
	previous := start
	for index, process := range processes {
		var task schema.Object
		for _, object := range model.Graph.Objects {
			if object.Class == "DataTransformationTask" && object.ParentID == process.ID {
				task = object
				break
			}
		}
		if task.ID == "" {
			continue
		}
		execution := addETLObject(model, "TransformationTaskExecution", "TransformationTaskExecutions", root,
			task.Name()+" 执行", uniqueETLCode(*model, fmt.Sprintf("etl_execution_%d", index+1)))
		execution.Attributes["ExecutionMode"] = "serial"
		execution.References["Task"] = []schema.ObjectReference{{Class: task.Class, ID: task.ID}}
		flow := addETLObject(model, "ControlFlow", "ControlFlows", root, previous.Name()+" → "+execution.Name(),
			uniqueETLCode(*model, fmt.Sprintf("etl_control_%d", index+1)))
		flow.Attributes["FlowType"] = "ETL"
		flow.References["Object1"] = []schema.ObjectReference{{Class: previous.Class, ID: previous.ID}}
		flow.References["Object2"] = []schema.ObjectReference{{Class: execution.Class, ID: execution.ID}}
		_ = model.Graph.SetGraphPosition(execution.ID, diagram, schema.Point{X: float64(index+1) * 360, Y: 0})
		_ = model.Graph.SetGraphPosition(flow.ID, diagram, schema.Point{X: float64(index) * 360, Y: 0})
		previous = execution
	}
	flow := addETLObject(model, "ControlFlow", "ControlFlows", root, previous.Name()+" → "+end.Name(), uniqueETLCode(*model, "etl_control_end"))
	flow.Attributes["FlowType"] = "ETL"
	flow.References["Object1"] = []schema.ObjectReference{{Class: previous.Class, ID: previous.ID}}
	flow.References["Object2"] = []schema.ObjectReference{{Class: end.Class, ID: end.ID}}
	_ = model.Graph.SetGraphPosition(start.ID, diagram, schema.Point{X: 0, Y: 0})
	_ = model.Graph.SetGraphPosition(end.ID, diagram, schema.Point{X: float64(len(processes)+1) * 360, Y: 0})
}
