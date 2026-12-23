package report

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type chartValue struct {
	label string
	value int
}

func chartSection(models []schema.Model) (Section, error) {
	values := make([]chartValue, 0, len(models))
	section := Section{Title: "对象数量图", Table: Table{Headers: []string{"模型", "对象数"}}}
	for _, model := range models {
		value := modelObjectCount(model)
		values = append(values, chartValue{model.Name, value})
		section.Table.Rows = append(section.Table.Rows, []string{model.Name, strconv.Itoa(value)})
	}
	if len(values) == 0 {
		return section, nil
	}
	section.Figures = []Figure{{Caption: "各模型对象数量", SVG: objectCountChart(values)}}
	return section, nil
}

func modelObjectCount(model schema.Model) int {
	if model.Graph != nil {
		count := 0
		for _, object := range model.Graph.Objects {
			if object.ID != model.Graph.RootID && !object.IsDiagram() {
				count++
			}
		}
		return count
	}
	return len(model.Tables) + len(model.Views) + len(model.Domains) + len(model.References) + len(model.Packages) + len(model.PhysicalObjects)
}

func objectCountChart(values []chartValue) string {
	const (
		width     = 760
		left      = 190
		barWidth  = 500
		rowHeight = 32
		top       = 36
		bottom    = 30
	)
	maxValue := 1
	for _, value := range values {
		if value.value > maxValue {
			maxValue = value.value
		}
	}
	height := top + len(values)*rowHeight + bottom
	var svg strings.Builder
	fmt.Fprintf(&svg, `<svg xmlns="http://www.w3.org/2000/svg" role="img" aria-label="对象数量图" width="%d" height="%d" viewBox="0 0 %d %d">`, width, height, width, height)
	svg.WriteString(`<rect width="100%" height="100%" rx="12" fill="#f7f8fc"/><text x="24" y="24" font-family="system-ui, sans-serif" font-size="14" font-weight="600" fill="#202233">对象数量</text>`)
	for index, value := range values {
		y := top + index*rowHeight
		bar := int(float64(barWidth) * float64(value.value) / float64(maxValue))
		if value.value > 0 && bar < 3 {
			bar = 3
		}
		fmt.Fprintf(&svg, `<text x="%d" y="%d" text-anchor="end" font-family="system-ui, sans-serif" font-size="12" fill="#3f4352">`, left-12, y+20)
		_ = xml.EscapeText(&svg, []byte(value.label))
		fmt.Fprintf(&svg, `</text><rect x="%d" y="%d" width="%d" height="18" rx="9" fill="#dfe3f3"/><rect x="%d" y="%d" width="%d" height="18" rx="9" fill="#6656b3"/><text x="%d" y="%d" font-family="system-ui, sans-serif" font-size="12" fill="#3f4352">%d</text>`,
			left, y+3, barWidth, left, y+3, bar, left+bar+10, y+17, value.value)
	}
	svg.WriteString(`</svg>`)
	return svg.String()
}
