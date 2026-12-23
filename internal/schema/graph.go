package schema

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type ObjectReference struct {
	Class string `json:"class"`
	ID    string `json:"id"`
}

type Object struct {
	ID         string                       `json:"id"`
	Class      string                       `json:"class"`
	ParentID   string                       `json:"parentID,omitempty"`
	Collection string                       `json:"collection,omitempty"`
	Attributes map[string]string            `json:"attributes"`
	References map[string][]ObjectReference `json:"references,omitempty"`
}

func (o Object) Name() string {
	if o.Class == "Requirement" && o.Attributes["Requirement.Title"] != "" {
		return o.Attributes["Requirement.Title"]
	}
	if name := o.Attributes["Name"]; name != "" {
		return name
	}
	if code := o.Attributes["Code"]; code != "" {
		return code
	}
	return o.Class
}

func (o Object) Code() string {
	if code := o.Attributes["Code"]; code != "" {
		return code
	}
	return o.Name()
}

func (o Object) Link(name string) string {
	if links := o.References[name]; len(links) > 0 {
		return links[0].ID
	}
	return ""
}

type Graph struct {
	Kind                string            `json:"kind"`
	RootID              string            `json:"rootID"`
	Target              string            `json:"target,omitempty"`
	Header              map[string]string `json:"header,omitempty"`
	Objects             []Object          `json:"objects"`
	InheritanceNotation string            `json:"inheritanceNotation,omitempty"`
}

type ModelKind struct {
	Label             string `json:"label"`
	ClassID           string `json:"classID"`
	Signature         string `json:"signature"`
	DiagramClass      string `json:"diagramClass"`
	DiagramCollection string `json:"diagramCollection"`
}

var ModelKinds = map[string]ModelKind{
	"cdm": {"概念数据模型", "1E597170-9350-11D1-AB3C-0020AF71E433", "CDM_DATA_MODEL_XML", "ConceptualDiagram", "ConceptualDiagrams"},
	"ldm": {"逻辑数据模型", "5F45F978-C4F3-4E35-A3FC-AF3318663A0F", "LDM_DATA_MODEL_XML", "LogicalDiagram", "LogicalDiagrams"},
	"bpm": {"业务流程模型", "3D3C409C-B60D-430E-A1C4-B880653AC634", "BPM_MODEL_XML", "BusinessProcessDiagram", "BusinessProcessDiagrams"},
	"eam": {"企业架构模型", "5215C79E-A9A1-4738-A627-36DA432EFE29", "EAM_MODEL_XML", "ProcessMapDiagram", "ProcessMapDiagrams"},
	"oom": {"面向对象模型", "18112060-1A4B-11D1-83D9-444553540000", "CLD_OBJECT_MODEL", "ClassDiagram", "ClassDiagrams"},
	"xsm": {"XML 模型", "029EAF0C-06EE-4282-8CB2-D70732085DEF", "XSM_MODEL", "XMLDiagram", "XsmDiagrams"},
	"dmm": {"数据移动模型", "3F78E634-A98C-4FB7-994C-DD5DE09F2C44", "ILM_MODEL_XML", "DataMovementDiagram", "DataMovementDiagrams"},
	"rqm": {"需求模型", "DABA1E0A-0922-4B05-B7F0-B0BD7A73FD33", "RQM_MODEL_XML", "RequirementsDocumentView", "DocumentViews"},
	"fem": {"自由模型", "A3D646C2-7F72-4197-8A31-32275EB456B4", "FRM_MODEL_XML", "FreeDiagram", "FreeDiagrams"},
	"prj": {"项目", "FF4B6538-9856-42CF-B9B9-304ED370CEAA", "PRJ_MODEL_XML", "ProjectDiagram", "ProjectDiagrams"},
	"iam": {"影响分析模型", "", "", "ImpactAnalysisDiagram", "ImpactAnalysisDiagrams"},
}

var xmlName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

func NewGraph(name, kind string) (Model, error) {
	spec, ok := ModelKinds[kind]
	if !ok {
		return Model{}, fmt.Errorf("未知的模型类型 %q", kind)
	}
	if strings.TrimSpace(name) == "" {
		name = "未命名" + spec.Label
	}
	m := New(name, "")
	m.Diagram = spec.Label
	rootClass := "Model"
	if kind == "prj" {
		rootClass = "Project"
	}
	root, diagram := NewID(), NewID()
	m.Graph = &Graph{Kind: kind, RootID: root, Objects: []Object{
		{ID: root, Class: rootClass, Attributes: map[string]string{"Name": name, "Code": name, "ObjectID": strings.ToUpper(m.DocumentID)},
			References: map[string][]ObjectReference{"DefaultDiagram": {{ID: diagram, Class: spec.DiagramClass}}}},
		{ID: diagram, Class: spec.DiagramClass, ParentID: root, Collection: spec.DiagramCollection,
			Attributes: map[string]string{"Name": spec.Label, "Code": "Diagram_1", "ObjectID": strings.ToUpper(NewID())}},
	}}
	m.Normalize()
	return m, nil
}

