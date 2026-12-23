package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"context"
	"encoding/json"
	"fmt"
	"os/user"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/bpel"
	"github.com/vscoder-loong/PDMix/internal/bpmn"
	"github.com/vscoder-loong/PDMix/internal/dmm"
	"github.com/vscoder-loong/PDMix/internal/erwin"
	"github.com/vscoder-loong/PDMix/internal/javamodel"
	"github.com/vscoder-loong/PDMix/internal/jdbc"
	"github.com/vscoder-loong/PDMix/internal/modelio"
	"github.com/vscoder-loong/PDMix/internal/pdm"
	"github.com/vscoder-loong/PDMix/internal/report"
	"github.com/vscoder-loong/PDMix/internal/repository"
	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/simul8"
	"github.com/vscoder-loong/PDMix/internal/sqlmodel"
	"github.com/vscoder-loong/PDMix/internal/uml"
	"github.com/vscoder-loong/PDMix/internal/vbscript"
	"github.com/vscoder-loong/PDMix/internal/visio"
	"github.com/vscoder-loong/PDMix/internal/wordrqm"
	"github.com/vscoder-loong/PDMix/internal/workbook"
	"github.com/vscoder-loong/PDMix/internal/workitems"
	"github.com/vscoder-loong/PDMix/internal/xmlmodel"
)

type request struct {
	WorkItems       workitems.Connection         `json:"workItems"`
	WorkItemMapping string                       `json:"workItemMapping"`
	ERwin           erwin.Options                `json:"erwin"`
	Paths           []string                     `json:"paths"`
	Glossary        *schema.Glossary             `json:"glossary"`
	Repository      repository.Action            `json:"repository"`
	Connection      repository.Connection        `json:"connection"`
	Generation      schema.GenerationOptions     `json:"generation"`
	Replication     dmm.ReplicationScriptOptions `json:"replication"`
	WarehouseData   jdbc.CubeDataOptions         `json:"warehouseData"`
	CubeFileName    string                       `json:"cubeFileName"`
	CubeExtension   string                       `json:"cubeExtension"`
	MappingETL      dmm.MappingETLOptions        `json:"mappingETL"`
	PDMMapping      pdm.MappingOptions           `json:"pdmMapping"`
	Command         string                       `json:"command"`
	Path            string                       `json:"path"`
	Value           string                       `json:"value"`
	Dialect         string                       `json:"dialect"`
	Model           json.RawMessage              `json:"model"`
	Canvas          json.RawMessage              `json:"canvas"`
	Edit            schema.Edit                  `json:"edit"`
	Options         sqlmodel.Options             `json:"options"`
	Compare         schema.CompareOptions        `json:"compare"`
	DataOptions     sqlmodel.DataOptions         `json:"dataOptions"`
	ChangeIDs       []string                     `json:"changeIDs"`
	Migration       sqlmodel.Migration           `json:"migration"`
	Create          bool                         `json:"create"`
	ID              string                       `json:"id"`
	Models          []json.RawMessage            `json:"models"`
	Location        schema.ObjectLocation        `json:"location"`
	Direction       string                       `json:"direction"`
	RulePath        string                       `json:"rulePath"`
	RuleAction      string                       `json:"ruleAction"`
	Depth           int                          `json:"depth"`
	Kinds           []string                     `json:"kinds"`
	From            string                       `json:"from"`
	To              string                       `json:"to"`
	Report          report.Options               `json:"report"`
	ReportCanvases  bool                         `json:"reportCanvases"`
	ReportImages    [][]byte                     `json:"reportImages"`
	TableReuse      schema.TableReuseOptions     `json:"tableReuse"`
	Title           string                       `json:"title"`
	Table           report.Table                 `json:"table"`
	JDBC            jdbc.Connection              `json:"jdbc"`
	WorkbookMapping modelio.WorkbookMapping      `json:"workbookMapping"`
}

