package schema

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
)

type WarehouseOptions struct {
	Name         string                 `json:"name"`
	SourceID     string                 `json:"sourceID"`
	PackageID    string                 `json:"packageID"`
	ReferenceIDs []string               `json:"referenceIDs"`
	MeasureIDs   []string               `json:"measureIDs"`
	Aggregations map[string]string      `json:"aggregations,omitempty"`
	Facts        []WarehouseFactOptions `json:"facts,omitempty"`
}

type WarehouseFactOptions struct {
	SourceID     string            `json:"sourceID"`
	ReferenceIDs []string          `json:"referenceIDs,omitempty"`
	MeasureIDs   []string          `json:"measureIDs,omitempty"`
	Aggregations map[string]string `json:"aggregations,omitempty"`
}

type WarehouseCubeQuery struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	FileName string `json:"fileName"`
	SQL      string `json:"sql"`
}

type warehouseSource struct {
	id, name, code, class string
	columns               []Column
}

func (m Model) warehouseSource(id string) (warehouseSource, error) {
	if table := m.Table(id); table != nil {
		return warehouseSource{table.ID, table.Name, table.Code, "Table", table.Columns}, nil
	}
	if view := m.View(id); view != nil {
		return warehouseSource{view.ID, view.Name, view.Code, "View", view.Columns}, nil
	}
	return warehouseSource{}, fmt.Errorf("请选择要生成多维图的源表或视图")
}

func (m Model) WarehouseCandidates(id string) (measures []string, dimensions []Reference, err error) {
	source, err := m.warehouseSource(id)
	if err != nil {
		return nil, nil, err
	}
	keys := map[string]bool{}
	if table := m.Table(id); table != nil {
		for _, key := range table.PrimaryKey {
			keys[key] = true
		}
		for _, key := range table.Keys {
			for _, column := range key.ColumnIDs {
				keys[column] = true
			}
		}
	}
	for _, reference := range m.References {
		if reference.Child != id || reference.Parent == id {
			continue
		}
		dimensions = append(dimensions, reference)
		for _, pair := range reference.Pairs {
			keys[pair.Child] = true
		}
	}
	for _, raw := range source.columns {
		column := m.EffectiveColumn(raw)
		if !keys[column.ID] && warehouseNumeric(column.Type) {
			measures = append(measures, column.ID)
		}
	}
	return measures, dimensions, nil
}

func warehouseNumeric(dataType string) bool {
	family := strings.FieldsFunc(strings.ToUpper(dataType), func(r rune) bool { return unicode.IsSpace(r) || r == '(' })
	if len(family) == 0 {
		return false
	}
	switch family[0] {
	case "BIGINT", "INT", "INTEGER", "INT2", "INT4", "INT8", "SMALLINT", "TINYINT", "DEC", "DECIMAL", "DOUBLE", "FLOAT", "FLOAT4", "FLOAT8", "REAL", "NUMBER", "NUMERIC", "MONEY", "SMALLMONEY":
		return true
	}
	return false
}

func warehouseAggregation(value string) bool {
	switch strings.ToUpper(strings.TrimSpace(value)) {
	case "SUM", "AVG", "AVERAGE", "MIN", "MAX", "COUNT":
		return true
	}
	return false
}

