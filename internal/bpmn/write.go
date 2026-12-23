package bpmn

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// Write serializes the editable model and preserves foreign namespaces for
// documents opened from BPMN 2.0 XML.
func Write(m schema.Model) (string, error) {
	if m.Graph == nil || m.Graph.Kind != "bpm" {
		return "", fmt.Errorf("请选择业务流程模型")
	}
	if err := m.CheckShape(); err != nil {
		return "", err
	}
	if m.Graph.Header["BPMN2"] != "1" {
		return writeNew(m)
	}
	layout := map[string]schema.Object{}
	for _, o := range m.Graph.Objects {
		if id := o.Attributes["BPMNShape"]; id != "" && o.Collection == "Symbols" {
			layout[id] = o
		}
	}
	var root *element
	byObject, byOldID := map[string]*element{}, map[string]*element{}
	externalIDs := map[string]bool{}
	for _, o := range m.Graph.Objects {
		tag := o.Attributes["BPMNTag"]
		if tag == "" && newTag(o) == "" {
			continue
		}
		e := &element{Tag: tag, NS: o.Attributes["BPMNNamespace"], Text: o.Attributes["BPMNText"], Tail: o.Attributes["BPMNTail"]}
		if tag == "" {
			e.Tag, e.NS = "ssbpmn:"+newTag(o), bpmnNS
		} else if err := json.Unmarshal([]byte(o.Attributes["BPMNAttributes"]), &e.Attrs); err != nil {
			return "", fmt.Errorf("对象 %s 的 BPMN XML 属性无法解析", o.Name())
		}
		if id := e.attr("id"); id != "" && (e.NS == bpmnNS || e.NS == diNS) {
			byOldID[id] = e
		}
		if tag == "" || (o.ID != m.Graph.RootID && o.Collection != details && o.Attributes["Code"] != "") {
			id := o.Attributes["Code"]
			if id == "" {
				id = objectID(o)
			}
			e.set("id", id)
		}
		if id := e.attr("id"); id != "" && (e.NS == bpmnNS || e.NS == diNS) {
			if !xmlID.MatchString(id) || externalIDs[id] {
				return "", fmt.Errorf("对象 %s 的 BPMN 标识 %q 无效或重复", o.Name(), id)
			}
			externalIDs[id] = true
		}
		if o.ID == m.Graph.RootID {
			root = e
			e.set("xmlns:ssbpmn", bpmnNS)
			e.set("name", m.Name)
		} else if o.Collection != details {
			e.set("name", o.Attributes["Name"])
		}
		byObject[o.ID] = e
	}
	if root == nil {
		return "", fmt.Errorf("BPMN 模型缺少 definitions")
	}
	for _, o := range m.Graph.Objects {
		e, parent := byObject[o.ID], byObject[o.ParentID]
		if o.ID == m.Graph.RootID || e == nil {
			continue
		}
		if parent == nil {
			return "", fmt.Errorf("BPMN 对象 %s 的父级无法导出", o.Name())
		}
		if o.Attributes["BPMNTag"] == "" && parent == root && !isDefinition(e.local()) {
			parent = chooseProcess(root, m.Graph, byObject)
		}
		parent.Nodes = append(parent.Nodes, e)
		if e.NS == bpmnNS || e.NS == diNS {
			for _, key := range []string{"sourceRef", "targetRef", "processRef", "attachedToRef", "messageRef", "default", "calledElement",
				"bpmnElement", "dataObjectRef", "dataStoreRef", "itemSubjectRef", "signalRef", "errorRef", "escalationRef"} {
				old := e.attr(key)
				if target := byOldID[localID(old)]; target != nil {
					e.set(key, setLocalID(old, target.attr("id")))
				}
			}
		}
		if e.NS == bpmnNS {
			edge := e.local() == "sequenceFlow" || e.local() == "messageFlow" || e.local() == "association"
			if edge {
				for attr, role := range map[string]string{"sourceRef": "Object1", "targetRef": "Object2"} {
					target := byObject[o.Link(role)]
					if target == nil || target.attr("id") == "" {
						return "", fmt.Errorf("BPMN 连线 %s 需要选择两个有效端点", o.Name())
					}
					e.set(attr, setLocalID(e.attr(attr), target.attr("id")))
				}
			}
			switch e.local() {
			case "incoming", "outgoing", "flowNodeRef":
				old := strings.TrimSpace(e.Text)
				if target := byOldID[localID(old)]; target != nil {
					e.Text = setLocalID(old, target.attr("id"))
				}
			}
		}
	}
	for _, o := range m.Graph.Objects {
		e := byObject[o.ID]
		if e == nil {
			continue
		}
		if placed, exists := layout[o.ID]; exists {
			if x, y, ok := position(placed.Attributes["Rect"], diagramScale); ok {
				for _, child := range e.Nodes {
					if child.NS == dcNS && child.local() == "Bounds" {
						replaceCoordinate(child, "x", x)
						replaceCoordinate(child, "y", y)
					}
				}
			}
		}
		if e.NS == bpmnNS && o.Collection != details && o.ID != m.Graph.RootID {
			setDocumentation(e, o.Attributes["Comment"])
		}
	}
	return serialize(root)
}

