package visio

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type importMode struct {
	kind        string
	target      string
	diagram     string
	collection  string
	link        string
	links       string
	languageID  string
	languageKey string
}

var modes = map[string]importMode{
	"flowchart":    {"bpm", "Analysis", "BusinessProcessDiagram", "BusinessProcessDiagrams", "Flow", "Flows", "193F9613-15E0-4E37-AA33-D39340D3D3FF", "Analysis"},
	"dataflow":     {"bpm", "Data Flow Diagram", "BusinessProcessDiagram", "BusinessProcessDiagrams", "Flow", "Flows", "B45F50B7-1927-406E-A25B-E8AFB1C13854", "DFD"},
	"organization": {"eam", "", "OrganizationChartDiagram", "OrganizationChartDiagrams", "HierarchyLink", "HierarchyLinks", "", ""},
}

func importDrawing(draw drawing, name, format, modeName string) (schema.Model, error) {
	if len(draw.Pages) == 0 || len(draw.Pages) > maxPages {
		return schema.Model{}, fmt.Errorf("Visio 文档缺少页面或页数超出范围")
	}
	if modeName == "" {
		modeName = detectMode(draw)
	}
	mode, ok := modes[modeName]
	if !ok {
		return schema.Model{}, fmt.Errorf("未知的 Visio 图形模板 %q", modeName)
	}
	m, err := schema.NewGraph(name, mode.kind)
	if err != nil {
		return schema.Model{}, err
	}
	g := m.Graph
	m.Source.Format, m.Source.Target = "Microsoft Visio "+format, mode.target
	g.Target = mode.target
	first := g.DefaultDiagram()
	g.Objects = g.Objects[:1]
	if mode.languageID != "" {
		id := appendObject(g, g.RootID, "", "Shortcut", "ProcessLanguage", mode.target, mode.languageKey)
		o := g.Object(id)
		classID := "7141CE88-2107-423A-A5D4-23B73A90B769"
		o.Attributes["TargetID"], o.Attributes["TargetClassID"], o.Attributes["GenerationType"] = mode.languageID, classID, "0"
		targetID := appendObject(g, g.RootID, "", "TargetModel", "TargetModels", mode.target, mode.languageKey)
		target := g.Object(targetID)
		target.Attributes["TargetModelID"], target.Attributes["TargetModelClassID"] = mode.languageID, classID
		target.References = map[string][]schema.ObjectReference{"SessionShortcuts": {{ID: id, Class: "Shortcut"}}}
	}
	masterNames := map[string]string{}
	for _, master := range draw.Masters {
		masterNames[master.ID] = firstValue(master.NameU, master.Name)
	}
	hasDiagram := false
	for _, p := range draw.Pages {
		if p.Back == "1" || strings.EqualFold(p.Back, "true") {
			continue
		}
		index := pageImporter{
			model: &m, mode: mode, modeName: modeName, masters: masterNames, ids: map[string]string{}, classes: map[string]string{},
			connectors: map[string]endpoints{}, wireNames: map[string]string{}, wireProperties: map[string]string{},
			seen: map[string]bool{}, symbols: map[string]schema.ObjectReference{},
		}
		pageName := firstValue(p.Name, p.NameU, "Page "+p.ID)
		diagramID := ""
		if !hasDiagram {
			diagramID = first
		}
		index.diagram = appendObject(g, g.RootID, diagramID, mode.diagram, mode.collection, pageName, "Page_"+p.ID)
		if diagramID != "" {
			hasDiagram = true
			m.Diagram = pageName
			g.Objects[0].References["DefaultDiagram"] = []schema.ObjectReference{{ID: first, Class: mode.diagram}}
		}
		index.pageHeight = valueOf(p.Sheet.Cells, "PageHeight", p.Sheet.Height)
		if index.pageHeight <= 0 {
			index.pageHeight = 11
		}
		for _, link := range p.Content.Connects {
			w := index.connectors[link.From]
			switch {
			case strings.HasPrefix(strings.ToLower(link.FromCell), "begin"), link.FromPart == "9":
				w.from = link.To
			case strings.HasPrefix(strings.ToLower(link.FromCell), "end"), link.FromPart == "12":
				w.to = link.To
			default:
				continue
			}
			index.connectors[link.From] = w
		}
		if err := index.shapes(p.Content.Shapes, 0, 0, "", 0); err != nil {
			return schema.Model{}, fmt.Errorf("Visio 页 %s：%w", pageName, err)
		}
		unresolved := index.addWires()
		if unresolved > 0 {
			m.Source.Warnings = append(m.Source.Warnings, fmt.Sprintf("%s 含 %d 条未连接两端的连线", pageName, unresolved))
		}
	}
	if !hasDiagram {
		return schema.Model{}, fmt.Errorf("Visio 文档缺少可导入的前景页面")
	}
	return m, m.CheckShape()
}

