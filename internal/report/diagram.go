package report

import (
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const (
	diagramInset  = 48
	diagramHeader = 59
	diagramRow    = 26
)

type diagramCard struct {
	schema.Table
	width, height float64
}

func diagramSection(models []schema.Model) (Section, error) {
	section := Section{Title: "模型图", Table: Table{Headers: []string{"模型", "图", "符号数"}}}
	add := func(model, name string, canvas schema.Model) error {
		if len(canvas.Tables) == 0 {
			return nil
		}
		if len(section.Figures) >= 128 || len(canvas.Tables) > 2000 {
			return fmt.Errorf("报告最多嵌入 128 张图，每张图最多 2000 个节点")
		}
		section.Figures = append(section.Figures, Figure{Caption: model + " · " + name, Canvas: canvas})
		section.Table.Rows = append(section.Table.Rows, []string{model, name, strconv.Itoa(len(canvas.Tables))})
		return nil
	}
	for _, m := range models {
		if m.Graph != nil {
			for _, d := range m.Graph.Objects {
				if d.IsDiagram() {
					if err := add(m.Name, d.Name(), m.Graph.Canvas(d.ID)); err != nil {
						return Section{}, err
					}
				}
			}
			continue
		}
		cards := map[string]schema.Table{}
		for _, t := range m.Tables {
			t.Columns = append([]schema.Column(nil), t.Columns...)
			for i, col := range t.Columns {
				t.Columns[i] = m.EffectiveColumn(col)
			}
			cards[t.ID] = t
		}
		for _, v := range m.Views {
			cards[v.ID] = schema.Table{ID: v.ID, Name: v.Name, Code: v.Code, Owner: v.Owner, Columns: v.Columns}
		}
		for _, o := range m.PhysicalObjects {
			if o.IsTableShortcut() {
				cards[o.ID] = schema.Table{ID: o.ID, Name: o.Name(), Code: o.Code()}
			}
		}
		refs := map[string]schema.Reference{}
		for _, r := range m.References {
			refs[r.ID] = r
		}
		for _, d := range m.DiagramList() {
			var canvas schema.Model
			for _, symbol := range d.Symbols {
				t, ok := cards[symbol.ObjectID]
				if ok {
					t.Position = symbol.Position
					canvas.Tables = append(canvas.Tables, t)
				}
			}
			for _, id := range d.ReferenceIDs {
				if r, ok := refs[id]; ok {
					canvas.References = append(canvas.References, r)
				}
			}
			if err := add(m.Name, d.Name, canvas); err != nil {
				return Section{}, err
			}
		}
		for _, o := range m.PhysicalObjects {
			if o.Class != "MultidimensionalDiagram" {
				continue
			}
			canvas, err := m.WarehouseCanvas(o.ID)
			if err != nil {
				return Section{}, err
			}
			if err := add(m.Name, o.Name(), canvas); err != nil {
				return Section{}, err
			}
		}
	}
	return section, nil
}

func DiagramSVG(canvas schema.Model) (string, error) {
	if len(canvas.Tables) == 0 {
		return "", fmt.Errorf("当前图没有可导出的符号")
	}
	left, top := math.Inf(1), math.Inf(1)
	right, bottom := math.Inf(-1), math.Inf(-1)
	cards := make(map[string]diagramCard, len(canvas.Tables))
	for _, table := range canvas.Tables {
		width := float64(schema.CardWidth)
		height := diagramCardHeight(table)
		if table.InheritanceSymbol != nil {
			width, height = 32, 22
		}
		if symbol := table.BarkerSymbol; symbol != nil {
			width, height = symbol.Width, symbol.Height
		}
		cards[table.ID] = diagramCard{Table: table, width: width, height: height}
		left = min(left, table.Position.X)
		top = min(top, table.Position.Y)
		right = max(right, table.Position.X+width)
		bottom = max(bottom, table.Position.Y+height)
	}
	left -= diagramInset
	top -= diagramInset
	width, height := right-left+diagramInset, bottom-top+diagramInset
	if math.IsInf(width, 0) || math.IsInf(height, 0) || math.IsNaN(width) || math.IsNaN(height) {
		return "", fmt.Errorf("图形坐标超出范围")
	}

	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" width="%.2f" height="%.2f" viewBox="%.2f %.2f %.2f %.2f">`, width, height, left, top, width, height)
	svg.WriteString(`<defs><pattern id="grid" width="20" height="20" patternUnits="userSpaceOnUse"><circle cx="1" cy="1" r=".72" fill="#dfe2f2"/></pattern><marker id="arrow" markerWidth="7" markerHeight="8" refX="6" refY="4" orient="auto"><path d="M0 0l6 4-6 4" fill="none" stroke="#6656b3"/></marker></defs>`)
	fmt.Fprintf(&svg, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="#f6f7fc"/><rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" fill="url(#grid)"/>`, left, top, width, height, left, top, width, height)
	for _, table := range canvas.Tables {
		if table.BarkerSymbol != nil && table.BarkerSymbol.Height > diagramCardHeight(table) {
			fmt.Fprintf(&svg, `<rect x="%.2f" y="%.2f" width="%.2f" height="%.2f" rx="18" fill="#eeebf9" stroke="#b3afd1"/>`,
				table.Position.X, table.Position.Y, table.BarkerSymbol.Width, table.BarkerSymbol.Height)
		}
	}
	for _, ref := range canvas.References {
		from, hasFrom := cards[ref.Parent]
		to, hasTo := cards[ref.Child]
		if hasFrom && hasTo {
			writeDiagramEdge(&svg, ref, from, to)
		}
	}
	for i, table := range canvas.Tables {
		writeDiagramCard(&svg, cards[table.ID], i)
	}
	svg.WriteString("</svg>")
	return svg.String(), nil
}

func writeDiagramEdge(svg *strings.Builder, ref schema.Reference, from, to diagramCard) {
	x, y := from.Position.X, from.Position.Y
	destX, destY := to.Position.X, to.Position.Y
	var path string
	switch {
	case len(ref.DiagramPath) >= 2:
		var routed strings.Builder
		node := ref.DiagramPath[0]
		fmt.Fprintf(&routed, "M%.2f %.2f", node.X, node.Y)
		for _, point := range ref.DiagramPath[1:] {
			fmt.Fprintf(&routed, "L%.2f %.2f", point.X, point.Y)
		}
		path = routed.String()
	case from.ID == to.ID:
		path = fmt.Sprintf("M%.2f %.2fh31V%.2fH%.2f", x+from.width, y+21, y+min(76, from.height-12), x+from.width)
	case x+from.width < destX || destX+to.width < x:
		start, end := x+from.width, destX
		if destX < x {
			start, end = x, destX+to.width
		}
		path = fmt.Sprintf("M%.2f %.2fH%.2fV%.2fH%.2f", start, y+min(31, from.height/2), (start+end)/2, destY+min(31, to.height/2), end)
	default:
		start, end := y+from.height, destY
		if destY < y {
			start, end = y, destY+to.height
		}
		path = fmt.Sprintf("M%.2f %.2fV%.2fH%.2fV%.2f", x+from.width/2, start, (start+end)/2, destX+to.width/2, end)
	}
	fmt.Fprintf(svg, `<path d="%s" fill="none" stroke="#6656b3" stroke-width="1.55" stroke-linejoin="round"`, path)
	if ref.Class != "InheritanceLink" && ref.Notation != "idef1x" {
		svg.WriteString(` marker-end="url(#arrow)"`)
	}
	svg.WriteString("><title>")
	_ = xml.EscapeText(svg, []byte(ref.Code))
	svg.WriteString("</title></path>")
}

func writeDiagramCard(svg *strings.Builder, card diagramCard, index int) {
	x, y := card.Position.X, card.Position.Y
	if inheritance := card.InheritanceSymbol; inheritance != nil {
		fmt.Fprintf(svg, `<g transform="translate(%.2f %.2f)" stroke="#6656b3" stroke-width="1.55"><title>`, x, y)
		_ = xml.EscapeText(svg, []byte(card.Name))
		if inheritance.Notation == "idef1x" {
			svg.WriteString(`</title><path d="M5 13h22"/>`)
			if !inheritance.MutuallyExclusive {
				svg.WriteString(`<ellipse cx="16" cy="7" rx="7" ry="6" fill="#fff"/>`)
				if inheritance.Complete {
					svg.WriteString(`<path d="M5 17h22"/>`)
				}
			}
			svg.WriteString("</g>")
			return
		}
		svg.WriteString(`</title><path d="M6 10a10 10 0 0 1 20 0z" fill="#fff"/>`)
		if inheritance.Complete {
			svg.WriteString(`<path d="M6 13h20"/>`)
		}
		if inheritance.MutuallyExclusive {
			svg.WriteString(`<path d="M12 4l8 7m0-7-8 7"/>`)
		}
		svg.WriteString("</g>")
		return
	}
	height := diagramCardHeight(card.Table)
	fmt.Fprintf(svg, `<g transform="translate(%.2f %.2f)">`, x, y)
	if card.BarkerSymbol == nil || card.height == height {
		fmt.Fprintf(svg, `<rect width="%.2f" height="%.2f" rx="13" fill="#fff" stroke="#d8dae5"/>`, card.width, height)
	}
	fmt.Fprintf(svg, `<clipPath id="card-%d"><rect x="13" y="0" width="%.2f" height="%.2f"/></clipPath><g clip-path="url(#card-%d)">`, index, card.width-26, height, index)
	code := card.Label()
	name := card.Name
	if name == "" || name == code {
		diagramText(svg, 14, 34, 14, "start", "#202233", code)
	} else {
		diagramText(svg, 14, 25, 14, "start", "#202233", name)
		diagramText(svg, 14, 44, 11, "start", "#52566a", code)
	}
	fmt.Fprintf(svg, `<path d="M13 %dh%d" stroke="#d8dae5"/>`, diagramHeader, schema.CardWidth-26)
	for i, column := range card.Columns[:min(len(card.Columns), schema.VisibleColumns)] {
		rowY := diagramHeader + i*diagramRow
		fmt.Fprintf(svg, `<clipPath id="column-%d-%d"><rect x="13" y="%d" width="132" height="%d"/></clipPath><g clip-path="url(#column-%d-%d)">`, index, i, rowY, diagramRow, index, i)
		label := column.Name
		if label == "" {
			label = column.Code
		}
		for _, key := range card.PrimaryKey {
			if key == column.ID {
				label = "◆ " + label
				break
			}
		}
		color := "#202233"
		if column.InheritedFrom != "" {
			label = "↳ " + label
			color = "#514395"
		}
		diagramText(svg, 14, rowY+17, 11, "start", color, label)
		svg.WriteString("</g>")
		fmt.Fprintf(svg, `<clipPath id="type-%d-%d"><rect x="149" y="%d" width="92" height="%d"/></clipPath><g clip-path="url(#type-%d-%d)">`, index, i, rowY, diagramRow, index, i)
		diagramText(svg, schema.CardWidth-14, rowY+17, 10, "end", "#52566a", column.Type)
		svg.WriteString("</g>")
	}
	if n := len(card.Columns) - schema.VisibleColumns; n > 0 {
		diagramText(svg, 14, int(height)-7, 10, "start", "#52566a", fmt.Sprintf("还有 %d 个字段", n))
	}
	svg.WriteString("</g></g>")
}

func diagramCardHeight(table schema.Table) float64 {
	height := diagramHeader + 3 + min(len(table.Columns), schema.VisibleColumns)*diagramRow
	if len(table.Columns) > schema.VisibleColumns {
		height += 21
	}
	return float64(height)
}

func diagramText(svg *strings.Builder, x, y, size int, anchor, color, value string) {
	fmt.Fprintf(svg, `<text x="%d" y="%d" font-family="system-ui, sans-serif" font-size="%d" text-anchor="%s" fill="%s">`, x, y, size, anchor, color)
	_ = xml.EscapeText(svg, []byte(value))
	svg.WriteString("</text>")
}