type response struct {
	Paths          []string                    `json:"paths,omitempty"`
	Glossary       *schema.Glossary            `json:"glossary,omitempty"`
	Terms          []schema.Term               `json:"terms,omitempty"`
	Repository     *repository.Result          `json:"repository,omitempty"`
	Canvas         *schema.Model               `json:"canvas,omitempty"`
	Diagrams       []schema.Object             `json:"diagrams,omitempty"`
	DefaultDiagram string                      `json:"defaultDiagram,omitempty"`
	Model          *schema.Model               `json:"model,omitempty"`
	RelatedModels  []schema.Model              `json:"relatedModels,omitempty"`
	Text           string                      `json:"text,omitempty"`
	Issues         []schema.Issue              `json:"issues,omitempty"`
	Error          string                      `json:"error,omitempty"`
	Changes        []schema.Change             `json:"changes,omitempty"`
	Other          *schema.Model               `json:"other,omitempty"`
	Plan           *sqlmodel.Migration         `json:"plan,omitempty"`
	Query          *sqlmodel.QueryResult       `json:"query,omitempty"`
	DataPreview    *sqlmodel.DataPreview       `json:"dataPreview,omitempty"`
	Table          *report.Table               `json:"table,omitempty"`
	ReportTemplate *report.Template            `json:"reportTemplate,omitempty"`
	Nodes          []schema.DependencyNode     `json:"nodes,omitempty"`
	Kinds          []string                    `json:"kinds,omitempty"`
	RuleName       string                      `json:"ruleName,omitempty"`
	RuleFamily     string                      `json:"ruleFamily,omitempty"`
	RuleActions    []string                    `json:"ruleActions,omitempty"`
	Links          []schema.TraceLink          `json:"links,omitempty"`
	Sections       []report.Section            `json:"sections,omitempty"`
	ReportCanvases []schema.Model              `json:"reportCanvases,omitempty"`
	TableReuse     []schema.TableReuseItem     `json:"tableReuse,omitempty"`
	Objects        []schema.Object             `json:"objects,omitempty"`
	MeasureIDs     []string                    `json:"measureIDs,omitempty"`
	Dimensions     []schema.Reference          `json:"dimensions,omitempty"`
	CubeQueries    []schema.WarehouseCubeQuery `json:"cubeQueries,omitempty"`
	DBMS           *schema.DBMS                `json:"dbms,omitempty"`
	Affected       *int64                      `json:"affected,omitempty"`
	Data           []byte                      `json:"data,omitempty"`
	Sheets         []workbook.Sheet            `json:"sheets,omitempty"`
	Warnings       []string                    `json:"warnings,omitempty"`
	Script         *scriptResponse             `json:"script,omitempty"`
}

type scriptResponse struct {
	vbscript.Result
	Failure string `json:"failure,omitempty"`
}

//export SSPerform
func SSPerform(input *C.char) *C.char {
	var job request
	var result response
	if e := json.Unmarshal([]byte(C.GoString(input)), &job); e != nil {
		result.Error = fmt.Sprintf("建模请求无效：%v", e)
	} else {
		result = perform(job)
	}
	data, err := json.Marshal(result)
	if err != nil {
		return C.CString(`{"error":"建模结果无法编码"}`)
	}
	return C.CString(string(data))
}

