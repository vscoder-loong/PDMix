package simul8

import (
	"encoding/xml"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// Write exports a business process diagram as a SIMUL8 XS8 model.
func Write(m schema.Model, diagramID string) (string, []string, error) {
	if m.Graph == nil || m.Graph.Kind != "bpm" {
		return "", nil, fmt.Errorf("请选择业务流程模型")
	}
	if err := m.CheckShape(); err != nil {
		return "", nil, err
	}
	g := m.Graph
	if diagramID == "" {
		diagramID = g.DefaultDiagram()
	}
	diagram := g.Object(diagramID)
	if diagram == nil || diagram.Class != "BusinessProcessDiagram" {
		return "", nil, fmt.Errorf("请选择业务流程图")
	}
	objects := make(map[string]schema.Object, len(g.Objects))
	for _, o := range g.Objects {
		objects[o.ID] = o
	}
	canvas := g.Canvas(diagramID)
	settings := nativeSettings(*diagram)
	timeCode := map[string]string{"Seconds": "0", "Minutes": "1", "Hours": "2", "Days": "3"}[settings["TimeUnit"]]
	doc := exchange{
		Solution: &solution{ID: diagram.Attributes["ObjectID"], FolderPath: m.Name + `\DIAG_SEP\` + diagram.Name()},
		Parameters: parameters{Time: first(settings["TimeUnitCode"], timeCode, "0"), Period: first(settings["SimulationRunningTime"], "2400"),
			Money: &finance{Cost: first(settings["FinanceOverheadCost"], "0"), Revenue: first(settings["FinanceOverheadRevenue"], "0")}},
		Environment: &environment{Arrows: "Yes", Speed: "1", Style: "1"},
		Graphics:    &graphics{Window: window{ID: "1", Name: ""}},
		Currency:    settings["FinanceCurrencySymbol"],
	}
	if settings["TimeUnit"] == "Simple unit count from zero" {
		doc.Environment.Style = "0"
	}
	doc.Environment.Style = first(settings["ClockStyle"], doc.Environment.Style)
	warnings := map[string]bool{}
	ids := map[string]int{}
	nameCount, usedNames := map[string]int{}, map[string]bool{}
	left, top := 0.0, 0.0
	for _, card := range canvas.Tables {
		left, top = min(left, card.Position.X), min(top, card.Position.Y)
	}
	for _, card := range canvas.Tables {
		o := objects[card.ID]
		row, ok := exportObject(o)
		if !ok {
			if o.Class != "ResourceFlow" {
				warnings["未导出 BPM 对象："+o.Name()+"（"+o.Class+"）"] = true
			}
			continue
		}
		row.ID = strconv.Itoa(len(doc.Objects) + 1)
		row.WindowID = "1"
		row.Display = &display{Type: displayType(row.Type)}
		x, y := math.Round((card.Position.X-left)/3), math.Round((card.Position.Y-top)/3)
		row.Display.X1, row.Display.Y1 = decimal(x), decimal(y)
		row.Display.X2, row.Display.Y2 = decimal(x+76), decimal(y+41)
		base := row.Name
		for usedNames[strings.ToLower(row.Name)] {
			nameCount[base]++
			row.Name = fmt.Sprintf("%s_%d", base, nameCount[base])
		}
		usedNames[strings.ToLower(row.Name)] = true
		row.Solution.Alias = row.Name
		for _, d := range []*distribution{row.Operation, row.Arrival} {
			if d != nil && d.Referenced != "" && d.Referenced != "0" {
				warnings["导出包含命名分布引用，分布定义需在 SIMUL8 中配置"] = true
			}
		}
		ids[o.ID] = len(doc.Objects)
		doc.Objects = append(doc.Objects, row)
	}
	if len(doc.Objects) == 0 {
		return "", nil, fmt.Errorf("当前流程图没有可导出的仿真对象")
	}
	for _, edge := range canvas.References {
		object := objects[edge.ID]
		if object.Class != "Flow" {
			continue
		}
		from, to := edge.Parent, edge.Child
		if m.Source.Format == "PowerDesigner XML" || m.Source.Format == "SIMUL8 XS8" {
			from, to = object.Link("Object2"), object.Link("Object1")
		}
		sourceIndex, sourceOK := ids[from]
		targetIndex, targetOK := ids[to]
		if !sourceOK || !targetOK {
			warnings["未导出路线："+object.Name()] = true
			continue
		}
		a, b := &doc.Objects[sourceIndex], &doc.Objects[targetIndex]
		opts := nativeSettings(object)
		percent := opts["Percent"]
		if value, ok := number(opts["RoutingOutPercent"]); percent == "" && ok && value != 100 {
			percent = decimal(value / 100)
		}
		required := opts["Required"]
		if b.Solution.Type == "BPMTYPE_SYNCHRO" {
			required = first(required, "1")
		}
		if first(opts["InputTransit"], opts["OutputTransit"]) != "" {
			warnings["路线行程引用需在 SIMUL8 中复核"] = true
		}
		a.Output = append(a.Output, route{Target: b.ID, Percent: percent})
		b.Input = append(b.Input, route{Target: a.ID, Required: required})
		if opts["Queue"] == "true" || opts["Queue"] == "1" {
			warnings["部分 PowerDesigner 路线的内嵌队列需在 SIMUL8 中配置"] = true
		}
	}
	for i := range doc.Objects {
		row := &doc.Objects[i]
		if row.OutMode == "3" && len(row.Output) > 0 {
			sum, missing := 0.0, 0
			for _, link := range row.Output {
				if value, ok := number(link.Percent); ok {
					sum += value
				} else {
					missing++
				}
			}
			for j := range row.Output {
				if row.Output[j].Percent == "" {
					row.Output[j].Percent = decimal(max(0, 1-sum) / float64(missing))
				}
			}
			if sum > 1.000001 || (missing == 0 && math.Abs(sum-1) > .000001) {
				warnings["路线百分比合计有误："+row.Solution.Name] = true
			}
		}
	}
	for _, o := range g.Objects {
		if o.Class != "ResourceFlow" || o.Attributes["ReadAccess"] == "0" {
			continue
		}
		task, taskOK := ids[o.Link("Process")]
		res, resOK := ids[o.Link("Resource")]
		if !taskOK || !resOK || doc.Objects[res].Type != "Resource" {
			continue
		}
		opts := nativeSettings(o)
		mode := map[string]string{"RequireRelease": "0", "RequireOnly": "1", "ReleaseOnly": "2", "DisplayOnly": "3"}[opts["ResourceRequire"]]
		step := &doc.Objects[task]
		step.Resources = append(step.Resources, resource{
			ID: doc.Objects[res].ID, Position: len(step.Resources) + 1,
			Minimum: first(opts["ResourceMinNumber"], "1"), Maximum: first(opts["ResourceMaxNumber"], "1"),
			Mode: first(opts["ResourceMode"], mode, "0"), Purpose: first(opts["ResourcePurpose"], "3"),
		})
	}
	data, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return "", nil, err
	}
	return xml.Header + string(data) + "\n", slices.Sorted(maps.Keys(warnings)), nil
}

func displayType(kind string) string {
	return map[string]string{"Work Entry Point": "1", "Work Complete": "2", "Storage Area": "3", "Work Center": "4", "Resource": "5"}[kind]
}

func exportObject(o schema.Object) (simObject, bool) {
	opts := nativeSettings(o)
	class := o.Class
	switch class {
	case "Start":
		class = "ProcessStart"
	case "End":
		class = "ProcessEnd"
	}
	var kind definition
	for _, candidate := range kinds {
		if candidate.class == class && (kind.class == "" || candidate.simType == opts["Type"]) {
			kind = candidate
		}
	}
	if kind.class == "" || (o.Class == "Process" && (o.Attributes["Composite"] == "1" || o.Attributes["Process.Composite"] == "1")) {
		return simObject{}, false
	}
	row := simObject{Type: kind.simType, Name: o.Name(), Notes: o.Attributes["Comment"],
		Solution: &solution{ID: o.Attributes["ObjectID"], Type: kind.bpmType, Name: o.Name()},
		Capacity: opts["Capacity"], Initial: opts["Initial"], MinWait: opts["MinWait"], UseLimit: opts["UseLimit"],
		Priority: opts["Priority"], Release: opts["Release"], InMode: opts["RouteIn"], OutMode: opts["RouteOut"], Assemble: opts["Assemble"],
	}
	costUnit := first(opts["CostUnit"], opts["FinanceCostByUnit"], opts["FinanceCapitalCostByUnit"], opts["FinanceRevenuePerUnit"])
	if first(opts["CostCapital"], opts["FinanceCapitalCost"], costUnit, opts["CostTime"], opts["FinanceCostByTimeUnit"]) != "" {
		row.Money = &finance{Capital: first(opts["CostCapital"], opts["FinanceCapitalCost"]), Unit: costUnit, Time: first(opts["CostTime"], opts["FinanceCostByTimeUnit"])}
	}
	switch kind.simType {
	case "Work Entry Point":
		row.OutMode = first(row.OutMode, "1")
		row.Arrival = timing(opts, "Arrival", opts["InterArrivalTimeDistribution"],
			first(opts["InterArrivalTimeAverage"], "10"), opts["InterArrivalTimeStandardDeviation"],
			opts["InterArrivalTimeBoundLower"], opts["InterArrivalTimeBoundUpper"], "Exponential")
	case "Work Complete":
		row.Capacity = first(row.Capacity, opts["SimulationLimit"])
	case "Work Center":
		row.Capacity = first(row.Capacity, opts["Replicate"], "1")
		row.InMode, row.OutMode = first(row.InMode, "1"), first(row.OutMode, "1")
		if kind.class == "Decision" {
			row.OutMode = first(opts["RouteOut"], "3")
		}
		if kind.class == "Synchronization" {
			row.InMode, row.Assemble = first(opts["RouteIn"], "8"), first(row.Assemble, "Yes")
		}
		defaultKind := "Average"
		if kind.class == "Decision" || kind.class == "Synchronization" {
			defaultKind = "Fixed"
		}
		row.Operation = timing(opts, "Operation", opts["TimingDistribution"],
			first(o.Attributes["Duration"], "0"), opts["TimingStandardDeviation"],
			opts["TimingBoundLower"], opts["TimingBoundUpper"], defaultKind)
	case "Resource":
		row.Capacity = first(row.Capacity, opts["NumberAvailable"], "1")
	case "Storage Area":
		row.Capacity = first(row.Capacity, "-1")
		row.Initial = first(row.Initial, "0")
	}
	return row, true
}

func timing(opts map[string]string, role, name, a, b, lower, upper, fallback string) *distribution {
	if opts[role+"Code"] != "" {
		return &distribution{
			Code: opts[role+"Code"], A: opts[role+"A"], B: opts[role+"B"], C: opts[role+"C"], D: opts[role+"D"],
			Rates: opts[role+"Rates"], Referenced: opts[role+"Referenced"],
		}
	}
	name = first(name, fallback)
	code := map[string]string{"Average": "3", "Fixed": "2", "Normal": "3", "Uniform": "6", "Exponential": "7"}[name]
	switch name {
	case "Average":
		if mean, ok := number(a); ok {
			b = decimal(mean / 4)
		}
	case "Uniform":
		a, b = first(lower, "0"), first(upper, "0")
	case "Fixed", "Exponential":
		b = "0"
	}
	return &distribution{Code: first(code, "2"), A: a, B: first(b, "0"), C: "0", D: "0", Rates: "No", Referenced: "0"}
}
