package schema

import (
	"fmt"
	"strings"
)

// MovementOptions controls generation of a data movement model from a PDM.
// The generated model is deliberately explicit about source and destination
// objects so that mappings remain inspectable after a PowerDesigner XML round
// trip.
type MovementOptions struct {
	Name         string
	TargetName   string
	IncludeViews bool
}

// GenerateDataMovement creates a DMM with a source database, a destination
// database, one table-copy process per source object, and field-level mappings.
func GenerateDataMovement(source Model, options MovementOptions) (Model, error) {
	if source.Graph != nil {
		return Model{}, fmt.Errorf("DMM 生成需要物理数据模型")
	}
	if err := source.CheckShape(); err != nil {
		return Model{}, err
	}
	name := strings.TrimSpace(options.Name)
	if name == "" {
		name = source.Name + " 数据移动"
	}
	targetName := strings.TrimSpace(options.TargetName)
	if targetName == "" {
		targetName = source.Name + " 目标库"
	}
	m, err := NewGraph(name, "dmm")
	if err != nil {
		return Model{}, err
	}
	m.Graph.Target = "Data Movement Model"
	m.Graph.Header = map[string]string{"DMM": "1", "Replication": "1", "Transformation": "1"}
	m.Source = Source{Format: "数据移动模型生成", Target: "Data Movement Model", Warnings: []string{}}
	m.Generation = nil
	g := m.Graph
	root := g.RootID
	diagram := g.DefaultDiagram()
	transformationDiagram := NewID()
	controlDiagram := NewID()
	g.Objects = append(g.Objects,
		Object{ID: transformationDiagram, Class: "DataTransformationDiagram", ParentID: root, Collection: "DataTransformationDiagrams",
			Attributes: map[string]string{"Name": "数据转换图", "Code": "TransformationDiagram_1", "ObjectID": strings.ToUpper(NewID())}},
		Object{ID: controlDiagram, Class: "TransformationControlFlowDiagram", ParentID: root, Collection: "TransformationControlFlowDiagrams",
			Attributes: map[string]string{"Name": "转换控制流图", "Code": "ControlFlowDiagram_1", "ObjectID": strings.ToUpper(NewID())}},
	)
	usedCodes := map[string]bool{}
	code := func(value, fallback string) string {
		value = strings.TrimSpace(value)
		if value == "" {
			value = fallback
		}
		value = strings.Map(func(r rune) rune {
			if r == ' ' || r == '/' || r == '\\' || r == ':' {
				return '_'
			}
			return r
		}, value)
		if value == "" {
			value = fallback
		}
		base := value
		for n := 2; usedCodes[value]; n++ {
			value = fmt.Sprintf("%s_%d", base, n)
		}
		usedCodes[value] = true
		return value
	}
	add := func(class, collection, parent, name, objectCode string) Object {
		return Object{ID: NewID(), Class: class, ParentID: parent, Collection: collection,
			Attributes: map[string]string{"Name": name, "Code": objectCode, "ObjectID": strings.ToUpper(NewID())},
			References: map[string][]ObjectReference{}}
	}
	appendObject := func(object Object) Object {
		g.Objects = append(g.Objects, object)
		return object
	}
	sourceDB := add("Database", "Databases", root, source.Name, code(source.Name, "SourceDatabase"))
	sourceDB.Attributes["Role"] = "source"
	sourceDB.Attributes["SourceDocumentID"] = source.DocumentID
	targetDB := add("Database", "Databases", root, targetName, code(targetName, "TargetDatabase"))
	targetDB.Attributes["Role"] = "target"
	appendObject(sourceDB)
	appendObject(targetDB)
	_ = g.setGraphPosition(sourceDB.ID, diagram, Point{X: 0, Y: 0})
	_ = g.setGraphPosition(targetDB.ID, diagram, Point{X: 360, Y: 0})

	server := add("Server", "Servers", root, targetName+" Replication Server", code("server_"+targetName, "ReplicationServer"))
	server.Attributes["ServerType"] = "Replication Server"
	appendObject(server)
	_ = g.setGraphPosition(server.ID, diagram, Point{X: 180, Y: 120})
	sourceServer := add("Server", "Servers", root, source.Name+" 数据服务器", code("data_server_source_"+source.Name, "PrimaryDataServer"))
	sourceServer.Attributes["ServerType"] = "Database Server"
	sourceServer.Attributes["InstanceName"] = sourceServer.Code()
	sourceServer.Attributes["Role"] = "source"
	appendObject(sourceServer)
	targetServer := add("Server", "Servers", root, targetName+" 数据服务器", code("data_server_target_"+targetName, "ReplicateDataServer"))
	targetServer.Attributes["ServerType"] = "Database Server"
	targetServer.Attributes["InstanceName"] = targetServer.Code()
	targetServer.Attributes["Role"] = "target"
	appendObject(targetServer)

	replication := add("ReplicationProcess", "ReplicationProcesses", root, "复制 "+source.Name, code("replication_"+source.Name, "ReplicationProcess"))
	replication.Attributes["ReplicationType"] = "Replication Server"
	replication.Attributes["ServerID"] = server.ID
	replication.References["SourceDatabase"] = []ObjectReference{{Class: sourceDB.Class, ID: sourceDB.ID}}
	replication.References["TargetDatabase"] = []ObjectReference{{Class: targetDB.Class, ID: targetDB.ID}}
	replication.References["Server"] = []ObjectReference{{Class: server.Class, ID: server.ID}}
	appendObject(replication)
	_ = g.setGraphPosition(replication.ID, diagram, Point{X: 180, Y: 280})

	sourceConnection := add("DataConnection", "DataConnections", replication.ID, source.Name+" 连接", code("connection_source_"+source.Name, "SourceConnection"))
	sourceConnection.Attributes["AccessType"] = "JDBC"
	sourceConnection.Attributes["Role"] = "source"
	sourceConnection.Attributes["DataSourceName"] = source.Name
	sourceConnection.References["Database"] = []ObjectReference{{Class: sourceDB.Class, ID: sourceDB.ID}}
	sourceConnection.References["Server"] = []ObjectReference{{Class: sourceServer.Class, ID: sourceServer.ID}}
	sourceConnection.References["Process"] = []ObjectReference{{Class: replication.Class, ID: replication.ID}}
	appendObject(sourceConnection)
	targetConnection := add("DataConnection", "DataConnections", replication.ID, targetName+" 连接", code("connection_target_"+targetName, "TargetConnection"))
	targetConnection.Attributes["AccessType"] = "JDBC"
	targetConnection.Attributes["Role"] = "target"
	targetConnection.Attributes["DataSourceName"] = targetName
	targetConnection.References["Database"] = []ObjectReference{{Class: targetDB.Class, ID: targetDB.ID}}
	targetConnection.References["Server"] = []ObjectReference{{Class: targetServer.Class, ID: targetServer.ID}}
	targetConnection.References["Process"] = []ObjectReference{{Class: replication.Class, ID: replication.ID}}
	appendObject(targetConnection)

	publication := add("Publication", "Publications", replication.ID, source.Name+" 发布", code("publication_"+source.Name, "Publication"))
	publication.Attributes["PublicationType"] = "Publication"
	publication.References["DataConnection"] = []ObjectReference{{Class: sourceConnection.Class, ID: sourceConnection.ID}}
	appendObject(publication)
	subscription := add("Subscription", "Subscriptions", replication.ID, targetName+" 订阅", code("subscription_"+targetName, "Subscription"))
	subscription.References["Publication"] = []ObjectReference{{Class: publication.Class, ID: publication.ID}}
	subscription.References["DataConnection"] = []ObjectReference{{Class: targetConnection.Class, ID: targetConnection.ID}}
	appendObject(subscription)

	processes := make([]Object, 0, len(source.Tables)+len(source.Views))
	addProcess := func(sourceID, sourceName, sourceCode string, columns []Column, objectType string) {
		process := add("TransformationProcess", "TransformationProcesses", root, "复制 "+sourceName, code("copy_"+sourceCode, "copy"))
		process.Attributes["ProcessType"] = "Table Copy"
		process.Attributes["SourceObjectID"] = sourceID
		process.Attributes["SourceObjectType"] = objectType
		process.References["SourceDatabase"] = []ObjectReference{{Class: sourceDB.Class, ID: sourceDB.ID}}
		process.References["TargetDatabase"] = []ObjectReference{{Class: targetDB.Class, ID: targetDB.ID}}
		process.References["Server"] = []ObjectReference{{Class: server.Class, ID: server.ID}}
		process.References["ReplicationProcess"] = []ObjectReference{{Class: replication.Class, ID: replication.ID}}
		appendObject(process)
		input := add("DataInput", "DataInputs", process.ID, sourceName, code("input_"+sourceCode, "input"))
		input.Attributes["SourceObjectID"] = sourceID
		input.Attributes["SourceObjectType"] = objectType
		input.References["Database"] = []ObjectReference{{Class: sourceDB.Class, ID: sourceDB.ID}}
		appendObject(input)
		output := add("DataOutput", "DataOutputs", process.ID, sourceName, code("output_"+sourceCode, "output"))
		output.Attributes["TargetObjectCode"] = sourceCode
		output.Attributes["TargetObjectType"] = objectType
		output.References["Database"] = []ObjectReference{{Class: targetDB.Class, ID: targetDB.ID}}
		appendObject(output)
		flow := add("DataFlow", "DataFlows", root, sourceName, code("flow_"+sourceCode, "flow"))
		flow.Attributes["SourceObjectID"] = sourceID
		flow.References["Object1"] = []ObjectReference{{Class: input.Class, ID: input.ID}}
		flow.References["Object2"] = []ObjectReference{{Class: output.Class, ID: output.ID}}
		flow.References["TransformationProcess"] = []ObjectReference{{Class: process.Class, ID: process.ID}}
		appendObject(flow)
		article := add("Article", "Articles", publication.ID, sourceName, code("article_"+sourceCode, "Article"))
		article.Attributes["SourceObjectID"] = sourceID
		article.Attributes["SourceObjectType"] = objectType
		article.Attributes["RemoteTableName"] = sourceCode
		article.Attributes["PrimaryTableName"] = sourceCode
		article.Attributes["ReplicationDefinitionName"] = sourceCode + "_rep"
		article.Attributes["ColumnReplication"] = "all columns"
		article.Attributes["EnableReplicate"] = "1"
		for _, table := range source.Tables {
			if table.ID != sourceID || len(table.PrimaryKey) == 0 {
				continue
			}
			primaryKeys := make([]string, 0, len(table.PrimaryKey))
			for _, columnID := range table.PrimaryKey {
				for _, column := range columns {
					if column.ID == columnID {
						primaryKeys = append(primaryKeys, column.Code)
						break
					}
				}
			}
			if len(primaryKeys) > 0 {
				article.Attributes["PrimaryKey"] = strings.Join(primaryKeys, ", ")
			}
			break
		}
		article.References["Publication"] = []ObjectReference{{Class: publication.Class, ID: publication.ID}}
		appendObject(article)
		for _, column := range columns {
			mapping := add("DataStructureColumn", "DataStructureColumns", process.ID, column.Name, code("map_"+sourceCode+"_"+column.Code, "mapping"))
			mapping.Attributes["DataType"] = column.Type
			mapping.Attributes["SourceColumnID"] = column.ID
			mapping.Attributes["SourceColumnCode"] = column.Code
			mapping.Attributes["TargetColumnCode"] = column.Code
			mapping.Attributes["Transformation"] = "identity"
			mapping.References["SourceColumn"] = []ObjectReference{{Class: "Column", ID: column.ID}}
			appendObject(mapping)
			articleColumn := add("ArticleColumn", "ArticleColumns", article.ID, column.Name, code("article_column_"+sourceCode+"_"+column.Code, "ArticleColumn"))
			articleColumn.Attributes["SourceColumnID"] = column.ID
			articleColumn.Attributes["SourceColumnCode"] = column.Code
			articleColumn.Attributes["ReplicationColumnName"] = column.Code
			articleColumn.Attributes["DataType"] = column.Type
			articleColumn.References["Article"] = []ObjectReference{{Class: article.Class, ID: article.ID}}
			articleColumn.References["SourceColumn"] = []ObjectReference{{Class: "Column", ID: column.ID}}
			appendObject(articleColumn)
		}
		g.setGraphPosition(process.ID, diagram, Point{X: float64(len(processes)%3) * 360, Y: float64(1+len(processes)/3) * 280})
		_ = g.setGraphPosition(process.ID, transformationDiagram, Point{X: float64(len(processes)%3) * 360, Y: float64(len(processes)/3) * 220})
		_ = g.setGraphPosition(input.ID, transformationDiagram, Point{X: float64(len(processes)%3) * 360, Y: float64(len(processes)/3)*220 + 120})
		_ = g.setGraphPosition(output.ID, transformationDiagram, Point{X: float64(len(processes)%3)*360 + 180, Y: float64(len(processes)/3)*220 + 120})
		processes = append(processes, process)
		recordGeneration(&m, source, sourceID, process.ID)
	}
	for _, table := range source.Tables {
		addProcess(table.ID, table.Name, table.Code, table.Columns, "Table")
	}
	if options.IncludeViews {
		for _, view := range source.Views {
			addProcess(view.ID, view.Name, view.Code, view.Columns, "View")
		}
	}
	for i := 1; i < len(processes); i++ {
		control := add("ControlFlow", "ControlFlows", root, processes[i-1].Name()+" → "+processes[i].Name(), code(fmt.Sprintf("control_%d", i), "control"))
		control.References["Object1"] = []ObjectReference{{Class: processes[i-1].Class, ID: processes[i-1].ID}}
		control.References["Object2"] = []ObjectReference{{Class: processes[i].Class, ID: processes[i].ID}}
		appendObject(control)
		_ = g.setGraphPosition(control.ID, controlDiagram, Point{X: float64(i-1) * 360, Y: 0})
	}
	enrichGeneratedDMM(&m, source, processes, transformationDiagram, controlDiagram)
	if len(processes) == 0 {
		m.Source.Warnings = append(m.Source.Warnings, "源模型没有可移动的表或视图")
	}
	m.Normalize()
	return m, m.CheckShape()
}

