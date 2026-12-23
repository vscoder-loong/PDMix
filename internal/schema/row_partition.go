package schema

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// RowPartition records the source fields and the integer interval for a
// horizontal partition. A missing bound denotes an open endpoint.
type RowPartition struct {
	GroupID        string `json:"groupID"`
	SourceTableID  string `json:"sourceTableID"`
	DiscriminantID string `json:"discriminantID"`
	Lower          *int64 `json:"lower,omitempty"`
	Upper          *int64 `json:"upper,omitempty"`
	Columns        []Pair `json:"columns"`
}

func (m Model) configureRowPartitions(source Table, spec PhysicalDesign, projections []tableProjection) error {
	c := source.Column(spec.DiscriminantID)
	if c == nil {
		return fmt.Errorf("请选择源表的分区字段")
	}
	columnType := strings.ToLower(strings.TrimSpace(m.EffectiveColumn(*c).Type))
	base, _, _ := strings.Cut(columnType, "(")
	switch strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(base), " unsigned")) {
	case "int", "integer", "tinyint", "smallint", "mediumint", "bigint", "int2", "int4", "int8", "serial", "bigserial", "smallserial":
	default:
		return fmt.Errorf("按范围搬迁需要整数分区字段")
	}
	groupID := NewID()
	ranges := make([]*RowPartition, 0, len(projections))
	for i := range projections {
		part := &projections[i]
		lower, err := integerBound(spec.Partitions[i].Lower)
		if err != nil {
			return fmt.Errorf("分表 %q 的下界无效", part.table.Code)
		}
		upper, err := integerBound(spec.Partitions[i].Upper)
		if err != nil {
			return fmt.Errorf("分表 %q 的上界无效", part.table.Code)
		}
		rangeSpec := &RowPartition{GroupID: groupID, SourceTableID: source.ID, DiscriminantID: c.ID, Lower: lower, Upper: upper}
		for _, column := range source.Columns {
			rangeSpec.Columns = append(rangeSpec.Columns, Pair{Parent: column.ID, Child: part.fields[column.ID]})
		}
		part.table.RowPartition = rangeSpec
		ranges = append(ranges, rangeSpec)
	}
	return CheckRowPartitions(ranges)
}

func integerBound(value string) (*int64, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	number, err := strconv.ParseInt(value, 10, 64)
	return &number, err
}

func CheckRowPartitions(ranges []*RowPartition) error {
	if len(ranges) < 2 || len(ranges) > 128 {
		return fmt.Errorf("每个水平分组需要 2 至 128 张分表")
	}
	sorted := slices.Clone(ranges)
	slices.SortStableFunc(sorted, func(a, b *RowPartition) int {
		switch {
		case a.Lower == nil && b.Lower == nil:
			return 0
		case a.Lower == nil:
			return -1
		case b.Lower == nil:
			return 1
		case *a.Lower < *b.Lower:
			return -1
		case *a.Lower > *b.Lower:
			return 1
		default:
			return 0
		}
	})
	for i, part := range sorted {
		if part.Lower != nil && part.Upper != nil && *part.Lower >= *part.Upper {
			return fmt.Errorf("分表下界必须小于上界")
		}
		if i > 0 {
			previous := sorted[i-1]
			if previous.Upper == nil || part.Lower == nil || *previous.Upper > *part.Lower {
				return fmt.Errorf("分表的整数范围重叠")
			}
		}
	}
	return nil
}
