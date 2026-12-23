package sqlmodel

import (
	"fmt"
	"slices"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func (r *importer) readView(c *cursor, materialized, replace bool) {
	conditional := c.takeWords("IF", "NOT", "EXISTS")
	owner, name := r.objectPath(c)
	view := schema.View{ID: schema.NewID(), Name: name, Code: name, Owner: owner, Materialized: materialized}
	if fields, ok := c.content(); ok {
		for _, field := range terms(fields, c.dameng) {
			view.ColumnAliases = append(view.ColumnAliases, field.name)
			if c.dameng {
				view.Columns = append(view.Columns, schema.Column{ID: schema.NewID(), Code: field.name, Name: field.name})
			}
		}
	}
	if c.dameng && materialized {
		start := c.i
		for c.i < len(c.tokens) && !c.at("AS") {
			if _, ok := c.content(); !ok && c.i < len(c.tokens) {
				c.i++
			}
		}
		view.PhysicalOptions = damengSQL(c.tokens[start:c.i])
	}
	if name == "" || !c.take("AS") || c.i == len(c.tokens) {
		r.warn(fmt.Sprintf("跳过无法解析的视图 %q", name))
		return
	}
	view.Query = r.input[c.tokens[c.i].start:c.tokens[len(c.tokens)-1].end]
	if c.dameng {
		if previous := r.findView(owner, name); previous != nil {
			if replace {
				view.ID, view.Comment = previous.ID, previous.Comment
				*previous = view
			} else if !conditional {
				r.warn(fmt.Sprintf("跳过重复的视图 %s", name))
			}
			return
		}
	}
	r.model.Views = append(r.model.Views, view)
}

func (r *importer) findView(owner, name string) *schema.View {
	for i := range r.model.Views {
		v := &r.model.Views[i]
		if v.Owner == owner && v.Code == name {
			return v
		}
	}
	return nil
}

func commentDamengViewColumn(v *schema.View, field, comment string) {
	if field == "" {
		return
	}
	for i := range v.Columns {
		if v.Columns[i].Code == field {
			v.Columns[i].Comment = comment
			return
		}
	}
	v.Columns = append(v.Columns, schema.Column{ID: schema.NewID(), Name: field, Code: field, Comment: comment})
}

func viewTokens(v schema.View, dameng bool) ([]token, error) {
	statements, _, err := scanSQL(v.Query, dameng)
	if err != nil {
		return nil, fmt.Errorf("视图 %s 查询无效：%w", v.Label(), err)
	}
	if len(statements) != 1 {
		return nil, fmt.Errorf("视图 %s 需要单条查询", v.Label())
	}
	first := statements[0][0]
	if !first.is("SELECT") && !first.is("WITH") && !first.is("VALUES") {
		return nil, fmt.Errorf("视图 %s 需要 SELECT、WITH 或 VALUES 查询", v.Label())
	}
	// Retain the original SQL, but stop at the last token when stripping a
	// statement terminator or a trailing line comment.
	return statements[0], nil
}

// SyncViewDependencies adds resolvable relations mentioned by a view's SQL.
func SyncViewDependencies(m *schema.Model) {
	linkViewDependencies(m)
}

func linkViewDependencies(m *schema.Model) {
	dameng := m.Dialect == "dameng"
	objects := make(map[string]string, len(m.Tables)+len(m.Views))
	for _, t := range m.Tables {
		objects[objectKey(t.Owner, t.Code, dameng)] = t.ID
	}
	for _, v := range m.Views {
		objects[objectKey(v.Owner, v.Code, dameng)] = v.ID
	}
	for i := range m.Views {
		v := &m.Views[i]
		tokens, err := viewTokens(*v, dameng)
		if err != nil {
			continue
		}
		aliases := cteNames(tokens, dameng)
		explicit := make(map[string]bool, len(v.Dependencies))
		for _, id := range v.Dependencies {
			explicit[id] = true
		}
		for n, t := range tokens {
			if !t.is("FROM") && !t.is("JOIN") {
				continue
			}
			c := cursor{tokens: tokens, i: n + 1, dameng: dameng}
			c.take("ONLY")
			owner, name := c.path()
			if name == "" || (owner == "" && aliases[objectKey("", name, dameng)]) || c.take("(") {
				continue
			}
			id := objects[objectKey(owner, name, dameng)]
			if owner == "" && v.Owner != "" {
				if qualified := objects[objectKey(v.Owner, name, dameng)]; qualified != "" {
					id = qualified
				}
			}
			if id != "" && id != v.ID && !explicit[id] {
				v.Dependencies = append(v.Dependencies, id)
				explicit[id] = true
			}
		}
	}
}

func cteNames(tokens []token, dameng bool) map[string]bool {
	aliases := map[string]bool{}
	c := cursor{tokens: tokens, dameng: dameng}
	if !c.take("WITH") {
		return aliases
	}
	c.take("RECURSIVE")
	for {
		name := c.name()
		if name == "" {
			return aliases
		}
		c.content()
		if !c.take("AS") {
			return aliases
		}
		c.take("NOT")
		c.take("MATERIALIZED")
		if _, ok := c.content(); !ok {
			return aliases
		}
		aliases[objectKey("", name, dameng)] = true
		if !c.take(",") {
			return aliases
		}
	}
}

func sortedViews(m schema.Model) ([]schema.View, error) {
	m.Views = slices.Clone(m.Views)
	for i := range m.Views {
		m.Views[i].Dependencies = slices.Clone(m.Views[i].Dependencies)
	}
	linkViewDependencies(&m)
	views := make(map[string]schema.View, len(m.Views))
	for _, v := range m.Views {
		views[v.ID] = v
	}
	var order []schema.View
	status := map[string]uint8{}
	var visit func(schema.View) error
	visit = func(v schema.View) error {
		switch status[v.ID] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("视图 %s 的依赖形成循环", v.Label())
		}
		status[v.ID] = 1
		for _, id := range v.Dependencies {
			if parent, exists := views[id]; exists {
				if err := visit(parent); err != nil {
					return err
				}
			}
		}
		status[v.ID] = 2
		order = append(order, v)
		return nil
	}
	for _, v := range m.Views {
		if err := visit(v); err != nil {
			return nil, err
		}
	}
	return order, nil
}