func (m *Model) generateWarehouse(edit Edit) error {
	if edit.Warehouse == nil {
		return fmt.Errorf("请选择多维图生成选项")
	}
	options := *edit.Warehouse
	name := strings.TrimSpace(options.Name)
	if !identifier(name) {
		return fmt.Errorf("请输入多维图名称")
	}
	facts := options.Facts
	if len(facts) == 0 {
		facts = []WarehouseFactOptions{{SourceID: options.SourceID, ReferenceIDs: options.ReferenceIDs,
			MeasureIDs: options.MeasureIDs, Aggregations: options.Aggregations}}
	}
	if len(facts) == 0 {
		return fmt.Errorf("请选择至少一个事实来源")
	}
	m.PhysicalObjects = slices.Clone(m.PhysicalObjects)
	if slices.ContainsFunc(m.PhysicalObjects, func(o Object) bool {
		return o.ParentID == options.PackageID && o.Class == "MultidimensionalDiagram" && strings.EqualFold(o.Name(), name)
	}) {
		return fmt.Errorf("已存在名为 %q 的多维图", name)
	}
	add := func(class, collection, owner, name, code string) Object {
		object := Object{ID: NewID(), Class: class, Collection: collection, ParentID: owner,
			Attributes: map[string]string{"Name": name, "Code": code, "ObjectID": strings.ToUpper(NewID())},
			References: map[string][]ObjectReference{}}
		m.PhysicalObjects = append(m.PhysicalObjects, object)
		return object
	}
	diagram := add("MultidimensionalDiagram", "MultidimensionalDiagrams", options.PackageID, name, name)

	addFields := func(owner Object, source warehouseSource, measures []string, aggregations map[string]string) (map[string]ObjectReference, error) {
		fields := make(map[string]ObjectReference, len(source.columns))
		for _, raw := range source.columns {
			c := m.EffectiveColumn(raw)
			class, role := owner.Class+"Attribute", "Attributes"
			if slices.Contains(measures, c.ID) {
				class, role = "FactMeasure", "Measures"
				if !warehouseNumeric(c.Type) {
					return nil, fmt.Errorf("度量 %q 需要数值类型", c.Code)
				}
			}
			item := add(class, role, owner.ID, c.Name, c.Code)
			item.Attributes["DataType"] = c.Type
			columnClass := "Column"
			if source.class == "View" {
				columnClass = "ViewColumn"
			}
			item.References["SourceColumns"] = []ObjectReference{{Class: columnClass, ID: c.ID}}
			if owner.Class == "Dimension" {
				item.References["SourceTable"] = []ObjectReference{{Class: source.class, ID: source.id}}
			}
			if class == "FactMeasure" {
				aggregation := aggregations[c.ID]
				if aggregation == "" {
					aggregation = "SUM"
				}
				if !warehouseAggregation(aggregation) {
					return nil, fmt.Errorf("度量 %q 的聚合函数 %q 不受支持", c.Code, aggregation)
				}
				item.Attributes["AggregateFunction"] = aggregation
			}
			fields[c.ID] = ObjectReference{Class: class, ID: item.ID}
		}
		for _, id := range measures {
			if _, ok := fields[id]; !ok {
				return nil, fmt.Errorf("度量字段已失效")
			}
		}
		for id, aggregation := range aggregations {
			if _, ok := fields[id]; !ok || !slices.Contains(measures, id) {
				return nil, fmt.Errorf("聚合函数引用了未选为度量的字段")
			}
			if !warehouseAggregation(aggregation) {
				return nil, fmt.Errorf("聚合函数 %q 不受支持", aggregation)
			}
		}
		return fields, nil
	}
	seenSources := make(map[string]bool, len(facts))
	for _, factOptions := range facts {
		source, err := m.warehouseSource(factOptions.SourceID)
		if err != nil {
			return err
		}
		if seenSources[source.id] {
			return fmt.Errorf("事实来源 %q 被重复选择", source.code)
		}
		seenSources[source.id] = true
		if len(source.columns) == 0 {
			return fmt.Errorf("源 %s 需要至少一个字段", source.code)
		}
		defaultMeasures, references, err := m.WarehouseCandidates(source.id)
		if err != nil {
			return err
		}
		requestedMeasures := factOptions.MeasureIDs
		if requestedMeasures == nil {
			requestedMeasures = defaultMeasures
		}
		factName, factCode := name, name
		if len(facts) > 1 {
			factName, factCode = source.name, source.code
			if factName == "" {
				factName = source.code
			}
		}
		fact := add("Fact", "Facts", options.PackageID, factName, factCode)
		fact.References["SourceTables"] = []ObjectReference{{Class: source.class, ID: source.id}}
		cube := add("Cube", "Cubes", options.PackageID, factName, factCode)
		cube.References["Fact"] = []ObjectReference{{Class: fact.Class, ID: fact.ID}}
		cube.References["MultidimensionalDiagram"] = []ObjectReference{{Class: diagram.Class, ID: diagram.ID}}
		graph := Graph{Objects: m.PhysicalObjects}
		if err := graph.setGraphPosition(fact.ID, diagram.ID, Point{}); err != nil {
			return err
		}
		m.PhysicalObjects = graph.Objects
		if _, err := addFields(fact, source, requestedMeasures, factOptions.Aggregations); err != nil {
			return err
		}
		wanted := map[string]bool{}
		for _, id := range factOptions.ReferenceIDs {
			wanted[id] = true
		}
		dimensionCount := 0
		for _, ref := range references {
			if factOptions.ReferenceIDs != nil && !wanted[ref.ID] {
				continue
			}
			delete(wanted, ref.ID)
			dimensionSource, err := m.warehouseSource(ref.Parent)
			if err != nil {
				return err
			}
			dimensionName := dimensionSource.name
			if dimensionName == "" {
				dimensionName = dimensionSource.code
			}
			dimensionCode := dimensionSource.code + "_" + ref.Code
			if len(facts) > 1 {
				dimensionCode = source.code + "_" + dimensionCode
			}
			dimension := add("Dimension", "Dimensions", options.PackageID, dimensionName, dimensionCode)
			path := m.warehouseDimensionPath(dimensionSource.id)
			if len(path) == 0 {
				path = []warehouseSource{dimensionSource}
			}
			fields := make(map[string]ObjectReference)
			for _, level := range path {
				dimension.References["SourceTables"] = append(dimension.References["SourceTables"], ObjectReference{Class: level.class, ID: level.id})
				levelFields, err := addFields(dimension, level, nil, nil)
				if err != nil {
					return err
				}
				for id, field := range levelFields {
					fields[id] = field
				}
			}
			hierarchy := add("DimensionHierarchy", "DimensionHierarchies", dimension.ID, "默认层级", "default")
			for _, level := range path {
				if table := m.Table(level.id); table != nil {
					for _, column := range table.Columns {
						if attr, ok := fields[column.ID]; ok {
							hierarchy.References["Attributes"] = append(hierarchy.References["Attributes"], attr)
						}
					}
				} else if view := m.View(level.id); view != nil {
					for _, column := range view.Columns {
						if attr, ok := fields[column.ID]; ok {
							hierarchy.References["Attributes"] = append(hierarchy.References["Attributes"], attr)
						}
					}
				}
			}
			dimension.References["DefaultHierarchy"] = []ObjectReference{{Class: hierarchy.Class, ID: hierarchy.ID}}
			link := add("CubeDimensionAssociation", "CubeDimensionAssociations", options.PackageID, ref.Code, ref.Code)
			link.References["Object1"] = []ObjectReference{{Class: dimension.Class, ID: dimension.ID}}
			link.References["Object2"] = []ObjectReference{{Class: fact.Class, ID: fact.ID}}
			link.References["Hierarchy"] = []ObjectReference{{Class: hierarchy.Class, ID: hierarchy.ID}}
			link.References["SourceReference"] = []ObjectReference{{Class: "Reference", ID: ref.ID}}
			cube.References["Associations"] = append(cube.References["Associations"], ObjectReference{Class: link.Class, ID: link.ID})
			graph := Graph{Objects: m.PhysicalObjects}
			column, row := dimensionCount%3, dimensionCount/3
			position := Point{X: float64((column - 1) * 340), Y: float64((row + 1) * 350)}
			if err := graph.setGraphPosition(dimension.ID, diagram.ID, position); err != nil {
				return err
			}
			m.PhysicalObjects = graph.Objects
			dimensionCount++
		}
		if len(wanted) != 0 {
			return fmt.Errorf("所选维度外键已失效")
		}
	}
	if len(facts) > 1 {
		graph := Graph{Objects: m.PhysicalObjects}
		if err := graph.layoutGraph(diagram.ID); err != nil {
			return err
		}
		m.PhysicalObjects = graph.Objects
	}
	return nil
}

