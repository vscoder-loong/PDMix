package schema

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

type Edit struct {
	Warehouse           *WarehouseOptions `json:"warehouse"`
	Design              *PhysicalDesign   `json:"design"`
	Trace               *TraceLink        `json:"trace"`
	IDs                 []string          `json:"ids"`
	Object              *Object           `json:"object"`
	Operation           string            `json:"operation"`
	ID                  string            `json:"id"`
	Name                string            `json:"name"`
	Dialect             string            `json:"dialect"`
	Position            *Point            `json:"position"`
	Table               *Table            `json:"table"`
	Reference           *Reference        `json:"reference"`
	Domain              *Domain           `json:"domain"`
	View                *View             `json:"view"`
	Package             *Package          `json:"package"`
	Diagram             *Diagram          `json:"diagram"`
	DiagramID           string            `json:"diagramID"`
	InheritanceNotation string            `json:"inheritanceNotation,omitempty"`
	CubeID              string            `json:"cubeID,omitempty"`
	Cascade             bool              `json:"cascade"`
	// Omission keeps the inheritance's existing specifying attributes.
	DiscriminatorCodes *[]string `json:"discriminatorCodes,omitempty"`
	// An omitted list preserves existing conditions. An empty list removes them.
	MeasureRestrictions *[]Object `json:"measureRestrictions,omitempty"`
}

func (m *Model) Apply(e Edit) error {
	next := *m
	if e.Operation == "trace" || e.Operation == "deleteTrace" {
		if err := next.editTrace(e); err != nil {
			return err
		}
		*m = next
		return nil
	}
	if m.Graph != nil {
		if err := next.applyGraph(e); err != nil {
			return err
		}
		*m = next
		return nil
	}
	next.Tables = slices.Clone(m.Tables)
	next.References = slices.Clone(m.References)
	next.Domains = slices.Clone(m.Domains)
	next.Views = slices.Clone(m.Views)
	next.Packages = slices.Clone(m.Packages)
	next.Diagrams = slices.Clone(m.Diagrams)
	for i := range next.Diagrams {
		next.Diagrams[i].Symbols = slices.Clone(next.Diagrams[i].Symbols)
		next.Diagrams[i].ReferenceIDs = slices.Clone(next.Diagrams[i].ReferenceIDs)
	}
	if err := next.apply(e); err != nil {
		return err
	}
	*m = next
	return nil
}

func (m *Model) apply(e Edit) error {
	switch e.Operation {
	case "settings":
		if strings.TrimSpace(e.Name) == "" {
			return fmt.Errorf("请输入模型名称")
		}
		m.Name, m.Dialect = strings.TrimSpace(e.Name), e.Dialect
	case "table":
		if e.Table == nil {
			return fmt.Errorf("未提供表")
		}
		t := *e.Table
		if previous := m.Table(t.ID); previous != nil {
			t.Position = previous.Position
			*previous = t
		} else {
			if t.ID == "" {
				t.ID = NewID()
			}
			t.Position = m.NextPosition()
			m.Tables = append(m.Tables, t)
			m.addSymbol(e.DiagramID, t.ID)
		}
		for _, r := range m.References {
			for _, p := range r.Pairs {
				if (r.Child == t.ID && t.Column(p.Child) == nil) ||
					(r.Parent == t.ID && t.Column(p.Parent) == nil) {
					return fmt.Errorf("字段仍被外键 %q 使用，请先修改或移除该外键", r.Code)
				}
			}
		}
	case "deleteTable":
		if err := m.checkViewDependency(e.ID); err != nil {
			return err
		}
		m.Tables = slices.DeleteFunc(m.Tables, func(t Table) bool { return t.ID == e.ID })
		m.References = slices.DeleteFunc(m.References, func(r Reference) bool { return r.Child == e.ID || r.Parent == e.ID })
		m.pruneSymbols()
	case "reference":
		if e.Reference == nil {
			return fmt.Errorf("未提供外键")
		}
		r := *e.Reference
		if r.ID == "" {
			r.ID = NewID()
		}
		i := slices.IndexFunc(m.References, func(existing Reference) bool { return existing.ID == r.ID })
		if i == -1 {
			m.References = append(m.References, r)
		} else {
			m.References[i] = r
		}
		m.pruneSymbols()
		if d := m.DiagramByID(e.DiagramID); d != nil {
			m.addVisibleReferences(d)
		}
	case "deleteReference":
		m.References = slices.DeleteFunc(m.References, func(r Reference) bool { return r.ID == e.ID })
		m.pruneSymbols()
	case "move":
		if m.isWarehouseDiagram(e.DiagramID) {
			if err := m.editWarehouseLayout(e); err != nil {
				return err
			}
		} else if err := m.moveSymbol(e); err != nil {
			return err
		}
	case "layout":
		if m.isWarehouseDiagram(e.DiagramID) {
			if err := m.editWarehouseLayout(e); err != nil {
				return err
			}
		} else if err := m.layoutDiagram(e.DiagramID); err != nil {
			return err
		}
	case "advancedObject", "deleteAdvancedObject":
		previous := *m
		if err := m.editAdvanced(e); err != nil {
			return err
		}
		if err := m.checkWarehouseMeasureEdit(previous, e); err != nil {
			return err
		}
	case "deleteTableShortcut":
		if err := m.deleteTableShortcut(e.ID); err != nil {
			return err
		}
	case "physicalDesign":
		if err := m.applyDesign(e); err != nil {
			return err
		}
	case "generateWarehouse":
		if err := m.generateWarehouse(e); err != nil {
			return err
		}
	default:
		if err := m.editPhysical(e); err != nil {
			return err
		}
	}
	m.syncDefaultDiagram()
	if err := m.CheckShape(); err != nil {
		return err
	}
	m.Normalize()
	return nil
}

