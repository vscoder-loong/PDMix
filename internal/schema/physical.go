package schema

import (
	"fmt"
	"slices"
	"strings"
)

type Domain struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Code      string `json:"code"`
	Type      string `json:"type"`
	Default   string `json:"default"`
	Required  bool   `json:"required"`
	Check     string `json:"check,omitempty"`
	Comment   string `json:"comment"`
	PackageID string `json:"packageID,omitempty"`
}

type View struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Code            string   `json:"code"`
	Owner           string   `json:"owner"`
	Comment         string   `json:"comment"`
	Query           string   `json:"query"`
	Materialized    bool     `json:"materialized"`
	PhysicalOptions string   `json:"physicalOptions,omitempty"`
	Columns         []Column `json:"columns,omitempty"`
	ColumnAliases   []string `json:"columnAliases,omitempty"`
	Dependencies    []string `json:"dependencies,omitempty"`
	PackageID       string   `json:"packageID,omitempty"`
}

func (v View) Label() string {
	return Table{Owner: v.Owner, Code: v.Code}.Label()
}

type Package struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Code     string `json:"code"`
	ParentID string `json:"parentID,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

type Symbol struct {
	ObjectID string `json:"objectID"`
	Position Point  `json:"position"`
}

type Diagram struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Code         string   `json:"code"`
	PackageID    string   `json:"packageID,omitempty"`
	Symbols      []Symbol `json:"symbols"`
	ReferenceIDs []string `json:"referenceIDs,omitempty"`
}

func (m Model) Domain(id string) *Domain {
	i := slices.IndexFunc(m.Domains, func(d Domain) bool { return d.ID == id })
	if i < 0 {
		return nil
	}
	return &m.Domains[i]
}

func (m Model) View(id string) *View {
	i := slices.IndexFunc(m.Views, func(v View) bool { return v.ID == id })
	if i < 0 {
		return nil
	}
	return &m.Views[i]
}

func (m Model) EffectiveColumn(c Column) Column {
	if c.DomainValuesFixed {
		return c
	}
	if d := m.Domain(c.DomainID); d != nil {
		if c.Type == "" {
			c.Type = d.Type
		}
		if c.Default == "" {
			c.Default = d.Default
		}
		c.Required = c.Required || d.Required
	}
	return c
}

func (m Model) DiagramByID(id string) *Diagram {
	if id == "" {
		id = m.DefaultDiagramID
	}
	i := slices.IndexFunc(m.Diagrams, func(d Diagram) bool { return d.ID == id })
	if i < 0 {
		return nil
	}
	return &m.Diagrams[i]
}

// DiagramList exposes the original implicit diagram in older .schema files.
func (m Model) DiagramList() []Diagram {
	if len(m.Diagrams) > 0 {
		return m.Diagrams
	}
	d := Diagram{ID: "main-diagram", Name: m.Diagram, Code: m.Diagram, Symbols: []Symbol{}}
	for _, t := range m.Tables {
		d.Symbols = append(d.Symbols, Symbol{ObjectID: t.ID, Position: t.Position})
	}
	for i, v := range m.Views {
		d.Symbols = append(d.Symbols, Symbol{ObjectID: v.ID, Position: Point{X: float64(i) * (CardWidth + 76), Y: m.NextPosition().Y}})
	}
	for _, r := range m.References {
		d.ReferenceIDs = append(d.ReferenceIDs, r.ID)
	}
	return []Diagram{d}
}

func (m *Model) syncDefaultDiagram() {
	d := m.DiagramByID("")
	if d == nil {
		return
	}
	m.Diagram = d.Name
	positions := make(map[string]Point, len(d.Symbols))
	for _, symbol := range d.Symbols {
		positions[symbol.ObjectID] = symbol.Position
	}
	for i := range m.Tables {
		if point, exists := positions[m.Tables[i].ID]; exists {
			m.Tables[i].Position = point
		}
	}
}

func (m *Model) ensureDiagrams() {
	if len(m.Diagrams) == 0 {
		m.Diagrams = m.DiagramList()
		m.DefaultDiagramID = m.Diagrams[0].ID
	}
}

func (d *Diagram) show(id string) {
	if slices.ContainsFunc(d.Symbols, func(s Symbol) bool { return s.ObjectID == id }) {
		return
	}
	y := 0.0
	for _, symbol := range d.Symbols {
		y = max(y, symbol.Position.Y+320)
	}
	d.Symbols = append(d.Symbols, Symbol{ObjectID: id, Position: Point{Y: y}})
}

func (m *Model) addSymbol(diagramID, id string) {
	if d := m.DiagramByID(diagramID); d != nil {
		d.show(id)
		m.addVisibleReferences(d)
	}
}

func (m Model) addVisibleReferences(d *Diagram) {
	visible := make(map[string]bool, len(d.Symbols))
	for _, s := range d.Symbols {
		visible[s.ObjectID] = true
	}
	for _, r := range m.References {
		if visible[r.Parent] && visible[r.Child] && !slices.Contains(d.ReferenceIDs, r.ID) {
			d.ReferenceIDs = append(d.ReferenceIDs, r.ID)
		}
	}
}

func (m *Model) pruneSymbols() {
	objects, references := map[string]bool{}, map[string]Reference{}
	for _, table := range m.Tables {
		objects[table.ID] = true
	}
	for _, view := range m.Views {
		objects[view.ID] = true
	}
	for _, o := range m.PhysicalObjects {
		if o.IsTableShortcut() {
			objects[o.ID] = true
		}
	}
	for _, ref := range m.References {
		references[ref.ID] = ref
	}
	for i := range m.Diagrams {
		d := &m.Diagrams[i]
		d.Symbols = slices.DeleteFunc(d.Symbols, func(s Symbol) bool { return !objects[s.ObjectID] })
		visible := make(map[string]bool, len(d.Symbols))
		for _, s := range d.Symbols {
			visible[s.ObjectID] = true
		}
		d.ReferenceIDs = slices.DeleteFunc(d.ReferenceIDs, func(id string) bool {
			ref, ok := references[id]
			return !ok || !visible[ref.Parent] || !visible[ref.Child]
		})
	}
}

func (m Model) checkPhysicalShape(ids map[string]bool) error {
	if len(m.Diagrams) > 10000 || len(m.Views) > 10000 || len(m.Packages) > 10000 || len(m.Domains) > 10000 {
		return fmt.Errorf("模型对象数量超过打开上限")
	}
	register := func(id string) error {
		if id == "" || ids[id] {
			return fmt.Errorf("模型对象标识 %q 为空或重复", id)
		}
		ids[id] = true
		return nil
	}
	packages := make(map[string]string, len(m.Packages))
	for _, p := range m.Packages {
		if err := register(p.ID); err != nil {
			return err
		}
		packages[p.ID] = p.ParentID
	}
	checkPackage := func(id string) error {
		if _, exists := packages[id]; id != "" && !exists {
			return fmt.Errorf("找不到对象所属的包 %q", id)
		}
		return nil
	}
	for _, p := range m.Packages {
		if err := checkPackage(p.ParentID); err != nil {
			return err
		}
		for id, depth := p.ParentID, 0; id != ""; id, depth = packages[id], depth+1 {
			if id == p.ID || depth >= 24 {
				return fmt.Errorf("包 %q 的父级循环或嵌套过深", p.Code)
			}
		}
	}
	for _, d := range m.Domains {
		if err := register(d.ID); err != nil {
			return err
		}
		if err := checkPackage(d.PackageID); err != nil {
			return err
		}
	}
	drawable := make(map[string]bool, len(m.Tables)+len(m.Views))
	for _, o := range m.PhysicalObjects {
		if o.IsTableShortcut() {
			drawable[o.ID] = true
		}
	}
	for _, t := range m.Tables {
		if err := checkPackage(t.PackageID); err != nil {
			return err
		}
		drawable[t.ID] = true
	}
	for _, v := range m.Views {
		if err := register(v.ID); err != nil {
			return err
		}
		if err := checkPackage(v.PackageID); err != nil {
			return err
		}
		drawable[v.ID] = true
		for _, c := range v.Columns {
			if err := register(c.ID); err != nil {
				return err
			}
		}
	}
	references := make(map[string]Reference, len(m.References))
	for _, r := range m.References {
		if err := checkPackage(r.PackageID); err != nil {
			return err
		}
		references[r.ID] = r
	}
	defaultExists := len(m.Diagrams) == 0 && m.DefaultDiagramID == ""
	for _, d := range m.Diagrams {
		if err := register(d.ID); err != nil {
			return err
		}
		if err := checkPackage(d.PackageID); err != nil {
			return err
		}
		defaultExists = defaultExists || d.ID == m.DefaultDiagramID
		symbols := make(map[string]bool, len(d.Symbols))
		for _, s := range d.Symbols {
			if !drawable[s.ObjectID] || symbols[s.ObjectID] || !usablePoint(s.Position) {
				return fmt.Errorf("图 %q 的对象 %q 或位置无效", d.Name, s.ObjectID)
			}
			symbols[s.ObjectID] = true
		}
		lines := make(map[string]bool, len(d.ReferenceIDs))
		for _, id := range d.ReferenceIDs {
			ref, exists := references[id]
			if !exists || lines[id] || !symbols[ref.Child] || !symbols[ref.Parent] {
				return fmt.Errorf("图 %q 的外键符号 %q 无效", d.Name, id)
			}
			lines[id] = true
		}
	}
	if !defaultExists {
		return fmt.Errorf("默认图不存在")
	}
	return m.checkAdvanced(ids)
}

func (m Model) validatePhysical(relationCodes map[string]bool) []Issue {
	var issues []Issue
	add := func(id, message string) { issues = append(issues, Issue{"error", message, id}) }
	domains := make(map[string]bool, len(m.Domains))
	domainCodes := map[string]bool{}
	for _, d := range m.Domains {
		code := d.PackageID + "\x00" + strings.ToLower(d.Code)
		if !identifier(d.Code) || strings.TrimSpace(d.Type) == "" || domainCodes[code] {
			add(d.ID, fmt.Sprintf("域 %q 的标识或数据类型无效", d.Code))
		}
		domainCodes[code], domains[d.ID] = true, true
	}
	for _, t := range m.Tables {
		keys := map[string]bool{}
		for _, k := range t.Keys {
			keys[k.ID] = true
		}
		for _, ix := range t.Indexes {
			if ix.KeyID != "" && ix.KeyID != "primary" && !keys[ix.KeyID] {
				add(t.ID, fmt.Sprintf("索引 %q 的关联候选键不存在", ix.Code))
			}
		}
		for _, c := range t.Columns {
			if c.DomainID != "" && !domains[c.DomainID] {
				add(t.ID, fmt.Sprintf("字段 %s.%s 引用了不存在的域", t.Label(), c.Code))
			}
			if c.SequenceID != "" {
				sequence := m.PhysicalObject(c.SequenceID)
				if sequence == nil || sequence.Class != "Sequence" {
					add(t.ID, fmt.Sprintf("字段 %s.%s 引用了不存在的序列", t.Label(), c.Code))
				}
			}
		}
	}
	relations := make(map[string]bool, len(m.Tables)+len(m.Views))
	for _, t := range m.Tables {
		relations[t.ID] = true
	}
	for _, v := range m.Views {
		relations[v.ID] = true
		code := m.identifierKey(v.Owner + "\x00" + v.Code)
		if !identifier(v.Code) || (v.Owner != "" && !identifier(v.Owner)) || relationCodes[code] || strings.TrimSpace(v.Query) == "" {
			add(v.ID, fmt.Sprintf("视图 %q 的标识重复、无效或缺少查询", v.Label()))
		}
		relationCodes[code] = true
	}
	for _, v := range m.Views {
		for _, id := range v.Dependencies {
			if !relations[id] || v.ID == id {
				add(v.ID, fmt.Sprintf("视图 %q 的依赖对象无效", v.Label()))
			}
		}
	}
	return issues
}

func (m *Model) layoutDiagram(id string) error {
	if len(m.Diagrams) == 0 {
		m.Layout()
		return nil
	}
	d := m.DiagramByID(id)
	if d == nil {
		return fmt.Errorf("图不存在")
	}
	subset := Model{}
	visible := map[string]bool{}
	for _, s := range d.Symbols {
		visible[s.ObjectID] = true
		if t := m.Table(s.ObjectID); t != nil {
			subset.Tables = append(subset.Tables, *t)
		} else if v := m.View(s.ObjectID); v != nil {
			subset.Tables = append(subset.Tables, Table{ID: v.ID, Columns: v.Columns})
		}
	}
	for _, r := range m.References {
		if visible[r.Parent] && visible[r.Child] {
			subset.References = append(subset.References, r)
		}
	}
	subset.Layout()
	positions := make(map[string]Point, len(subset.Tables))
	for _, t := range subset.Tables {
		positions[t.ID] = t.Position
	}
	for i := range d.Symbols {
		d.Symbols[i].Position = positions[d.Symbols[i].ObjectID]
	}
	return nil
}

func (m *Model) editPhysical(e Edit) error {
	switch e.Operation {
	case "domain":
		if e.Domain == nil || !identifier(e.Domain.Code) || strings.TrimSpace(e.Domain.Type) == "" {
			return fmt.Errorf("请输入域的标识和数据类型")
		}
		d := *e.Domain
		if d.ID == "" {
			d.ID = NewID()
		}
		for _, existing := range m.Domains {
			if existing.ID != d.ID && existing.PackageID == d.PackageID && strings.EqualFold(existing.Code, d.Code) {
				return fmt.Errorf("域 %q 在所属包中已存在", d.Code)
			}
		}
		if previous := m.Domain(d.ID); previous != nil {
			for i := range m.Tables {
				t := &m.Tables[i]
				if !slices.ContainsFunc(t.Columns, func(c Column) bool { return c.DomainID == d.ID }) {
					continue
				}
				t.Columns = slices.Clone(t.Columns)
				for j, c := range t.Columns {
					if c.DomainID != d.ID {
						continue
					}
					if e.Cascade {
						c.Type, c.Default, c.Required = "", "", false
					} else {
						c = m.EffectiveColumn(c)
					}
					c.DomainValuesFixed = !e.Cascade
					t.Columns[j] = c
				}
			}
			*previous = d
		} else {
			m.Domains = append(m.Domains, d)
		}
	case "deleteDomain":
		for _, t := range m.Tables {
			if slices.ContainsFunc(t.Columns, func(c Column) bool { return c.DomainID == e.ID }) {
				return fmt.Errorf("表 %q 的字段仍在使用该域", t.Label())
			}
		}
		m.Domains = slices.DeleteFunc(m.Domains, func(d Domain) bool { return d.ID == e.ID })
	case "view":
		if e.View == nil || !identifier(e.View.Code) || strings.TrimSpace(e.View.Query) == "" {
			return fmt.Errorf("请输入视图标识和查询")
		}
		m.ensureDiagrams()
		v := *e.View
		if v.ID == "" {
			v.ID = NewID()
		}
		if previous := m.View(v.ID); previous != nil {
			if previous.Query != v.Query {
				v.Columns = nil
				v.ColumnAliases = nil
				v.Dependencies = nil
			}
			*previous = v
		} else {
			m.Views = append(m.Views, v)
			m.addSymbol(e.DiagramID, v.ID)
		}
	case "deleteView":
		if err := m.checkViewDependency(e.ID); err != nil {
			return err
		}
		m.Views = slices.DeleteFunc(m.Views, func(v View) bool { return v.ID == e.ID })
		m.pruneSymbols()
	case "package":
		if e.Package == nil || !identifier(e.Package.Code) {
			return fmt.Errorf("请输入包的标识")
		}
		p := *e.Package
		if p.ID == "" {
			p.ID = NewID()
		}
		if p.Name == "" {
			p.Name = p.Code
		}
		i := slices.IndexFunc(m.Packages, func(old Package) bool { return old.ID == p.ID })
		if i == -1 {
			m.Packages = append(m.Packages, p)
		} else {
			m.Packages[i] = p
		}
	case "deletePackage":
		m.Packages = slices.DeleteFunc(m.Packages, func(p Package) bool { return p.ID == e.ID })
	case "diagram":
		if e.Diagram == nil || !identifier(e.Diagram.Name) {
			return fmt.Errorf("请输入图的名称")
		}
		m.ensureDiagrams()
		d := *e.Diagram
		if d.ID == "" {
			d.ID = NewID()
		}
		if d.Code == "" {
			d.Code = d.Name
		}
		if previous := m.DiagramByID(d.ID); previous != nil {
			previous.Name, previous.Code, previous.PackageID = d.Name, d.Code, d.PackageID
		} else {
			d.Symbols = []Symbol{}
			d.ReferenceIDs = nil
			m.Diagrams = append(m.Diagrams, d)
		}
	case "defaultDiagram":
		m.ensureDiagrams()
		m.DefaultDiagramID = e.DiagramID
	case "deleteDiagram":
		if len(m.Diagrams) <= 1 {
			return fmt.Errorf("模型需要保留至少一张图")
		}
		m.Diagrams = slices.DeleteFunc(m.Diagrams, func(d Diagram) bool { return d.ID == e.DiagramID })
		if m.DefaultDiagramID == e.DiagramID {
			m.DefaultDiagramID = m.Diagrams[0].ID
		}
	case "showSymbol", "hideSymbol":
		m.ensureDiagrams()
		d := m.DiagramByID(e.DiagramID)
		if d == nil {
			return fmt.Errorf("图不存在")
		}
		if e.Operation == "showSymbol" {
			d.show(e.ID)
			m.addVisibleReferences(d)
		} else {
			d.Symbols = slices.DeleteFunc(d.Symbols, func(s Symbol) bool { return s.ObjectID == e.ID })
			m.pruneSymbols()
		}
	default:
		return fmt.Errorf("未知的模型操作 %q", e.Operation)
	}
	return nil
}

func (m Model) checkViewDependency(id string) error {
	for _, v := range m.Views {
		if v.ID != id && slices.Contains(v.Dependencies, id) {
			return fmt.Errorf("视图 %q 仍然引用该对象", v.Label())
		}
	}
	return nil
}

func (m *Model) moveSymbol(e Edit) error {
	if e.Position == nil || !usablePoint(*e.Position) {
		return fmt.Errorf("符号位置无效")
	}
	if len(m.Diagrams) == 0 {
		if t := m.Table(e.ID); t != nil {
			t.Position = *e.Position
			return nil
		}
	}
	if d := m.DiagramByID(e.DiagramID); d != nil {
		for i := range d.Symbols {
			if d.Symbols[i].ObjectID == e.ID {
				d.Symbols[i].Position = *e.Position
				return nil
			}
		}
	}
	return fmt.Errorf("当前图中没有该符号")
}
