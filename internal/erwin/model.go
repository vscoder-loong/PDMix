package erwin

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type importer struct {
	document *element
	kind     string
	model    schema.Model
	ids      map[string]string
	columns  map[string][]string
	byID     map[string]*element
	warnings map[string]bool
}

var pdUUID = regexp.MustCompile("^[0-9A-F]{8}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{4}-[0-9A-F]{12}$")

func newImporter(name, version string, model *element, kind, dialect string) *importer {
	r := &importer{document: model, kind: kind, ids: map[string]string{}, byID: map[string]*element{},
		columns: map[string][]string{}, warnings: map[string]bool{}}
	if dialect == "" && kind == "pdm" {
		dialect = targetDialect(model)
		if dialect == "" {
			dialect = "ansi"
			r.warn("无法识别 ERwin 目标数据库，已保留原始物理类型并选择 ANSI")
		}
	}
	r.model = schema.New(name, first(dialect, "ansi"))
	r.model.Source.Format, r.model.Source.Version = "ERwin XML", version
	r.model.Source.Target = dialect
	r.model.Source.ObjectIDs = map[string]string{}
	return r
}

func targetDialect(m *element) string {
	p := m.props()
	target := strings.ToLower(first(p.value("Target_DBMS", "Target_Server_Name"), p.value("Target_Server")))
	switch {
	case strings.Contains(target, "dameng"), strings.Contains(target, "达梦"), target == "dm8":
		return "dameng"
	case strings.Contains(target, "oracle"):
		return "oracle"
	case strings.Contains(target, "postgres"):
		return "postgres"
	case strings.Contains(target, "mysql"):
		return "mysql"
	case strings.Contains(target, "sql server"), strings.Contains(target, "sqlserver"):
		return "sqlserver"
	case strings.Contains(target, "sqlite"):
		return "sqlite"
	}
	for _, table := range m.group("Entity") {
		for _, field := range table.group("Attribute") {
			t := strings.ToUpper(field.props().value("Physical_Data_Type"))
			switch {
			case strings.HasPrefix(t, "VARCHAR2"), strings.HasPrefix(t, "NVARCHAR2"):
				return "oracle"
			case t == "UNIQUEIDENTIFIER", t == "DATETIME2":
				return "sqlserver"
			}
		}
	}
	return ""
}

func (r *importer) warn(value string) {
	r.warnings[value] = true
}

func (r *importer) id(e *element) string {
	if stored := r.ids[e.key()]; stored != "" {
		return stored
	}
	id := schema.NewID()
	if key := e.key(); key != "" {
		r.ids[key] = id
		r.byID[id] = e
		if uuid := strings.Trim(key, "{}"); pdUUID.MatchString(uuid) {
			r.model.Source.ObjectIDs[id] = uuid
		}
	}
	return id
}

