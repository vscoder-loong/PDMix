package schema

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type ImpactOptions struct {
	Start     ObjectLocation `json:"start"`
	Direction string         `json:"direction"`
	Kinds     []string       `json:"kinds,omitempty"`
	Depth     int            `json:"depth,omitempty"`
}

func (g DependencyGraph) Analyze(options ImpactOptions) ([]DependencyNode, error) {
	if options.Depth < 0 || options.Depth > 100 {
		return nil, fmt.Errorf("分析深度应为 0 到 100，0 表示不限层数")
	}
	return g.trace(options.Start, options.Direction, options.Kinds, options.Depth)
}

// ImpactModel stores the analysis settings, objects, links and diagram as a native model.
func (g DependencyGraph) ImpactModel(title string, options ImpactOptions) (Model, error) {
	nodes, err := g.Analyze(options)
	if err != nil {
		return Model{}, err
	}
	if len(nodes) > 2000 {
		return Model{}, fmt.Errorf("分析超过 2000 个节点，请缩小深度或链接范围")
	}
	start := options.Start
	if strings.TrimSpace(title) == "" {
		title = g.Nodes[start] + " · 影响与血缘"
	}
	model, err := NewGraph(title, "iam")
	if err != nil {
		return Model{}, err
	}
	model.Source.Format = "PDMix IAM"
	diagram := model.Graph.DefaultDiagram()
	root := model.Graph.Object(model.Graph.RootID)
	root.Attributes["AnalysisDirection"] = options.Direction
	root.Attributes["AnalysisLinkKinds"] = strings.Join(options.Kinds, "\n")
	root.Attributes["AnalysisDepth"] = strconv.Itoa(options.Depth)
	root.Attributes["StartDocumentID"] = start.DocumentID
	root.Attributes["StartObjectID"] = start.ObjectID
	nodes = append(nodes, DependencyNode{Location: start, Name: g.Nodes[start], Model: g.Models[start.DocumentID]})
	if options.Direction == "upstream" {
		for i := range nodes {
			nodes[i].Depth = -nodes[i].Depth
		}
	}
	// An object in a dependency cycle can appear on both sides of the starting object.
	byDepth := make(map[int][]DependencyNode)
	var levels []int
	for _, node := range nodes {
		if len(byDepth[node.Depth]) == 0 {
			levels = append(levels, node.Depth)
		}
		byDepth[node.Depth] = append(byDepth[node.Depth], node)
	}
	slices.Sort(levels)
	width := 1
	for _, level := range levels {
		width = max(width, len(byDepth[level]))
	}
	before, after := make(map[ObjectLocation]string), make(map[ObjectLocation]string)
	for row, level := range levels {
		for col, node := range byDepth[level] {
			id := NewID()
			attributes := map[string]string{
				"Name": node.Name, "Code": node.Model, "SourceDocumentID": node.Location.DocumentID,
				"SourceObjectID": node.Location.ObjectID, "Depth": strconv.Itoa(level),
				"ObjectID": strings.ToUpper(id),
			}
			model.Graph.Objects = append(model.Graph.Objects, Object{ID: id, Class: "AnalysisObject",
				Collection: "AnalysisObjects", ParentID: model.Graph.RootID, Attributes: attributes})
			if level <= 0 {
				before[node.Location] = id
			}
			if level >= 0 {
				after[node.Location] = id
			}
			offset := (float64(width-len(byDepth[level]))/2 + float64(col)) * (CardWidth + 52)
			if err := model.Graph.setGraphPosition(id, diagram, Point{X: 64 + offset, Y: 64 + float64(row)*175}); err != nil {
				return Model{}, err
			}
		}
	}
	for _, edge := range g.Edges {
		if len(options.Kinds) > 0 && !slices.Contains(options.Kinds, edge.Kind) {
			continue
		}
		for _, side := range []map[ObjectLocation]string{before, after} {
			from, to := side[edge.From], side[edge.To]
			if from == "" || to == "" {
				continue
			}
			id := NewID()
			model.Graph.Objects = append(model.Graph.Objects, Object{ID: id, Class: "AnalysisLink",
				Collection: "AnalysisLinks", ParentID: model.Graph.RootID,
				Attributes: map[string]string{"Name": edge.Kind, "Comment": edge.Detail, "ObjectID": strings.ToUpper(id)},
				References: map[string][]ObjectReference{
					"Source": {{ID: from, Class: "AnalysisObject"}},
					"Target": {{ID: to, Class: "AnalysisObject"}},
				}})
			if len(model.Graph.Objects) > 30000 {
				return Model{}, fmt.Errorf("分析图超过 30000 个对象，请缩小深度或链接范围")
			}
		}
	}
	return model, model.CheckShape()
}
