package schema

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const inheritanceAttributePrefix = "BaseLogicalInheritance."

func inheritanceFlag(object Object, name string, fallback bool) bool {
	value := object.Attributes[inheritanceAttributePrefix+name]
	if value == "" {
		value = object.Attributes[name]
	}
	if value == "" {
		return fallback
	}
	return value != "0" && !strings.EqualFold(value, "false")
}

type inheritanceLink struct {
	id, group, parent, child string
	inheritAll               bool
	foldChild                bool
}

type inheritancePlan struct {
	generated      map[string]bool
	incoming       map[string][]inheritanceLink
	outgoing       map[string][]inheritanceLink
	discriminators map[string][]Object
	order          []string
	issues         []Issue
}

func (g Graph) planInheritance() inheritancePlan {
	barker := g.InheritanceNotation == "barker"
	plan := inheritancePlan{
		generated:      map[string]bool{},
		incoming:       map[string][]inheritanceLink{},
		outgoing:       map[string][]inheritanceLink{},
		discriminators: map[string][]Object{},
	}
	objects := make(map[string]Object, len(g.Objects))
	children := map[string][]Object{}
	attributes := map[string][]Object{}
	var entities []string
	for _, object := range g.Objects {
		objects[object.ID] = object
		switch object.Class {
		case "Entity":
			entities = append(entities, object.ID)
			plan.generated[object.ID] = inheritanceFlag(object, "Generated", true)
		case "InheritanceLink":
			children[object.Link("Object1")] = append(children[object.Link("Object1")], object)
		case "EntityAttribute":
			if object.Collection == "Attributes" {
				attributes[object.ParentID] = append(attributes[object.ParentID], object)
			}
		}
	}
	addIssue := func(severity string, object Object, description string) {
		plan.issues = append(plan.issues, Issue{severity, object.Name() + "：" + description, object.ID})
	}
	seenPairs := map[[2]string]bool{}
	names, codes := map[[2]string]bool{}, map[[2]string]bool{}
	for _, group := range g.Objects {
		if group.Class != "Inheritance" {
			continue
		}
		name := [2]string{group.ParentID, strings.ToLower(group.Name())}
		code := [2]string{group.ParentID, strings.ToLower(group.Code())}
		if names[name] || codes[code] {
			addIssue("error", group, "继承名称和标识在同一模型或包内必须唯一")
		}
		names[name], codes[code] = true, true
		parent := group.Link("ParentEntity")
		if objects[parent].Class != "Entity" {
			addIssue("error", group, "请选择有效的父实体")
			continue
		}
		parentGenerated := inheritanceFlag(group, "ParentGenerated", true)
		childrenGenerated := inheritanceFlag(group, "ChildrenGenerated", true)
		if barker {
			parentGenerated, childrenGenerated = false, true
		}
		if !parentGenerated && !childrenGenerated {
			addIssue("error", group, "至少生成父实体或子实体")
		}
		plan.generated[parent] = plan.generated[parent] && parentGenerated
		if len(children[group.ID]) == 0 {
			addIssue("error", group, "继承至少需要一个子实体")
		}
		for _, object := range children[group.ID] {
			child := object.Link("Object2")
			if objects[child].Class != "Entity" || child == parent {
				addIssue("error", group, "子实体必须存在且与父实体不同")
				continue
			}
			pair := [2]string{parent, child}
			if seenPairs[pair] {
				addIssue("error", group, "同一个父实体和子实体已建立继承")
				continue
			}
			seenPairs[pair] = true
			childGenerated := inheritanceFlag(objects[child], "Generated", true) && inheritanceFlag(object, "Generated", true)
			link := inheritanceLink{id: object.ID, group: group.ID, parent: parent, child: child,
				foldChild: parentGenerated && (!childrenGenerated || !childGenerated)}
			plan.incoming[child] = append(plan.incoming[child], link)
			plan.outgoing[parent] = append(plan.outgoing[parent], link)
			plan.generated[child] = plan.generated[child] && childrenGenerated && inheritanceFlag(object, "Generated", true)
		}
	}
	for _, object := range g.Objects {
		if object.Class == "InheritanceLink" && objects[object.Link("Object1")].Class != "Inheritance" {
			addIssue("error", object, "继承子实体缺少所属继承")
		}
	}
	remaining := make(map[string]int, len(entities))
	for _, id := range entities {
		remaining[id] = len(plan.incoming[id])
		if remaining[id] == 0 {
			plan.order = append(plan.order, id)
		}
		if barker && remaining[id] > 1 {
			addIssue("error", objects[id], "Barker 子实体只能有一个父实体")
		} else if remaining[id] > 1 {
			addIssue("warning", objects[id], "此实体有多个继承父实体")
		}
	}
	for i := 0; i < len(plan.order); i++ {
		for _, link := range plan.outgoing[plan.order[i]] {
			remaining[link.child]--
			if remaining[link.child] == 0 {
				plan.order = append(plan.order, link.child)
			}
		}
	}
	for _, child := range entities {
		for i, link := range plan.incoming[child] {
			group := objects[link.group]
			link.inheritAll = barker || inheritanceFlag(group, "InheritAll", !plan.generated[link.parent])
			plan.incoming[child][i] = link
		}
	}
	discriminatorCodes := map[string]map[string]bool{}
	for _, group := range g.Objects {
		if group.Class != "Inheritance" {
			continue
		}
		parent := group.Link("ParentEntity")
		if remaining[parent] != 0 {
			addIssue("error", group, "继承不能包含循环")
		}
		if g.Kind == "ldm" && !barker && objects[parent].Class == "Entity" && !plan.generated[parent] &&
			!inheritanceFlag(group, "Complete", true) {
			addIssue("warning", group, "继承不完整，未生成父实体可能丢失数据")
		}
		if !plan.generated[parent] || inheritanceFlag(group, "ChildrenGenerated", true) {
			continue
		}
		for _, attribute := range attributes[group.ID] {
			code := inheritanceDiscriminatorCode(attribute, objects[attribute.Link("DataItem")])
			if discriminatorCodes[parent] == nil {
				discriminatorCodes[parent] = make(map[string]bool)
				for _, field := range attributes[parent] {
					name := inheritanceDiscriminatorCode(field, objects[field.Link("DataItem")])
					discriminatorCodes[parent][strings.ToLower(name)] = true
				}
			}
			foldedCode := strings.ToLower(code)
			if code == "" || discriminatorCodes[parent][foldedCode] {
				addIssue("error", group, "判别属性必须有唯一标识，且不能与父实体属性重复")
				continue
			}
			discriminatorCodes[parent][foldedCode] = true
			plan.discriminators[parent] = append(plan.discriminators[parent], attribute)
		}
	}
	return plan
}