func (r *importer) convert(mergeItems bool) (schema.Model, error) {
	if !slices.Contains([]string{"ansi", "postgres", "oracle", "mysql", "sqlserver", "sqlite", "hana", "dameng"}, r.model.Dialect) {
		return schema.Model{}, fmt.Errorf("未知的目标数据库方言 %q", r.model.Dialect)
	}
	var domains []*element
	collectDomains(r.document, &domains)
	domainCodes := map[string]bool{}
	for _, d := range domains {
		name := d.label()
		if name == "" {
			continue
		}
		props := d.props()
		dataType := r.dataType(props)
		r.model.Domains = append(r.model.Domains, schema.Domain{
			ID: r.id(d), Name: name, Code: r.unique(domainCodes, r.code(d), name), Type: dataType,
			Comment: r.comment(props), Default: props.value("Default_Value", "Default", "Initial_Value"),
			Required: yes(props.value("Null_Option_Type", "Not_Null")), Check: props.value("Check_Expression"),
		})
	}
	tableCodes := map[string]bool{}
	for _, entity := range r.document.group("Entity") {
		if r.hidden(entity) {
			continue
		}
		table := r.table(entity, tableCodes)
		r.model.Tables = append(r.model.Tables, table)
	}
	if r.kind == "pdm" {
		for _, view := range r.document.group("View") {
			props := view.props()
			query := props.value("SQL", "SQL_Text", "View_SQL", "View_Text", "Query")
			if query == "" {
				r.warn("视图 " + view.label() + " 缺少可导入的 SELECT 定义")
				continue
			}
			r.model.Views = append(r.model.Views, schema.View{
				ID: r.id(view), Name: view.label(), Code: r.unique(tableCodes, r.code(view), view.label()),
				Owner: props.value("Owner", "Schema_Name"), Comment: r.comment(props), Query: query,
			})
		}
	}
	if len(r.model.Tables)+len(r.model.Views) == 0 {
		return schema.Model{}, fmt.Errorf("ERwin 模型没有可导入的表、实体或视图")
	}
	for _, relationship := range r.document.group("Relationship") {
		r.relationship(relationship)
	}
	if len(r.document.group("Trigger_Template"))+len(r.document.group("Stored_Procedure")) > 0 {
		r.warn("ERwin 的触发器模板与存储过程需通过生成的 DDL 迁移")
	}
	r.model.Normalize()
	r.model.Layout()
	r.diagrams()
	if r.kind == "pdm" {
		r.finish(&r.model)
		return r.model, r.model.CheckShape()
	}
	m, err := schema.GenerateDataModel(r.model, schema.GenerationOptions{Kind: r.kind})
	if err != nil {
		return m, err
	}
	m.Name = r.model.Name
	m.Dialect = r.model.Dialect
	m.Generation = nil
	m.Graph.Objects[0].Attributes["Name"], m.Graph.Objects[0].Attributes["Code"] = m.Name, m.Name
	r.logicalProperties(&m)
	r.logicalDiagrams(&m)
	if r.kind == "cdm" && mergeItems {
		mergeDataItems(m.Graph)
	}
	r.finish(&m)
	return m, m.CheckShape()
}

func (r *importer) finish(m *schema.Model) {
	m.Source = r.model.Source
	for warning := range r.warnings {
		m.Source.Warnings = append(m.Source.Warnings, warning)
	}
	slices.Sort(m.Source.Warnings)
}

func collectDomains(parent *element, out *[]*element) {
	for _, domain := range parent.group("Domain") {
		*out = append(*out, domain)
		collectDomains(domain, out)
	}
}

func (r *importer) comment(props *element) string {
	if r.kind == "pdm" {
		return props.value("Comment", "Definition", "Description")
	}
	return props.value("Definition", "Description", "Comment")
}

func (r *importer) code(e *element) string {
	if r.kind == "pdm" {
		value := e.props().value("Physical_Name")
		if value != "" && !strings.Contains(value, "%") {
			return value
		}
		return first(e.props().value("User_Formatted_Physical_Name"), e.label())
	}
	return e.label()
}

func (r *importer) unique(used map[string]bool, code, name string) string {
	code = first(code, name, "ERwin_Object")
	if strings.Contains(code, "%") {
		code = first(name, "ERwin_Object")
		r.warn("部分 ERwin 命名宏以原逻辑名称代替")
	}
	candidate := code
	for suffix := 2; used[strings.ToLower(candidate)]; suffix++ {
		candidate = code + "_" + strconv.Itoa(suffix)
	}
	used[strings.ToLower(candidate)] = true
	if code != candidate {
		r.warn("已为重复代码 " + code + " 加上后缀")
	}
	return candidate
}

func (r *importer) hidden(e *element) bool {
	props := e.props()
	if r.kind == "pdm" {
		return yes(props.value("Is_Logical_Only")) || yes(props.value("Hide_In_Physical"))
	}
	return yes(props.value("Is_Physical_Only")) || yes(props.value("Hide_In_Logical"))
}

func (r *importer) dataType(p *element) string {
	if r.kind == "pdm" {
		return p.value("Physical_Data_Type", "Data_Type", "Logical_Data_Type")
	}
	return p.value("Logical_Data_Type", "Data_Type", "Physical_Data_Type")
}

