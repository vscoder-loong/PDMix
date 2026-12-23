package schema

import (
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	graphUnits              = 50
	inheritanceSymbolWidth  = 32
	inheritanceSymbolHeight = 22
)

type InheritanceSymbol struct {
	Complete          bool   `json:"complete"`
	MutuallyExclusive bool   `json:"mutuallyExclusive"`
	Notation          string `json:"notation,omitempty"`
}

var coordinates = regexp.MustCompile(`-?\d+`)

func readRectangle(value string) (left, top, right, bottom float64, ok bool) {
	parts := coordinates.FindAllString(value, 4+1)
	if len(parts) != 4 {
		return 0, 0, 0, 0, false
	}
	var rect [4]float64
	for i, part := range parts {
		v, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return 0, 0, 0, 0, false
		}
		rect[i] = v
	}
	return min(rect[0], rect[2]), min(rect[1], rect[3]), max(rect[0], rect[2]), max(rect[1], rect[3]), true
}

func (g *Graph) setGraphPosition(id, diagramID string, point Point) error {
	if diagramID == "" {
		diagramID = g.DefaultDiagram()
	}
	if d := g.Object(diagramID); d == nil || !d.IsDiagram() {
		return fmt.Errorf("图不存在")
	}
	rect := func(width, height float64) string {
		x, y := point.X*graphUnits, point.Y*graphUnits
		return fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", x, y, x+width, y+height)
	}
	for i := range g.Objects {
		symbol := &g.Objects[i]
		if symbol.ParentID != diagramID || symbol.Collection != "Symbols" || symbol.Link("Object") != id ||
			symbol.Class == "InheritanceRootLinkSymbol" {
			continue
		}
		left, top, right, bottom, ok := readRectangle(symbol.Attributes["Rect"])
		if !ok {
			left, top, right, bottom = 0, 0, CardWidth*graphUnits, 124*graphUnits
		}
		symbol.Attributes = maps.Clone(symbol.Attributes)
		symbol.Attributes["Rect"] = rect(right-left, bottom-top)
		return nil
	}
	object := g.Object(id)
	if object == nil || !object.IsNavigatorObject() || object.IsDiagram() {
		return fmt.Errorf("无可用的图形对象")
	}
	class := object.Class
	if class == "Shortcut" {
		class = "ExtendedObject"
	}
	width, height := float64(CardWidth), float64(124)
	if class == "Inheritance" {
		width, height = inheritanceSymbolWidth, inheritanceSymbolHeight
	}
	g.Objects = append(g.Objects, Object{ID: NewID(), Class: class + "Symbol", ParentID: diagramID, Collection: "Symbols",
		Attributes: map[string]string{"Rect": rect(width*graphUnits, height*graphUnits), "IconMode": "-1"},
		References: map[string][]ObjectReference{"Object": {{ID: id, Class: object.Class}}}})
	return nil
}

// SetGraphPosition places an object on a graph diagram for exchange imports.
func (g *Graph) SetGraphPosition(id, diagramID string, point Point) error {
	return g.setGraphPosition(id, diagramID, point)
}

func (g *Graph) layoutGraph(diagramID string) error {
	if diagramID == "" {
		diagramID = g.DefaultDiagram()
	}
	layout := *g
	if layout.InheritanceNotation == "barker" {
		layout.InheritanceNotation = "er"
	}
	canvas := layout.Canvas(diagramID)
	canvas.Layout()
	for _, card := range canvas.Tables {
		if err := g.setGraphPosition(card.ID, diagramID, card.Position); err != nil {
			return err
		}
	}
	return nil
}