func (m Model) warehouseDimensionPath(start string) []warehouseSource {
	path := make([]warehouseSource, 0, 4)
	seen := map[string]bool{}
	var visit func(string)
	visit = func(current string) {
		if seen[current] {
			return
		}
		seen[current] = true
		source, err := m.warehouseSource(current)
		if err != nil {
			return
		}
		path = append(path, source)
		for _, reference := range m.References {
			if reference.Child == current && reference.Parent != current {
				visit(reference.Parent)
			}
		}
	}
	visit(start)
	return path
}

// WarehouseCubeQueries returns one relational extraction query per mapped fact.
func (m Model) WarehouseCubeQueries(diagramID string) ([]WarehouseCubeQuery, error) {
	if !m.isWarehouseDiagram(diagramID) {
		return nil, fmt.Errorf("请选择多维图")
	}
	catalog := m.warehouseCatalog()
	objects, children := catalog.objects, catalog.children
	quote := func(name string) string { return sqlQuoteIdentifier(name, m.Dialect) }
	var queries []WarehouseCubeQuery
	for _, cube := range m.PhysicalObjects {
		if cube.Class != "Cube" || cube.Link("MultidimensionalDiagram") != diagramID {
			continue
		}
		factID := cube.Link("Fact")
		fact := objects[factID]
		factSource, err := m.warehouseFactSource(fact)
		if err != nil {
			return nil, fmt.Errorf("多维数据集 %q：%w", cube.Name(), err)
		}
		nextAlias := 1
		associationAliases := make(map[string]map[string]string)
		joins := make([]string, 0)
		joinReference := func(reference Reference, sourceByID map[string]warehouseSource, aliases map[string]string, joins *[]string) error {
			child, childOK := sourceByID[reference.Child]
			parent, parentErr := m.warehouseSource(reference.Parent)
			if !childOK || parentErr != nil {
				return fmt.Errorf("关联 %q 的源对象无效", reference.Code)
			}
			if aliases[parent.id] != "" {
				return nil
			}
			if len(reference.Pairs) == 0 {
				return fmt.Errorf("关联 %q 没有字段映射", reference.Code)
			}
			alias := fmt.Sprintf("t%d", nextAlias)
			nextAlias++
			conditions := make([]string, 0, len(reference.Pairs))
			for _, pair := range reference.Pairs {
				childColumn := m.sourceColumn(child.id, pair.Child)
				parentColumn := m.sourceColumn(parent.id, pair.Parent)
				if childColumn == "" || parentColumn == "" {
					return fmt.Errorf("关联 %q 引用了不存在的字段", reference.Code)
				}
				conditions = append(conditions, aliases[child.id]+"."+quote(childColumn)+" = "+alias+"."+quote(parentColumn))
			}
			tableName := quote(parent.code)
			if parent.class == "Table" {
				table := m.Table(parent.id)
				if table.Owner != "" {
					tableName = quote(table.Owner) + "." + tableName
				}
			}
			*joins = append(*joins, "LEFT JOIN "+tableName+" AS "+alias+" ON "+strings.Join(conditions, " AND "))
			aliases[parent.id], sourceByID[parent.id] = alias, parent
			return nil
		}
		associations, err := catalog.cubeAssociations(cube)
		if err != nil {
			return nil, err
		}
		for _, association := range associations {
			sourceByID := map[string]warehouseSource{factSource.id: factSource}
			aliases := map[string]string{factSource.id: "t0"}
			dimension := objects[association.Link("Object1")]
			path, err := m.warehouseRolePath(association, dimension, factSource.id)
			if err != nil {
				return nil, err
			}
			for _, reference := range path {
				if err := joinReference(reference, sourceByID, aliases, &joins); err != nil {
					return nil, err
				}
			}
			associationAliases[association.ID] = aliases
		}
		measures := m.newWarehouseMeasureScope(catalog, fact, factSource, associations, associationAliases)
		selects := make([]string, 0)
		usedLabels := make(map[string]bool)
		addField := func(expression, label string) {
			base := label
			for n := 2; usedLabels[strings.ToLower(label)]; n++ {
				label = fmt.Sprintf("%s_%d", base, n)
			}
			usedLabels[strings.ToLower(label)] = true
			selects = append(selects, expression+" AS "+quote(label))
		}
		for _, field := range children[factID] {
			if !field.isFactMeasure() && field.Class != "FactAttribute" {
				continue
			}
			if len(measures.fields[strings.ToLower(field.Code())]) != 1 {
				return nil, fmt.Errorf("事实 %q 的字段标识 %q 重复", fact.Name(), field.Code())
			}
			expression, err := measures.expression(field)
			if err != nil {
				return nil, fmt.Errorf("事实字段 %q：%w", field.Name(), err)
			}
			addField(expression, field.Code())
		}
		for _, association := range associations {
			dimension := objects[association.Link("Object1")]
			hierarchy := objects[association.Link("Hierarchy")]
			if dimension.Class != "Dimension" || hierarchy.Class != "DimensionHierarchy" || hierarchy.ParentID != dimension.ID {
				return nil, fmt.Errorf("关联 %q 的维度或层级无效", association.Name())
			}
			attributeCounts := make(map[string]int)
			for _, attribute := range children[dimension.ID] {
				if attribute.Class == "DimensionAttribute" {
					attributeCounts[strings.ToLower(attribute.Code())]++
				}
			}
			for _, member := range hierarchy.References["Attributes"] {
				field := objects[member.ID]
				if field.Class != "DimensionAttribute" || field.ParentID != dimension.ID {
					return nil, fmt.Errorf("关联 %q 的层级包含无效维度属性", association.Name())
				}
				expression, err := measures.dimensionColumn(field, association)
				if err != nil {
					return nil, fmt.Errorf("维度属性 %q：%w", field.Name(), err)
				}
				label := association.Name() + "_" + field.Code()
				if attributeCounts[strings.ToLower(field.Code())] > 1 {
					if source, err := m.warehouseSource(field.Link("SourceTable")); err == nil {
						label = association.Name() + "_" + source.code + "_" + field.Code()
					}
				}
				addField(expression, label)
			}
		}
		if len(selects) == 0 {
			return nil, fmt.Errorf("事实 %q 没有可导出的度量或维度属性", fact.Name())
		}
		tableName := quote(factSource.code)
		if factSource.class == "Table" && m.Table(factSource.id).Owner != "" {
			tableName = quote(m.Table(factSource.id).Owner) + "." + tableName
		}
		sql := "SELECT " + strings.Join(selects, ", ") + "\nFROM " + tableName + " AS t0"
		if len(joins) > 0 {
			sql += "\n" + strings.Join(joins, "\n")
		}
		queries = append(queries, WarehouseCubeQuery{ID: cube.ID, Name: cube.Code(),
			FileName: fact.Code() + "_" + factSource.code, SQL: sql + ";"})
	}
	if len(queries) == 0 {
		return nil, fmt.Errorf("所选多维图没有已映射的 Cube")
	}
	return queries, nil
}