func inheritanceDiscriminatorCode(attribute, dataItem Object) string {
	code := strings.TrimSpace(attribute.Attributes["Code"])
	if code == "" {
		code = strings.TrimSpace(dataItem.Attributes["Code"])
	}
	return code
}

func (g *Graph) editInheritanceDiscriminators(groupID string, codes []string) error {
	requested := make(map[string]bool, len(codes))
	for _, code := range codes {
		key := strings.ToLower(strings.TrimSpace(code))
		if key == "" || requested[key] {
			return fmt.Errorf("每个判别属性都需要唯一的标识")
		}
		requested[key] = true
	}
	kept, removed := map[string]bool{}, map[string]bool{}
	for _, object := range g.Objects {
		if object.ParentID != groupID || object.Class != "EntityAttribute" || object.Collection != "Attributes" {
			continue
		}
		var item Object
		if linked := g.Object(object.Link("DataItem")); linked != nil {
			item = *linked
		}
		key := strings.ToLower(inheritanceDiscriminatorCode(object, item))
		if requested[key] && !kept[key] {
			kept[key] = true
		} else {
			removed[object.ID] = true
		}
	}
	g.removeGraphObjects(removed)
	for _, code := range codes {
		code = strings.TrimSpace(code)
		if !kept[strings.ToLower(code)] {
			attribute := appendObject(g, NewID(), "EntityAttribute", groupID, "Attributes", code, code)
			attribute.Attributes["DataType"] = "BL"
		}
	}
	return nil
}

