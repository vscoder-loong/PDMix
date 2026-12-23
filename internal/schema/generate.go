package schema

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

type GeneratedObject struct {
	SourceDocument string `json:"sourceDocument"`
	SourceObject   string `json:"sourceObject"`
	TargetObject   string `json:"targetObject"`
}

type GenerationOptions struct {
	Kind         string            `json:"kind"`
	Dialect      string            `json:"dialect"`
	TypeMap      map[string]string `json:"typeMap,omitempty"`
	Name         string            `json:"name,omitempty"`
	TargetName   string            `json:"targetName,omitempty"`
	IncludeViews bool              `json:"includeViews,omitempty"`
}

// UnmarshalJSON accepts both JSON booleans and the 0/1 values produced by
// older Cocoa controls for checkbox options.
func (o *GenerationOptions) UnmarshalJSON(data []byte) error {
	var raw struct {
		Kind         string            `json:"kind"`
		Dialect      string            `json:"dialect"`
		TypeMap      map[string]string `json:"typeMap"`
		Name         string            `json:"name"`
		TargetName   string            `json:"targetName"`
		IncludeViews json.RawMessage   `json:"includeViews"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	includeViews := false
	if len(raw.IncludeViews) != 0 && string(raw.IncludeViews) != "null" {
		if err := json.Unmarshal(raw.IncludeViews, &includeViews); err != nil {
			var number int
			if numberErr := json.Unmarshal(raw.IncludeViews, &number); numberErr != nil {
				return err
			}
			includeViews = number != 0
		}
	}
	*o = GenerationOptions{Kind: raw.Kind, Dialect: raw.Dialect, TypeMap: raw.TypeMap,
		Name: raw.Name, TargetName: raw.TargetName, IncludeViews: includeViews}
	return nil
}

func (o GenerationOptions) MarshalJSON() ([]byte, error) {
	type plain GenerationOptions
	return json.Marshal(plain(o))
}

var standardType = regexp.MustCompile(`^([A-Z]+)(\d+)?(?:[,\.]([0-9]+))?$`)

func relType(value string, attrs map[string]string, custom map[string]string) string {
	if mapped := custom[value]; mapped != "" {
		return mapped
	}
	switch value = strings.TrimSpace(value); value {
	case "":
		return "text"
	case "I", "SI":
		return "integer"
	case "LI":
		return "bigint"
	case "BL":
		return "boolean"
	case "D":
		return "date"
	case "T":
		return "time"
	case "DT", "TS":
		return "timestamp"
	case "TXT", "LA":
		return "text"
	case "F", "LF", "SF":
		return "double precision"
	case "BIN", "LB", "PIC", "OLE", "BMP":
		return "blob"
	}
	parts := standardType.FindStringSubmatch(value)
	if len(parts) == 0 {
		return value
	}
	size, precision := parts[2], parts[3]
	if size == "" {
		size = attrs["Length"]
	}
	if precision == "" {
		precision = attrs["Precision"]
	}
	switch parts[1] {
	case "A", "VA", "V", "NOA", "NOVA":
		if size == "" || size == "0" {
			size = "255"
		}
		return "varchar(" + size + ")"
	case "N", "DC", "MN", "M":
		if size == "" || size == "0" {
			return "numeric"
		}
		if precision != "" && precision != "0" {
			size += "," + precision
		}
		return "numeric(" + size + ")"
	default:
		return value
	}
}

func GenerateDataModel(source Model, options GenerationOptions) (Model, error) {
	if err := source.CheckShape(); err != nil {
		return Model{}, err
	}
	if options.Kind == "dmm" {
		return GenerateDataMovement(source, MovementOptions{
			Name:         options.Name,
			TargetName:   options.TargetName,
			IncludeViews: options.IncludeViews,
		})
	}
	if options.Kind != "pdm" && options.Kind != "cdm" && options.Kind != "ldm" {
		return Model{}, fmt.Errorf("目标模型需要是 CDM、LDM、PDM 或 DMM")
	}
	if source.Graph != nil && source.Graph.Kind != "cdm" && source.Graph.Kind != "ldm" {
		return Model{}, fmt.Errorf("源模型需要是 CDM、LDM 或 PDM")
	}
	if source.Graph != nil && options.Kind != "pdm" {
		return generateLogical(source, options)
	}
	if source.Graph != nil {
		return generatePhysical(source, options)
	}
	if options.Kind == "pdm" {
		m, err := source.clone()
		if err != nil {
			return Model{}, err
		}
		m.DocumentID, m.Name = NewID(), source.Name+"（生成）"
		if options.Dialect != "" {
			m.Dialect = options.Dialect
		}
		m.Generation = nil
		for _, p := range m.Packages {
			recordGeneration(&m, source, p.ID, p.ID)
		}
		for _, d := range m.Domains {
			recordGeneration(&m, source, d.ID, d.ID)
		}
		for _, t := range m.Tables {
			recordGeneration(&m, source, t.ID, t.ID)
			for i, c := range t.Columns {
				recordGeneration(&m, source, c.ID, c.ID)
				if replacement := options.TypeMap[c.Type]; replacement != "" {
					t.Columns[i].Type = replacement
				}
			}
			for _, index := range t.Indexes {
				recordGeneration(&m, source, index.ID, index.ID)
			}
			for _, key := range t.Keys {
				recordGeneration(&m, source, key.ID, key.ID)
			}
		}
		for _, view := range m.Views {
			recordGeneration(&m, source, view.ID, view.ID)
			for _, column := range view.Columns {
				recordGeneration(&m, source, column.ID, column.ID)
			}
		}
		for _, reference := range m.References {
			recordGeneration(&m, source, reference.ID, reference.ID)
		}
		for _, diagram := range m.Diagrams {
			recordGeneration(&m, source, diagram.ID, diagram.ID)
		}
		for _, object := range m.PhysicalObjects {
			recordGeneration(&m, source, object.ID, object.ID)
		}
		return m, nil
	}
	return physicalToGraph(source, options.Kind)
}

func recordGeneration(target *Model, source Model, from, to string) {
	target.Generation = append(target.Generation, GeneratedObject{source.DocumentID, from, to})
}

func appendObject(g *Graph, id, class, parent, collection, name, code string) *Object {
	o := Object{ID: id, Class: class, ParentID: parent, Collection: collection,
		Attributes: map[string]string{"Name": name, "Code": code, "ObjectID": strings.ToUpper(NewID())}}
	g.Objects = append(g.Objects, o)
	return &g.Objects[len(g.Objects)-1]
}

func generateLogical(source Model, options GenerationOptions) (Model, error) {
	m, err := source.clone()
	if err != nil {
		return Model{}, err
	}
	m.DocumentID, m.Name = NewID(), source.Name+"（生成）"
	m.Generation = nil
	g := m.Graph
	g.Kind = options.Kind
	spec := ModelKinds[g.Kind]
	root := g.Object(g.RootID)
	root.Attributes["Name"], root.Attributes["ObjectID"] = m.Name, strings.ToUpper(m.DocumentID)
	for i := range g.Objects {
		o := &g.Objects[i]
		if o.Class == "ConceptualDiagram" || o.Class == "LogicalDiagram" {
			o.Class, o.Collection = spec.DiagramClass, spec.DiagramCollection
		}
		o.Attributes = maps.Clone(o.Attributes)
		for role, refs := range o.References {
			for j, ref := range refs {
				if ref.Class == "ConceptualDiagram" || ref.Class == "LogicalDiagram" {
					o.References[role][j].Class = spec.DiagramClass
				}
			}
		}
		switch o.Class {
		case "EntityAttribute":
			if item := g.Object(o.Link("DataItem")); item != nil && g.Kind == "ldm" {
				for _, attr := range []string{"Name", "Code", "DataType", "Length", "Precision", "Comment", "DefaultValue"} {
					if o.Attributes[attr] == "" && item.Attributes[attr] != "" {
						o.Attributes[attr] = item.Attributes[attr]
					}
				}
				if o.Link("Domain") == "" && item.Link("Domain") != "" {
					o.References["Domain"] = slices.Clone(item.References["Domain"])
				}
				delete(o.References, "DataItem")
			}
		}
		if o.IsNavigatorObject() {
			recordGeneration(&m, source, o.ID, o.ID)
		}
	}
	if g.Kind == "ldm" {
		g.Objects = slices.DeleteFunc(g.Objects, func(o Object) bool { return o.Class == "DataItem" })
		m.Generation = slices.DeleteFunc(m.Generation, func(o GeneratedObject) bool { return g.Object(o.TargetObject) == nil })
	}
	if options.Kind == "cdm" {
		var newItems []Object
		for i := range g.Objects {
			o := &g.Objects[i]
			if o.Class != "EntityAttribute" || o.Link("DataItem") != "" {
				continue
			}
			id := "item:" + o.ID
			item := Object{ID: id, Class: "DataItem", ParentID: g.RootID, Collection: "DataItems", Attributes: maps.Clone(o.Attributes), References: maps.Clone(o.References)}
			item.Attributes["ObjectID"] = strings.ToUpper(NewID())
			newItems = append(newItems, item)
			if o.References == nil {
				o.References = map[string][]ObjectReference{}
			}
			o.References["DataItem"] = []ObjectReference{{Class: "DataItem", ID: id}}
		}
		g.Objects = append(g.Objects, newItems...)
	}
	m.Source = Source{Format: "模型生成", Warnings: []string{}}
	return m, m.CheckShape()
}

func generatePhysical(source Model, options GenerationOptions) (Model, error) {
	dialect := options.Dialect
	if dialect == "" {
		dialect = "postgres"
	}
	m := New(source.Name+"（物理）", dialect)
	m.Source.Format = "模型生成"
	g := source.Graph
	objects := make(map[string]Object, len(g.Objects))
	entities := map[string]int{}
	children := map[string][]Object{}
	inheritance := g.planInheritance()
	for _, issue := range inheritance.issues {
		if issue.Severity == "error" {
			return Model{}, fmt.Errorf("无法生成物理模型：%s", issue.Message)
		}
		m.Source.Warnings = append(m.Source.Warnings, issue.Message)
	}
	packageFor := func(id string) string {
		for current := g.Object(id); current != nil; current = g.Object(current.ParentID) {
			if current.Class == "Package" {
				return current.ID
			}
		}
		return ""
	}
	for _, o := range g.Objects {
		objects[o.ID] = o
		children[o.ParentID] = append(children[o.ParentID], o)
	}
	for _, o := range g.Objects {
		switch o.Class {
		case "Package":
			m.Packages = append(m.Packages, Package{ID: o.ID, Name: o.Name(), Code: o.Code(),
				ParentID: packageFor(o.ParentID), Comment: o.Attributes["Comment"]})
		case "Domain":
			m.Domains = append(m.Domains, Domain{ID: o.ID, Name: o.Name(), Code: o.Code(), PackageID: packageFor(o.ParentID),
				Type:    relType(o.Attributes["DataType"], o.Attributes, options.TypeMap),
				Comment: o.Attributes["Comment"], Required: o.Attributes["Mandatory"] == "1", Default: o.Attributes["DefaultValue"]})
		case "Entity":
			fields := slices.Concat(children[o.ID], inheritance.discriminators[o.ID])
			t := logicalEntityTable(o, fields, objects, &options)
			t.PackageID = packageFor(o.ParentID)
			for _, field := range t.Columns {
				recordGeneration(&m, source, field.ID, field.ID)
			}
			entities[o.ID] = len(m.Tables)
			m.Tables = append(m.Tables, t)
			recordGeneration(&m, source, o.ID, o.ID)
		}
	}
	endpoints := generateInheritance(&m, source, inheritance, entities, objects)
	for _, o := range g.Objects {
		if o.Class != "Relationship" {
			continue
		}
		endsA, endsB := endpoints[o.Link("Object1")], endpoints[o.Link("Object2")]
		if len(endsA.tables) == 0 || len(endsB.tables) == 0 {
			m.Source.Warnings = append(m.Source.Warnings, "关系 "+o.Code()+" 的端点没有对应的物理表")
			continue
		}
		cardA := o.Attributes["Entity2ToEntity1RoleCardinality"]
		cardB := o.Attributes["Entity1ToEntity2RoleCardinality"]
		if many(cardA) && !many(cardB) {
			endsA, endsB = endsB, endsA
			cardA, cardB = cardB, cardA
		}
		if many(cardA) && many(cardB) {
			generateAssociationTables(&m, source, o, endsA.tables, endsB.tables, packageFor(o.ParentID))
			continue
		}
		for _, childID := range endsB.tables {
			// A collapsed subtype's mandatory reference applies only to its rows.
			mandatory := strings.HasPrefix(cardA, "1") && !endsB.rolledUp
			generateRelationshipReferences(&m, source, o, childID, endsA.tables, len(endsB.tables) > 1, mandatory, !many(cardA) && !many(cardB))
		}
	}
	associationSources := make(map[string]Object)
	for _, record := range m.Generation {
		if strings.HasPrefix(record.TargetObject, "association:") && objects[record.SourceObject].Class == "Relationship" {
			associationSources[record.TargetObject] = objects[record.SourceObject]
		}
	}
	for _, d := range g.Objects {
		if !d.IsDiagram() {
			continue
		}
		view := Diagram{ID: d.ID, Name: d.Name(), Code: d.Code(), PackageID: packageFor(d.ParentID), Symbols: []Symbol{}}
		canvas := g.Canvas(d.ID)
		for _, card := range canvas.Tables {
			if m.Table(card.ID) != nil {
				view.Symbols = append(view.Symbols, Symbol{ObjectID: card.ID, Position: card.Position})
			}
		}
		for _, table := range m.Tables {
			if relation, exists := associationSources[table.ID]; exists &&
				canvas.Table(relation.Link("Object1")) != nil && canvas.Table(relation.Link("Object2")) != nil {
				view.show(table.ID)
			}
		}
		m.addVisibleReferences(&view)
		m.Diagrams = append(m.Diagrams, view)
	}
	m.DefaultDiagramID = g.DefaultDiagram()
	if m.DiagramByID("") == nil && len(m.Diagrams) > 0 {
		m.DefaultDiagramID = m.Diagrams[0].ID
	}
	m.Layout()
	m.syncDefaultDiagram()
	m.Normalize()
	targetIDs := generatedTargetIDs(m)
	m.Generation = slices.DeleteFunc(m.Generation, func(record GeneratedObject) bool { return !targetIDs[record.TargetObject] })
	return m, m.CheckShape()
}

func generateRelationshipReferences(m *Model, source Model, relationship Object, childID string, parentIDs []string, expandChildren, mandatory, unique bool) {
	refID, code := relationship.ID, relationship.Code()
	if expandChildren {
		refID += ":" + childID
		code += "_" + m.Table(childID).Code
	}
	start := len(m.References)
	for _, parentID := range parentIDs {
		if parentID == childID && relationship.Link("Object1") != relationship.Link("Object2") {
			continue
		}
		parent := m.Table(parentID)
		if len(parent.PrimaryKey) == 0 {
			m.Source.Warnings = append(m.Source.Warnings, "关系 "+relationship.Code()+" 的目标表 "+parent.Code+" 缺少标识符")
			continue
		}
		id, name := refID, code
		if len(parentIDs) > 1 {
			id += ":parent:" + parentID
			name += "_" + parent.Code
		}
		migrateIdentifier(m, childID, parentID, id, name, mandatory && len(parentIDs) == 1, false)
		ref := &m.References[len(m.References)-1]
		if unique {
			ref.Cardinality = "0..1"
			key := Key{ID: "unique:" + id, Code: "UQ_" + name}
			for _, pair := range ref.Pairs {
				key.ColumnIDs = append(key.ColumnIDs, pair.Child)
			}
			child := m.Table(childID)
			child.Keys = append(child.Keys, key)
		}
		recordGeneration(m, source, relationship.ID, id)
	}
	if len(parentIDs) > 1 {
		for i := start; i < len(m.References); i++ {
			m.References[i].AlternativeGroup = relationship.ID
			m.References[i].AlternativeRequired = mandatory
		}
	}
}

func generateAssociationTables(m *Model, source Model, relationship Object, leftIDs, rightIDs []string, packageID string) {
	expand := len(leftIDs)*len(rightIDs) > 1
	for _, left := range leftIDs {
		for _, right := range rightIDs {
			if left == right && relationship.Link("Object1") != relationship.Link("Object2") {
				continue
			}
			a, b := m.Table(left), m.Table(right)
			if len(a.PrimaryKey) == 0 || len(b.PrimaryKey) == 0 {
				m.Source.Warnings = append(m.Source.Warnings, "多对多关系 "+relationship.Code()+" 的目标表缺少标识符")
				continue
			}
			base, code := relationship.ID, relationship.Code()
			if expand {
				base += ":" + left + ":" + right
				code += "_" + a.Code + "_" + b.Code
			}
			join := "association:" + base
			m.Tables = append(m.Tables, Table{ID: join, Name: relationship.Name(), Code: unusedTableCode(*m, code), PackageID: packageID})
			for i, target := range []string{left, right} {
				refID := fmt.Sprintf("%s:%d", base, i+1)
				migrateIdentifier(m, join, target, refID, fmt.Sprintf("FK_%s_%d", code, i+1), true, true)
				recordGeneration(m, source, relationship.ID, refID)
			}
			recordGeneration(m, source, relationship.ID, join)
		}
	}
}

func many(card string) bool {
	card = strings.TrimSpace(strings.ToLower(card))
	return strings.HasSuffix(card, "n") || strings.HasSuffix(card, "*") || strings.HasSuffix(card, "m")
}

func unusedTableCode(m Model, code string) string {
	candidate := code
	for n := 2; slices.ContainsFunc(m.Tables, func(t Table) bool { return strings.EqualFold(t.Code, candidate) }); n++ {
		candidate = fmt.Sprintf("%s_%d", code, n)
	}
	return candidate
}

func migrateIdentifier(m *Model, childID, parentID, refID, code string, required, identifying bool) {
	child, parent := m.Table(childID), m.Table(parentID)
	r := Reference{ID: refID, Code: code, Child: childID, Parent: parentID, OnDelete: "NO ACTION", OnUpdate: "NO ACTION", Cardinality: "0..n"}
	for _, id := range slices.Clone(parent.PrimaryKey) {
		field := parent.Column(id)
		if field == nil {
			continue
		}
		c := *field
		c.ID, c.Code, c.Identity, c.Required = refID+":"+field.ID, parent.Code+"_"+field.Code, false, required
		c.Default = ""
		if c.DomainID != "" {
			c.Type = m.EffectiveColumn(*field).Type
			c.DomainValuesFixed = true
		}
		for i := 2; slices.ContainsFunc(child.Columns, func(col Column) bool { return strings.EqualFold(col.Code, c.Code) }); i++ {
			c.Code = fmt.Sprintf("%s_%s_%d", parent.Code, field.Code, i)
		}
		child.Columns = append(child.Columns, c)
		if identifying {
			child.PrimaryKey = append(child.PrimaryKey, c.ID)
		}
		r.Pairs = append(r.Pairs, Pair{Child: c.ID, Parent: field.ID})
	}
	m.References = append(m.References, r)
}

func physicalToGraph(source Model, kind string) (Model, error) {
	m, err := NewGraph(source.Name+"（生成）", kind)
	if err != nil {
		return Model{}, err
	}
	g := m.Graph
	for _, p := range source.Packages {
		parent := p.ParentID
		if parent == "" {
			parent = g.RootID
		}
		o := appendObject(g, p.ID, "Package", parent, "Packages", p.Name, p.Code)
		o.Attributes["Comment"] = p.Comment
	}
	for _, d := range source.Domains {
		parent := d.PackageID
		if parent == "" {
			parent = g.RootID
		}
		o := appendObject(g, d.ID, "Domain", parent, "Domains", d.Name, d.Code)
		o.Attributes["DataType"], o.Attributes["Comment"], o.Attributes["DefaultValue"] = d.Type, d.Comment, d.Default
	}
	for _, t := range source.Tables {
		parent := t.PackageID
		if parent == "" {
			parent = g.RootID
		}
		o := appendObject(g, t.ID, "Entity", parent, "Entities", t.Name, t.Code)
		o.Attributes["Comment"] = t.Comment
		if len(t.PrimaryKey) > 0 {
			o.References = map[string][]ObjectReference{"PrimaryIdentifier": {{Class: "Identifier", ID: "primary:" + t.ID}}}
		}
		for _, c := range t.Columns {
			o := appendObject(g, c.ID, "EntityAttribute", t.ID, "Attributes", c.Name, c.Code)
			o.Attributes["DataType"], o.Attributes["DefaultValue"], o.Attributes["Comment"] = c.Type, c.Default, c.Comment
			if c.Required {
				o.Attributes["BaseAttribute.Mandatory"] = "1"
			}
			if c.DomainID != "" {
				o.References = map[string][]ObjectReference{"Domain": {{Class: "Domain", ID: c.DomainID}}}
			}
			if kind == "cdm" {
				itemID := "item:" + c.ID
				o.References = map[string][]ObjectReference{"DataItem": {{Class: "DataItem", ID: itemID}}}
				item := appendObject(g, itemID, "DataItem", parent, "DataItems", c.Name, c.Code)
				item.Attributes["DataType"], item.Attributes["DefaultValue"], item.Attributes["Comment"] = c.Type, c.Default, c.Comment
				if c.DomainID != "" {
					item.References = map[string][]ObjectReference{"Domain": {{Class: "Domain", ID: c.DomainID}}}
				}
			}
			recordGeneration(&m, source, c.ID, c.ID)
		}
		keys := slices.Clone(t.Keys)
		if len(t.PrimaryKey) > 0 {
			name := t.PrimaryKeyName
			if name == "" {
				name = "PK_" + t.Code
			}
			keys = append(keys, Key{ID: "primary:" + t.ID, Code: name, ColumnIDs: t.PrimaryKey})
		}
		for _, k := range keys {
			o := appendObject(g, k.ID, "Identifier", t.ID, "Identifiers", k.Code, k.Code)
			o.References = map[string][]ObjectReference{}
			for _, id := range k.ColumnIDs {
				o.References["Identifier.Attributes"] = append(o.References["Identifier.Attributes"], ObjectReference{"EntityAttribute", id})
			}
		}
		recordGeneration(&m, source, t.ID, t.ID)
	}
	for _, fk := range source.References {
		parent := fk.PackageID
		if parent == "" {
			parent = g.RootID
		}
		o := appendObject(g, fk.ID, "Relationship", parent, "Relationships", fk.Code, fk.Code)
		o.Attributes["Entity1ToEntity2RoleCardinality"] = "0..n"
		o.Attributes["Entity2ToEntity1RoleCardinality"] = "1..1"
		o.References = map[string][]ObjectReference{
			"Object1": {{Class: "Entity", ID: fk.Parent}},
			"Object2": {{Class: "Entity", ID: fk.Child}},
		}
		recordGeneration(&m, source, fk.ID, fk.ID)
	}
	if len(source.Views) > 0 {
		m.Source.Warnings = append(m.Source.Warnings, "物理视图的查询保留在源 PDM")
	}
	return m, m.CheckShape()
}
