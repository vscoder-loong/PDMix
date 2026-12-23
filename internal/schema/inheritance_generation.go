package schema

import (
	"fmt"
	"slices"
	"strings"
)

type physicalEntity struct {
	tables   []string
	rolledUp bool
}

func (plan inheritancePlan) physicalEndpoints() (map[string]physicalEntity, map[string][]string) {
	endpoints := make(map[string]physicalEntity, len(plan.order))
	parents := make(map[string][]string)
	nearestTables := func(id string) []string {
		if plan.generated[id] {
			return []string{id}
		}
		return parents[id]
	}
	for _, id := range plan.order {
		var folded []string
		for _, link := range plan.incoming[id] {
			for _, parent := range nearestTables(link.parent) {
				parents[id] = appendOnce(parents[id], parent)
				if link.foldChild {
					folded = appendOnce(folded, parent)
				}
			}
		}
		if plan.generated[id] {
			endpoints[id] = physicalEntity{tables: []string{id}}
		} else if len(folded) > 0 {
			endpoints[id] = physicalEntity{tables: folded, rolledUp: true}
		}
	}
	for i := len(plan.order) - 1; i >= 0; i-- {
		id := plan.order[i]
		if len(endpoints[id].tables) > 0 {
			continue
		}
		var concrete []string
		for _, link := range plan.outgoing[id] {
			if child := endpoints[link.child]; !child.rolledUp {
				for _, table := range child.tables {
					concrete = appendOnce(concrete, table)
				}
			}
		}
		if len(concrete) > 0 {
			endpoints[id] = physicalEntity{tables: concrete}
		} else if len(parents[id]) > 0 {
			endpoints[id] = physicalEntity{tables: parents[id], rolledUp: true}
		}
	}
	return endpoints, parents
}

func generateInheritance(m *Model, source Model, plan inheritancePlan, indices map[string]int, objects map[string]Object) map[string]physicalEntity {
	endpoints, parents := plan.physicalEndpoints()
	entityTable := func(id string) *Table { return &m.Tables[indices[id]] }
	original := make(map[string]Table, len(indices))
	for _, table := range m.Tables {
		table.Columns = slices.Clone(table.Columns)
		original[table.ID] = table
	}
	lineage, origins := migrateInheritanceColumns(m.Tables, indices, plan, objects, false)
	for _, table := range m.Tables {
		for _, column := range table.Columns {
			if origin := origins[column.ID]; origin != column.ID {
				recordGeneration(m, source, origin, column.ID)
			}
		}
	}
	for _, id := range plan.order {
		if !plan.generated[id] {
			continue
		}
		child := entityTable(id)
		joined := map[string]bool{}
		for _, link := range plan.incoming[id] {
			parentIDs := parents[link.parent]
			if plan.generated[link.parent] {
				parentIDs = []string{link.parent}
			}
			for _, parentID := range parentIDs {
				if joined[parentID] {
					continue
				}
				joined[parentID] = true
				parent := entityTable(parentID)
				pairs := make([]Pair, 0, len(parent.PrimaryKey))
				for _, key := range parent.PrimaryKey {
					if column := lineage[id][origins[key]]; column != "" {
						pairs = append(pairs, Pair{Child: column, Parent: key})
					}
				}
				if len(pairs) == 0 || len(pairs) != len(parent.PrimaryKey) {
					m.Source.Warnings = append(m.Source.Warnings, "继承 "+objects[link.group].Code()+" 无法迁移父实体 "+parent.Code+" 的主标识符")
					continue
				}
				refID := link.id
				if parentID != link.parent {
					refID += ":" + parentID
				}
				m.References = append(m.References, Reference{
					ID: refID, Code: "FK_" + child.Code + "_" + parent.Code, Child: id, Parent: parentID, Pairs: pairs,
					OnDelete: "NO ACTION", OnUpdate: "NO ACTION", Cardinality: "0..n",
				})
				recordGeneration(m, source, link.id, refID)
			}
		}
	}
	for _, id := range plan.order {
		if plan.generated[id] || !endpoints[id].rolledUp {
			continue
		}
		for _, targetID := range endpoints[id].tables {
			target := entityTable(targetID)
			recordGeneration(m, source, id, targetID)
			for _, column := range original[id].Columns {
				origin := inheritedAttributeSource(objects, column.ID)
				if lineage[targetID][origin] != "" {
					continue
				}
				copyColumn := m.EffectiveColumn(column)
				copyColumn.Code = inheritedColumnCode(*target, original[id].Code, copyColumn.Code)
				copyColumn.Required, copyColumn.Identity, copyColumn.Default = false, false, ""
				copyColumn.DomainValuesFixed = true
				if len(endpoints[id].tables) > 1 {
					copyColumn.ID = "subtype:" + targetID + ":" + column.ID
				}
				target.Columns = append(target.Columns, copyColumn)
				lineage[targetID][origin] = copyColumn.ID
				recordGeneration(m, source, origin, copyColumn.ID)
			}
		}
	}
	m.Tables = slices.DeleteFunc(m.Tables, func(table Table) bool { return !plan.generated[table.ID] })
	return endpoints
}