func (g Graph) Object(id string) *Object {
	for i := range g.Objects {
		if g.Objects[i].ID == id {
			return &g.Objects[i]
		}
	}
	return nil
}

func (g Graph) DefaultDiagram() string {
	if root := g.Object(g.RootID); root != nil {
		if id := root.Link("DefaultDiagram"); id != "" && g.Object(id) != nil {
			return id
		}
	}
	for _, object := range g.Objects {
		if object.IsDiagram() {
			return object.ID
		}
	}
	return ""
}

func (o Object) IsDiagram() bool {
	return strings.HasSuffix(o.Class, "Diagram") || strings.HasSuffix(o.Class, "DocumentView") ||
		o.Class == "DependencyMatrix" || o.Class == "RequirementsTraceabilityMatrix" || o.Class == "RequirementsUserAllocationMatrix"
}

func (o Object) IsNavigatorObject() bool {
	switch o.Class {
	case "Model", "Project", "TargetModel", "ExtendedModelDefinition", "PersistentSelectionManager",
		"DefaultGroup", "ExtendedCollection", "DTDDeclaration", "DTDAttributeList", "SchemaExtension":
		return false
	case "Shortcut":
		return o.Collection != "SessionShortcuts" && o.Collection != "DBMS" && o.Collection != "GenerationOrigins" &&
			o.Collection != "GeneratedModels" && o.Collection != "ObjectLanguage" && o.Collection != "ProcessLanguage" && o.Collection != "SchemaLanguage"
	}
	return o.Collection != "Symbols" && o.Collection != "BPMNDetails" && !strings.HasSuffix(o.Class, "Symbol")
}

func (g Graph) checkShape() error {
	if _, ok := ModelKinds[g.Kind]; !ok || len(g.Objects) > 100000 || g.RootID == "" {
		return fmt.Errorf("模型类型或对象数量无效")
	}
	objects := make(map[string]Object, len(g.Objects))
	for _, o := range g.Objects {
		if o.ID == "" || objects[o.ID].ID != "" || !xmlName.MatchString(o.Class) {
			return fmt.Errorf("模型对象 %q 的标识或类型无效", o.Name())
		}
		for key := range o.Attributes {
			if !xmlName.MatchString(key) {
				return fmt.Errorf("对象 %s 的属性名 %q 无效", o.Name(), key)
			}
		}
		for key, refs := range o.References {
			if !xmlName.MatchString(key) {
				return fmt.Errorf("对象 %s 的集合 %q 无效", o.Name(), key)
			}
			for _, ref := range refs {
				if !xmlName.MatchString(ref.Class) || ref.ID == "" {
					return fmt.Errorf("对象 %s 的集合 %q 存在无效引用", o.Name(), key)
				}
			}
		}
		objects[o.ID] = o
	}
	root, found := objects[g.RootID]
	if !found || root.ParentID != "" || (root.Class != "Model" && root.Class != "Project") {
		return fmt.Errorf("模型缺少根对象")
	}
	for _, o := range g.Objects {
		if o.ID == g.RootID {
			continue
		}
		if !xmlName.MatchString(o.Collection) {
			return fmt.Errorf("对象 %s 需要所属集合", o.Name())
		}
		parent := o.ParentID
		for depth := 0; parent != g.RootID; depth++ {
			if parent == o.ID || parent == "" || depth >= 34 {
				return fmt.Errorf("对象 %s 的父级不存在、循环或嵌套过深", o.Name())
			}
			parent = objects[parent].ParentID
		}
	}
	return nil
}

func (g Graph) validate() []Issue {
	issues := []Issue{}
	ids := make(map[string]bool, len(g.Objects))
	for _, o := range g.Objects {
		ids[o.ID] = true
	}
	for _, o := range g.Objects {
		for key, refs := range o.References {
			for _, ref := range refs {
				if !ids[ref.ID] {
					issues = append(issues, Issue{"warning", fmt.Sprintf("%s 的 %s 指向当前模型以外的对象 %s", o.Name(), key, ref.ID), o.ID})
				}
			}
		}
		if o.Collection == "Relationships" && (o.Link("Object1") == "" || o.Link("Object2") == "") {
			issues = append(issues, Issue{"error", fmt.Sprintf("关系 %q 需要两个端点", o.Name()), o.ID})
		}
	}
	if g.Kind == "eam" {
		issues = append(issues, g.validateEAMRelationships()...)
		issues = append(issues, g.validateEAMPeople()...)
		issues = append(issues, g.validateEAMInfrastructure()...)
	}
	if g.Kind == "cdm" || g.Kind == "ldm" {
		issues = append(issues, g.planInheritance().issues...)
	}
	return issues
}

