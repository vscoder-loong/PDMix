package simul8

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const prefix = "SIMUL8."

type definition struct {
	class, collection, simType, bpmType string
}

var kinds = []definition{
	{"ProcessStart", "ProcessStarts", "Work Entry Point", "BPMTYPE_START"},
	{"ProcessEnd", "ProcessEnds", "Work Complete", "BPMTYPE_END"},
	{"Process", "Processes", "Work Center", "BPMTYPE_PROCESS"},
	{"Process", "Processes", "Storage Area", ""},
	{"Decision", "Decisions", "Work Center", "BPMTYPE_DECISION"},
	{"Synchronization", "Synchronizations", "Work Center", "BPMTYPE_SYNCHRO"},
	{"Resource", "Resources", "Resource", "BPMTYPE_RESOURCE"},
}

func toModel(doc exchange, name string) (schema.Model, error) {
	diagramName := name
	if doc.Solution != nil {
		parts := strings.Split(doc.Solution.FolderPath, `\DIAG_SEP\`)
		if len(parts) > 1 {
			name, diagramName = parts[0], parts[len(parts)-1]
		}
	}
	m, err := schema.NewGraph(name, "bpm")
	if err != nil {
		return schema.Model{}, err
	}
	m.Source.Format, m.Source.Target = "SIMUL8 XS8", "Analysis"
	m.Graph.Target = "Analysis"
	g := m.Graph
	diagram := &g.Objects[1]
	if diagramName != "" {
		diagram.Attributes["Name"] = diagramName
		m.Diagram = diagramName
	}
	put(diagram.Attributes, "TimeUnitCode", doc.Parameters.Time)
	if doc.Environment != nil {
		put(diagram.Attributes, "ClockStyle", doc.Environment.Style)
	}
	put(diagram.Attributes, "SimulationRunningTime", doc.Parameters.Period)
	put(diagram.Attributes, "FinanceCurrencySymbol", doc.Currency)
	if money := doc.Parameters.Money; money != nil {
		put(diagram.Attributes, "FinanceOverheadCost", money.Cost)
		put(diagram.Attributes, "FinanceOverheadRevenue", money.Revenue)
	}
	diagramID := diagram.ID
	index := map[string]schema.Object{}
	seen := map[string]bool{}
	warnings := map[string]bool{}
	positions := map[string]*display{}
	for _, row := range doc.Objects {
		id := strings.TrimSpace(row.ID)
		if id == "" || seen[id] {
			return schema.Model{}, fmt.Errorf("XS8 对象 %q 缺少标识或标识重复", row.Name)
		}
		seen[id] = true
		obj, ok := importObject(row, g.RootID)
		if !ok {
			warnings["未转换 XS8 对象类型："+row.Type] = true
			continue
		}
		if row.WindowID != "" && row.WindowID != "1" {
			warnings["XS8 多窗口对象已汇入同一张业务流程图"] = true
		}
		for _, timing := range []*distribution{row.Operation, row.Arrival} {
			if timing != nil && timing.Referenced != "" && timing.Referenced != "0" {
				warnings["命名分布引用已保留，分布定义需在 SIMUL8 中复核"] = true
			}
		}
		index[id], positions[obj.ID] = obj, row.Display
		g.Objects = append(g.Objects, obj)
	}
	if len(index) == 0 {
		return schema.Model{}, fmt.Errorf("XS8 中没有可转换的仿真对象")
	}
	type pair struct{ source, target string }
	flows := map[pair]int{}
	appendFlow := func(from, to string, link route, input bool) {
		source, target := index[from], index[to]
		if source.ID == "" || target.ID == "" {
			warnings[fmt.Sprintf("缺少仿真路线端点 %s → %s", from, to)] = true
			return
		}
		key := pair{from, to}
		if i, ok := flows[key]; ok {
			if input {
				put(g.Objects[i].Attributes, "Required", link.Required)
				put(g.Objects[i].Attributes, "InputTransit", link.Transit)
			} else {
				warnings["重叠路线已合并："+source.Name()+" → "+target.Name()] = true
			}
			return
		}
		o := newObject("Flow", "Flows", source.Name()+" → "+target.Name(), g.RootID)
		o.References = map[string][]schema.ObjectReference{"Object1": {ref(target)}, "Object2": {ref(source)}}
		put(o.Attributes, "Percent", link.Percent)
		if input {
			put(o.Attributes, "Required", link.Required)
			put(o.Attributes, "InputTransit", link.Transit)
		} else {
			put(o.Attributes, "OutputTransit", link.Transit)
		}
		flows[key] = len(g.Objects)
		g.Objects = append(g.Objects, o)
	}
	for _, row := range doc.Objects {
		id := strings.TrimSpace(row.ID)
		if index[id].ID == "" {
			continue
		}
		for _, link := range row.Output {
			appendFlow(id, strings.TrimSpace(link.Target), link, false)
		}
	}
	for _, row := range doc.Objects {
		id := strings.TrimSpace(row.ID)
		process := index[id]
		if process.ID == "" {
			continue
		}
		for _, link := range row.Input {
			appendFlow(strings.TrimSpace(link.Target), id, link, true)
		}
		for _, entry := range row.Resources {
			res := index[strings.TrimSpace(entry.ID)]
			if res.Class != "Resource" {
				warnings["缺少资源 "+entry.ID] = true
				continue
			}
			o := newObject("ResourceFlow", "ResourceFlows", res.Name()+" → "+process.Name(), g.RootID)
			o.Attributes["ReadAccess"] = "1"
			put(o.Attributes, "ResourceMinNumber", entry.Minimum)
			put(o.Attributes, "ResourceMaxNumber", entry.Maximum)
			put(o.Attributes, "ResourceMode", entry.Mode)
			put(o.Attributes, "ResourcePurpose", entry.Purpose)
			o.References = map[string][]schema.ObjectReference{"Resource": {ref(res)}, "Process": {ref(process)}}
			g.Objects = append(g.Objects, o)
		}
	}
	if err := m.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	addSymbols(g, diagramID, positions)
	m.Source.Warnings = slices.Sorted(maps.Keys(warnings))
	m.Normalize()
	return m, m.CheckShape()
}

func newObject(class, collection, name, parent string) schema.Object {
	return schema.Object{ID: schema.NewID(), Class: class, ParentID: parent, Collection: collection,
		Attributes: map[string]string{"Name": name, "Code": name, "ObjectID": strings.ToUpper(schema.NewID())}}
}

func ref(o schema.Object) schema.ObjectReference {
	return schema.ObjectReference{Class: o.Class, ID: o.ID}
}

func put(attrs map[string]string, key, value string) {
	if value != "" {
		attrs[prefix+key] = value
	}
}

func importObject(row simObject, parent string) (schema.Object, bool) {
	code := ""
	if row.Solution != nil {
		code = row.Solution.Type
	}
	var kind definition
	for _, candidate := range kinds {
		if candidate.simType == row.Type && candidate.bpmType == code && code != "" {
			kind = candidate
			break
		}
		if candidate.simType == row.Type && kind.class == "" {
			kind = candidate
		}
	}
	if kind.class == "" || strings.Contains(code, "COMPOSITE") || strings.Contains(code, "SHORTCUT") {
		return schema.Object{}, false
	}
	if kind.bpmType == "BPMTYPE_PROCESS" && row.OutMode == "3" {
		kind = kinds[4]
	} else if kind.bpmType == "BPMTYPE_PROCESS" && row.InMode == "8" && row.Assemble == "Yes" {
		kind = kinds[5]
	}
	name := first(row.Name, row.Type+" "+row.ID)
	if row.Solution != nil && row.Solution.Alias == row.Name {
		name = first(row.Solution.Name, name)
	}
	obj := newObject(kind.class, kind.collection, name, parent)
	attrs := obj.Attributes
	attrs["Stereotype"] = row.Type
	attrs["Comment"] = row.Notes
	put(attrs, "Type", row.Type)
	put(attrs, "SourceID", strings.TrimSpace(row.ID))
	put(attrs, "Capacity", row.Capacity)
	put(attrs, "Initial", row.Initial)
	put(attrs, "MinWait", row.MinWait)
	put(attrs, "UseLimit", row.UseLimit)
	put(attrs, "Priority", row.Priority)
	put(attrs, "Release", row.Release)
	put(attrs, "RouteIn", row.InMode)
	put(attrs, "RouteOut", row.OutMode)
	put(attrs, "Assemble", row.Assemble)
	if row.Operation != nil {
		saveDistribution(attrs, "Operation", *row.Operation)
		if row.Operation.Code != "6" {
			attrs["Duration"] = row.Operation.A
		}
	}
	if row.Arrival != nil {
		saveDistribution(attrs, "Arrival", *row.Arrival)
	}
	if money := row.Money; money != nil {
		put(attrs, "CostCapital", money.Capital)
		put(attrs, "CostUnit", money.Unit)
		put(attrs, "CostTime", money.Time)
	}
	return obj, true
}

func saveDistribution(attrs map[string]string, role string, d distribution) {
	for key, value := range map[string]string{
		"Code": d.Code, "A": d.A, "B": d.B, "C": d.C, "D": d.D, "Rates": d.Rates, "Referenced": d.Referenced,
	} {
		put(attrs, role+key, value)
	}
}

func addSymbols(g *schema.Graph, diagramID string, positions map[string]*display) {
	canvas := g.Canvas(diagramID)
	symbols := map[string]schema.ObjectReference{}
	objects := map[string]schema.Object{}
	for _, o := range g.Objects {
		objects[o.ID] = o
	}
	for _, card := range canvas.Tables {
		o := objects[card.ID]
		if o.Class == "ResourceFlow" {
			continue
		}
		x, y := card.Position.X, card.Position.Y
		if bounds := positions[o.ID]; bounds != nil {
			left, xOK := number(bounds.X1)
			top, yOK := number(bounds.Y1)
			if xOK && yOK && left >= -100000 && left <= 100000 && top >= -100000 && top <= 100000 {
				x, y = left*3, top*3
			}
		}
		s := newObject(o.Class+"Symbol", "Symbols", "", diagramID)
		s.Attributes["Rect"] = fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", 50*x, 50*y, 50*(x+schema.CardWidth), 50*(y+124))
		s.References = map[string][]schema.ObjectReference{"Object": {ref(o)}}
		symbols[o.ID] = ref(s)
		g.Objects = append(g.Objects, s)
	}
	for _, o := range slices.Clone(g.Objects) {
		from, to := o.Link("Object2"), o.Link("Object1")
		if o.Class == "ResourceFlow" {
			from, to = o.Link("Resource"), o.Link("Process")
		}
		if symbols[from].ID == "" || symbols[to].ID == "" {
			continue
		}
		s := newObject(o.Class+"Symbol", "Symbols", "", diagramID)
		s.References = map[string][]schema.ObjectReference{
			"Object": {ref(o)}, "SourceSymbol": {symbols[from]}, "DestinationSymbol": {symbols[to]},
		}
		g.Objects = append(g.Objects, s)
	}
}

func nativeSettings(o schema.Object) map[string]string {
	fields := map[string]string{}
	text := o.Attributes["ExtendedAttributesText"]
	// PowerDesigner groups extended attributes under each attached extension.
	inside := false
	for _, line := range strings.Split(text, "\n") {
		info, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		parts := strings.Split(info, ",")
		if len(parts) != 3 {
			continue
		}
		if strings.HasPrefix(value, "{") {
			inside = parts[1] == "SIMUL8"
			info, value, ok = strings.Cut(value, "=")
			if !ok {
				continue
			}
			parts = strings.Split(info, ",")
		}
		if inside && len(parts) == 3 {
			length, err := strconv.Atoi(parts[2])
			if err == nil && length >= 0 && length <= len(value) {
				fields[parts[1]] = value[:length]
			}
		}
	}
	for key, value := range o.Attributes {
		if name, ok := strings.CutPrefix(key, prefix); ok {
			fields[name] = value
		}
	}
	return fields
}
