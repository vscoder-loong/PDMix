package report

import (
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"html/template"
	"image/png"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type Table struct {
	Headers []string   `json:"headers"`
	Rows    [][]string `json:"rows"`
}

type Options struct {
	Format   string   `json:"format"`
	Scope    string   `json:"scope"`
	Filter   string   `json:"filter"`
	Columns  []string `json:"columns,omitempty"`
	Sections []string `json:"sections,omitempty"`
}

type Section struct {
	Title   string   `json:"title"`
	Table   Table    `json:"table"`
	Figures []Figure `json:"figures,omitempty"`
}

type Figure struct {
	Caption string       `json:"caption"`
	Canvas  schema.Model `json:"-"`
	SVG     string       `json:"svg,omitempty"`
}

func ModelSections(models []schema.Model, options Options) ([]Section, error) {
	kinds := options.Sections
	if len(kinds) == 0 {
		kinds = []string{"summary", "objects"}
	}
	sections := make([]Section, 0, len(kinds))
	for _, kind := range kinds {
		switch kind {
		case "summary":
			table := Table{Headers: []string{"模型", "类型", "图或视图", "对象数"}}
			for _, model := range models {
				modelKind := "PDM"
				if model.Graph != nil {
					modelKind = strings.ToUpper(model.Graph.Kind)
					for _, diagram := range model.Graph.Objects {
						if diagram.IsDiagram() {
							table.Rows = append(table.Rows, []string{model.Name, modelKind, diagram.Name(), strconv.Itoa(len(model.Graph.Canvas(diagram.ID).Tables))})
						}
					}
				} else {
					for _, diagram := range model.DiagramList() {
						table.Rows = append(table.Rows, []string{model.Name, modelKind, diagram.Name, strconv.Itoa(len(diagram.Symbols))})
					}
				}
			}
			sections = append(sections, Section{Title: "模型与图", Table: table})
		case "objects":
			sections = append(sections, Section{Title: "模型对象", Table: Objects(models, options)})
		case "dependencies":
			sections = append(sections, Section{Title: "依赖关系", Table: DependencyTable(schema.Dependencies(models))})
		case "diagrams":
			section, err := diagramSection(models)
			if err != nil {
				return nil, err
			}
			sections = append(sections, section)
		case "charts":
			section, err := chartSection(models)
			if err != nil {
				return nil, err
			}
			sections = append(sections, section)
		default:
			return nil, fmt.Errorf("未知的报告章节 %q", kind)
		}
	}
	return sections, nil
}

func Objects(models []schema.Model, options Options) Table {
	list := Table{Headers: []string{"模型", "类型", "对象", "标识", "数据类型", "备注"}, Rows: [][]string{}}
	query := strings.ToLower(strings.TrimSpace(options.Filter))
	add := func(m, k, name, code, dataType, comment string) {
		values := []string{m, k, name, code, dataType, comment}
		if query == "" || slices.ContainsFunc(values, func(s string) bool { return strings.Contains(strings.ToLower(s), query) }) {
			list.Rows = append(list.Rows, values)
		}
	}
	detailed := options.Scope != "objects"
	for _, m := range models {
		for _, table := range m.Tables {
			add(m.Name, "表", table.Name, table.Label(), "", table.Comment)
			if detailed {
				for _, column := range table.Columns {
					c := m.EffectiveColumn(column)
					add(m.Name, "字段", c.Name, table.Label()+"."+c.Code, c.Type, c.Comment)
				}
				for _, key := range table.Keys {
					add(m.Name, "候选键", key.Code, table.Label()+"."+key.Code, "", "")
				}
				for _, ix := range table.Indexes {
					add(m.Name, "索引", ix.Code, table.Label()+"."+ix.Code, "", "")
				}
			}
		}
		for _, view := range m.Views {
			kind := "视图"
			if view.Materialized {
				kind = "物化视图"
			}
			add(m.Name, kind, view.Name, view.Label(), "", view.Comment)
		}
		for _, d := range m.Domains {
			add(m.Name, "域", d.Name, d.Code, d.Type, d.Comment)
		}
		for _, fk := range m.References {
			add(m.Name, "外键", fk.Code, fk.Code, fk.Cardinality, "")
		}
		for _, o := range m.PhysicalObjects {
			if o.IsNavigatorObject() {
				add(m.Name, o.Class, o.Name(), o.Code(), o.Attributes["DataType"], o.Attributes["Comment"])
			}
		}
		if m.Graph != nil {
			for _, o := range m.Graph.Objects {
				if o.IsNavigatorObject() {
					add(m.Name, o.Class, o.Name(), o.Code(), o.Attributes["DataType"], o.Attributes["Comment"])
				}
			}
		}
	}
	if len(options.Columns) > 0 {
		list = project(list, options.Columns)
	}
	return list
}

func project(table Table, columns []string) Table {
	indexes := make([]int, 0, len(columns))
	out := Table{}
	for _, name := range columns {
		i := slices.Index(table.Headers, name)
		if i >= 0 && !slices.Contains(indexes, i) {
			indexes = append(indexes, i)
			out.Headers = append(out.Headers, name)
		}
	}
	if len(indexes) == 0 {
		return table
	}
	out.Rows = make([][]string, 0, len(table.Rows))
	for _, row := range table.Rows {
		values := make([]string, 0, len(indexes))
		for _, i := range indexes {
			values = append(values, row[i])
		}
		out.Rows = append(out.Rows, values)
	}
	return out
}

func TraceTable(nodes []schema.DependencyNode) Table {
	table := Table{Headers: []string{"深度", "模型", "对象"}, Rows: [][]string{}}
	for _, n := range nodes {
		table.Rows = append(table.Rows, []string{strconv.Itoa(n.Depth), n.Model, n.Name})
	}
	return table
}

func RuleTraceTable(nodes []schema.DependencyNode, graph schema.DependencyGraph, direction string) Table {
	table := TraceTable(nodes)
	table.Headers = append(table.Headers, "集合", "影响")
	type ruleEffect struct{ collection, effect string }
	incoming := map[schema.ObjectLocation][]ruleEffect{}
	for _, edge := range graph.Edges {
		target := edge.To
		if direction == "upstream" {
			target = edge.From
		}
		effect := ruleEffect{edge.Kind, edge.Detail}
		if !slices.Contains(incoming[target], effect) {
			incoming[target] = append(incoming[target], effect)
		}
	}
	for i, node := range nodes {
		var collections, effects []string
		for _, e := range incoming[node.Location] {
			collections = append(collections, e.collection)
			effects = append(effects, e.effect)
		}
		table.Rows[i] = append(table.Rows[i], strings.Join(collections, " / "), strings.Join(effects, " / "))
	}
	return table
}

func DependencyTable(graph schema.DependencyGraph) Table {
	table := Table{Headers: []string{"源模型", "源对象", "目标模型", "目标对象", "链接类型", "备注"}, Rows: [][]string{}}
	for _, edge := range graph.Edges {
		name := func(loc schema.ObjectLocation) string {
			if label := graph.Nodes[loc]; label != "" {
				return label
			}
			return loc.ObjectID
		}
		model := func(loc schema.ObjectLocation) string {
			if label := graph.Models[loc.DocumentID]; label != "" {
				return label
			}
			return loc.DocumentID
		}
		table.Rows = append(table.Rows, []string{model(edge.From), name(edge.From), model(edge.To), name(edge.To), edge.Kind, edge.Detail})
	}
	return table
}

func Matrix(graph schema.DependencyGraph, from, to, kind, filter string) (Table, error) {
	nodes := graph.Objects()
	query := strings.ToLower(strings.TrimSpace(filter))
	var rows, columns []schema.DependencyNode
	rowIndex, columnIndex := map[schema.ObjectLocation]int{}, map[schema.ObjectLocation]int{}
	for _, node := range nodes {
		if query != "" && !strings.Contains(strings.ToLower(node.Name), query) {
			continue
		}
		if node.Location.DocumentID == from {
			rowIndex[node.Location] = len(rows)
			rows = append(rows, node)
		}
		if node.Location.DocumentID == to {
			columnIndex[node.Location] = len(columns)
			columns = append(columns, node)
		}
	}
	if len(rows) > 10000 || len(columns) > 120 || len(rows)*len(columns) > 100000 {
		return Table{}, fmt.Errorf("矩阵最多显示 120 列和 100,000 个单元格。请用对象名称缩小范围")
	}
	table := Table{Headers: []string{"源对象 / 目标对象"}, Rows: [][]string{}}
	for _, column := range columns {
		table.Headers = append(table.Headers, column.Name)
	}
	for _, node := range rows {
		row := make([]string, len(columns)+1)
		row[0] = node.Name
		table.Rows = append(table.Rows, row)
	}
	for _, edge := range graph.Edges {
		i, hasRow := rowIndex[edge.From]
		j, hasColumn := columnIndex[edge.To]
		if !hasRow || !hasColumn || (kind != "" && kind != edge.Kind) {
			continue
		}
		cell := &table.Rows[i][j+1]
		if *cell == "" {
			*cell = edge.Kind
		} else if !slices.Contains(strings.Split(*cell, " · "), edge.Kind) {
			*cell += " · " + edge.Kind
		}
	}
	return table, nil
}

var htmlReport = template.Must(template.New("report").Parse(`<!doctype html><html lang="zh-CN">
<head><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>{{.Title}}</title>
<style>
body{font-family:system-ui,sans-serif;margin:2.2rem auto;padding:0 1.4rem;max-width:96rem;color:#18212f;background:#fff}
h1{font-size:1.7rem}h2{font-size:1.15rem;margin-top:2rem}table{width:100%;border-collapse:collapse;font-size:.9rem}th,td{text-align:left;padding:.6rem .8rem;border-bottom:1px solid #d5dbe3}
thead{background:#edf2f7}td{white-space:pre-wrap;overflow-wrap:anywhere}figure{margin:1rem 0}img{max-width:100%;height:auto}@media print{body{margin:0}tr,figure{break-inside:avoid}}
</style></head><body><h1>{{.Title}}</h1>{{range .Sections}}{{if .Title}}<h2>{{.Title}}</h2>{{end}}<table>
<thead><tr>{{range .Table.Headers}}<th scope="col">{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Table.Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>{{end}}</tbody></table>
{{range .Figures}}<figure>{{if .Markup}}{{.Markup}}{{else}}<img src="{{.Image}}" alt="{{.Caption}}">{{end}}<figcaption>{{.Caption}}</figcaption></figure>{{end}}
{{end}}</body></html>`))

func RenderModel(title string, sections []Section, format string, pictures ...[]byte) (string, error) {
	var out bytes.Buffer
	switch strings.ToLower(format) {
	case "html":
		type htmlFigure struct {
			Caption string
			Image   template.URL
			Markup  template.HTML
		}
		type htmlSection struct {
			Section
			Figures []htmlFigure
		}
		var total int
		htmlSections := make([]htmlSection, 0, len(sections))
		for _, section := range sections {
			rendered := htmlSection{Section: section}
			for _, figure := range section.Figures {
				svg := figure.SVG
				if svg == "" {
					var err error
					svg, err = DiagramSVG(figure.Canvas)
					if err != nil {
						return "", err
					}
				}
				total += len(svg)
				if total > 16<<20 {
					return "", fmt.Errorf("报告图形超过 16 MB")
				}
				if figure.SVG != "" {
					rendered.Figures = append(rendered.Figures, htmlFigure{Caption: figure.Caption, Markup: template.HTML(svg)})
				} else {
					image := template.URL("data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg)))
					rendered.Figures = append(rendered.Figures, htmlFigure{Caption: figure.Caption, Image: image})
				}
			}
			htmlSections = append(htmlSections, rendered)
		}
		err := htmlReport.Execute(&out, struct {
			Title    string
			Sections []htmlSection
		}{title, htmlSections})
		return out.String(), err
	case "rtf":
		var count, total int
		for _, section := range sections {
			for _, figure := range section.Figures {
				if figure.SVG == "" {
					count++
				}
			}
		}
		if count != len(pictures) {
			return "", fmt.Errorf("RTF 报告需要 %d 张已渲染的图", count)
		}
		for _, picture := range pictures {
			total += len(picture)
			if total > 16<<20 {
				return "", fmt.Errorf("报告图形超过 16 MB")
			}
		}
		out.WriteString("{\\rtf1\\ansi\\deff0{\\fonttbl{\\f0 Helvetica;}}\\fs24 ")
		rtfText(&out, title)
		out.WriteString("\\par\n")
		i := 0
		for _, section := range sections {
			if section.Title != "" {
				out.WriteString("\\par\\b ")
				rtfText(&out, section.Title)
				out.WriteString("\\b0\\par\n")
			}
			for _, row := range append([][]string{section.Table.Headers}, section.Table.Rows...) {
				for i, cell := range row {
					if i > 0 {
						out.WriteString("\\tab ")
					}
					rtfText(&out, cell)
				}
				out.WriteString("\\par\n")
			}
			for _, figure := range section.Figures {
				rtfText(&out, figure.Caption)
				out.WriteString("\\par\n")
				if figure.SVG != "" {
					rtfText(&out, "图表请使用 HTML 格式查看")
					out.WriteString("\\par\n")
					continue
				}
				if i >= len(pictures) {
					return "", fmt.Errorf("RTF 报告缺少第 %d 张图", i+1)
				}
				if err := writeRTFPicture(&out, pictures[i]); err != nil {
					return "", err
				}
				i++
			}
		}
		out.WriteByte('}')
		return out.String(), nil
	default:
		return "", fmt.Errorf("不支持的模型报告格式 %q", format)
	}
}

func writeRTFPicture(out *bytes.Buffer, picture []byte) error {
	cfg, err := png.DecodeConfig(bytes.NewReader(picture))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 {
		return fmt.Errorf("RTF 报告的 PNG 图形无效")
	}
	scale := min(15.0, 9360.0/float64(cfg.Width), 12960.0/float64(cfg.Height))
	fmt.Fprintf(out, "{\\pict\\pngblip\\picw%d\\pich%d\\picwgoal%d\\pichgoal%d\n",
		cfg.Width, cfg.Height, max(1, int(float64(cfg.Width)*scale)), max(1, int(float64(cfg.Height)*scale)))
	// Bound the length of each line for older RTF readers.
	encoder := hex.NewEncoder(out)
	for len(picture) > 0 {
		line := min(64, len(picture))
		_, _ = encoder.Write(picture[:line])
		out.WriteByte('\n')
		picture = picture[line:]
	}
	out.WriteString("}\\par\n")
	return nil
}

func Render(title string, table Table, format string) (string, error) {
	var out bytes.Buffer
	switch strings.ToLower(format) {
	case "html", "rtf":
		return RenderModel(title, []Section{{Table: table}}, format)
	case "csv":
		writer := csv.NewWriter(&out)
		if err := writer.Write(table.Headers); err != nil {
			return "", err
		}
		if err := writer.WriteAll(table.Rows); err != nil {
			return "", err
		}
		return out.String(), nil
	case "xml":
		type row struct {
			Cells []string `xml:"cell"`
		}
		root := struct {
			XMLName xml.Name `xml:"report"`
			Title   string   `xml:"title,attr"`
			Headers []string `xml:"columns>column"`
			Rows    []row    `xml:"rows>row"`
		}{Title: title, Headers: table.Headers}
		for _, values := range table.Rows {
			root.Rows = append(root.Rows, row{values})
		}
		data, err := xml.MarshalIndent(root, "", "  ")
		return xml.Header + string(data), err
	default:
		return "", fmt.Errorf("不支持的报表格式 %q", format)
	}
}

func rtfText(out *bytes.Buffer, value string) {
	for _, code := range utf16.Encode([]rune(value)) {
		switch code {
		case '\\', '{', '}':
			out.WriteByte('\\')
			out.WriteByte(byte(code))
		case '\n':
			out.WriteString("\\line ")
		case '\r':
		default:
			if code >= 32 && code <= 126 {
				out.WriteByte(byte(code))
			} else {
				fmt.Fprintf(out, "\\u%d?", int16(code))
			}
		}
	}
}