func (g *Graph) linkInheritance(ids []string, diagramID string) error {
	if (g.Kind != "cdm" && g.Kind != "ldm") || len(ids) != 2 {
		return fmt.Errorf("请选择子实体和父实体或继承符号")
	}
	child, target := g.Object(ids[0]), g.Object(ids[1])
	if child == nil || target == nil || child.Class != "Entity" ||
		(target.Class != "Entity" && target.Class != "Inheritance") {
		return fmt.Errorf("请选择子实体和父实体或继承符号")
	}
	if target.Class == "Entity" && g.InheritanceNotation == "barker" {
		for _, object := range g.Objects {
			if object.Class == "Inheritance" && object.Link("ParentEntity") == target.ID {
				target = g.Object(object.ID)
				break
			}
		}
	}
	var group Object
	children := []string{child.ID}
	if target.Class == "Inheritance" {
		group = *target
		for _, object := range g.Objects {
			if object.Class == "InheritanceLink" && object.Link("Object1") == group.ID {
				children = append(children, object.Link("Object2"))
			}
		}
	} else {
		parentID := target.ParentID
		if owner := g.Object(parentID); owner == nil || (owner.Class != "Model" && owner.Class != "Package") {
			parentID = g.RootID
		}
		baseName, baseCode := target.Name()+" 继承", target.Code()+"_inheritance"
		name, code := baseName, baseCode
		for suffix := 2; slices.ContainsFunc(g.Objects, func(object Object) bool {
			return object.Class == "Inheritance" && object.ParentID == parentID &&
				(strings.EqualFold(object.Name(), name) || strings.EqualFold(object.Code(), code))
		}); suffix++ {
			name = fmt.Sprintf("%s %d", baseName, suffix)
			code = fmt.Sprintf("%s_%d", baseCode, suffix)
		}
		group = Object{ID: NewID(), Class: "Inheritance", ParentID: parentID,
			Attributes: map[string]string{"Name": name, "Code": code},
			References: map[string][]ObjectReference{"ParentEntity": {{ID: target.ID, Class: "Entity"}}}}
	}
	return g.editInheritance(Edit{Object: &group, IDs: children, DiagramID: diagramID})
}

