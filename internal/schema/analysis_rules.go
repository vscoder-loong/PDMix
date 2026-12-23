package schema

import (
	"fmt"
	"slices"
	"strings"
)

type AnalysisRule struct {
	Class        string `json:"class"`
	Action       string `json:"action"`
	Collection   string `json:"collection"`
	Effect       string `json:"effect"`
	Enabled      bool   `json:"enabled"`
	ReplaceLink  bool   `json:"replaceLink"`
	Recursive    bool   `json:"recursive"`
	ResourceFlag bool   `json:"resourceFlag"`
}

type AnalysisRules struct {
	Name       string         `json:"name"`
	Code       string         `json:"code"`
	Family     string         `json:"family"`
	ClassCount int            `json:"classCount"`
	Rules      []AnalysisRule `json:"rules"`
}

func (r AnalysisRules) Actions() []string {
	actions := map[string]bool{}
	var result []string
	for _, rule := range r.Rules {
		if !rule.Enabled || actions[rule.Action] {
			continue
		}
		actions[rule.Action] = true
		result = append(result, rule.Action)
	}
	slices.Sort(result)
	return result
}

type collectionMember struct {
	location  ObjectLocation
	extremity ObjectLocation
}

type ruleObject struct {
	class       string
	collections map[string][]collectionMember
}

type ruleIndex struct {
	graph   DependencyGraph
	objects map[ObjectLocation]ruleObject
}

func (i *ruleIndex) add(location ObjectLocation, class, name string) {
	i.objects[location] = ruleObject{class: class, collections: map[string][]collectionMember{}}
	i.graph.Nodes[location] = name
}

func (i *ruleIndex) link(from ObjectLocation, collection string, target ObjectLocation, opposite ...ObjectLocation) {
	if target.ObjectID == "" || from == target || i.objects[from].collections == nil {
		return
	}
	var extremity ObjectLocation
	if len(opposite) > 0 {
		extremity = opposite[0]
	}
	objects := i.objects[from].collections
	objects[collection] = append(objects[collection], collectionMember{target, extremity})
}

func indexRules(models []Model) ruleIndex {
	i := ruleIndex{graph: DependencyGraph{Models: map[string]string{}, Nodes: map[ObjectLocation]string{}}, objects: map[ObjectLocation]ruleObject{}}
	for _, m := range models {
		i.graph.Models[m.DocumentID] = m.Name
		loc := func(id string) ObjectLocation { return ObjectLocation{m.DocumentID, id} }
		if m.Graph == nil {
			i.addPhysical(m, loc)
			continue
		}
		module := map[string]string{"cdm": "PdCDM", "ldm": "PdLDM", "oom": "PdOOM", "bpm": "PdBPM", "eam": "PdEAM",
			"xsm": "PdXSM", "dmm": "PdILM", "rqm": "PdRQM", "fem": "PdFRM", "prj": "PdPRJ"}[m.Graph.Kind]
		for _, o := range m.Graph.Objects {
			if o.IsNavigatorObject() && !o.IsDiagram() {
				i.add(loc(o.ID), module+"."+o.Class, o.Name())
			}
		}
		for _, o := range m.Graph.Objects {
			if _, known := i.objects[loc(o.ID)]; !known {
				continue
			}
			i.link(loc(o.ParentID), o.Collection, loc(o.ID))
			for role, refs := range o.References {
				for _, ref := range refs {
					i.link(loc(o.ID), role, loc(ref.ID))
					if role == "DataItem" && o.Class == "EntityAttribute" {
						i.link(loc(ref.ID), "Attributes", loc(o.ID))
					}
				}
			}
		}
	}
	for _, m := range models {
		for _, t := range m.Traces {
			i.link(t.From, "IncomingTraceabilityLinks", t.To)
			i.link(t.To, "OutgoingTraceabilityLinks", t.From)
		}
		for _, generated := range m.Generation {
			source := ObjectLocation{generated.SourceDocument, generated.SourceObject}
			target := ObjectLocation{m.DocumentID, generated.TargetObject}
			i.link(source, "Generated Objects", target)
			i.link(target, "GenerationOrigin", source)
		}
	}
	return i
}