func ordered(items []*element, order []string, position string) []*element {
	if len(order) == 0 && position == "" {
		return items
	}
	rank := map[string]int{}
	for i, id := range order {
		rank[id] = i + 1
	}
	index := func(e *element) int {
		if i := rank[e.key()]; i > 0 {
			return i
		}
		if n, err := strconv.Atoi(e.props().value(position)); err == nil && n > 0 {
			return len(order) + n
		}
		return int(^uint(0) >> 1)
	}
	slices.SortStableFunc(items, func(a, b *element) int { return cmp.Compare(index(a), index(b)) })
	return items
}

func (r *importer) table(e *element, codes map[string]bool) schema.Table {
	p := e.props()
	owner := ""
	order, orderName := p.refList("Attributes_Order_Ref"), "Attribute_Order"
	if r.kind == "pdm" {
		owner = p.value("Owner", "Schema_Name")
		order, orderName = p.refList("Physical_Columns_Order_Ref", "Columns_Order_Ref"), "Physical_Order"
	}
	name := e.label()
	t := schema.Table{ID: r.id(e), Name: name, Code: r.unique(codes, r.code(e), name), Owner: owner, Comment: r.comment(p)}
	fields := ordered(e.group("Attribute"), order, orderName)
	fieldIDs, fieldCodes := map[string]string{}, map[string]bool{}
	for _, field := range fields {
		if r.hidden(field) {
			continue
		}
		p := field.props()
		domain := r.ids[ref(p.value("Parent_Domain_Ref", "Domain_Ref"))]
		dataType := r.dataType(p)
		if dataType == "" && domain != "" {
			dataType = r.model.Domain(domain).Type
		}
		c := schema.Column{
			ID: r.id(field), Name: field.label(), Code: r.unique(fieldCodes, r.code(field), field.label()),
			Type: first(dataType, "text"), Comment: r.comment(p), DomainID: domain, DomainValuesFixed: true,
			Default:  p.value("Default_Value", "Default", "Initial_Value"),
			Required: yes(p.value("Null_Option_Type", "Not_Null")), Identity: yes(p.value("Is_Identity", "Identity")),
		}
		t.Columns = append(t.Columns, c)
		r.columns[t.ID] = append(r.columns[t.ID], c.ID)
		fieldIDs[field.key()] = c.ID
	}
	keyCodes := map[string]bool{}
	for _, key := range e.group("Key_Group") {
		p := key.props()
		members := ordered(key.group("Key_Group_Member"), p.refList("Key_Group_Members_Order_Ref", "Index_Members_Order_Ref"), "Key_Group_Member_Order")
		terms := make([]schema.IndexTerm, 0, len(members))
		var ids []string
		for _, member := range members {
			p := member.props()
			column := fieldIDs[ref(p.value("Attribute_Ref", "Column_Ref"))]
			if column != "" {
				ids = append(ids, column)
				terms = append(terms, schema.IndexTerm{ColumnID: column, Descending: strings.EqualFold(p.value("Key_Group_Sort_Order"), "DESC")})
			}
		}
		if len(ids) == 0 || len(terms) != len(members) {
			r.warn("键 " + key.label() + " 缺少当前模型层的完整字段")
			continue
		}
		kind := strings.ToUpper(p.value("Key_Group_Type", "Type"))
		code := r.unique(keyCodes, first(p.value("Constraint_Name"), r.code(key)), key.label())
		unique := yes(p.value("Is_Unique")) || strings.HasPrefix(kind, "AK") || kind == "ALTERNATE_KEY" || kind == "UNIQUE"
		switch {
		case kind == "PK" || kind == "PRIMARY_KEY":
			t.PrimaryKey, t.PrimaryKeyName = ids, code
		case p.value("Relationship_Ref") != "" || strings.HasPrefix(kind, "IF"):
			continue
		case unique && (yes(p.value("Generate_As_Constraint")) || r.kind != "pdm" || strings.HasPrefix(kind, "AK")):
			t.Keys = append(t.Keys, schema.Key{ID: r.id(key), Code: code, ColumnIDs: ids})
		case r.kind == "pdm":
			t.Indexes = append(t.Indexes, schema.Index{ID: r.id(key), Code: code, Terms: terms, Unique: unique})
		}
	}
	return t
}

