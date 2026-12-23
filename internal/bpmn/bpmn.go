// Package bpmn exchanges OMG Business Process Model and Notation 2.0 files.
package bpmn

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const (
	format       = "BPMN2"
	details      = "BPMNDetails"
	diagramClass = "BusinessProcessDiagram"
)

var xmlID = regexp.MustCompile(`^[\pL_][\pL\pN_.\pM-]*$`)

func Open(path string) (schema.Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.Model{}, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return schema.Model{}, err
	}
	if stat.Size() > 32<<20 {
		return schema.Model{}, fmt.Errorf("BPMN 文件超过 32 MB")
	}
	return Read(io.LimitReader(file, 32<<20), strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

func Read(data io.Reader, fallbackName string) (schema.Model, error) {
	root, err := parse(data)
	if err != nil {
		return schema.Model{}, err
	}
	name := root.attr("name")
	if name == "" {
		name = fallbackName
	}
	m, err := schema.NewGraph(name, "bpm")
	if err != nil {
		return schema.Model{}, err
	}
	g := m.Graph
	g.Target = "BPMN 2.0"
	m.Source.Format = format
	g.Header = map[string]string{"BPMN2": "1"}
	defaultDiagram := g.DefaultDiagram()
	g.Objects = g.Objects[:1]
	saveMetadata(&g.Objects[0], root)
	index := imported{elements: map[string]*element{}, ids: map[string]string{}, classes: map[string]string{}, objectIDs: map[*element]string{}}
	if id := root.attr("id"); id != "" {
		if !xmlID.MatchString(id) {
			return schema.Model{}, fmt.Errorf("BPMN definitions 标识 %q 无效", id)
		}
		index.ids[id], index.classes[g.RootID] = g.RootID, g.Objects[0].Class
	}
	// Build the IDs before resolving flows and diagram interchange references.
	if err := index.add(g, root.Nodes, g.RootID); err != nil {
		return schema.Model{}, err
	}
	if len(index.diagrams) == 0 {
		g.Objects = append(g.Objects, schema.Object{ID: defaultDiagram, Class: diagramClass, ParentID: g.RootID, Collection: "BusinessProcessDiagrams",
			Attributes: map[string]string{"Name": "业务流程图", "Code": "Diagram_1"}})
		layoutGraph(g, index)
	} else {
		g.Objects[0].References["DefaultDiagram"] = []schema.ObjectReference{{ID: index.diagrams[0], Class: diagramClass}}
		for _, id := range index.diagrams {
			index.addSymbols(g, id)
		}
	}
	index.link(g)
	return m, m.CheckShape()
}

type imported struct {
	elements  map[string]*element
	ids       map[string]string
	classes   map[string]string
	objectIDs map[*element]string
	diagrams  []string
}

var knownElements = map[string][2]string{
	"process": {"Process", "Processes"}, "collaboration": {"Collaboration", "Collaborations"},
	"participant": {"OrganizationUnit", "OrganizationUnits"}, "lane": {"OrganizationUnit", "OrganizationUnits"},
	"sequenceFlow": {"Flow", "Flows"}, "messageFlow": {"MessageFlow", "MessageFlows"},
	"association": {"Association", "Associations"}, "startEvent": {"ProcessStart", "ProcessStarts"},
	"endEvent": {"ProcessEnd", "ProcessEnds"}, "message": {"MessageFormat", "MessageFormats"},
	"dataObject": {"Variable", "Variables"}, "dataObjectReference": {"Variable", "Variables"},
	"dataStore": {"Resource", "Resources"}, "dataStoreReference": {"Resource", "Resources"},
	"textAnnotation": {"Annotation", "Annotations"}, "group": {"Group", "Groups"},
}

func elementClass(e *element) (string, string) {
	name := e.local()
	if e.NS == diNS && name == "BPMNDiagram" {
		return diagramClass, "BusinessProcessDiagrams"
	}
	if e.NS != bpmnNS {
		return "BPMNDetail", details
	}
	if kind, ok := knownElements[name]; ok {
		return kind[0], kind[1]
	}
	switch {
	case strings.HasSuffix(name, "Gateway"):
		return "Decision", "Decisions"
	case strings.HasSuffix(name, "Task"), name == "task", name == "transaction", name == "callActivity",
		strings.HasSuffix(name, "SubProcess"), name == "subProcess":
		return "Process", "Processes"
	case name == "boundaryEvent", strings.HasSuffix(name, "CatchEvent"), strings.HasSuffix(name, "ThrowEvent"):
		return "Event", "Events"
	}
	return "BPMNDetail", details
}

func saveMetadata(o *schema.Object, e *element) {
	payload, _ := json.Marshal(e.Attrs)
	o.Attributes["BPMNTag"] = e.Tag
	o.Attributes["BPMNNamespace"] = e.NS
	o.Attributes["BPMNAttributes"] = string(payload)
	o.Attributes["BPMNText"], o.Attributes["BPMNTail"] = e.Text, e.Tail
}

func (in *imported) add(g *schema.Graph, elements []*element, parent string) error {
	for _, e := range elements {
		o := schema.Object{ID: schema.NewID(), ParentID: parent, Attributes: map[string]string{}, References: map[string][]schema.ObjectReference{}}
		o.Class, o.Collection = elementClass(e)
		externalID := e.attr("id")
		if externalID != "" && (e.NS == bpmnNS || e.NS == diNS) {
			if !xmlID.MatchString(externalID) || in.ids[externalID] != "" {
				return fmt.Errorf("BPMN 元素标识 %q 无效或重复", externalID)
			}
			in.ids[externalID] = o.ID
			o.Attributes["Code"] = externalID
		}
		if o.Collection != details {
			o.Attributes["Name"] = e.attr("name")
			o.Attributes["Stereotype"] = e.local()
			for _, doc := range e.Nodes {
				if doc.NS == bpmnNS && doc.local() == "documentation" {
					o.Attributes["Comment"] = strings.TrimSpace(doc.Text)
					break
				}
			}
		}
		saveMetadata(&o, e)
		g.Objects = append(g.Objects, o)
		in.elements[o.ID], in.classes[o.ID] = e, o.Class
		in.objectIDs[e] = o.ID
		if o.Class == diagramClass {
			in.diagrams = append(in.diagrams, o.ID)
		}
		if err := in.add(g, e.Nodes, o.ID); err != nil {
			return err
		}
	}
	return nil
}

func localID(text string) string {
	_, tail, prefixed := strings.Cut(text, ":")
	if prefixed {
		return tail
	}
	return text
}

func (in imported) reference(target string) []schema.ObjectReference {
	if id := in.ids[localID(strings.TrimSpace(target))]; id != "" {
		return []schema.ObjectReference{{ID: id, Class: in.classes[id]}}
	}
	return nil
}

func (in imported) link(g *schema.Graph) {
	for i := range g.Objects {
		o := &g.Objects[i]
		e := in.elements[o.ID]
		if e == nil || e.NS != bpmnNS {
			continue
		}
		for name, role := range map[string]string{"sourceRef": "Object1", "targetRef": "Object2", "processRef": "Process",
			"attachedToRef": "AttachedTo", "messageRef": "Message", "default": "DefaultFlow", "calledElement": "CalledElement"} {
			if refs := in.reference(e.attr(name)); len(refs) > 0 {
				o.References[role] = refs
			}
		}
		if e.local() == "lane" {
			for _, child := range e.Nodes {
				if child.NS == bpmnNS && child.local() == "flowNodeRef" {
					o.References["FlowNodes"] = append(o.References["FlowNodes"], in.reference(child.Text)...)
				}
			}
		}
	}
}

const diagramScale = 3.0
const graphUnits = 50.0

func (in imported) addSymbols(g *schema.Graph, diagramID string) {
	snapshot := in.elements[diagramID]
	shapes := map[string]bool{}
	for _, plane := range snapshot.Nodes {
		if plane.NS != diNS || plane.local() != "BPMNPlane" {
			continue
		}
		for _, shape := range plane.Nodes {
			if shape.NS != diNS || shape.local() != "BPMNShape" {
				continue
			}
			o := in.reference(shape.attr("bpmnElement"))
			if len(o) == 0 || shapes[o[0].ID] {
				continue
			}
			var bounds *element
			for _, child := range shape.Nodes {
				if child.NS == dcNS && child.local() == "Bounds" {
					bounds = child
					break
				}
			}
			if bounds == nil {
				continue
			}
			var rect [4]float64
			for i, attr := range []string{"x", "y", "width", "height"} {
				value, err := strconv.ParseFloat(bounds.attr(attr), 64)
				if err != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 100000 {
					bounds = nil
					break
				}
				rect[i] = value * diagramScale * graphUnits
			}
			if bounds == nil {
				continue
			}
			id := in.objectIDs[shape]
			shapes[o[0].ID] = true
			g.Objects = append(g.Objects, symbol(o[0], diagramID, id, rect))
		}
	}
}

func symbol(target schema.ObjectReference, diagram, layoutID string, rect [4]float64) schema.Object {
	return schema.Object{ID: schema.NewID(), Class: target.Class + "Symbol", ParentID: diagram, Collection: "Symbols",
		Attributes: map[string]string{"Rect": fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", rect[0], rect[1], rect[0]+rect[2], rect[1]+rect[3]),
			"BPMNShape": layoutID},
		References: map[string][]schema.ObjectReference{"Object": {target}}}
}

func layoutGraph(g *schema.Graph, in imported) {
	diagramID := g.DefaultDiagram()
	count := 0
	for _, o := range g.Objects {
		e := in.elements[o.ID]
		if e == nil || o.Collection == details || o.Link("Object1") != "" {
			continue
		}
		name := e.local()
		if name == "process" || name == "participant" || name == "lane" || name == "collaboration" || name == "message" ||
			name == "sequenceFlow" || name == "messageFlow" || name == "association" {
			continue
		}
		rect := [4]float64{float64(56+count%5*308) * graphUnits, float64(56+count/5*156) * graphUnits, 254 * graphUnits, 106 * graphUnits}
		g.Objects = append(g.Objects, symbol(schema.ObjectReference{ID: o.ID, Class: o.Class}, diagramID, "", rect))
		count++
	}
}
