package schema

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const maxMeasureExpression = 64 << 10

func (o Object) isFactMeasure() bool {
	return o.Class == "FactMeasure" || o.Class == "Measure" && o.Collection == "Measures"
}

func (o Object) measureType() string {
	for _, key := range []string{"Type", "MeasureType"} {
		if value := strings.TrimSpace(o.Attributes[key]); value != "" {
			return strings.ToLower(value)
		}
	}
	if o.Link("BaseMeasure") != "" {
		return "restricted"
	}
	if o.Attributes["Formula"] == "1" || strings.EqualFold(o.Attributes["Formula"], "true") || o.Attributes["FormulaExpression"] != "" {
		return "calculated"
	}
	return "standard"
}

type warehouseCatalog struct {
	objects       map[string]Object
	children      map[string][]Object
	cubes         map[string][]Object
	unlinkedRoles map[string][]Object
}

func (m Model) warehouseCatalog() warehouseCatalog {
	catalog := warehouseCatalog{
		objects: make(map[string]Object, len(m.PhysicalObjects)), children: make(map[string][]Object),
		cubes: make(map[string][]Object), unlinkedRoles: make(map[string][]Object),
	}
	linked := make(map[string]bool)
	for _, object := range m.PhysicalObjects {
		catalog.objects[object.ID] = object
		catalog.children[object.ParentID] = append(catalog.children[object.ParentID], object)
		if object.Class == "Cube" {
			factID := object.Link("Fact")
			catalog.cubes[factID] = append(catalog.cubes[factID], object)
			for _, reference := range object.References["Associations"] {
				linked[reference.ID] = true
			}
		}
	}
	for _, object := range m.PhysicalObjects {
		if object.Class == "CubeDimensionAssociation" && !linked[object.ID] {
			id := object.Link("Object2")
			catalog.unlinkedRoles[id] = append(catalog.unlinkedRoles[id], object)
		}
	}
	return catalog
}

func (m Model) warehouseFactSource(fact Object) (warehouseSource, error) {
	if fact.Class != "Fact" {
		return warehouseSource{}, fmt.Errorf("度量必须属于事实")
	}
	if len(fact.References["SourceTables"]) != 1 {
		return warehouseSource{}, fmt.Errorf("事实 %q 需要且只能映射到一个源表或视图", fact.Name())
	}
	return m.warehouseSource(fact.Link("SourceTables"))
}

func (m Model) validateWarehouseMeasures() []Issue {
	catalog := m.warehouseCatalog()
	var issues []Issue
	checked := make(map[string]bool)
	for _, object := range m.PhysicalObjects {
		if object.Class == "MeasureRestriction" {
			parent := catalog.objects[object.ParentID]
			if !parent.isFactMeasure() || parent.measureType() != "restricted" {
				issues = append(issues, Issue{"error", "限制条件必须属于受限度量", object.ID})
			}
		}
		if !object.isFactMeasure() {
			continue
		}
		fact := catalog.objects[object.ParentID]
		if fact.Class != "Fact" {
			issues = append(issues, Issue{"error", "度量必须属于事实", object.ID})
			continue
		}
		if !checked[fact.ID] {
			checked[fact.ID] = true
			issues = append(issues, m.validateFactMeasures(catalog, fact)...)
		}
	}
	return issues
}

func (m Model) validateFactMeasures(catalog warehouseCatalog, fact Object) []Issue {
	var issues []Issue
	source, sourceErr := m.warehouseFactSource(fact)
	cubes := catalog.cubes[fact.ID]
	if len(cubes) == 0 {
		cubes = []Object{{}}
	}
	for _, cube := range cubes {
		associations, roleErr := catalog.cubeAssociations(cube)
		scope := m.newWarehouseMeasureScope(catalog, fact, source, associations, nil)
		for _, field := range catalog.children[fact.ID] {
			if !field.isFactMeasure() {
				continue
			}
			problem := sourceErr
			if problem == nil && roleErr != nil && field.measureType() == "restricted" {
				problem = roleErr
			}
			if problem == nil {
				if len(scope.fields[strings.ToLower(field.Code())]) != 1 {
					problem = fmt.Errorf("事实字段标识必须唯一")
				} else {
					_, problem = scope.expression(field)
				}
			}
			if problem != nil {
				context := field.Code()
				if len(cubes) > 1 {
					context = cube.Code() + " / " + context
				}
				severity := "error"
				// A native model can define measures before mapping them to relational sources.
				if len(fact.References["SourceTables"]) == 0 ||
					(field.measureType() == "standard" && len(field.References["SourceColumns"]) == 0) {
					severity = "warning"
				}
				issues = append(issues, Issue{severity, fmt.Sprintf("度量 %q：%v", context, problem), field.ID})
			}
		}
	}
	return issues
}

