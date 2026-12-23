package erwin

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func (r *importer) diagrams() {
	tables := map[string]schema.Point{}
	for _, table := range r.model.Tables {
		tables[table.ID] = table.Position
	}
	for _, area := range r.document.group("Subject_Area") {
		p := area.props()
		displays := area.group("Stored_Display")
		if len(displays) == 0 {
			displays = []*element{area}
		}
		for _, display := range displays {
			name := first(display.label(), area.label(), r.model.Diagram)
			d := schema.Diagram{ID: r.id(display), Name: name, Code: name, Symbols: []schema.Symbol{}}
			positions := map[string]schema.Point{}
			for _, obj := range display.group("Drawing_Object_Entity") {
				id := r.ids[ref(obj.props().value("Model_Object_Ref"))]
				if _, exists := tables[id]; !exists {
					continue
				}
				if p, ok := position(obj); ok {
					positions[id] = p
				}
			}
			member := map[string]bool{}
			for _, key := range p.refList("Referenced_Entities_Ref", "User_Attached_Objects_Ref") {
				member[r.ids[key]] = true
			}
			for _, t := range r.model.Tables {
				pos, shown := positions[t.ID]
				if len(positions) == 0 {
					pos, shown = tables[t.ID], member[t.ID]
				}
				if shown {
					d.Symbols = append(d.Symbols, schema.Symbol{ObjectID: t.ID, Position: pos})
				}
			}
			if len(d.Symbols) == 0 {
				continue
			}
			shown := map[string]bool{}
			for _, symbol := range d.Symbols {
				shown[symbol.ObjectID] = true
			}
			lines := map[string]bool{}
			for _, obj := range display.group("Drawing_Object_Relationship") {
				lines[r.ids[ref(obj.props().value("Model_Object_Ref"))]] = true
			}
			for _, link := range r.model.References {
				if shown[link.Parent] && shown[link.Child] && (len(lines) == 0 || lines[link.ID]) {
					d.ReferenceIDs = append(d.ReferenceIDs, link.ID)
				}
			}
			if r.model.DefaultDiagramID == "" || yes(p.value("Is_Main_Subject_Area")) && display == displays[0] {
				r.model.DefaultDiagramID = d.ID
				r.model.Diagram = d.Name
			}
			r.model.Diagrams = append(r.model.Diagrams, d)
		}
	}
}

func (r *importer) logicalProperties(m *schema.Model) {
	g := m.Graph
	subtypes := map[string]string{}
	var links []schema.Object
	for i := range g.Objects {
		object := &g.Objects[i]
		source := r.byID[object.ID]
		if source == nil || object.Class != "Relationship" {
			continue
		}
		p := source.props()
		attrs := object.Attributes
		attrs["Name"] = first(source.label(), object.Name())
		attrs["Code"] = attrs["Name"]
		attrs["Comment"] = r.comment(p)
		attrs["Entity1ToEntity2RoleCardinality"] = cardinality(p.value("Cardinality"))
		attrs["Entity1ToEntity2RoleName"] = p.value("Parent_To_Child_Verb_Phrase")
		attrs["Entity2ToEntity1RoleName"] = p.value("Child_To_Parent_Verb_Phrase")
		kind := strings.ToLower(p.value("Type", "Relationship_Type"))
		if kind == "7" || kind == "identifying" {
			attrs["DependentRole"] = "2"
		}
		if !strings.Contains(kind, "subtype") {
			continue
		}
		parent, child := object.Link("Object1"), object.Link("Object2")
		id := subtypes[parent]
		if id == "" {
			id = schema.NewID()
			subtypes[parent] = id
			links = append(links, schema.Object{
				ID: id, Class: "Inheritance", ParentID: g.RootID, Collection: "Inheritances",
				Attributes: map[string]string{"Name": attrs["Name"], "Code": attrs["Code"], "ObjectID": strings.ToUpper(id)},
				References: map[string][]schema.ObjectReference{"ParentEntity": {{Class: "Entity", ID: parent}}},
			})
		}
		object.Class, object.Collection, object.ParentID = "InheritanceLink", "InheritanceLinks", id
		object.References = map[string][]schema.ObjectReference{"ChildEntity": {{Class: "Entity", ID: child}}}
	}
	g.Objects = append(g.Objects, links...)
}

func (r *importer) logicalDiagrams(m *schema.Model) {
	g := m.Graph
	spec := schema.ModelKinds[g.Kind]
	defaultID := g.DefaultDiagram()
	if len(r.model.Diagrams) == 0 {
		return
	}
	for _, d := range r.model.Diagrams {
		id := d.ID
		if d.ID == r.model.DefaultDiagramID {
			id = defaultID
			g.Object(id).Attributes["Name"] = d.Name
			m.Diagram = d.Name
		} else {
			g.Objects = append(g.Objects, schema.Object{ID: id, Class: spec.DiagramClass, ParentID: g.RootID,
				Collection: spec.DiagramCollection,
				Attributes: map[string]string{"Name": d.Name, "Code": d.Code, "ObjectID": strings.ToUpper(id)}})
		}
		for _, symbol := range d.Symbols {
			x, y := symbol.Position.X*50, symbol.Position.Y*50
			g.Objects = append(g.Objects, schema.Object{
				ID: schema.NewID(), Class: "EntitySymbol", ParentID: id, Collection: "Symbols",
				Attributes: map[string]string{"Rect": fmt.Sprintf("((%.0f, %.0f), (%.0f, %.0f))", x, y, x+schema.CardWidth*50, y+6200)},
				References: map[string][]schema.ObjectReference{"Object": {{Class: "Entity", ID: symbol.ObjectID}}},
			})
		}
	}
}

func mergeDataItems(g *schema.Graph) {
	type key struct {
		name, dataType, defaultValue, comment, domain string
	}
	canonical := map[key]string{}
	duplicates := map[string]string{}
	for _, o := range g.Objects {
		if o.Class != "DataItem" {
			continue
		}
		k := key{o.Name(), o.Attributes["DataType"], o.Attributes["DefaultValue"], o.Attributes["Comment"], o.Link("Domain")}
		if id := canonical[k]; id != "" {
			duplicates[o.ID] = id
		} else {
			canonical[k] = o.ID
		}
	}
	g.Objects = slices.DeleteFunc(g.Objects, func(o schema.Object) bool { return duplicates[o.ID] != "" })
	for i := range g.Objects {
		for _, refs := range g.Objects[i].References {
			for j := range refs {
				if id := duplicates[refs[j].ID]; id != "" {
					refs[j].ID = id
				}
			}
		}
	}
}
