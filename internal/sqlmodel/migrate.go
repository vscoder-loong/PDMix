package sqlmodel

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type Migration struct {
	Script    string   `json:"script"`
	Warnings  []string `json:"warnings,omitempty"`
	Signature string   `json:"signature,omitempty"`
}

type sqliteDefinitions struct {
	tables   map[string]string
	indexes  map[string]map[string]string
	views    []schema.View
	triggers map[string]string
}

func sqliteDDL(m schema.Model) (sqliteDefinitions, error) {
	defs := sqliteDefinitions{tables: map[string]string{}, indexes: map[string]map[string]string{}, triggers: map[string]string{}}
	if len(m.Tables)+len(m.Views) == 0 {
		return defs, nil
	}
	ddl, err := Generate(m, "sqlite", Options{SkipAdvanced: true})
	if err != nil {
		return defs, err
	}
	statements, _, err := tokenize(ddl)
	if err != nil {
		return defs, err
	}
	for _, ts := range statements {
		c := cursor{tokens: ts}
		if !c.take("CREATE") {
			continue
		}
		text := ddl[ts[0].start:ts[len(ts)-1].end] + ";"
		switch {
		case c.take("TABLE"):
			defs.tables[c.name()] = text
		default:
			c.take("UNIQUE")
			if !c.take("INDEX") {
				continue
			}
			index := c.name()
			if !c.take("ON") {
				continue
			}
			table := c.name()
			if defs.indexes[table] == nil {
				defs.indexes[table] = map[string]string{}
			}
			defs.indexes[table][index] = text
		}
	}
	defs.views, err = sortedViews(m)
	if err != nil {
		return defs, err
	}
	for _, object := range SQLObjects(m) {
		if object.Class != "Trigger" {
			return defs, fmt.Errorf("SQLite 迁移暂不支持 %s %q", object.Class, object.Code())
		}
		stmt, err := advancedDDL(m, object, "sqlite")
		if err != nil {
			return defs, err
		}
		defs.triggers[object.Code()] = stmt
	}
	return defs, err
}