func (c warehouseCatalog) cubeAssociations(cube Object) ([]Object, error) {
	factID := cube.Link("Fact")
	references := cube.References["Associations"]
	if len(references) == 0 && len(c.cubes[factID]) == 1 {
		return c.unlinkedRoles[factID], nil
	}
	associations := make([]Object, 0, len(references))
	for _, reference := range references {
		association := c.objects[reference.ID]
		if association.Class != "CubeDimensionAssociation" || association.Link("Object2") != factID {
			return nil, fmt.Errorf("多维数据集 %q 引用了不属于当前事实的维度关联", cube.Name())
		}
		associations = append(associations, association)
	}
	return associations, nil
}

type warehouseMeasureScope struct {
	model        Model
	catalog      warehouseCatalog
	fact         Object
	source       warehouseSource
	associations []Object
	aliases      map[string]map[string]string
	fields       map[string][]Object
	expressions  map[string]string
	visiting     map[string]bool
}

func (m Model) newWarehouseMeasureScope(catalog warehouseCatalog, fact Object, source warehouseSource,
	associations []Object, aliases map[string]map[string]string) *warehouseMeasureScope {
	scope := &warehouseMeasureScope{model: m, catalog: catalog, fact: fact, source: source,
		associations: associations, aliases: aliases, fields: make(map[string][]Object),
		expressions: make(map[string]string), visiting: make(map[string]bool)}
	for _, field := range catalog.children[fact.ID] {
		if field.isFactMeasure() || field.Class == "FactAttribute" {
			code := strings.ToLower(field.Code())
			scope.fields[code] = append(scope.fields[code], field)
		}
	}
	return scope
}

func (s *warehouseMeasureScope) expression(field Object) (string, error) {
	if result, ok := s.expressions[field.ID]; ok {
		return result, nil
	}
	if s.visiting[field.ID] {
		return "", fmt.Errorf("度量或公式引用形成循环，涉及 %q", field.Code())
	}
	if len(s.visiting) >= 64 {
		return "", fmt.Errorf("度量依赖层数超过上限")
	}
	s.visiting[field.ID] = true
	defer delete(s.visiting, field.ID)

	expression, err := s.fieldExpression(field)
	if err != nil {
		return "", err
	}
	s.expressions[field.ID] = expression
	return expression, nil
}

func (s *warehouseMeasureScope) fieldExpression(field Object) (string, error) {
	kind := field.measureType()
	if field.isFactMeasure() {
		aggregation := field.Attributes["AggregateFunction"]
		if aggregation != "" && !warehouseAggregation(aggregation) {
			return "", fmt.Errorf("聚合函数 %q 不受支持", aggregation)
		}
		if kind != "restricted" && len(s.catalog.children[field.ID]) > 0 {
			for _, child := range s.catalog.children[field.ID] {
				if child.Class == "MeasureRestriction" {
					return "", fmt.Errorf("只有受限度量可以包含限制条件")
				}
			}
		}
	}
	switch kind {
	case "standard":
		column, err := s.mappedColumn(field, s.source)
		if err != nil {
			return "", err
		}
		if field.isFactMeasure() && !strings.EqualFold(strings.TrimSpace(field.Attributes["AggregateFunction"]), "COUNT") && !warehouseNumeric(column.Type) {
			return "", fmt.Errorf("标准度量需要数值类型的来源字段")
		}
		return "t0." + sqlQuoteIdentifier(column.Code, s.model.Dialect), nil
	case "calculated":
		return renderMeasureFormula(field.Attributes["FormulaExpression"], s.model.Dialect, func(code string) (string, error) {
			fields := s.fields[strings.ToLower(code)]
			if len(fields) != 1 {
				return "", fmt.Errorf("公式中的标识 %q 不存在或重复", code)
			}
			return s.expression(fields[0])
		})
	case "restricted":
		if field.isFactMeasure() {
			return s.restrictedExpression(field)
		}
	}
	return "", fmt.Errorf("字段类型 %q 不受支持", kind)
}

