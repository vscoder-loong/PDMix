package sqlmodel

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func sqlitePartitionCopies(before, after schema.Model) (sql []string, warnings []string, err error) {
	groups := map[string][]schema.Table{}
	var order []string
	for _, t := range after.Tables {
		if p := t.RowPartition; p != nil {
			if _, exists := groups[p.GroupID]; !exists {
				order = append(order, p.GroupID)
			}
			groups[p.GroupID] = append(groups[p.GroupID], t)
		}
	}
	q := func(s string) string { return quoteIdentifier(s, "sqlite") }
	for _, id := range order {
		partitions := groups[id]
		existing := 0
		for _, t := range partitions {
			if before.Table(t.ID) != nil {
				existing++
			}
		}
		if existing == len(partitions) {
			continue
		}
		if existing > 0 {
			return nil, nil, fmt.Errorf("已有部分分表，请核对 %q 的数据后再迁移", partitions[0].Code)
		}
		group := partitions[0].RowPartition
		source := after.Table(group.SourceTableID)
		if source == nil || before.Table(group.SourceTableID) == nil || source.RowPartition != nil || id == "" {
			return nil, nil, fmt.Errorf("分表 %q 需要现有的独立源表才能搬迁数据", partitions[0].Code)
		}
		discriminant := source.Column(group.DiscriminantID)
		if discriminant == nil {
			return nil, nil, fmt.Errorf("表 %s 的分区字段不存在", source.Code)
		}
		var ranges []*schema.RowPartition
		for _, t := range partitions {
			p := t.RowPartition
			if p.SourceTableID != source.ID || p.DiscriminantID != discriminant.ID {
				return nil, nil, fmt.Errorf("同一组分表需要同一个源表和分区字段")
			}
			ranges = append(ranges, p)
		}
		if err := schema.CheckRowPartitions(ranges); err != nil {
			return nil, nil, fmt.Errorf("分表组 %q：%w", partitions[0].Code, err)
		}
		field := q(discriminant.Code)
		var predicates, copies []string
		for _, t := range partitions {
			p := t.RowPartition
			var sourceFields, targetFields, conditions []string
			for _, pair := range p.Columns {
				from, to := source.Column(pair.Parent), t.Column(pair.Child)
				if from == nil || to == nil {
					return nil, nil, fmt.Errorf("分表 %q 有字段映射需要更新", t.Code)
				}
				sourceFields, targetFields = append(sourceFields, q(from.Code)), append(targetFields, q(to.Code))
			}
			if len(targetFields) == 0 {
				return nil, nil, fmt.Errorf("分表 %q 缺少字段映射", t.Code)
			}
			if p.Lower != nil {
				conditions = append(conditions, field+" >= "+strconv.FormatInt(*p.Lower, 10))
			}
			if p.Upper != nil {
				conditions = append(conditions, field+" < "+strconv.FormatInt(*p.Upper, 10))
			}
			if len(conditions) == 0 {
				return nil, nil, fmt.Errorf("分表 %q 需要至少一个范围边界", t.Code)
			}
			predicate := "(" + strings.Join(conditions, " AND ") + ")"
			predicates = append(predicates, predicate)
			copies = append(copies, fmt.Sprintf("INSERT INTO main.%s (%s) SELECT %s FROM main.%s WHERE %s;",
				q(t.Code), strings.Join(targetFields, ", "), strings.Join(sourceFields, ", "), q(source.Code), predicate))
		}
		// Reject uncovered and non-integer rows inside the same write transaction.
		const guard = "schema_studio_partition_coverage"
		sql = append(sql, "CREATE TEMP TABLE "+guard+" (unassigned INTEGER CONSTRAINT all_rows_in_one_partition CHECK(unassigned = 0));",
			fmt.Sprintf("INSERT OR ROLLBACK INTO temp.%s SELECT EXISTS (SELECT 1 FROM main.%s WHERE typeof(%s) <> 'integer' OR NOT (%s));",
				guard, q(source.Code), field, strings.Join(predicates, " OR ")),
			"DROP TABLE temp."+guard+";")
		sql = append(sql, copies...)
		warnings = append(warnings, fmt.Sprintf("从 %s 按整数范围复制数据至 %d 张分表，保留源表", source.Code, len(partitions)))
	}
	return sql, warnings, nil
}