func perform(req request) response {
	var result response
	var model schema.Model
	var err error
	switch req.Command {
	case "openGlossary":
		result.Glossary = &schema.Glossary{}
		*result.Glossary, err = modelio.OpenGlossary(req.Path)
	case "suggestTerms":
		if req.Glossary == nil {
			err = fmt.Errorf("请先载入术语表")
		} else {
			result.Terms, err = req.Glossary.Suggest(req.Value)
		}
	case "setGlossary", "glossaryFromModel":
		model, err = schema.Decode(req.Model)
		if err == nil {
			if req.Command == "glossaryFromModel" {
				glossary := modelio.GlossaryFromModel(model)
				result.Glossary = &glossary
				model = schema.Model{}
			} else if req.Glossary == nil || len(req.Glossary.Terms) == 0 {
				model.Glossary = nil
			} else if err = req.Glossary.Check(); err == nil {
				model.Glossary = req.Glossary
			}
		}
	case "repository":
		var snapshot *schema.Model
		if len(req.Model) != 0 {
			parsed, decodeErr := schema.Decode(req.Model)
			if decodeErr != nil {
				err = decodeErr
				break
			}
			snapshot = &parsed
		}
		var repoResult repository.Result
		if req.Connection.Endpoint != "" {
			repoResult, err = repository.Remote(context.Background(), req.Connection, req.Repository, snapshot)
		} else {
			person, userErr := user.Current()
			if userErr != nil {
				err = userErr
				break
			}
			repoResult, err = repository.Run(req.Repository, snapshot, person.Username)
		}
		if err == nil {
			result.Repository = &repoResult
		}
	case "diagramSVG":
		var canvas schema.Model
		if err = json.Unmarshal(req.Canvas, &canvas); err == nil {
			result.Text, err = report.DiagramSVG(canvas)
		}
	case "openWorkbook":
		var book workbook.Workbook
		book, err = workbook.Open(req.Path)
		if err == nil {
			for _, sheet := range book.Sheets {
				sheet.Rows = sheet.Rows[:min(10, len(sheet.Rows))]
				result.Sheets = append(result.Sheets, sheet)
			}
		}
	case "saveReportTemplate":
		t := report.Template{Version: 1, Mode: req.Value, Options: req.Report}
		result.Data, err = t.Encode()
	case "openReportTemplate":
		t, templateErr := report.OpenTemplate(req.Path)
		err = templateErr
		result.ReportTemplate = &t
	case "importWorkbook":
		model, err = schema.Decode(req.Model)
		if err != nil {
			break
		}
		var book workbook.Workbook
		book, err = workbook.Open(req.Path)
		if err == nil {
			index := req.WorkbookMapping.Sheet
			if index < 0 || index >= len(book.Sheets) {
				err = fmt.Errorf("找不到所选工作表")
			} else {
				model, err = modelio.ImportWorkbook(model, book.Sheets[index], req.WorkbookMapping)
			}
		}
	case "analysisObjects", "trace", "impactModel", "matrix", "listReport", "modelReport", "exportReport", "tableReuse":
		return analyze(req)
	case "querySQLite":
		result.Query = &sqlmodel.QueryResult{}
		*result.Query, err = sqlmodel.QuerySQLite(req.Path, req.Value)
	case "reverseJDBC":
		model, err = jdbc.Reverse(req.JDBC)
	case "queryJDBC":
		result.Query = &sqlmodel.QueryResult{}
		*result.Query, err = jdbc.Query(req.JDBC, req.Value)
	case "exportCubeData":
		result.Data, err = jdbc.ExportCubeData(req.JDBC, req.Value, req.WarehouseData)
	case "exportCubeFile":
		var path string
		path, err = jdbc.ExportCubeFile(req.JDBC, req.Value, req.Path, req.CubeFileName, req.CubeExtension, req.WarehouseData)
		if err == nil {
			result.Paths = []string{path}
		}
	case "executeJDBC":
		result.Affected = new(int64)
		*result.Affected, err = jdbc.Execute(req.JDBC, req.Value)
	case "applySQLite":
		err = sqlmodel.ApplySQLite(req.Path, req.Value, req.Create)
	case "applyMigration":
		err = sqlmodel.ApplySQLiteMigration(req.Path, req.Migration)
	case "open":
		model, err = modelio.Open(req.Path)
	case "openXMLDefinition":
		var models []schema.Model
		models, err = xmlmodel.OpenSet(req.Path)
		if err == nil {
			model, result.RelatedModels = models[0], models[1:]
		}
	case "openBPMN":
		model, err = bpmn.Open(req.Path)
	case "openBPEL":
		model, err = bpel.Open(req.Path)
	case "openVisio":
		model, err = visio.Open(req.Path, req.Value)
	case "openERwin":
		var models []schema.Model
		models, err = erwin.Open(req.Path, req.ERwin)
		if err == nil {
			model, result.RelatedModels = models[0], models[1:]
		}
	case "batchERwin":
		result.Paths, result.Warnings, err = erwin.Batch(req.Paths, req.Path, req.ERwin)
	case "openXMI":
		model, err = uml.Open(req.Path)
	case "reverseJava":
		var current *schema.Model
		if len(req.Model) != 0 {
			parsed, decodeErr := schema.Decode(req.Model)
			if decodeErr != nil {
				err = decodeErr
				break
			}
			current = &parsed
		}
		model, err = javamodel.Reverse(req.Path, req.Value, current)
	case "syncJava":
		var current *schema.Model
		if len(req.Model) != 0 {
			parsed, decodeErr := schema.Decode(req.Model)
			if decodeErr != nil {
				err = decodeErr
				break
			}
			current = &parsed
		}
		model, err = javamodel.Sync(req.Path, req.Value, current)
	case "generateEclipse":
		source, decodeErr := schema.Decode(req.Model)
		if decodeErr != nil {
			err = decodeErr
			break
		}
		result.Warnings, err = javamodel.Generate(source, req.Path)
	case "importWorkItems":
		var current *schema.Model
		if len(req.Model) != 0 {
			parsed, decodeErr := schema.Decode(req.Model)
			if decodeErr != nil {
				err = decodeErr
				break
			}
			current = &parsed
		}
		var mapping workitems.FieldMapping
		mapping, err = workitems.ParseMapping(req.WorkItemMapping)
		if err == nil {
			var ids []int
			ids, err = workitems.ParseIDs(req.Value)
			if err == nil {
				model, err = workitems.ImportWithMapping(context.Background(), req.WorkItems, ids, current, mapping)
			}
		}
	case "updateWorkItem":
		var source schema.Model
		source, err = schema.Decode(req.Model)
		if err == nil {
			var mapping workitems.FieldMapping
			mapping, err = workitems.ParseMapping(req.WorkItemMapping)
			if err == nil {
				model, err = workitems.PushWithMapping(context.Background(), req.WorkItems, source, req.ID, mapping)
			}
		}
	case "createWorkItem":
		var source schema.Model
		source, err = schema.Decode(req.Model)
		if err == nil {
			var mapping workitems.FieldMapping
			mapping, err = workitems.ParseMapping(req.WorkItemMapping)
			if err == nil {
				model, err = workitems.Create(context.Background(), req.WorkItems, source, req.ID, req.Dialect, mapping)
			}
		}
	case "openWord":
		model, err = wordrqm.Open(req.Path, req.Value)
	case "openDBMS":
		result.DBMS, err = pdm.OpenDBMS(req.Path)
	case "openAnalysisRules":
		var rules schema.AnalysisRules
		rules, err = pdm.OpenAnalysisRules(req.Path)
		if err == nil {
			result.RuleName, result.RuleFamily, result.RuleActions = rules.Name, rules.Family, rules.Actions()
		}
	case "reverseReplicationSQL":
		model, err = dmm.ReverseReplicationServerFile(req.Path)
	case "new":
		if req.Value == "" || req.Value == "pdm" {
			model = schema.New("未命名模型", "postgres")
		} else if req.Value == "xsm" {
			model, err = xmlmodel.New("", req.Dialect)
		} else {
			model, err = schema.NewGraph("", req.Value)
		}
	case "demo":
		model = schema.Demo()
	case "pdm":
		model, err = pdm.FromFile(req.Path)
	case "importSQL":
		model, err = sqlmodel.FromSQLWithDialect(req.Path, req.Dialect)
	case "sqlite":
		model, err = sqlmodel.FromSQLite(req.Path)
	case "decode":
		model, err = schema.Decode([]byte(req.Value))
	case "runVBScript":
		model, err = schema.Decode(req.Model)
		if err != nil {
			break
		}
		next, report, runError := vbscript.Run(model, req.Value)
		result.Script = &scriptResponse{Result: report}
		if runError != nil {
			result.Script.Failure = runError.Error()
			return result
		}
		model = next
	case "edit", "sql", "sqlObjects", "testData", "estimateSize", "statisticsSQLite", "validate", "exportPDM", "exportBPMN", "exportBPEL", "exportXMI", "exportSIMUL8", "exportXMLDefinition", "exportWord", "syncWord", "exportReplicationSQL", "validateReplication", "compare", "merge", "migration", "graphCanvas", "generateModel", "createPDMMapping", "convertMappingsToETL", "useDBMS", "editDBMS",
		"warehouseCanvas", "warehouseCandidates", "warehouseCubeQueries", "prepareModelUpdate", "prepareXMLUpdate", "mergeXMLUpdate":
		model, err = schema.Decode(req.Model)
		if err != nil {
			break
		}
		switch req.Command {
		case "createPDMMapping":
			if len(req.Models) != 1 {
				err = fmt.Errorf("请选择一个源物理数据模型")
				break
			}
			var source schema.Model
			source, err = schema.Decode(req.Models[0])
			if err == nil {
				model, err = pdm.CreateTableMapping(source, model, req.PDMMapping)
			}
		case "convertMappingsToETL":
			if len(req.Models) == 0 {
				err = fmt.Errorf("请选择至少一个源物理数据模型")
				break
			}
			sources := make([]schema.Model, 0, len(req.Models))
			for _, data := range req.Models {
				var source schema.Model
				source, err = schema.Decode(data)
				if err != nil {
					break
				}
				sources = append(sources, source)
			}
			if err == nil {
				model, err = dmm.ConvertMappingsToETL(sources, model, req.MappingETL)
			}
		case "useDBMS":
			model.DBMS, err = pdm.OpenDBMS(req.Path)
			if err == nil {
				if model.Graph != nil {
					err = fmt.Errorf("XDB 定义用于物理数据模型")
					break
				}
				model.Dialect = model.DBMS.Dialect
			}
		case "editDBMS":
			if model.DBMS == nil {
				err = fmt.Errorf("请选择一个 XDB 定义")
				break
			}
			item, exists := model.DBMS.Items[req.ID]
			if !exists {
				err = fmt.Errorf("找不到 XDB 条目 %q", req.ID)
				break
			}
			item.Value = req.Value
			model.DBMS.Items[req.ID] = item
		case "generateModel":
			model, err = schema.GenerateDataModel(model, req.Generation)
		case "prepareModelUpdate":
			if len(req.Models) != 1 {
				err = fmt.Errorf("请选择一个源模型")
				break
			}
			var source schema.Model
			source, err = schema.Decode(req.Models[0])
			if err == nil {
				var updated schema.Model
				updated, result.Changes, err = schema.PrepareGeneratedModelUpdate(model, source, req.Generation)
				if err == nil {
					result.Other = &updated
				}
			}
		case "prepareXMLUpdate":
			var imports []schema.Model
			imports, err = xmlmodel.OpenSet(req.Path)
			if err == nil {
				var candidate schema.Model
				candidate, err = xmlmodel.PrepareUpdate(model, imports[0])
				if err == nil {
					result.Changes, err = schema.CompareModels(model, candidate)
					result.Other, result.RelatedModels, result.Warnings = &candidate, imports[1:], imports[0].Source.Warnings
				}
			}
		case "mergeXMLUpdate":
			var candidate schema.Model
			candidate, err = schema.Decode([]byte(req.Value))
			if err == nil {
				model, err = xmlmodel.MergeUpdate(model, candidate, req.ChangeIDs)
			}
		case "warehouseCandidates":
			result.MeasureIDs, result.Dimensions, err = model.WarehouseCandidates(req.ID)
		case "warehouseCanvas":
			var canvas schema.Model
			canvas, err = model.WarehouseCanvas(req.ID)
			result.Canvas = &canvas
		case "warehouseCubeQueries":
			result.CubeQueries, err = model.WarehouseCubeQueries(req.ID)
		case "graphCanvas":
			if model.Graph == nil {
				err = fmt.Errorf("请选择图形模型")
				break
			}
			canvas := model.Graph.Canvas(req.ID)
			result.Canvas = &canvas
			result.DefaultDiagram = model.Graph.DefaultDiagram()
			for _, object := range model.Graph.Objects {
				if object.IsDiagram() {
					result.Diagrams = append(result.Diagrams, object)
				}
			}
		case "edit":
			err = model.Apply(req.Edit)
			if err == nil && req.Edit.Operation == "view" {
				sqlmodel.SyncViewDependencies(&model)
			}
		case "sql":
			result.Text, err = sqlmodel.Generate(model, strings.TrimSpace(req.Dialect), req.Options)
		case "testData":
			var data sqlmodel.DataPreview
			data, err = sqlmodel.GenerateTestData(model, req.Dialect, req.DataOptions)
			result.DataPreview = &data
		case "estimateSize":
			result.Table, err = estimateSizeTable(model, req.DataOptions)
		case "statisticsSQLite":
			model, err = sqlmodel.SQLiteStatistics(req.Path, model, req.ID)
			if err == nil {
				result.Table = statisticsTable(model, req.ID)
			}
		case "sqlObjects":
			result.Objects = sqlmodel.SQLObjects(model)
		case "exportPDM":
			if model.Graph == nil {
				result.Text, err = pdm.Write(model)
			} else {
				result.Text, err = pdm.WriteGraph(model)
			}
		case "exportBPMN":
			result.Text, err = bpmn.Write(model)
		case "exportBPEL":
			result.Text, err = bpel.Write(model)
		case "exportXMI":
			result.Text, result.Warnings, err = uml.Write(model)
		case "exportSIMUL8":
			result.Text, result.Warnings, err = simul8.Write(model, req.ID)
		case "exportXMLDefinition":
			result.Text, err = xmlmodel.Write(model, req.Value)
		case "exportWord":
			result.Data, err = wordrqm.Write(model, req.Value)
		case "exportReplicationSQL":
			result.Text, err = dmm.GenerateReplicationScript(model, req.Replication)
		case "syncWord":
			model, err = wordrqm.Sync(model, req.Path, req.Value)
		case "validate":
			result.Issues = model.Validate()
		case "validateReplication":
			result.Issues = append(model.Validate(), dmm.ValidateReplicationModel(model)...)
		case "compare", "merge", "migration":
			if req.Command == "migration" && req.Create {
				result.Plan = &sqlmodel.Migration{}
				*result.Plan, err = sqlmodel.PlanSQLiteFile(req.Path, model)
				break
			}
			var incoming schema.Model
			if req.Value != "" {
				incoming, err = schema.Decode([]byte(req.Value))
			} else {
				incoming, err = modelio.Open(req.Path)
			}
			if err != nil {
				break
			}
			switch req.Command {
			case "compare":
				result.Changes, err = schema.CompareModelsWithOptions(model, incoming, req.Compare)
				result.Other = &incoming
			case "merge":
				model, err = schema.MergeModels(model, incoming, req.ChangeIDs)
			case "migration":
				result.Plan = &sqlmodel.Migration{}
				*result.Plan, err = sqlmodel.PlanSQLite(incoming, model)
			}
		}
	default:
		err = fmt.Errorf("未知的建模命令")
	}
	if err != nil {
		return response{Error: err.Error()}
	}
	if model.Version != 0 {
		switch req.Command {
		case "sql", "sqlObjects", "testData", "estimateSize", "validate", "exportPDM", "exportBPMN", "exportBPEL", "exportXMI", "exportSIMUL8", "exportXMLDefinition", "exportWord", "compare", "migration", "graphCanvas", "warehouseCanvas", "warehouseCandidates", "warehouseCubeQueries", "prepareModelUpdate", "prepareXMLUpdate":
		default:
			result.Model = &model
		}
	}
	return result
}