// enrichGeneratedDMM adds the lower-level objects that PowerDesigner creates
// when a replication wizard result is opened in the transformation and control
// flow diagrams. The graph format deliberately keeps these objects generic so
// later edits can use the same graphObject operation as every other model kind.
func enrichGeneratedDMM(m *Model, source Model, processes []Object, transformationDiagram, controlDiagram string) {
	if m == nil || m.Graph == nil {
		return
	}
	g := m.Graph
	root := g.RootID
	used := map[string]bool{}
	for _, object := range g.Objects {
		used[strings.ToLower(object.Code())] = true
	}
	code := func(value, fallback string) string {
		value = strings.TrimSpace(value)
		if value == "" {
			value = fallback
		}
		value = strings.Map(func(r rune) rune {
			if r == ' ' || r == '/' || r == '\\' || r == ':' || r == '.' {
				return '_'
			}
			return r
		}, value)
		if value == "" {
			value = fallback
		}
		base := value
		for n := 2; used[strings.ToLower(value)]; n++ {
			value = fmt.Sprintf("%s_%d", base, n)
		}
		used[strings.ToLower(value)] = true
		return value
	}
	add := func(class, collection, parent, name, objectCode string) Object {
		return Object{ID: NewID(), Class: class, ParentID: parent, Collection: collection,
			Attributes: map[string]string{"Name": name, "Code": objectCode, "ObjectID": strings.ToUpper(NewID())},
			References: map[string][]ObjectReference{}}
	}
	appendObject := func(object Object) Object {
		g.Objects = append(g.Objects, object)
		return object
	}
	objectByID := func(id string) *Object {
		for i := range g.Objects {
			if g.Objects[i].ID == id {
				return &g.Objects[i]
			}
		}
		return nil
	}
	children := func(parent string, class string) []Object {
		var result []Object
		for _, object := range g.Objects {
			if object.ParentID == parent && (class == "" || object.Class == class) {
				result = append(result, object)
			}
		}
		return result
	}

	// A transformation process contains at least one task. The generated table
	// copy process gets a task, an identity query action, and a parameter that can
	// be reused by expressions in the mapping editor.
	for index := range processes {
		process := objectByID(processes[index].ID)
		if process == nil {
			continue
		}
		tasks := children(process.ID, "DataTransformationTask")
		var task Object
		if len(tasks) == 0 {
			task = add("DataTransformationTask", "DataTransformationTasks", process.ID,
				process.Name()+" 任务", code("task_"+process.Code(), "TransformationTask"))
			task.Attributes["TaskType"] = "ETL"
			task.Attributes["ExecutionMode"] = "serial"
			task.References["Process"] = []ObjectReference{{Class: process.Class, ID: process.ID}}
			task = appendObject(task)
		} else {
			task = tasks[0]
		}

		inputs := children(process.ID, "DataInput")
		outputs := children(process.ID, "DataOutput")
		for i := range g.Objects {
			if g.Objects[i].ParentID == process.ID && (g.Objects[i].Class == "DataInput" || g.Objects[i].Class == "DataOutput") {
				g.Objects[i].ParentID = task.ID
			}
		}
		if len(inputs) == 0 {
			inputs = children(task.ID, "DataInput")
		}
		if len(outputs) == 0 {
			outputs = children(task.ID, "DataOutput")
		}
		if len(inputs) > 0 {
			inputs = children(task.ID, "DataInput")
		}
		if len(outputs) > 0 {
			outputs = children(task.ID, "DataOutput")
		}

		actions := children(task.ID, "DataQueryExecution")
		var action Object
		if len(actions) == 0 {
			action = add("DataQueryExecution", "DataQueryExecutions", task.ID,
				process.Name()+" 查询", code("query_"+process.Code(), "DataQueryExecution"))
			action.Attributes["ActionType"] = "Data Query Execution"
			action.Attributes["Script"] = "SELECT * FROM " + process.Attributes["SourceObjectCode"]
			action.Attributes["ExecutionMode"] = "serial"
			action.References["Task"] = []ObjectReference{{Class: task.Class, ID: task.ID}}
			action = appendObject(action)
		} else {
			action = actions[0]
		}
		for i := range g.Objects {
			if g.Objects[i].ParentID == process.ID && g.Objects[i].Class == "DataStructureColumn" {
				g.Objects[i].ParentID = action.ID
			}
		}
		if len(inputs) > 0 && len(outputs) > 0 {
			for i := range g.Objects {
				if g.Objects[i].Class != "DataFlow" || g.Objects[i].Link("TransformationProcess") != process.ID {
					continue
				}
				g.Objects[i].References["Object2"] = []ObjectReference{{Class: action.Class, ID: action.ID}}
				flow := add("DataFlow", "DataFlows", task.ID, action.Name()+" → "+outputs[0].Name(),
					code("flow_"+process.Code()+"_output", "DataFlow"))
				flow.Attributes["FlowType"] = "output"
				flow.References["Object1"] = []ObjectReference{{Class: action.Class, ID: action.ID}}
				flow.References["Object2"] = []ObjectReference{{Class: outputs[0].Class, ID: outputs[0].ID}}
				flow.References["TransformationTask"] = []ObjectReference{{Class: task.Class, ID: task.ID}}
				appendObject(flow)
				break
			}
		}
		parameter := add("TransformationParameter", "TransformationParameters", task.ID,
			"批次号", code("parameter_"+process.Code(), "TransformationParameter"))
		parameter.Attributes["DataType"] = "string"
		parameter.Attributes["DefaultValue"] = "${batch_id}"
		parameter.References["Task"] = []ObjectReference{{Class: task.Class, ID: task.ID}}
		appendObject(parameter)
		_ = g.setGraphPosition(action.ID, transformationDiagram, Point{X: float64(index%3)*360 + 90, Y: float64(index/3)*220 + 60})
	}

	// Add a complete control-flow skeleton so the model can be refined in the
	// diagram editor without first creating hidden control objects manually.
	var start, end Object
	for _, object := range g.Objects {
		if object.Class == "TransformationStart" && object.ParentID == root {
			start = object
		}
		if object.Class == "TransformationEnd" && object.ParentID == root {
			end = object
		}
	}
	if start.ID == "" {
		start = add("TransformationStart", "TransformationStarts", root, "转换开始", code("transformation_start", "TransformationStart"))
		start.Attributes["Result"] = "Success"
		appendObject(start)
	}
	if end.ID == "" {
		end = add("TransformationEnd", "TransformationEnds", root, "转换结束", code("transformation_end", "TransformationEnd"))
		end.Attributes["Result"] = "Success"
		appendObject(end)
	}
	_ = g.setGraphPosition(start.ID, controlDiagram, Point{X: 0, Y: 0})
	_ = g.setGraphPosition(end.ID, controlDiagram, Point{X: float64(max(1, len(processes))) * 360, Y: 0})
	var previous Object = start
	for index, process := range processes {
		tasks := children(process.ID, "DataTransformationTask")
		if len(tasks) == 0 {
			continue
		}
		execution := add("TransformationTaskExecution", "TransformationTaskExecutions", root,
			tasks[0].Name()+" 执行", code(fmt.Sprintf("task_execution_%d", index+1), "TransformationTaskExecution"))
		execution.Attributes["ExecutionMode"] = "serial"
		execution.References["Task"] = []ObjectReference{{Class: tasks[0].Class, ID: tasks[0].ID}}
		appendObject(execution)
		flow := add("ControlFlow", "ControlFlows", root, previous.Name()+" → "+execution.Name(),
			code(fmt.Sprintf("etl_control_%d", index+1), "ControlFlow"))
		flow.Attributes["FlowType"] = "ETL"
		flow.References["Object1"] = []ObjectReference{{Class: previous.Class, ID: previous.ID}}
		flow.References["Object2"] = []ObjectReference{{Class: execution.Class, ID: execution.ID}}
		appendObject(flow)
		_ = g.setGraphPosition(execution.ID, controlDiagram, Point{X: float64(index+1) * 360, Y: 0})
		_ = g.setGraphPosition(flow.ID, controlDiagram, Point{X: float64(index) * 360, Y: 0})
		previous = execution
	}
	flow := add("ControlFlow", "ControlFlows", root, previous.Name()+" → "+end.Name(),
		code("etl_control_end", "ControlFlow"))
	flow.Attributes["FlowType"] = "ETL"
	flow.References["Object1"] = []ObjectReference{{Class: previous.Class, ID: previous.ID}}
	flow.References["Object2"] = []ObjectReference{{Class: end.Class, ID: end.ID}}
	appendObject(flow)
	if len(processes) > 1 {
		decision := add("TransformationDecision", "TransformationDecisions", root, "转换分支", code("transformation_decision", "TransformationDecision"))
		decision.Attributes["DecisionType"] = "conditional branch"
		decision.Attributes["Condition"] = "batch_id IS NOT NULL"
		appendObject(decision)
		synchronization := add("TransformationSynchronization", "TransformationSynchronizations", root, "转换同步", code("transformation_sync", "TransformationSynchronization"))
		synchronization.Attributes["SynchronizationType"] = "join"
		appendObject(synchronization)
		_ = g.setGraphPosition(decision.ID, controlDiagram, Point{X: 180, Y: 140})
		_ = g.setGraphPosition(synchronization.ID, controlDiagram, Point{X: 540, Y: 140})
	}

	// A generated DMM always has a backup connection group. Additional physical
	// connections can be added later and linked to this group in the editor.
	for _, replication := range children(root, "ReplicationProcess") {
		connections := children(replication.ID, "DataConnection")
		if len(connections) < 2 {
			continue
		}
		groups := children(replication.ID, "DataConnectionGroup")
		if len(groups) > 0 {
			continue
		}
		group := add("DataConnectionGroup", "DataConnectionGroups", replication.ID, replication.Name()+" 备用连接组", code("connection_group_"+replication.Code(), "DataConnectionGroup"))
		group.Attributes["ConnectionMode"] = "active/standby"
		group.References["Connections"] = []ObjectReference{{Class: connections[0].Class, ID: connections[0].ID}, {Class: connections[1].Class, ID: connections[1].ID}}
		appendObject(group)
		for index, connection := range connections {
			if object := objectByID(connection.ID); object != nil {
				object.Attributes["ConnectionOrder"] = fmt.Sprintf("%d", index+1)
				object.Attributes["IsStandbyConnection"] = map[bool]string{true: "0", false: "1"}[index == 0]
				object.References["DataConnectionGroup"] = []ObjectReference{{Class: group.Class, ID: group.ID}}
			}
		}
	}

	// Replication Server uses articles as replication definitions. Keep explicit
	// article columns and server options so script generation can be round-tripped
	// without reopening the source PDM.
	for _, replication := range children(root, "ReplicationProcess") {
		for _, publication := range children(replication.ID, "Publication") {
			for _, article := range children(publication.ID, "Article") {
				if article.Attributes["ReplicationDefinitionName"] == "" {
					article.Attributes["ReplicationDefinitionName"] = article.Code()
				}
				if article.Attributes["PrimaryTableName"] == "" {
					article.Attributes["PrimaryTableName"] = article.Attributes["SourceObjectCode"]
				}
				if article.Attributes["ColumnReplication"] == "" {
					article.Attributes["ColumnReplication"] = "all columns"
				}
				for _, column := range children(article.ID, "ArticleColumn") {
					if column.Attributes["DataType"] == "" {
						column.Attributes["DataType"] = "varchar(255)"
					}
				}
			}
		}
	}
	_ = source
}