var rectNumber = regexp.MustCompile(`-?[0-9]+`)

func position(rect string, scale float64) (float64, float64, bool) {
	points := rectNumber.FindAllString(rect, 5)
	if len(points) != 4 {
		return 0, 0, false
	}
	x, errX := strconv.ParseFloat(points[0], 64)
	y, errY := strconv.ParseFloat(points[1], 64)
	return x / (scale * graphUnits), y / (scale * graphUnits), errX == nil && errY == nil
}

func replaceCoordinate(bounds *element, key string, value float64) {
	original, err := strconv.ParseFloat(bounds.attr(key), 64)
	if err != nil || original-value < -0.005 || original-value > 0.005 {
		bounds.set(key, strconv.FormatFloat(value, 'f', 4, 64))
	}
}

func setLocalID(original, id string) string {
	if prefix, _, ok := strings.Cut(original, ":"); ok {
		return prefix + ":" + id
	}
	return id
}

func setDocumentation(node *element, text string) {
	for _, child := range node.Nodes {
		if child.NS == bpmnNS && child.local() == "documentation" {
			if text != strings.TrimSpace(child.Text) {
				child.Text, child.Nodes = text, nil
			}
			return
		}
	}
	if text != "" {
		node.Nodes = append([]*element{{Tag: "ssbpmn:documentation", NS: bpmnNS, Text: text}}, node.Nodes...)
	}
}

func isDefinition(local string) bool {
	switch local {
	case "process", "collaboration", "message", "dataStore":
		return true
	}
	return false
}

func chooseProcess(root *element, g *schema.Graph, byObject map[string]*element) *element {
	for _, candidate := range g.Objects {
		if n := byObject[candidate.ID]; n != nil && n.NS == bpmnNS && n.local() == "process" {
			return n
		}
	}
	for _, n := range root.Nodes {
		if n.NS == bpmnNS && n.local() == "process" {
			return n
		}
	}
	n := &element{Tag: "ssbpmn:process", NS: bpmnNS, Attrs: []attribute{{"id", "SchemaStudio_Process"}}}
	root.Nodes = append(root.Nodes, n)
	return n
}

func objectID(o schema.Object) string { return "id_" + o.ID }

func newTag(o schema.Object) string {
	switch o.Class {
	case "Process":
		if strings.EqualFold(o.Attributes["Stereotype"], "Process") {
			return "process"
		}
		for kind, tag := range map[string]string{"User Task": "userTask", "Manual Task": "manualTask", "Script Task": "scriptTask",
			"Service Task": "serviceTask", "Send Task": "sendTask", "Receive Task": "receiveTask", "Business Rule Task": "businessRuleTask", "Sub-Process": "subProcess"} {
			if strings.EqualFold(o.Attributes["Stereotype"], kind) {
				return tag
			}
		}
		return "task"
	case "ProcessStart", "Start":
		return "startEvent"
	case "ProcessEnd", "End":
		return "endEvent"
	case "Decision":
		for kind, tag := range map[string]string{"Parallel Gateway": "parallelGateway", "Inclusive Gateway": "inclusiveGateway",
			"Event-Based Gateway": "eventBasedGateway", "Complex Gateway": "complexGateway"} {
			if strings.EqualFold(o.Attributes["Stereotype"], kind) {
				return tag
			}
		}
		return "exclusiveGateway"
	case "Flow":
		if strings.EqualFold(o.Attributes["Stereotype"], "Message Flow") {
			return "messageFlow"
		}
		return "sequenceFlow"
	case "MessageFlow":
		return "messageFlow"
	case "Association":
		return "association"
	case "MessageFormat":
		return "message"
	case "Collaboration":
		return "collaboration"
	}
	return ""
}