func (r *importer) relationship(e *element) {
	p := e.props()
	parent := r.ids[ref(p.value("Parent_Entity_Ref", "Parent_Table_Ref"))]
	child := r.ids[ref(p.value("Child_Entity_Ref", "Child_Table_Ref"))]
	if parent == "" || child == "" {
		r.warn("关系 " + e.label() + " 有未导入的端点")
		return
	}
	code := first(p.value("Constraint_Name"), r.code(e), "Relationship")
	if r.kind == "pdm" {
		entity := r.byID[child]
		for _, key := range entity.group("Key_Group") {
			if ref(key.props().value("Relationship_Ref")) == e.key() {
				code = first(key.props().value("Constraint_Name"), code)
				break
			}
		}
	}
	f := schema.Reference{ID: r.id(e), Code: code, Parent: parent, Child: child, Cardinality: cardinality(p.value("Cardinality"))}
	parentFields := map[string]bool{}
	for _, id := range r.columns[parent] {
		parentFields[id] = true
	}
	for _, id := range r.columns[child] {
		column := r.byID[id]
		if column == nil {
			continue
		}
		properties := column.props()
		if ref(properties.value("Parent_Relationship_Ref", "Relationship_Ref")) != e.key() {
			continue
		}
		origin := r.ids[ref(properties.value("Parent_Attribute_Ref", "Parent_Column_Ref"))]
		if parentFields[origin] {
			f.Pairs = append(f.Pairs, schema.Pair{Child: id, Parent: origin})
		}
	}
	if r.kind == "pdm" {
		if len(f.Pairs) == 0 {
			r.warn("关系 " + e.label() + " 缺少外键字段映射")
			return
		}
		f.OnDelete = r.action(e, "DELETE")
		f.OnUpdate = r.action(e, "UPDATE")
	}
	r.model.References = append(r.model.References, f)
}

func (r *importer) action(e *element, event string) string {
	p := e.props()
	key := event[:1] + strings.ToLower(event[1:])
	value := p.value("On_"+key, "Parent_"+key+"_Rule")
	if action, ok := map[string]string{
		"10000": "RESTRICT", "10001": "CASCADE", "10002": "SET NULL", "10003": "SET DEFAULT",
		"10004": "RESTRICT", "10005": "CASCADE", "10006": "SET NULL", "10007": "SET DEFAULT",
	}[value]; ok {
		return action
	}
	template := ref(p.value("Parent_" + key + "_Trigger_Template_Ref"))
	for _, t := range r.document.group("Trigger_Template") {
		if template != "" && t.key() == template {
			label := strings.ToUpper(t.label())
			if action, ok := strings.CutPrefix(label, "PARENT "+event+" "); ok {
				value = action
			}
			break
		}
	}
	text := strings.ToUpper(strings.Join(strings.Fields(strings.ReplaceAll(value, "_", " ")), " "))
	switch text {
	case "", "0":
		return ""
	case "CASCADE", "SET NULL", "SET DEFAULT", "NO ACTION", "RESTRICT":
		return text
	default:
		r.warn("关系 " + e.label() + " 的 ERwin 参照动作代码 " + value + " 需要在目标模型中确认")
		return ""
	}
}

func cardinality(value string) string {
	switch strings.ToLower(value) {
	case "one_or_more", "oneormore", "1..*", "1..n":
		return "1..n"
	case "zero_or_one", "zeroorone", "0..1":
		return "0..1"
	case "exactly_one", "one", "1", "1..1":
		return "1..1"
	default:
		return "0..n"
	}
}
