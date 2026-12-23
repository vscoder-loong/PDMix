package schema

import (
	"fmt"
	"slices"
	"strings"
)

type ObjectLocation struct {
	DocumentID string `json:"documentID"`
	ObjectID   string `json:"objectID"`
}

type TraceLink struct {
	ID     string         `json:"id"`
	From   ObjectLocation `json:"from"`
	To     ObjectLocation `json:"to"`
	Kind   string         `json:"kind"`
	Detail string         `json:"detail,omitempty"`
}

type DependencyNode struct {
	Location ObjectLocation `json:"location"`
	Model    string         `json:"model"`
	Name     string         `json:"name"`
	Depth    int            `json:"depth"`
}

type DependencyGraph struct {
	Models map[string]string
	Nodes  map[ObjectLocation]string
	Edges  []TraceLink
}

func (g DependencyGraph) Objects() []DependencyNode {
	nodes := make([]DependencyNode, 0, len(g.Nodes))
	for loc, name := range g.Nodes {
		nodes = append(nodes, DependencyNode{Location: loc, Model: g.Models[loc.DocumentID], Name: name})
	}
	slices.SortFunc(nodes, compareDependencyNodes)
	return nodes
}

func (g DependencyGraph) Kinds() []string {
	seen := map[string]bool{}
	for _, edge := range g.Edges {
		seen[edge.Kind] = true
	}
	kinds := make([]string, 0, len(seen))
	for kind := range seen {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	return kinds
}

func Dependencies(models []Model) DependencyGraph {
	graph := DependencyGraph{Models: map[string]string{}, Nodes: map[ObjectLocation]string{}}
	edges := map[TraceLink]bool{}
	putEdge := func(link TraceLink) {
		if link.From == link.To || link.From.ObjectID == "" || link.To.ObjectID == "" || edges[link] {
			return
		}
		edges[link] = true
		graph.Edges = append(graph.Edges, link)
	}
	for _, m := range models {
		graph.Models[m.DocumentID] = m.Name
		loc := func(id string) ObjectLocation { return ObjectLocation{m.DocumentID, id} }
		add := func(from, to, kind, detail string) {
			putEdge(TraceLink{From: loc(from), To: loc(to), Kind: kind, Detail: detail})
		}
		for _, t := range m.Tables {
			graph.Nodes[loc(t.ID)] = t.Label()
			for _, c := range t.Columns {
				graph.Nodes[loc(c.ID)] = t.Label() + "." + c.Code
				add(c.ID, t.ID, "字段", "")
				if c.DomainID != "" {
					add(c.DomainID, c.ID, "域", "")
				}
				if c.SequenceID != "" {
					add(c.SequenceID, c.ID, "序列", "")
				}
			}
		}
		for _, d := range m.Domains {
			graph.Nodes[loc(d.ID)] = d.Code
		}
		for _, v := range m.Views {
			graph.Nodes[loc(v.ID)] = v.Label()
			for _, id := range v.Dependencies {
				add(id, v.ID, "视图查询", "")
			}
		}
		for _, object := range m.PhysicalObjects {
			if !object.IsNavigatorObject() {
				continue
			}
			graph.Nodes[loc(object.ID)] = object.Name()
			if object.ParentID != "" {
				add(object.ParentID, object.ID, "物理对象", "")
			}
			for role, refs := range object.References {
				for _, ref := range refs {
					add(ref.ID, object.ID, role, "")
				}
			}
		}
		for _, r := range m.References {
			graph.Nodes[loc(r.ID)] = r.Code
			add(r.Parent, r.Child, "外键", r.Code)
			add(r.Parent, r.ID, "外键定义", "")
			add(r.ID, r.Child, "外键定义", "")
			for _, p := range r.Pairs {
				add(p.Parent, p.Child, "外键字段", r.Code)
			}
		}
		if m.Graph != nil {
			objects := make(map[string]Object, len(m.Graph.Objects))
			for _, o := range m.Graph.Objects {
				objects[o.ID] = o
			}
			for _, o := range m.Graph.Objects {
				if !o.IsNavigatorObject() || o.IsDiagram() {
					continue
				}
				graph.Nodes[loc(o.ID)] = o.Name()
				if from, to := o.graphEndpoints(); from != "" && to != "" && from != to {
					add(from, to, o.Class, o.Name())
					continue
				}
				for role, refs := range o.References {
					for _, r := range refs {
						if target, found := objects[r.ID]; found && target.IsNavigatorObject() && !target.IsDiagram() {
							add(r.ID, o.ID, role, "")
						}
					}
				}
			}
		}
		for _, t := range m.Generation {
			putEdge(TraceLink{From: ObjectLocation{t.SourceDocument, t.SourceObject}, To: loc(t.TargetObject), Kind: "模型生成"})
		}
		for _, trace := range m.Traces {
			putEdge(trace)
		}
		for _, item := range m.TableReuseItems(models) {
			if item.Source.ObjectID != "" {
				kind := "表快捷方式"
				if item.Kind == "replica" {
					kind = "表副本"
				}
				putEdge(TraceLink{From: item.Source, To: loc(item.ID), Kind: kind})
			}
		}
	}
	slices.SortFunc(graph.Edges, func(a, b TraceLink) int {
		for _, pair := range [][2]string{{a.From.DocumentID, b.From.DocumentID}, {a.From.ObjectID, b.From.ObjectID},
			{a.To.DocumentID, b.To.DocumentID}, {a.To.ObjectID, b.To.ObjectID}, {a.Kind, b.Kind}, {a.ID, b.ID}, {a.Detail, b.Detail}} {
			if result := strings.Compare(pair[0], pair[1]); result != 0 {
				return result
			}
		}
		return 0
	})
	return graph
}

func compareDependencyNodes(a, b DependencyNode) int {
	if a.Depth != b.Depth {
		return a.Depth - b.Depth
	}
	for _, pair := range [][2]string{{a.Model, b.Model}, {a.Name, b.Name},
		{a.Location.DocumentID, b.Location.DocumentID}, {a.Location.ObjectID, b.Location.ObjectID}} {
		if result := strings.Compare(pair[0], pair[1]); result != 0 {
			return result
		}
	}
	return 0
}

func (g DependencyGraph) Trace(start ObjectLocation, direction string, kinds []string) ([]DependencyNode, error) {
	return g.trace(start, direction, kinds, 0)
}

func (g DependencyGraph) trace(start ObjectLocation, direction string, kinds []string, limit int) ([]DependencyNode, error) {
	if g.Nodes[start] == "" {
		return nil, fmt.Errorf("请选择一个可分析的模型对象")
	}
	if direction == "both" {
		up, err := g.trace(start, "upstream", kinds, limit)
		if err != nil {
			return nil, err
		}
		down, err := g.trace(start, "downstream", kinds, limit)
		for i := range up {
			up[i].Depth = -up[i].Depth
		}
		result := append(up, down...)
		slices.SortFunc(result, compareDependencyNodes)
		return result, err
	}
	if direction != "upstream" && direction != "downstream" {
		return nil, fmt.Errorf("未知的分析方向 %q", direction)
	}
	edges := map[ObjectLocation][]ObjectLocation{}
	for _, edge := range g.Edges {
		if len(kinds) > 0 && !slices.Contains(kinds, edge.Kind) {
			continue
		}
		from, to := edge.From, edge.To
		if direction == "upstream" {
			from, to = to, from
		}
		edges[from] = append(edges[from], to)
	}
	queue := []ObjectLocation{start}
	depth := map[ObjectLocation]int{start: 0}
	result := []DependencyNode{}
	for i := 0; i < len(queue); i++ {
		node := queue[i]
		if limit > 0 && depth[node] >= limit {
			continue
		}
		for _, next := range edges[node] {
			if _, seen := depth[next]; seen {
				continue
			}
			depth[next] = depth[node] + 1
			queue = append(queue, next)
			name, model := g.Nodes[next], g.Models[next.DocumentID]
			if name == "" {
				name = next.ObjectID
			}
			if model == "" {
				model = next.DocumentID
			}
			result = append(result, DependencyNode{next, model, name, depth[next]})
		}
	}
	slices.SortFunc(result, compareDependencyNodes)
	return result, nil
}

func (m *Model) editTrace(edit Edit) error {
	m.Traces = slices.Clone(m.Traces)
	if edit.Operation == "deleteTrace" {
		if !slices.ContainsFunc(m.Traces, func(link TraceLink) bool { return link.ID == edit.ID }) {
			return fmt.Errorf("追踪链接不存在")
		}
		m.Traces = slices.DeleteFunc(m.Traces, func(link TraceLink) bool { return link.ID == edit.ID })
		return nil
	}
	if edit.Trace == nil {
		return fmt.Errorf("请输入追踪链接")
	}
	link := *edit.Trace
	if link.From == link.To || !identifier(link.Kind) {
		return fmt.Errorf("追踪链接需要不同的起点和终点以及链接类型")
	}
	graph := Dependencies([]Model{*m})
	local := false
	for _, location := range []ObjectLocation{link.From, link.To} {
		if location.ObjectID == "" || location.DocumentID == "" {
			return fmt.Errorf("追踪端点需要文档和对象标识")
		}
		if location.DocumentID == m.DocumentID {
			if graph.Nodes[location] == "" {
				return fmt.Errorf("模型对象 %q 不存在", location.ObjectID)
			}
			local = true
		}
	}
	if !local {
		return fmt.Errorf("至少一端必须属于当前模型")
	}
	if link.ID == "" {
		link.ID = NewID()
	}
	if slices.ContainsFunc(m.Traces, func(other TraceLink) bool {
		return other.ID != link.ID && other.From == link.From && other.To == link.To && other.Kind == link.Kind
	}) {
		return fmt.Errorf("已存在相同的追踪链接")
	}
	if index := slices.IndexFunc(m.Traces, func(other TraceLink) bool { return other.ID == link.ID }); index >= 0 {
		m.Traces[index] = link
	} else {
		m.Traces = append(m.Traces, link)
	}
	return nil
}