func writeNew(m schema.Model) (string, error) {
	g := m.Graph
	root := &element{Tag: "ssbpmn:definitions", NS: bpmnNS, Attrs: []attribute{
		{"xmlns:ssbpmn", bpmnNS}, {"xmlns:bpmndi", diNS}, {"xmlns:dc", dcNS}, {"xmlns:di", ddNS},
		{"id", "defs_" + m.DocumentID}, {"name", m.Name}, {"targetNamespace", "urn:schemastudio:bpmn:" + m.DocumentID},
	}}
	if g.Target != "" && g.Target != "BPMN 2.0" {
		return "", fmt.Errorf("当前业务流程模型的目标语言为 %s", g.Target)
	}
	byObject := map[string]*element{}
	for _, o := range g.Objects {
		tag := newTag(o)
		if tag == "" {
			continue
		}
		e := &element{Tag: "ssbpmn:" + tag, NS: bpmnNS}
		e.set("id", objectID(o))
		e.set("name", o.Name())
		setDocumentation(e, o.Attributes["Comment"])
		byObject[o.ID] = e
	}
	for _, o := range g.Objects {
		e := byObject[o.ID]
		if e == nil {
			continue
		}
		parent := byObject[o.ParentID]
		if isDefinition(e.local()) {
			parent = root
		} else if parent == nil || (parent.local() != "process" && parent.local() != "subProcess") {
			parent = chooseProcess(root, g, byObject)
		}
		if e.local() == "messageFlow" {
			parent = collaboration(root)
		}
		if e.local() == "sequenceFlow" || e.local() == "messageFlow" || e.local() == "association" {
			a, b := byObject[o.Link("Object1")], byObject[o.Link("Object2")]
			if a == nil || b == nil {
				return "", fmt.Errorf("连线 %s 的 BPMN 端点无法导出", o.Name())
			}
			e.set("sourceRef", a.attr("id"))
			e.set("targetRef", b.attr("id"))
		}
		parent.Nodes = append(parent.Nodes, e)
	}
	writeDiagrams(root, m, byObject)
	return serialize(root)
}

func collaboration(root *element) *element {
	for _, n := range root.Nodes {
		if n.NS == bpmnNS && n.local() == "collaboration" {
			return n
		}
	}
	n := &element{Tag: "ssbpmn:collaboration", NS: bpmnNS, Attrs: []attribute{{"id", "SchemaStudio_Collaboration"}}}
	root.Nodes = append(root.Nodes, n)
	return n
}

func writeDiagrams(root *element, model schema.Model, byObject map[string]*element) {
	g := model.Graph
	for _, o := range g.Objects {
		if !o.IsDiagram() {
			continue
		}
		canvas := g.Canvas(o.ID)
		if len(canvas.Tables) == 0 {
			continue
		}
		planeTarget := chooseProcess(root, g, byObject).attr("id")
		if process := byObject[o.ParentID]; process != nil && process.local() == "process" {
			planeTarget = process.attr("id")
		}
		diagram := &element{Tag: "bpmndi:BPMNDiagram", NS: diNS, Attrs: []attribute{{"id", objectID(o)}, {"name", o.Name()}}}
		plane := &element{Tag: "bpmndi:BPMNPlane", NS: diNS, Attrs: []attribute{{"id", "plane_" + o.ID}, {"bpmnElement", planeTarget}}}
		positions := map[string]schema.Point{}
		for _, card := range canvas.Tables {
			e := byObject[card.ID]
			if e == nil || isDefinition(e.local()) {
				continue
			}
			id := e.attr("id")
			p := schema.Point{X: card.Position.X / diagramScale, Y: card.Position.Y / diagramScale}
			positions[card.ID] = p
			shape := &element{Tag: "bpmndi:BPMNShape", NS: diNS, Attrs: []attribute{{"id", "shape_" + o.ID + "_" + card.ID}, {"bpmnElement", id}}}
			shape.Nodes = []*element{{Tag: "dc:Bounds", NS: dcNS, Attrs: []attribute{
				{"x", num(p.X)}, {"y", num(p.Y)}, {"width", "85"}, {"height", "42"}}}}
			plane.Nodes = append(plane.Nodes, shape)
		}
		for _, r := range canvas.References {
			e := byObject[r.ID]
			from, okFrom := positions[r.Parent]
			to, okTo := positions[r.Child]
			if e == nil || !okFrom || !okTo {
				continue
			}
			edge := &element{Tag: "bpmndi:BPMNEdge", NS: diNS, Attrs: []attribute{{"id", "edge_" + o.ID + "_" + r.ID}, {"bpmnElement", e.attr("id")}}}
			for _, p := range []schema.Point{{X: from.X + 85, Y: from.Y + 21}, {X: to.X, Y: to.Y + 21}} {
				edge.Nodes = append(edge.Nodes, &element{Tag: "di:waypoint", NS: ddNS, Attrs: []attribute{{"x", num(p.X)}, {"y", num(p.Y)}}})
			}
			plane.Nodes = append(plane.Nodes, edge)
		}
		if len(plane.Nodes) != 0 {
			diagram.Nodes = []*element{plane}
			root.Nodes = append(root.Nodes, diagram)
		}
	}
}

func num(v float64) string { return strconv.FormatFloat(v, 'f', 3, 64) }