func analyze(req request) (result response) {
	var err error
	defer func() {
		if err != nil {
			result = response{Error: err.Error()}
		}
	}()
	if req.Command == "exportReport" {
		if strings.EqualFold(req.Report.Format, "xlsx") {
			result.Data, err = workbook.Write(req.Title, req.Table.Headers, req.Table.Rows)
		} else {
			result.Text, err = report.Render(req.Title, req.Table, req.Report.Format)
		}
		return
	}
	models := make([]schema.Model, 0, len(req.Models))
	seen := map[string]bool{}
	for _, data := range req.Models {
		var model schema.Model
		model, err = schema.Decode(data)
		if err != nil {
			return
		}
		if seen[model.DocumentID] {
			err = fmt.Errorf("有多个窗口打开了同一个模型，请关闭重复的窗口")
			return
		}
		seen[model.DocumentID] = true
		models = append(models, model)
	}
	switch req.Command {
	case "tableReuse":
		if len(models) == 0 || models[0].Graph != nil {
			err = fmt.Errorf("请选择当前物理模型")
			return
		}
		model := models[0]
		if req.TableReuse.Operation != "" {
			model, err = model.ReuseTable(models, req.TableReuse)
			if err != nil {
				return
			}
			result.Model = &model
			models[0] = model
		}
		result.TableReuse = model.TableReuseItems(models)
	case "analysisObjects", "trace", "impactModel", "matrix":
		impact := schema.ImpactOptions{Start: req.Location, Direction: req.Direction, Kinds: req.Kinds, Depth: req.Depth}
		var graph schema.DependencyGraph
		var rules schema.AnalysisRules
		action := ""
		if req.RulePath != "" && (req.Command == "trace" || req.Command == "impactModel") {
			rules, err = pdm.OpenAnalysisRules(req.RulePath)
			if err == nil {
				graph, impact, action, err = schema.RuleDependencies(models, rules, impact, req.RuleAction)
			}
			if err != nil {
				return
			}
		} else {
			graph = schema.Dependencies(models)
		}
		switch req.Command {
		case "analysisObjects":
			result.Nodes, result.Kinds = graph.Objects(), graph.Kinds()
			if len(models) > 0 {
				result.Links = models[0].Traces
			}
		case "trace":
			result.Nodes, err = graph.Analyze(impact)
			table := report.TraceTable(result.Nodes)
			if action != "" {
				table = report.RuleTraceTable(result.Nodes, graph, impact.Direction)
			}
			result.Table = &table
		case "impactModel":
			var model schema.Model
			model, err = graph.ImpactModel(req.Title, impact)
			if err == nil && action != "" {
				root := model.Graph.Object(model.Graph.RootID)
				root.Attributes["AnalysisRuleSet"] = rules.Name
				root.Attributes["AnalysisAction"] = action
			}
			result.Model = &model
		case "matrix":
			if !seen[req.From] || !seen[req.To] {
				err = fmt.Errorf("请选择已打开的源模型及目标模型")
				return
			}
			table, matrixErr := report.Matrix(graph, req.From, req.To, req.Value, req.Report.Filter)
			result.Table, err = &table, matrixErr
		}
	case "listReport":
		table := report.Objects(models, req.Report)
		result.Table = &table
	case "modelReport":
		result.Sections, err = report.ModelSections(models, req.Report)
		if err != nil {
			return
		}
		if req.ReportCanvases {
			for _, section := range result.Sections {
				for _, figure := range section.Figures {
					if figure.Canvas.Version != 0 || figure.Canvas.Graph != nil || len(figure.Canvas.Tables) > 0 || len(figure.Canvas.References) > 0 {
						result.ReportCanvases = append(result.ReportCanvases, figure.Canvas)
					}
				}
			}
		} else if req.Report.Format != "" {
			result.Text, err = report.RenderModel(req.Title, result.Sections, req.Report.Format, req.ReportImages...)
		}
	}
	return
}

func main() {}