func (s *warehouseMeasureScope) restrictedExpression(measure Object) (string, error) {
	base := s.catalog.objects[measure.Link("BaseMeasure")]
	if len(measure.References["BaseMeasure"]) != 1 || !base.isFactMeasure() || base.ParentID != s.fact.ID {
		return "", fmt.Errorf("受限度量需要引用同一事实中的基础度量")
	}
	baseExpression, err := s.expression(base)
	if err != nil {
		return "", err
	}
	var conditions []string
	size := len(baseExpression)
	for _, restriction := range s.catalog.children[measure.ID] {
		if restriction.Class != "MeasureRestriction" {
			continue
		}
		condition, err := s.condition(restriction)
		if err != nil {
			return "", err
		}
		size += len(condition) + 5
		if size > maxMeasureExpression {
			return "", fmt.Errorf("展开后的受限度量表达式过长")
		}
		conditions = append(conditions, condition)
	}
	if len(conditions) == 0 {
		return "", fmt.Errorf("受限度量需要至少一条属性限制条件")
	}
	return "(CASE WHEN " + strings.Join(conditions, " AND ") + " THEN " + baseExpression + " ELSE NULL END)", nil
}

func (s *warehouseMeasureScope) condition(restriction Object) (string, error) {
	attribute := restriction.References["LinkedObject"]
	if len(attribute) == 0 {
		attribute = restriction.References["Attribute"]
	}
	if len(attribute) != 1 || len(restriction.References["Association"]) > 1 {
		return "", fmt.Errorf("每条限制条件需要一个属性及至多一个维度角色")
	}
	field := s.catalog.objects[attribute[0].ID]
	if field.Class != attribute[0].Class {
		return "", fmt.Errorf("限制条件引用了无效的属性")
	}
	roleID := restriction.Link("Association")
	var expression, dataType string
	switch {
	case field.Class == "FactAttribute" && field.ParentID == s.fact.ID && roleID == "":
		var err error
		expression, err = s.expression(field)
		if err != nil {
			return "", fmt.Errorf("限制属性 %q：%w", field.Name(), err)
		}
		dataType = field.Attributes["DataType"]
		if column, err := s.mappedColumn(field, s.source); err == nil {
			dataType = column.Type
		}
	case field.Class == "DimensionAttribute":
		var matches []Object
		for _, role := range s.associations {
			if role.Link("Object1") == field.ParentID && (roleID == "" || role.ID == roleID) {
				matches = append(matches, role)
			}
		}
		if len(matches) != 1 {
			return "", fmt.Errorf("限制属性 %q 需要当前 Cube 中唯一的维度角色", field.Name())
		}
		column, alias, err := s.dimensionMapping(field, matches[0])
		if err != nil {
			return "", fmt.Errorf("限制属性 %q：%w", field.Name(), err)
		}
		expression, dataType = alias+"."+sqlQuoteIdentifier(column.Code, s.model.Dialect), column.Type
	default:
		return "", fmt.Errorf("限制条件需要当前事实的属性或当前 Cube 的维度属性")
	}
	return measurePredicate(expression, dataType, restriction.Attributes, s.model.Dialect)
}

func (s *warehouseMeasureScope) mappedColumn(field Object, source warehouseSource) (Column, error) {
	columns := field.References["SourceColumns"]
	if len(columns) == 1 && len(field.References["SourceTable"]) < 2 &&
		(field.Link("SourceTable") == "" || field.Link("SourceTable") == source.id) {
		for _, column := range source.columns {
			if column.ID == columns[0].ID {
				return s.model.EffectiveColumn(column), nil
			}
		}
	}
	return Column{}, fmt.Errorf("需要一个有效的来源字段")
}