func (g Graph) Canvas(diagramID string) Model {
	if diagramID == "" {
		diagramID = g.DefaultDiagram()
	}
	if diagram := g.Object(diagramID); diagram != nil {
		switch diagram.Class {
		case "TimelineDiagram":
			return g.timelineCanvas()
		case "OrganizationChartDiagram":
			return g.organizationChartCanvas(diagramID)
		}
	}
	cardModel := Model{}
	barker := g.InheritanceNotation == "barker" && (g.Kind == "cdm" || g.Kind == "ldm")
	objects, symbols := make(map[string]Object, len(g.Objects)), map[string]Object{}
	children := make(map[string][]Object, len(g.Objects))
	for _, o := range g.Objects {
		objects[o.ID] = o
		children[o.ParentID] = append(children[o.ParentID], o)
		if o.ParentID == diagramID && o.Collection == "Symbols" {
			symbols[o.ID] = o
		}
	}
	var logicalTables []Table
	logicalIndices := map[string]int{}
	var inheritance inheritancePlan
	if g.Kind == "ldm" || barker {
		inheritance = g.planInheritance()
	}
	if g.Kind == "ldm" {
		for _, o := range g.Objects {
			if o.Class == "Entity" {
				logicalIndices[o.ID] = len(logicalTables)
				logicalTables = append(logicalTables, logicalEntityTable(o, children[o.ID], objects, nil))
			}
		}
		migrateInheritanceColumns(logicalTables, logicalIndices, inheritance, objects, true)
	}
	cards := map[string]bool{}
	addCard := func(o Object, position Point) {
		if !o.IsNavigatorObject() || o.IsDiagram() || cards[o.ID] {
			return
		}
		cards[o.ID] = true
		if index, ok := logicalIndices[o.ID]; ok {
			table := logicalTables[index]
			table.Position = position
			cardModel.Tables = append(cardModel.Tables, table)
			return
		}
		t := Table{ID: o.ID, Name: o.Name(), Code: o.Code(), Comment: o.Attributes["Comment"], Position: position}
		if o.Class == "Inheritance" {
			t.InheritanceSymbol = &InheritanceSymbol{Complete: inheritanceFlag(o, "Complete", true),
				MutuallyExclusive: inheritanceFlag(o, "MutuallyExclusive", false), Notation: g.InheritanceNotation}
		}
		for _, field := range children[o.ID] {
			if !isGraphField(field.Class) && !field.isFactMeasure() {
				continue
			}
			name, dataType := field.Name(), field.Attributes["DataType"]
			if g.Kind == "oom" && field.Class == "Operation" {
				dataType = field.Attributes["ReturnType"]
			}
			if aggregation := field.Attributes["AggregateFunction"]; field.isFactMeasure() && aggregation != "" {
				if dataType != "" {
					aggregation += " · " + dataType
				}
				dataType = aggregation
			}
			if item := objects[field.Link("DataItem")]; item.ID != "" {
				if field.Attributes["Name"] == "" {
					name = item.Name()
				}
				if dataType == "" {
					dataType = item.Attributes["DataType"]
				}
			}
			t.Columns = append(t.Columns, Column{ID: field.ID, Name: name, Code: name, Type: dataType})
		}
		cardModel.Tables = append(cardModel.Tables, t)
	}
	edges := map[string]bool{}
	for _, s := range children[diagramID] {
		if s.Collection != "Symbols" {
			continue
		}
		object := objects[s.Link("Object")]
		if object.ID == "" {
			continue
		}
		source, dest := s.Link("SourceSymbol"), s.Link("DestinationSymbol")
		if source != "" && dest != "" {
			edges[object.ID] = true
			cardModel.References = append(cardModel.References, Reference{ID: object.ID, Code: object.Code(),
				Class: object.Class, Parent: symbols[source].Link("Object"), Child: symbols[dest].Link("Object")})
			continue
		}
		x, y, _, _, _ := readRectangle(s.Attributes["Rect"])
		addCard(object, Point{x / graphUnits, y / graphUnits})
	}
	if len(cardModel.Tables) == 0 {
		for _, o := range g.Objects {
			if (o.ParentID == g.RootID || objects[o.ParentID].Class == "Package" || o.Class == "Requirement") &&
				!isGraphField(o.Class) && !o.isEdge() && o.Class != "Shortcut" {
				addCard(o, Point{})
			}
		}
		cardModel.Layout()
	}
	for _, o := range g.Objects {
		if edges[o.ID] || !o.isEdge() {
			continue
		}
		from, to := o.graphEndpoints()
		if cards[from] && cards[to] {
			cardModel.References = append(cardModel.References, Reference{ID: o.ID, Code: o.Code(), Class: o.Class, Parent: from, Child: to})
		}
	}
	for _, object := range g.Objects {
		parent := object.Link("ParentEntity")
		if object.Class == "Inheritance" && !edges[object.ID] && cards[object.ID] && cards[parent] {
			cardModel.References = append(cardModel.References, Reference{ID: object.ID, Code: object.Code(),
				Class: object.Class, Parent: object.ID, Child: parent})
		}
	}
	if barker {
		cardModel.layoutBarkerInheritance(inheritance)
		return cardModel
	}
	cardModel.routeInheritanceLinks()
	return cardModel
}