// warehouseRolePath follows the selected role's foreign key and the reachable
// dimension sources in join order.
func (m Model) warehouseRolePath(association, dimension Object, factSourceID string) ([]Reference, error) {
	referenceID := association.Link("SourceReference")
	index := slices.IndexFunc(m.References, func(item Reference) bool { return item.ID == referenceID })
	if index < 0 || m.References[index].Child != factSourceID {
		return nil, fmt.Errorf("关联 %q 的源外键不存在", association.Name())
	}
	root := m.References[index]
	path := []Reference{root}
	sources := map[string]bool{root.Parent: true}
	for _, source := range dimension.References["SourceTables"] {
		sources[source.ID] = true
	}
	visited := map[string]bool{factSourceID: true, root.Parent: true}
	for {
		size := len(path)
		for _, edge := range m.References {
			if sources[edge.Child] && sources[edge.Parent] && visited[edge.Child] && !visited[edge.Parent] {
				path = append(path, edge)
				visited[edge.Parent] = true
			}
		}
		if len(path) == size {
			return path, nil
		}
	}
}

func (m Model) sourceColumn(sourceID, columnID string) string {
	if table := m.Table(sourceID); table != nil {
		if column := table.Column(columnID); column != nil {
			return column.Code
		}
	}
	if view := m.View(sourceID); view != nil {
		for _, column := range view.Columns {
			if column.ID == columnID {
				return column.Code
			}
		}
	}
	return ""
}