func detectMode(draw drawing) string {
	for _, s := range draw.Masters {
		name := shapeLabel(firstValue(s.NameU, s.Name))
		switch {
		case slices.Contains([]string{"executive", "manager", "position", "assistant", "org chart", "organization chart"}, name):
			return "organization"
		case slices.Contains([]string{"data store", "external entity", "data flow"}, name):
			return "dataflow"
		}
	}
	return "flowchart"
}

func appendObject(g *schema.Graph, parent, id, class, collection, name, code string) string {
	if id == "" {
		id = schema.NewID()
	}
	g.Objects = append(g.Objects, schema.Object{ID: id, ParentID: parent, Class: class, Collection: collection,
		Attributes: map[string]string{"Name": name, "Code": code, "ObjectID": strings.ToUpper(id)}})
	return id
}

type endpoints struct{ from, to string }

type pageImporter struct {
	model          *schema.Model
	diagram        string
	mode           importMode
	modeName       string
	pageHeight     float64
	masters        map[string]string
	connectors     map[string]endpoints
	wireNames      map[string]string
	wireProperties map[string]string
	ids            map[string]string
	classes        map[string]string
	seen           map[string]bool
	symbols        map[string]schema.ObjectReference
}

func (p *pageImporter) shapes(shapes []shape, baseX, baseY float64, container string, depth int) error {
	for _, s := range shapes {
		if depth >= 24 || len(p.model.Graph.Objects) >= 95000 {
			return fmt.Errorf("图形数量或组层级超出范围")
		}
		if s.ID == "" || p.seen[s.ID] {
			return fmt.Errorf("图形标识 %q 为空或重复", s.ID)
		}
		p.seen[s.ID] = true
		masterName := p.masters[s.Master]
		label := shapeLabel(firstValue(masterName, s.NameU, s.Name))
		properties := shapeProperties(s)
		_, connected := p.connectors[s.ID]
		if connected || strings.Contains(label, "connector") || label == "data flow" || label == "dynamic connector" {
			p.wireNames[s.ID], p.wireProperties[s.ID] = string(s.Text), properties
			if !connected {
				p.connectors[s.ID] = endpoints{}
			}
			continue
		}
		t := shapePosition(s)
		x, y := baseX+t.PinX-t.LocPinX, baseY+t.PinY-t.LocPinY
		class, collection := objectClass(label, p.modeName)
		nextContainer := container
		if s.Type != "Group" || class != "Process" || s.Text != "" || masterName != "" && len(s.Children) == 0 {
			name := firstValue(string(s.Text), s.Name, masterName, s.NameU, "Shape "+s.ID)
			g := p.model.Graph
			id := appendObject(g, g.RootID, "", class, collection, name, "Shape_"+s.ID)
			o := &g.Objects[len(g.Objects)-1]
			o.Attributes["Stereotype"], o.Attributes["Visio.Master"] = label, masterName
			if properties != "" {
				o.Attributes["Visio.Properties"] = properties
			}
			if container != "" {
				o.References = map[string][]schema.ObjectReference{"Container": {{ID: container, Class: "OrganizationUnit"}}}
			}
			if class == "OrganizationUnit" && p.modeName == "flowchart" {
				nextContainer = id
			}
			p.ids[s.ID], p.classes[s.ID] = id, class
			symbol := symbolClass(class)
			symbolID := appendObject(g, p.diagram, "", symbol, "Symbols", "", "")
			obj := &g.Objects[len(g.Objects)-1]
			if s.XForm == nil && math.IsNaN(valueOf(s.Cells, "PinX", math.NaN())) {
				n := len(p.ids) - 1
				x, y = float64(n%4)*3.5, p.pageHeight-float64(n/4)*2-1
			}
			obj.Attributes["Rect"] = visioRect(x, p.pageHeight-y-t.Height, t.Width, t.Height)
			obj.References = map[string][]schema.ObjectReference{"Object": {{ID: id, Class: class}}}
			p.symbols[s.ID] = schema.ObjectReference{ID: symbolID, Class: symbol}
		}
		if err := p.shapes(s.Children, baseX+t.PinX-t.LocPinX, baseY+t.PinY-t.LocPinY, nextContainer, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (p *pageImporter) addWires() int {
	unresolved := 0
	wireIDs := make([]string, 0, len(p.connectors))
	for id := range p.connectors {
		wireIDs = append(wireIDs, id)
	}
	slices.Sort(wireIDs)
	g := p.model.Graph
	for _, id := range wireIDs {
		link := p.connectors[id]
		if p.ids[link.from] == "" || p.ids[link.to] == "" {
			unresolved++
			continue
		}
		appendObject(g, g.RootID, "", p.mode.link, p.mode.links, p.wireNames[id], "Connection_"+id)
		o := &g.Objects[len(g.Objects)-1]
		linkID := o.ID
		o.References = map[string][]schema.ObjectReference{
			"Object1": {{ID: p.ids[link.from], Class: p.classes[link.from]}},
			"Object2": {{ID: p.ids[link.to], Class: p.classes[link.to]}},
		}
		if properties := p.wireProperties[id]; properties != "" {
			o.Attributes["Visio.Properties"] = properties
		}
		appendObject(g, p.diagram, "", p.mode.link+"Symbol", "Symbols", "", "")
		symbol := &g.Objects[len(g.Objects)-1]
		symbol.References = map[string][]schema.ObjectReference{
			"Object":       {{ID: linkID, Class: p.mode.link}},
			"SourceSymbol": {p.symbols[link.from]}, "DestinationSymbol": {p.symbols[link.to]},
		}
	}
	return unresolved
}

func shapeLabel(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	if last := strings.LastIndexByte(lower, '.'); last > 0 {
		if _, err := strconv.Atoi(lower[last+1:]); err == nil {
			return lower[:last]
		}
	}
	return lower
}

func objectClass(label, mode string) (string, string) {
	if mode == "organization" {
		switch label {
		case "person", "position", "manager", "executive", "assistant", "staff", "consultant":
			return "Person", "People"
		default:
			return "OrganizationUnit", "OrganizationUnits"
		}
	}
	switch label {
	case "decision", "gateway":
		return "Decision", "ProcessDecisions"
	case "end", "stop":
		return "ProcessEnd", "ProcessEnds"
	case "start", "terminator", "start/end":
		return "ProcessStart", "ProcessStarts"
	case "swimlane", "functional band", "external entity", "external interactor":
		return "OrganizationUnit", "OrganizationUnits"
	case "data store", "database", "stored data":
		return "Resource", "Resources"
	default:
		return "Process", "Processes"
	}
}

func symbolClass(class string) string {
	switch class {
	case "ProcessStart":
		return "StartSymbol"
	case "ProcessEnd":
		return "EndSymbol"
	default:
		return class + "Symbol"
	}
}

func shapePosition(s shape) transform {
	if s.XForm != nil {
		return *s.XForm
	}
	width, height := valueOf(s.Cells, "Width", 2.6), valueOf(s.Cells, "Height", .8)
	return transform{
		PinX: valueOf(s.Cells, "PinX", 0), PinY: valueOf(s.Cells, "PinY", 0),
		LocPinX: valueOf(s.Cells, "LocPinX", width/2), LocPinY: valueOf(s.Cells, "LocPinY", height/2),
		Width: width, Height: height,
	}
}

func valueOf(cells []cell, key string, fallback float64) float64 {
	for _, cell := range cells {
		if cell.Name == key {
			v, err := strconv.ParseFloat(cell.Value, 64)
			if err == nil && !math.IsInf(v, 0) && !math.IsNaN(v) && math.Abs(v) < 10000 {
				return v
			}
		}
	}
	return fallback
}

func visioRect(x, y, width, height float64) string {
	const units = 50 * 96
	left, top := x*units, y*units
	return fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", left, top, left+max(width*units, schema.CardWidth*50), top+max(height*units, 124*50))
}

func firstValue(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func shapeProperties(s shape) string {
	properties := map[string]string{}
	for _, property := range s.Properties {
		if name := firstValue(property.Label, property.Name); name != "" {
			properties[name] = property.Value
		}
	}
	for _, section := range s.Sections {
		if section.Name != "Property" {
			continue
		}
		for _, row := range section.Rows {
			name, value := row.Name, ""
			for _, cell := range row.Cells {
				switch cell.Name {
				case "Label":
					name = firstValue(cell.Value, name)
				case "Value":
					value = cell.Value
				}
			}
			if name != "" {
				properties[name] = value
			}
		}
	}
	if len(properties) == 0 {
		return ""
	}
	data, _ := json.Marshal(properties)
	return string(data)
}