func (g Graph) organizationChartCanvas(diagramID string) Model {
	objects := make(map[string]Object, len(g.Objects))
	positions := make(map[string]Point)
	for _, object := range g.Objects {
		objects[object.ID] = object
		if object.ParentID == diagramID && object.Collection == "Symbols" {
			if id := object.Link("Object"); id != "" {
				left, top, _, _, ok := readRectangle(object.Attributes["Rect"])
				if ok {
					positions[id] = Point{X: left / graphUnits, Y: top / graphUnits}
				}
			}
		}
	}

	units, people, roles := make([]Object, 0), make([]Object, 0), make([]Object, 0)
	for _, object := range g.Objects {
		switch object.Class {
		case "OrganizationUnit":
			units = append(units, object)
		case "Person":
			people = append(people, object)
		case "Role":
			roles = append(roles, object)
		}
	}

	unitIDs := make(map[string]bool, len(units))
	for _, unit := range units {
		unitIDs[unit.ID] = true
	}
	unitParent := make(map[string]string, len(units))
	for _, unit := range units {
		if unitIDs[unit.ParentID] {
			unitParent[unit.ID] = unit.ParentID
		}
		for _, reference := range unit.References["SubOrganizations"] {
			if unitIDs[reference.ID] {
				unitParent[reference.ID] = unit.ID
			}
		}
	}

	depths := make(map[string]int, len(units))
	maxDepth := 0
	for _, unit := range units {
		if _, known := depths[unit.ID]; known {
			continue
		}
		path := make([]string, 0)
		seen := make(map[string]bool)
		currentID := unit.ID
		for currentID != "" {
			if _, known := depths[currentID]; known || seen[currentID] {
				break
			}
			seen[currentID] = true
			path = append(path, currentID)
			currentID = unitParent[currentID]
		}
		depth := depths[currentID]
		for index := len(path) - 1; index >= 0; index-- {
			depth++
			depths[path[index]] = depth
			maxDepth = max(maxDepth, depth-1)
		}
	}

	rowByDepth := make(map[int]int)
	tables := make([]Table, 0, len(units)+len(people)+len(roles))
	cardIDs := make(map[string]bool, cap(tables))
	addCard := func(object Object, position Point) {
		if _, exists := positions[object.ID]; exists {
			position = positions[object.ID]
		}
		cardIDs[object.ID] = true
		tables = append(tables, Table{ID: object.ID, Name: object.Name(), Code: object.Code(),
			Comment: object.Attributes["Comment"], Position: position})
	}
	columnWidth := float64(CardWidth + 110)
	rowHeight := float64(158)
	for _, unit := range units {
		depth := max(0, depths[unit.ID]-1)
		row := rowByDepth[depth]
		rowByDepth[depth]++
		addCard(unit, Point{X: float64(depth) * columnWidth, Y: float64(row) * rowHeight})
	}
	personX := float64(maxDepth+1) * columnWidth
	for index, person := range people {
		addCard(person, Point{X: personX, Y: float64(index) * rowHeight})
	}
	roleX := personX + columnWidth
	for index, role := range roles {
		addCard(role, Point{X: roleX, Y: float64(index) * rowHeight})
	}

	references := make([]Reference, 0)
	seenReferences := make(map[string]bool)
	addReference := func(class, code, parentID, childID string) {
		if !cardIDs[parentID] || !cardIDs[childID] || parentID == childID {
			return
		}
		key := class + "\x00" + parentID + "\x00" + childID
		if seenReferences[key] {
			return
		}
		seenReferences[key] = true
		references = append(references, Reference{ID: "organization-chart:" + class + ":" + parentID + ":" + childID,
			Code: code, Class: class, Parent: parentID, Child: childID})
	}
	for _, unit := range units {
		for _, reference := range unit.References["SubOrganizations"] {
			addReference("SubOrganization", "子组织", unit.ID, reference.ID)
		}
		if parentID := unitParent[unit.ID]; parentID != "" {
			addReference("SubOrganization", "子组织", parentID, unit.ID)
		}
		for _, reference := range unit.References["People"] {
			addReference("PersonMembership", "组织成员", unit.ID, reference.ID)
		}
		for _, reference := range unit.References["Roles"] {
			addReference("RoleMembership", "组织角色", unit.ID, reference.ID)
		}
	}
	for _, person := range people {
		managerID := person.Link("Manager")
		addReference("PersonManager", "经理", managerID, person.ID)
		for _, reference := range person.References["Roles"] {
			addReference("RoleMembership", "人员角色", reference.ID, person.ID)
		}
	}
	for _, role := range roles {
		for _, reference := range role.References["People"] {
			addReference("RoleMembership", "角色成员", role.ID, reference.ID)
		}
	}
	for _, edge := range g.Objects {
		if !edge.isEdge() {
			continue
		}
		parentID, childID := edge.graphEndpoints()
		if !cardIDs[parentID] || !cardIDs[childID] || parentID == childID {
			continue
		}
		key := edge.Class + "\x00" + parentID + "\x00" + childID
		if seenReferences[key] {
			continue
		}
		seenReferences[key] = true
		references = append(references, Reference{ID: edge.ID, Code: edge.Name(), Class: edge.Class,
			Parent: parentID, Child: childID})
	}
	return Model{Tables: tables, References: references}
}