func (g *Graph) editInheritance(edit Edit) error {
	if (g.Kind != "cdm" && g.Kind != "ldm") || edit.Object == nil || edit.Object.ID == "" || edit.Object.Class != "Inheritance" {
		return fmt.Errorf("请选择概念或逻辑模型中的继承")
	}
	group := *edit.Object
	priorIssues := g.planInheritance().issues
	parent := g.Object(group.Link("ParentEntity"))
	if parent == nil || parent.Class != "Entity" {
		return fmt.Errorf("请选择继承的父实体")
	}
	if len(edit.IDs) == 0 {
		return fmt.Errorf("至少选择一个子实体")
	}
	if strings.TrimSpace(group.Attributes["Name"]) == "" || strings.TrimSpace(group.Attributes["Code"]) == "" {
		return fmt.Errorf("请输入继承的名称和标识")
	}
	group.Attributes = maps.Clone(group.Attributes)
	group.Collection = "Inheritances"
	if previous := g.Object(group.ID); previous != nil {
		if previous.Class != group.Class {
			return fmt.Errorf("此标识已由其他模型对象使用")
		}
		group.ParentID = previous.ParentID
		group.Attributes["ObjectID"] = previous.Attributes["ObjectID"]
	} else {
		group.ParentID = parent.ParentID
		if owner := g.Object(group.ParentID); owner == nil || (owner.Class != "Package" && owner.Class != "Model") {
			group.ParentID = g.RootID
		}
	}
	if group.Attributes["ObjectID"] == "" {
		group.Attributes["ObjectID"] = strings.ToUpper(NewID())
	}
	selected := map[string]bool{}
	for _, id := range edit.IDs {
		if object := g.Object(id); object == nil || object.Class != "Entity" || selected[id] || id == parent.ID {
			return fmt.Errorf("请选择各不相同且有别于父实体的子实体")
		}
		selected[id] = true
	}
	kept, removed := map[string]bool{}, map[string]bool{}
	for _, object := range g.Objects {
		if object.Class != "InheritanceLink" || object.Link("Object1") != group.ID {
			continue
		}
		child := object.Link("Object2")
		if !selected[child] || kept[child] {
			removed[object.ID] = true
		} else {
			kept[child] = true
		}
	}
	g.removeGraphObjects(removed)
	if current := g.Object(group.ID); current != nil {
		*current = group
	} else {
		g.Objects = append(g.Objects, group)
	}
	if edit.DiscriminatorCodes != nil {
		if err := g.editInheritanceDiscriminators(group.ID, *edit.DiscriminatorCodes); err != nil {
			return err
		}
	}
	for _, id := range edit.IDs {
		if kept[id] {
			continue
		}
		g.Objects = append(g.Objects, Object{
			ID: NewID(), Class: "InheritanceLink", Collection: "InheritanceLinks", ParentID: group.ParentID,
			Attributes: map[string]string{"ObjectID": strings.ToUpper(NewID())},
			References: map[string][]ObjectReference{
				"Object1": {{Class: "Inheritance", ID: group.ID}}, "Object2": {{Class: "Entity", ID: id}},
			},
		})
	}
	for _, issue := range g.planInheritance().issues {
		if issue.Severity == "error" && (issue.ObjectID == group.ID || !slices.Contains(priorIssues, issue)) {
			return fmt.Errorf("%s", issue.Message)
		}
	}
	return g.placeInheritance(group.ID, edit.DiagramID)
}

func (g *Graph) placeInheritance(groupID, diagramID string) error {
	group := *g.Object(groupID)
	if diagramID == "" {
		diagramID = g.DefaultDiagram()
	}
	links := []Object{}
	symbolsByDiagram := map[string]map[string]Object{}
	rootSymbols := map[string]Object{}
	var diagrams []string
	for _, object := range g.Objects {
		if object.IsDiagram() {
			diagrams = append(diagrams, object.ID)
		}
		if object.Class == "InheritanceLink" && object.Link("Object1") == groupID {
			links = append(links, object)
		}
		if object.Collection == "Symbols" {
			if object.Class == "InheritanceRootLinkSymbol" {
				if object.Link("Object") == groupID {
					rootSymbols[object.ParentID] = object
				}
				continue
			}
			if symbolsByDiagram[object.ParentID] == nil {
				symbolsByDiagram[object.ParentID] = map[string]Object{}
			}
			symbolsByDiagram[object.ParentID][object.Link("Object")] = object
		}
	}
	for _, diagram := range diagrams {
		symbols := symbolsByDiagram[diagram]
		parent := symbols[group.Link("ParentEntity")]
		marker := symbols[groupID]
		if diagram == diagramID && marker.ID == "" && parent.ID != "" {
			// Place the exchange symbol using the original diagram coordinates, even in Barker mode.
			original := *g
			original.InheritanceNotation = "er"
			position := inheritanceSymbolPosition(original.Canvas(diagram), group.Link("ParentEntity"), links)
			if err := g.setGraphPosition(groupID, diagram, position); err != nil {
				return err
			}
			marker = g.Objects[len(g.Objects)-1]
		}
		root := rootSymbols[diagram]
		if marker.ID == "" || parent.ID == "" {
			if root.ID != "" {
				g.removeGraphObjects(map[string]bool{root.ID: true})
			}
		} else {
			g.putInheritanceEdge(diagram, root, group, marker, parent, "InheritanceRootLinkSymbol")
		}
		if marker.ID != "" {
			for _, link := range links {
				child, edge := symbols[link.Link("Object2")], symbols[link.ID]
				if child.ID != "" && child.Class == "EntitySymbol" {
					g.putInheritanceEdge(diagram, edge, link, child, marker, "InheritanceLinkSymbol")
				}
			}
		}
	}
	return nil
}

