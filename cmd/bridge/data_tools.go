package main

import (
	"fmt"
	"math"
	"strconv"

	"github.com/vscoder-loong/PDMix/internal/report"
	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/sqlmodel"
)

func estimateSizeTable(model schema.Model, options sqlmodel.DataOptions) (*report.Table, error) {
	estimates, err := sqlmodel.EstimateSize(model, options)
	if err != nil {
		return nil, err
	}
	table := report.Table{Headers: []string{"表", "预计行数", "数据（字节）", "索引（字节）"}}
	var data, indexes int64
	for _, e := range estimates {
		if e.DataBytes > math.MaxInt64-data || e.IndexBytes > math.MaxInt64-indexes {
			return nil, fmt.Errorf("估算容量超出范围")
		}
		table.Rows = append(table.Rows, []string{e.Table, strconv.FormatInt(e.Rows, 10), strconv.FormatInt(e.DataBytes, 10), strconv.FormatInt(e.IndexBytes, 10)})
		data, indexes = data+e.DataBytes, indexes+e.IndexBytes
	}
	table.Rows = append(table.Rows, []string{"合计", "", strconv.FormatInt(data, 10), strconv.FormatInt(indexes, 10)})
	return &table, nil
}

func statisticsTable(model schema.Model, id string) *report.Table {
	table := report.Table{Headers: []string{"表", "字段", "行数", "空值比例", "不同值数", "平均字节数"}, Rows: [][]string{}}
	for _, t := range model.Tables {
		if id != "" && t.ID != id {
			continue
		}
		for _, c := range t.Columns {
			s := c.Statistics
			if s == nil {
				continue
			}
			nulls := "—"
			if s.Rows > 0 {
				nulls = fmt.Sprintf("%.1f%%", float64(s.Nulls)*100/float64(s.Rows))
			}
			avg := "—"
			if s.Rows > s.Nulls {
				avg = strconv.FormatFloat(s.AvgBytes, 'f', 2, 64)
			}
			table.Rows = append(table.Rows, []string{t.Label(), c.Code, strconv.FormatInt(s.Rows, 10), nulls, strconv.FormatInt(s.Distinct, 10), avg})
		}
	}
	return &table
}