func (g Graph) timelineCanvas() Model {
	type candidate struct {
		item   TimelineItem
		parent string
	}
	tracked := map[string]bool{"Program": true, "Project": true, "Phase": true, "Initiative": true, "Goal": true}
	objects := make(map[string]Object, len(g.Objects))
	for _, object := range g.Objects {
		objects[object.ID] = object
	}
	candidates := make([]candidate, 0)
	children := make(map[string][]candidate)
	roots := make([]candidate, 0)
	for _, object := range g.Objects {
		if !tracked[object.Class] {
			continue
		}
		item := TimelineItem{
			ID: object.ID, ParentID: object.ParentID, Class: object.Class, Name: object.Name(),
			StartDate: object.Attributes["StartDate"], EndDate: object.Attributes["EndDate"],
			Status: object.Attributes["Status"], Progress: object.Attributes["Progress"],
		}
		if object.Class == "Goal" && item.StartDate == "" {
			item.StartDate = object.Attributes["TargetDate"]
			item.EndDate = item.StartDate
		}
		if owner := objects[object.Link("Owner")]; owner.ID != "" {
			item.Owner = owner.Name()
		}
		parentItem := ""
		for parentID := object.ParentID; parentID != "" && parentID != g.RootID; {
			parent, ok := objects[parentID]
			if !ok {
				break
			}
			if tracked[parent.Class] {
				item.Depth++
				if parentItem == "" {
					parentItem = parent.ID
				}
			}
			parentID = parent.ParentID
		}
		candidates = append(candidates, candidate{item: item, parent: parentItem})
	}
	for _, candidate := range candidates {
		if candidate.parent == "" {
			roots = append(roots, candidate)
		} else {
			children[candidate.parent] = append(children[candidate.parent], candidate)
		}
	}
	ordered := make([]candidate, 0, len(candidates))
	var appendTree func(candidate)
	appendTree = func(candidate candidate) {
		ordered = append(ordered, candidate)
		for _, child := range children[candidate.item.ID] {
			appendTree(child)
		}
	}
	for _, root := range roots {
		appendTree(root)
	}

	items := make([]TimelineItem, len(ordered))
	tables := make([]Table, len(ordered))
	var first, last time.Time
	for index, candidate := range ordered {
		item := candidate.item
		items[index] = item
		tables[index] = Table{ID: item.ID, Name: item.Name, Code: item.Class, Position: Point{Y: float64(index * 48)}}
		for _, value := range []string{item.StartDate, item.EndDate} {
			date, ok := parseTimelineDate(value)
			if !ok {
				continue
			}
			if first.IsZero() || date.Before(first) {
				first = date
			}
			if last.IsZero() || date.After(last) {
				last = date
			}
		}
	}
	timeline := &Timeline{Items: items}
	if !first.IsZero() {
		timeline.StartDate = first.Format(time.DateOnly)
		timeline.EndDate = last.Format(time.DateOnly)
	}
	return Model{Tables: tables, References: []Reference{}, Timeline: timeline}
}

func parseTimelineDate(value string) (time.Time, bool) {
	for _, layout := range []string{time.DateOnly, time.RFC3339, "2006-01-02 15:04:05"} {
		date, err := time.Parse(layout, value)
		if err == nil {
			return date, true
		}
	}
	return time.Time{}, false
}

func isGraphField(class string) bool {
	switch class {
	case "EntityAttribute", "Attribute", "Operation", "Parameter", "Port", "Part", "Identifier", "DataItem", "Domain", "BusinessRule",
		"FactMeasure", "FactAttribute", "DimensionAttribute":
		return true
	}
	return false
}

func (o Object) isEdge() bool {
	if strings.HasSuffix(o.Class, "Diagram") {
		return false
	}
	if strings.HasSuffix(o.Class, "Link") || strings.HasSuffix(o.Class, "Flow") ||
		strings.HasSuffix(o.Class, "Relationship") || strings.HasSuffix(o.Class, "Association") {
		return true
	}
	from, to := o.graphEndpoints()
	return from != "" && to != ""
}

func (o Object) graphEndpoints() (string, string) {
	for _, pair := range [][2]string{{"Object1", "Object2"}, {"Source", "Target"}, {"Source", "Destination"}, {"StartObject", "EndObject"}, {"From", "To"}} {
		if from, to := o.Link(pair[0]), o.Link(pair[1]); from != "" && to != "" {
			return from, to
		}
	}
	return "", ""
}