func inheritanceSymbolPosition(canvas Model, entity string, links []Object) Point {
	parent := canvas.Table(entity)
	if parent == nil {
		return canvas.NextPosition()
	}
	halfWidth, halfHeight := float64(inheritanceSymbolWidth)/2, float64(inheritanceSymbolHeight)/2
	parentHeight := cardHeight(len(parent.Columns))
	position := Point{X: parent.Position.X + CardWidth/2 - halfWidth, Y: parent.Position.Y + parentHeight + 22}
	for _, link := range links {
		child := canvas.Table(link.Link("Object2"))
		if child == nil {
			continue
		}
		a, b := parent.Position, child.Position
		childHeight := cardHeight(len(child.Columns))
		switch {
		case b.Y >= a.Y+parentHeight+inheritanceSymbolHeight:
			position.Y = (a.Y+parentHeight+b.Y)/2 - halfHeight
		case a.Y >= b.Y+childHeight+inheritanceSymbolHeight:
			position.Y = (b.Y+childHeight+a.Y)/2 - halfHeight
		case b.X >= a.X+CardWidth+inheritanceSymbolWidth || a.X >= b.X+CardWidth+inheritanceSymbolWidth:
			position.X = (a.X+b.X+CardWidth)/2 - halfWidth
			position.Y = (a.Y+b.Y)/2 + 22
		}
		break
	}
	return avoidInheritanceSymbolOverlap(canvas, "", position)
}

func (g *Graph) putInheritanceEdge(diagramID string, edge, object, source, destination Object, class string) {
	if edge.Link("SourceSymbol") == source.ID && edge.Link("DestinationSymbol") == destination.ID {
		return
	}
	sourceX1, sourceY1, sourceX2, sourceY2, _ := readRectangle(source.Attributes["Rect"])
	destX1, destY1, destX2, destY2, _ := readRectangle(destination.Attributes["Rect"])
	x1, y1 := (sourceX1+sourceX2)/2, (sourceY1+sourceY2)/2
	x2, y2 := (destX1+destX2)/2, (destY1+destY2)/2
	if edge.ID == "" {
		edge = Object{ID: NewID(), Class: class, ParentID: diagramID, Collection: "Symbols"}
	}
	edge.Attributes = maps.Clone(edge.Attributes)
	if edge.Attributes == nil {
		edge.Attributes = map[string]string{}
	}
	edge.Attributes["Rect"] = fmt.Sprintf("((%.0f,%.0f),(%.0f,%.0f))", min(x1, x2), min(y1, y2), max(x1, x2), max(y1, y2))
	edge.Attributes["ListOfPoints"] = fmt.Sprintf("((%.0f,%.0f),(%.0f,%.0f))", x1, y1, x2, y2)
	edge.References = maps.Clone(edge.References)
	if edge.References == nil {
		edge.References = map[string][]ObjectReference{}
	}
	edge.References["Object"] = []ObjectReference{{Class: object.Class, ID: object.ID}}
	edge.References["SourceSymbol"] = []ObjectReference{{Class: source.Class, ID: source.ID}}
	edge.References["DestinationSymbol"] = []ObjectReference{{Class: destination.Class, ID: destination.ID}}
	if previous := g.Object(edge.ID); previous != nil {
		*previous = edge
	} else {
		g.Objects = append(g.Objects, edge)
	}
}