func (s *warehouseMeasureScope) dimensionMapping(field, association Object) (Column, string, error) {
	dimension := s.catalog.objects[association.Link("Object1")]
	sourceID := field.Link("SourceTable")
	if sourceID == "" && len(dimension.References["SourceTables"]) == 1 {
		sourceID = dimension.Link("SourceTables")
	}
	source, err := s.model.warehouseSource(sourceID)
	if err != nil {
		return Column{}, "", fmt.Errorf("需要有效的维度来源")
	}
	column, err := s.mappedColumn(field, source)
	if err != nil {
		return Column{}, "", err
	}
	alias := s.aliases[association.ID][sourceID]
	if s.aliases == nil {
		// Model checks use the same mapping without assigning query aliases.
		path, err := s.model.warehouseRolePath(association, dimension, s.source.id)
		if err != nil {
			return Column{}, "", err
		}
		if sourceID == s.source.id || slices.ContainsFunc(path, func(link Reference) bool { return link.Parent == sourceID }) {
			alias = "dimension"
		}
	}
	if alias == "" {
		return Column{}, "", fmt.Errorf("来源字段缺少维度关联路径")
	}
	return column, alias, nil
}

func (s *warehouseMeasureScope) dimensionColumn(field, association Object) (string, error) {
	column, alias, err := s.dimensionMapping(field, association)
	if err != nil {
		return "", err
	}
	return alias + "." + sqlQuoteIdentifier(column.Code, s.model.Dialect), nil
}

func measurePredicate(column, dataType string, attrs map[string]string, dialect string) (string, error) {
	operator := strings.ToUpper(strings.TrimSpace(attrs["Operator"]))
	exclude := attrs["Including"] == "0" || strings.EqualFold(attrs["Including"], "false") || strings.EqualFold(attrs["Mode"], "Exclude")
	var predicate string
	switch operator {
	case "IS NULL", "IS NOT NULL":
		predicate = column + " " + operator
	case "", "IN", "=", "<>", "!=", "<", "<=", ">", ">=":
		values := []string{attrs["Value"]}
		if raw := attrs["Values"]; raw != "" {
			if len(raw) > maxMeasureExpression {
				return "", fmt.Errorf("限制条件的成员值过长")
			}
			if err := json.Unmarshal([]byte(raw), &values); err != nil || len(values) == 0 || len(values) > 256 {
				return "", fmt.Errorf("限制条件的成员值无效")
			}
		}
		if operator == "" {
			operator = "="
			if len(values) > 1 {
				operator = "IN"
			}
		}
		if operator != "IN" && len(values) != 1 {
			return "", fmt.Errorf("此比较运算要求一个成员值")
		}
		literals := make([]string, len(values))
		for i, value := range values {
			literal, err := measureLiteral(value, dataType, dialect)
			if err != nil {
				return "", err
			}
			literals[i] = literal
		}
		if operator == "IN" {
			predicate = column + " IN (" + strings.Join(literals, ", ") + ")"
		} else {
			predicate = column + " " + operator + " " + literals[0]
		}
	default:
		return "", fmt.Errorf("限制条件的比较运算 %q 不受支持", operator)
	}
	if exclude {
		return "NOT (" + predicate + ")", nil
	}
	return predicate, nil
}

var measureNumber = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func measureLiteral(value, dataType, dialect string) (string, error) {
	if strings.ContainsRune(value, 0) || len(value) > 4096 {
		return "", fmt.Errorf("限制条件的成员值过长或包含空字符")
	}
	if warehouseNumeric(dataType) {
		value = strings.TrimSpace(value)
		if !measureNumber.MatchString(value) {
			return "", fmt.Errorf("数值属性需要数值成员")
		}
		return value, nil
	}
	if dataType = strings.ToUpper(strings.TrimSpace(dataType)); dataType == "BOOL" || dataType == "BOOLEAN" ||
		(dataType == "BIT" && dialect == "sqlserver") {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "1", "true":
			if dialect == "sqlserver" {
				return "1", nil
			}
			return "TRUE", nil
		case "0", "false":
			if dialect == "sqlserver" {
				return "0", nil
			}
			return "FALSE", nil
		default:
			return "", fmt.Errorf("布尔属性需要 true、false、1 或 0")
		}
	}
	quoted := "'" + strings.ReplaceAll(value, "'", "''") + "'"
	switch dialect {
	case "mysql":
		if strings.ContainsAny(value, "\\\r\n\x1a") {
			return "CONVERT(X'" + hex.EncodeToString([]byte(value)) + "' USING utf8mb4)", nil
		}
	case "postgres":
		if strings.ContainsRune(value, '\\') {
			return "E" + strings.ReplaceAll(quoted, "\\", "\\\\"), nil
		}
	case "sqlserver":
		return "N" + quoted, nil
	}
	return quoted, nil
}