func (i *ruleIndex) addPhysical(m Model, loc func(string) ObjectLocation) {
	for _, d := range m.Domains {
		i.add(loc(d.ID), "PdPDM.Domain", d.Code)
	}
	for _, t := range m.Tables {
		table := loc(t.ID)
		i.add(table, "PdPDM.Table", t.Label())
		for _, c := range t.Columns {
			col := loc(c.ID)
			i.add(col, "PdPDM.Column", t.Label()+"."+c.Code)
			i.link(table, "Columns", col)
			i.link(col, "Tables", table)
			i.link(col, "Domain", loc(c.DomainID))
			i.link(col, "Sequence", loc(c.SequenceID))
		}
		addKey := func(id, name string, columns []string) {
			key := loc(id)
			i.add(key, "PdPDM.Key", t.Label()+"."+name)
			i.link(table, "Keys", key)
			i.link(key, "Tables", table)
			for _, column := range columns {
				i.link(key, "Columns", loc(column))
				i.link(loc(column), "Keys", key)
			}
		}
		if len(t.PrimaryKey) > 0 {
			name := t.PrimaryKeyName
			if name == "" {
				name = "PRIMARY KEY"
			}
			addKey(t.ID+"/primary-key", name, t.PrimaryKey)
		}
		for _, key := range t.Keys {
			addKey(key.ID, key.Code, key.ColumnIDs)
		}
		for _, x := range t.Indexes {
			index := loc(x.ID)
			i.add(index, "PdPDM.Index", t.Label()+"."+x.Code)
			i.link(table, "Indexes", index)
			i.link(index, "Tables", table)
			i.link(index, "LinkedObject", table)
			for _, term := range x.Terms {
				i.link(index, "IndexColumns", loc(term.ColumnID))
				i.link(loc(term.ColumnID), "IndexColumns", index)
			}
		}
	}
	for _, ref := range m.References {
		link, child, parent := loc(ref.ID), loc(ref.Child), loc(ref.Parent)
		i.add(link, "PdPDM.Reference", ref.Code)
		i.link(child, "OutReferences", link, parent)
		i.link(parent, "InReferences", link, child)
		i.link(link, "ChildTable", child)
		i.link(link, "ParentTable", parent)
		for _, pair := range ref.Pairs {
			i.link(loc(pair.Child), "ForeignKeyJoins", link, loc(pair.Parent))
			i.link(loc(pair.Parent), "PrimaryKeyJoins", link, loc(pair.Child))
		}
	}
	for _, view := range m.Views {
		i.add(loc(view.ID), "PdPDM.View", view.Label())
	}
	for _, view := range m.Views {
		for _, dep := range view.Dependencies {
			viewLoc, source := loc(view.ID), loc(dep)
			i.link(source, "Views", viewLoc)
			i.link(source, "InViewReferences", viewLoc)
			i.link(viewLoc, "OutViewReferences", source)
			collection := "Tables"
			if i.objects[source].class == "PdPDM.View" {
				collection = "Views"
			}
			i.link(viewLoc, collection, source)
		}
	}
	for _, o := range m.PhysicalObjects {
		if o.IsNavigatorObject() {
			i.add(loc(o.ID), "PdPDM."+o.Class, o.Name())
		}
	}
	for _, o := range m.PhysicalObjects {
		i.link(loc(o.ParentID), o.Collection, loc(o.ID))
		for role, refs := range o.References {
			for _, ref := range refs {
				i.link(loc(o.ID), role, loc(ref.ID))
			}
		}
	}
}

func RuleDependencies(models []Model, rules AnalysisRules, options ImpactOptions, action string) (DependencyGraph, ImpactOptions, string, error) {
	index := indexRules(models)
	if index.graph.Nodes[options.Start] == "" {
		return DependencyGraph{}, options, "", fmt.Errorf("请选择规则集可分析的模型对象")
	}
	if options.Depth < 0 || options.Depth > 100 {
		return DependencyGraph{}, options, "", fmt.Errorf("分析深度应为 0 到 100")
	}
	if rules.Family == "Lineage" {
		options.Direction, action = "upstream", "Lineage"
	} else {
		options.Direction = "downstream"
		if action == "" {
			action = "Change"
		}
	}
	if !slices.Contains(rules.Actions(), action) {
		return DependencyGraph{}, options, "", fmt.Errorf("规则集没有启用的 %s 操作", action)
	}
	byClass := map[string][]AnalysisRule{}
	for _, rule := range rules.Rules {
		if rule.Enabled && (len(options.Kinds) == 0 || slices.Contains(options.Kinds, rule.Collection)) {
			byClass[rule.Class] = append(byClass[rule.Class], rule)
		}
	}
	type step struct {
		location ObjectLocation
		action   string
	}
	start := step{options.Start, action}
	queue, depth := []step{start}, map[step]int{start: 0}
	edges := map[TraceLink]bool{}
	for cursor := 0; cursor < len(queue); cursor++ {
		current := queue[cursor]
		if options.Depth > 0 && depth[current] >= options.Depth {
			continue
		}
		object := index.objects[current.location]
		for _, rule := range byClass[object.class] {
			if !strings.EqualFold(rule.Action, current.action) {
				continue
			}
			for _, member := range object.collections[rule.Collection] {
				target := member.location
				if rule.ReplaceLink && member.extremity.ObjectID != "" {
					target = member.extremity
				}
				if target == current.location || index.graph.Nodes[target] == "" {
					continue
				}
				edge := TraceLink{From: current.location, To: target, Kind: rule.Collection, Detail: rule.Effect}
				if rules.Family == "Lineage" {
					edge.From, edge.To = edge.To, edge.From
				}
				if !edges[edge] {
					edges[edge] = true
					index.graph.Edges = append(index.graph.Edges, edge)
				}
				next := step{location: target, action: rule.Effect}
				if _, seen := depth[next]; rule.Recursive && !seen {
					depth[next] = depth[current] + 1
					queue = append(queue, next)
				}
			}
		}
		if len(edges) > 50000 || len(queue) > 50000 {
			return DependencyGraph{}, options, "", fmt.Errorf("规则集分析超过 50000 条关联，请缩小范围")
		}
	}
	return index.graph, options, action, nil
}
