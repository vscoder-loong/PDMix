package schema

import (
	"maps"
	"slices"
	"strings"
)

// InstantiateTemplate detaches a model from its document identity.
func (m *Model) InstantiateTemplate() {
	previous := m.DocumentID
	m.DocumentID = NewID()
	m.Source.ObjectIDs = nil
	m.Traces = slices.Clone(m.Traces)
	for i := range m.Traces {
		if m.Traces[i].From.DocumentID == previous {
			m.Traces[i].From.DocumentID = m.DocumentID
		}
		if m.Traces[i].To.DocumentID == previous {
			m.Traces[i].To.DocumentID = m.DocumentID
		}
		m.Traces[i].ID = NewID()
	}
	m.Generation = slices.Clone(m.Generation)
	for i := range m.Generation {
		if m.Generation[i].SourceDocument == previous {
			m.Generation[i].SourceDocument = m.DocumentID
		}
	}
	if m.Graph != nil {
		g := *m.Graph
		g.Objects = slices.Clone(g.Objects)
		for i := range g.Objects {
			o := &g.Objects[i]
			o.Attributes = maps.Clone(o.Attributes)
			if o.Attributes == nil {
				o.Attributes = map[string]string{}
			}
			if o.ID == g.RootID {
				o.Attributes["ObjectID"] = strings.ToUpper(m.DocumentID)
			} else if o.Attributes["ObjectID"] != "" {
				o.Attributes["ObjectID"] = strings.ToUpper(NewID())
			}
		}
		m.Graph = &g
	}
}