// The logical diagram and PDM generation use the same attribute migration rules.
// A saved LDM may already carry a copy through its InheritedFrom reference.
func migrateInheritanceColumns(tables []Table, indices map[string]int, plan inheritancePlan, objects map[string]Object,
	logical bool) (map[string]map[string]string, map[string]string) {
	lineage := make(map[string]map[string]string, len(tables))
	origins := make(map[string]string)
	for i := range tables {
		table := &tables[i]
		lineage[table.ID] = make(map[string]string, len(table.Columns))
		for j := range table.Columns {
			column := &table.Columns[j]
			origin := inheritedAttributeSource(objects, column.ID)
			lineage[table.ID][origin] = column.ID
			origins[column.ID] = origin
			if logical && origin != column.ID {
				column.InheritedFrom = origin
			}
		}
	}
	for _, id := range plan.order {
		child := &tables[indices[id]]
		if len(plan.incoming[id]) == 0 {
			continue
		}
		inherited := map[string]bool{}
		for _, link := range plan.incoming[id] {
			parent := &tables[indices[link.parent]]
			migrated := map[string]string{}
			for _, parentColumn := range parent.Columns {
				isKey := slices.Contains(parent.PrimaryKey, parentColumn.ID)
				if !(link.inheritAll || isKey) {
					continue
				}
				origin := origins[parentColumn.ID]
				target := lineage[id][origin]
				if target == "" {
					column := parentColumn
					column.ID = "inherited:" + id + ":" + origin
					column.Code = inheritedColumnCode(*child, parent.Code, column.Code)
					column.Identity = false
					if logical {
						column.InheritedFrom = origin
					} else if isKey && plan.generated[parent.ID] {
						column.Default = ""
					}
					child.Columns = append(child.Columns, column)
					lineage[id][origin] = column.ID
					origins[column.ID] = origin
					target = column.ID
				} else if logical {
					// An imported copy keeps its local name and ID, and follows the source type.
					for i := range child.Columns {
						if column := &child.Columns[i]; column.ID == target {
							column.Type, column.DomainID = parentColumn.Type, parentColumn.DomainID
							break
						}
					}
				}
				migrated[parentColumn.ID] = target
				inherited[target] = true
			}
			for _, key := range parent.PrimaryKey {
				if id := migrated[key]; id != "" {
					child.PrimaryKey = appendOnce(child.PrimaryKey, id)
				}
			}
		}
		removed := map[string]bool{}
		child.Columns = slices.DeleteFunc(child.Columns, func(column Column) bool {
			drop := origins[column.ID] != column.ID && !inherited[column.ID]
			if drop {
				removed[column.ID] = true
				delete(lineage[id], origins[column.ID])
			}
			return drop
		})
		if len(removed) != 0 {
			child.PrimaryKey = slices.DeleteFunc(child.PrimaryKey, func(id string) bool { return removed[id] })
			child.Keys = slices.DeleteFunc(child.Keys, func(key Key) bool {
				return slices.ContainsFunc(key.ColumnIDs, func(id string) bool { return removed[id] })
			})
			if len(child.PrimaryKey) == 0 {
				child.PrimaryKeyName = ""
			}
		}
	}
	return lineage, origins
}

func inheritedAttributeSource(objects map[string]Object, id string) string {
	start := id
	for depth := 0; depth < 100; depth++ {
		parent := objects[id].Link("InheritedFrom")
		if objects[parent].Class != "EntityAttribute" {
			return id
		}
		id = parent
	}
	return start
}

func inheritedColumnCode(table Table, sourceCode, code string) string {
	found := func(candidate string) bool {
		return slices.ContainsFunc(table.Columns, func(column Column) bool { return strings.EqualFold(column.Code, candidate) })
	}
	if !found(code) {
		return code
	}
	prefixed := sourceCode + "_" + code
	candidate := prefixed
	for suffix := 2; found(candidate); suffix++ {
		candidate = fmt.Sprintf("%s_%d", prefixed, suffix)
	}
	return candidate
}

func appendOnce(values []string, id string) []string {
	if slices.Contains(values, id) {
		return values
	}
	return append(values, id)
}