// Layout places related tables next to one another, then packs rows using the
// rendered height of the tallest table in each row.
func (m *Model) Layout() {
	adjacent := map[string][]string{}
	for _, r := range m.References {
		adjacent[r.Parent] = append(adjacent[r.Parent], r.Child)
		adjacent[r.Child] = append(adjacent[r.Child], r.Parent)
	}
	byID := map[string]*Table{}
	for i := range m.Tables {
		byID[m.Tables[i].ID] = &m.Tables[i]
	}
	seen := map[string]bool{}
	order := make([]*Table, 0, len(m.Tables))
	// Start with referenced roots so common diagrams read from parent to child.
	starts := make([]string, 0, len(m.Tables)+len(m.References))
	for _, r := range m.References {
		starts = append(starts, r.Parent)
	}
	for _, t := range m.Tables {
		starts = append(starts, t.ID)
	}
	for _, id := range starts {
		if seen[id] || byID[id] == nil {
			continue
		}
		queue := []string{id}
		seen[id] = true
		for i := 0; i < len(queue); i++ {
			current := queue[i]
			order = append(order, byID[current])
			for _, related := range adjacent[current] {
				if !seen[related] && byID[related] != nil {
					queue = append(queue, related)
					seen[related] = true
				}
			}
		}
	}
	columns := max(1, int(math.Ceil(math.Sqrt(float64(len(order))))))
	y, rowHeight := 0.0, 0.0
	for i, t := range order {
		if i > 0 && i%columns == 0 {
			y += rowHeight + 68
			rowHeight = 0
		}
		t.Position = Point{X: float64(i%columns) * (CardWidth + 76), Y: y}
		rowHeight = max(rowHeight, cardHeight(len(t.Columns)))
	}
}

func cardHeight(n int) float64 {
	if n > VisibleColumns {
		return 83 + VisibleColumns*26
	}
	return 62 + float64(n)*26
}

func (m Model) NextPosition() Point {
	if len(m.Tables) == 0 {
		return Point{}
	}
	x, y := m.Tables[0].Position.X, m.Tables[0].Position.Y
	for _, t := range m.Tables {
		x = min(x, t.Position.X)
		y = max(y, t.Position.Y+cardHeight(len(t.Columns)))
	}
	return Point{X: x, Y: y + 64}
}

func Demo() Model {
	m := New("Commerce", "postgres")
	m.Diagram = "订单与库存"
	type field struct {
		code, title, dataType string
		required              bool
	}
	makeTable := func(code, name, note string, p Point, fields ...field) Table {
		t := Table{ID: code, Code: code, Name: name, Comment: note, Position: p, PrimaryKey: []string{code + ".id"}}
		for _, f := range fields {
			t.Columns = append(t.Columns, Column{
				ID: code + "." + f.code, Code: f.code, Name: f.title, Type: f.dataType, Required: f.required,
			})
		}
		return t
	}
	m.Tables = []Table{
		makeTable("customers", "客户", "存放客户账户和联系信息。", Point{0, 0},
			field{"id", "客户 ID", "bigint", true}, field{"email", "邮箱", "varchar(240)", true},
			field{"full_name", "姓名", "varchar(120)", true}, field{"created_at", "注册时间", "timestamp", true}),
		makeTable("orders", "订单", "每张订单关联一位客户。订单明细可包含多种商品。", Point{354, 0},
			field{"id", "订单 ID", "bigint", true}, field{"customer_id", "客户 ID", "bigint", true},
			field{"status", "订单状态", "varchar(24)", true}, field{"total_amount", "合计金额", "decimal(12,2)", true},
			field{"placed_at", "下单时间", "timestamp", true}),
		makeTable("products", "商品", "可销售的商品及其库存编码。", Point{0, 265},
			field{"id", "商品 ID", "bigint", true}, field{"sku", "库存编码", "varchar(48)", true},
			field{"name", "商品名称", "varchar(120)", true}, field{"unit_price", "销售单价", "decimal(12,2)", true}),
		makeTable("order_items", "订单明细", "为每项商品保留下单时的数量与成交单价。", Point{354, 286},
			field{"id", "明细 ID", "bigint", true}, field{"order_id", "订单 ID", "bigint", true},
			field{"product_id", "商品 ID", "bigint", true}, field{"quantity", "数量", "integer", true},
			field{"unit_price", "成交单价", "decimal(12,2)", true}),
	}
	m.Tables[0].Indexes = []Index{{ID: "ix_customers_email", Code: "uq_customers_email", Unique: true, Terms: []IndexTerm{{ColumnID: "customers.email"}}}}
	m.Tables[1].Columns[2].Default = "'pending'"
	m.Tables[1].Columns[4].Default = "CURRENT_TIMESTAMP"
	makeReference := func(child, field, parent, action string) Reference {
		name := "fk_" + child + "_" + field
		return Reference{ID: name, Code: name, Child: child, Parent: parent,
			Pairs:    []Pair{{Child: child + "." + field, Parent: parent + ".id"}},
			OnDelete: action, OnUpdate: "NO ACTION", Cardinality: "0..*"}
	}
	m.References = []Reference{
		makeReference("orders", "customer_id", "customers", "RESTRICT"),
		makeReference("order_items", "order_id", "orders", "CASCADE"),
		makeReference("order_items", "product_id", "products", "RESTRICT"),
	}
	m.Normalize()
	return m
}