// PlanSQLite builds a migration between two models. Table rebuilds copy the
// intersection of mapped columns, so defaults apply to newly added columns.
func PlanSQLite(before, after schema.Model) (Migration, error) {
	before, after = inSQLiteNamespace(before), inSQLiteNamespace(after)
	aligned, err := schema.AlignPhysical(before, after)
	if err != nil {
		return Migration{}, err
	}
	old, err := sqliteDDL(before)
	if err != nil {
		return Migration{}, fmt.Errorf("源数据库定义：%w", err)
	}
	next, err := sqliteDDL(aligned)
	if err != nil {
		return Migration{}, fmt.Errorf("目标数据库定义：%w", err)
	}
	copies, partitionNotes, err := sqlitePartitionCopies(before, aligned)
	if err != nil {
		return Migration{}, err
	}
	q := func(s string) string { return quoteIdentifier(s, "sqlite") }
	var drop, rebuild, create, indexes []string
	plan := Migration{Warnings: partitionNotes}
	tableChanges := false
	reserved := map[string]bool{}
	for _, m := range []schema.Model{before, aligned} {
		for _, t := range m.Tables {
			reserved[strings.ToLower(t.Code)] = true
		}
		for _, v := range m.Views {
			reserved[strings.ToLower(v.Code)] = true
		}
	}
	for _, t := range before.Tables {
		if aligned.Table(t.ID) == nil {
			drop = append(drop, "DROP TABLE "+q(t.Code)+";")
			plan.Warnings = append(plan.Warnings, "删除表 "+t.Code+" 及其中的数据")
			tableChanges = true
		}
	}
	renameStatements := []string{}
	for _, t := range aligned.Tables {
		previous := before.Table(t.ID)
		if previous == nil {
			create = append(create, next.tables[t.Code])
			indexes = append(indexes, sortedStatements(next.indexes[t.Code])...)
			tableChanges = true
			continue
		}
		if old.tables[previous.Code] == next.tables[t.Code] {
			for _, name := range sortedKeys(old.indexes[previous.Code]) {
				if next.indexes[t.Code][name] != old.indexes[previous.Code][name] {
					drop = append(drop, "DROP INDEX "+q(name)+";")
				}
			}
			for _, name := range sortedKeys(next.indexes[t.Code]) {
				if next.indexes[t.Code][name] != old.indexes[previous.Code][name] {
					indexes = append(indexes, next.indexes[t.Code][name])
				}
			}
			continue
		}
		tableChanges = true
		temporary := "__schema_studio_rebuild"
		for n := 2; reserved[strings.ToLower(temporary)]; n++ {
			temporary = fmt.Sprintf("__schema_studio_rebuild_%d", n)
		}
		reserved[temporary] = true
		rebuild = append(rebuild, strings.Replace(next.tables[t.Code], "CREATE TABLE "+q(t.Code), "CREATE TABLE "+q(temporary), 1))
		var source, target []string
		for _, column := range t.Columns {
			if prior := previous.Column(column.ID); prior != nil {
				source, target = append(source, q(prior.Code)), append(target, q(column.Code))
			}
		}
		if len(source) == 0 {
			return Migration{}, fmt.Errorf("表 %s 没有可用于迁移的数据字段映射", previous.Code)
		}
		for _, column := range previous.Columns {
			if t.Column(column.ID) == nil {
				plan.Warnings = append(plan.Warnings, fmt.Sprintf("删除字段 %s.%s 及其中的数据", previous.Code, column.Code))
			}
		}
		rebuild = append(rebuild, fmt.Sprintf("INSERT INTO %s (%s) SELECT %s FROM %s;",
			q(temporary), strings.Join(target, ", "), strings.Join(source, ", "), q(previous.Code)))
		rebuild = append(rebuild, "DROP TABLE "+q(previous.Code)+";")
		renameStatements = append(renameStatements, "ALTER TABLE "+q(temporary)+" RENAME TO "+q(t.Code)+";")
		indexes = append(indexes, sortedStatements(next.indexes[t.Code])...)
	}
	viewsChanged := tableChanges || !slices.EqualFunc(old.views, next.views, func(a, b schema.View) bool {
		return a.Code == b.Code && a.Query == b.Query && slices.Equal(a.ColumnAliases, b.ColumnAliases)
	})
	var beforeTriggers, afterTriggers []string
	for _, name := range sortedKeys(old.triggers) {
		if viewsChanged || old.triggers[name] != next.triggers[name] {
			beforeTriggers = append(beforeTriggers, "DROP TRIGGER "+q(name)+";")
			if next.triggers[name] == "" {
				plan.Warnings = append(plan.Warnings, "删除触发器 "+name)
			}
		}
	}
	for _, name := range sortedKeys(next.triggers) {
		if viewsChanged || next.triggers[name] != old.triggers[name] {
			afterTriggers = append(afterTriggers, next.triggers[name])
		}
	}
	var beforeViews, afterViews []string
	if viewsChanged {
		for i := len(old.views) - 1; i >= 0; i-- {
			beforeViews = append(beforeViews, "DROP VIEW "+q(old.views[i].Code)+";")
		}
		for _, view := range next.views {
			stmt, err := createView(view, "sqlite")
			if err != nil {
				return Migration{}, err
			}
			afterViews = append(afterViews, stmt)
		}
	}
	var groups []string
	for _, group := range [][]string{beforeTriggers, beforeViews, drop, rebuild, renameStatements, create, copies, indexes, afterViews, afterTriggers} {
		if len(group) > 0 {
			groups = append(groups, strings.Join(group, "\n"))
		}
	}
	if len(groups) > 0 {
		plan.Script = strings.Join(groups, "\n\n") + "\n"
	}
	return plan, nil
}

func inSQLiteNamespace(m schema.Model) schema.Model {
	m.Tables = slices.Clone(m.Tables)
	for i := range m.Tables {
		m.Tables[i].Owner = ""
	}
	m.Views = slices.Clone(m.Views)
	for i := range m.Views {
		m.Views[i].Owner = ""
	}
	return m
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func sortedStatements(m map[string]string) []string {
	var statements []string
	for _, key := range sortedKeys(m) {
		statements = append(statements, m[key])
	}
	return statements
}