func sqlQuoteIdentifier(raw, dialect string) string {
	open, close := `"`, `"`
	switch dialect {
	case "mysql":
		open, close = "`", "`"
	case "sqlserver":
		open, close = "[", "]"
	}
	return open + strings.ReplaceAll(raw, close, close+close) + close
}

func (m Model) WarehouseCanvas(id string) (Model, error) {
	if !m.isWarehouseDiagram(id) {
		return Model{}, fmt.Errorf("请选择多维图")
	}
	for _, symbol := range m.PhysicalObjects {
		if symbol.ParentID == id && symbol.Collection == "Symbols" {
			return (Graph{Objects: m.PhysicalObjects}).Canvas(id), nil
		}
	}
	return Model{Tables: []Table{}, References: []Reference{}}, nil
}

func (m Model) isWarehouseDiagram(id string) bool {
	if item := m.PhysicalObject(id); item != nil {
		return item.Class == "MultidimensionalDiagram"
	}
	return false
}

func (m *Model) editWarehouseLayout(edit Edit) error {
	m.PhysicalObjects = slices.Clone(m.PhysicalObjects)
	g := Graph{Objects: m.PhysicalObjects}
	var err error
	if edit.Operation == "move" {
		if edit.Position == nil || !usablePoint(*edit.Position) {
			return fmt.Errorf("模型符号的位置无效")
		}
		err = g.setGraphPosition(edit.ID, edit.DiagramID, *edit.Position)
	} else {
		err = g.layoutGraph(edit.DiagramID)
	}
	m.PhysicalObjects = g.Objects
	return err
}