func (m *Model) applyGraph(e Edit) error {
	g := *m.Graph
	g.Objects = slices.Clone(g.Objects)
	m.Graph = &g
	switch e.Operation {
	case "settings":
		name := strings.TrimSpace(e.Name)
		if name == "" {
			return fmt.Errorf("请输入模型名称")
		}
		root := g.Object(g.RootID)
		root.Attributes = maps.Clone(root.Attributes)
		root.Attributes["Name"] = name
		m.Name = name
		if e.InheritanceNotation != "" {
			if (g.Kind != "cdm" && g.Kind != "ldm") || !slices.Contains([]string{"er", "idef1x", "barker"}, e.InheritanceNotation) {
				return fmt.Errorf("请选择有效的数据模型继承表示法")
			}
			g.InheritanceNotation = e.InheritanceNotation
		}
	case "graphObject":
		if e.Object == nil || !xmlName.MatchString(e.Object.Class) {
			return fmt.Errorf("请输入有效的对象类型")
		}
		o := *e.Object
		if o.ID == g.RootID || o.ID == "" {
			return fmt.Errorf("对象标识无效")
		}
		if o.Attributes == nil {
			o.Attributes = map[string]string{}
		}
		if o.Attributes["ObjectID"] == "" {
			o.Attributes["ObjectID"] = strings.ToUpper(NewID())
		}
		if o.ParentID == "" {
			o.ParentID = g.RootID
		}
		if previous := g.Object(o.ID); previous != nil {
			*previous = o
		} else {
			g.Objects = append(g.Objects, o)
			if o.IsNavigatorObject() && !o.IsDiagram() && !o.isEdge() && !isGraphField(o.Class) {
				id := e.DiagramID
				if id == "" {
					id = g.DefaultDiagram()
				}
				if id != "" {
					canvas := g.Canvas(id)
					if err := g.setGraphPosition(o.ID, id, canvas.NextPosition()); err != nil {
						return err
					}
				}
			}
		}
	case "inheritance":
		if err := g.editInheritance(e); err != nil {
			return err
		}
	case "linkInheritance":
		if err := g.linkInheritance(e.IDs, e.DiagramID); err != nil {
			return err
		}
	case "identifier":
		target := g.Object(e.ID)
		if target == nil || target.Class != "Identifier" {
			return fmt.Errorf("请选择实体标识符")
		}
		entity := g.Object(target.ParentID)
		if entity == nil || entity.Class != "Entity" || len(e.IDs) == 0 {
			return fmt.Errorf("标识符需要至少一个实体属性")
		}
		refs := make([]ObjectReference, 0, len(e.IDs))
		for _, id := range e.IDs {
			field := g.Object(id)
			if field == nil || field.ParentID != entity.ID || field.Class != "EntityAttribute" ||
				slices.ContainsFunc(refs, func(ref ObjectReference) bool { return ref.ID == id }) {
				return fmt.Errorf("标识符的属性必须属于同一实体且唯一")
			}
			refs = append(refs, ObjectReference{Class: "EntityAttribute", ID: id})
		}
		target.References = maps.Clone(target.References)
		if target.References == nil {
			target.References = map[string][]ObjectReference{}
		}
		target.References["Identifier.Attributes"] = refs
		if e.Cascade {
			entity.References = maps.Clone(entity.References)
			if entity.References == nil {
				entity.References = map[string][]ObjectReference{}
			}
			entity.References["PrimaryIdentifier"] = []ObjectReference{{Class: "Identifier", ID: target.ID}}
		}
	case "layout":
		if err := g.layoutGraph(e.DiagramID); err != nil {
			return err
		}

	case "deleteGraphObject":
		if e.ID == g.RootID || g.Object(e.ID) == nil {
			return fmt.Errorf("选择要移除的模型对象")
		}
		g.removeGraphObjects(map[string]bool{e.ID: true})
	case "move":
		if e.Position == nil || !usablePoint(*e.Position) {
			return fmt.Errorf("模型符号的位置无效")
		}
		if err := g.setGraphPosition(e.ID, e.DiagramID, *e.Position); err != nil {
			return err
		}
	default:
		return fmt.Errorf("未知的模型编辑操作 %q", e.Operation)
	}
	return g.checkShape()
}

func (g *Graph) removeGraphObjects(removed map[string]bool) {
	if len(removed) == 0 {
		return
	}
	for changed := true; changed; {
		changed = false
		for _, object := range g.Objects {
			if removed[object.ID] {
				continue
			}
			if removed[object.ParentID] ||
				(object.Collection == "Symbols" && (removed[object.Link("Object")] ||
					removed[object.Link("SourceSymbol")] || removed[object.Link("DestinationSymbol")])) ||
				(object.Class == "Inheritance" && removed[object.Link("ParentEntity")]) ||
				(object.Class == "InheritanceLink" && (removed[object.Link("Object1")] || removed[object.Link("Object2")])) {
				removed[object.ID], changed = true, true
			}
		}
	}
	g.Objects = slices.DeleteFunc(g.Objects, func(o Object) bool { return removed[o.ID] })
	for i := range g.Objects {
		object := &g.Objects[i]
		object.References = maps.Clone(object.References)
		for key, refs := range object.References {
			object.References[key] = slices.DeleteFunc(slices.Clone(refs), func(ref ObjectReference) bool { return removed[ref.ID] })
		}
	}
}
