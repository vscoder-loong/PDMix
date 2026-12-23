package schema

import (
	"fmt"
	"slices"
	"strings"
)

type PartitionSpec struct {
	Code      string   `json:"code"`
	ColumnIDs []string `json:"columnIDs"`
	Lower     string   `json:"lower,omitempty"`
	Upper     string   `json:"upper,omitempty"`
}

type PhysicalDesign struct {
	Kind           string          `json:"kind"`
	TableID        string          `json:"tableID"`
	TargetID       string          `json:"targetID"`
	ReferenceID    string          `json:"referenceID"`
	DiscriminantID string          `json:"discriminantID,omitempty"`
	Code           string          `json:"code"`
	ColumnIDs      []string        `json:"columnIDs"`
	Partitions     []PartitionSpec `json:"partitions"`
}

type tableProjection struct {
	source string
	table  Table
	fields map[string]string
}

func (m *Model) applyDesign(edit Edit) error {
	if edit.Design == nil {
		return fmt.Errorf("请选择物理设计操作")
	}
	spec := *edit.Design
	source := m.Table(spec.TableID)
	if source == nil {
		return fmt.Errorf("请选择源表")
	}
	m.Traces = slices.Clone(m.Traces)
	if spec.Kind == "replicate" {
		if err := m.replicateFields(*source, spec.TargetID, spec.ColumnIDs); err != nil {
			return err
		}
		return m.checkDesignedObjects(map[string]bool{spec.TargetID: true})
	}

	refCount := len(m.References)
	var projections []tableProjection
	var err error
	switch spec.Kind {
	case "horizontal", "vertical":
		projections, err = m.partitionTable(*source, spec)
	case "collapse":
		projections, err = m.collapseTables(*source, spec)
	default:
		return fmt.Errorf("未知的物理设计操作 %q", spec.Kind)
	}
	if err != nil {
		return err
	}
	if spec.Kind == "horizontal" && spec.DiscriminantID != "" {
		if err := m.configureRowPartitions(*source, spec, projections); err != nil {
			return err
		}
	}
	targets := map[string]bool{}
	added := map[string]bool{}
	for _, t := range m.Tables {
		targets[strings.ToLower(t.Owner+"\x00"+t.Code)] = true
	}
	for _, view := range m.Views {
		targets[strings.ToLower(view.Owner+"\x00"+view.Code)] = true
	}
	for _, p := range projections {
		if added[p.table.ID] {
			continue
		}
		code := strings.ToLower(p.table.Owner + "\x00" + p.table.Code)
		if !identifier(p.table.Code) || targets[code] {
			return fmt.Errorf("目标表标识 %q 为空、重复或无效", p.table.Label())
		}
		targets[code] = true
		added[p.table.ID] = true
	}
	clear(added)
	for _, p := range projections {
		if added[p.table.ID] {
			continue
		}
		table := p.table
		table.Position = m.NextPosition()
		m.Tables = append(m.Tables, table)
		added[table.ID] = true
		m.addSymbol(edit.DiagramID, table.ID)
	}
	m.designLinks(spec.Kind, projections)
	if d := m.DiagramByID(edit.DiagramID); d != nil {
		m.addVisibleReferences(d)
	}
	for _, reference := range m.References[refCount:] {
		added[reference.ID] = true
	}
	m.recordDenormalization(spec.Kind, spec.DiscriminantID, projections)
	return m.checkDesignedObjects(added)
}

func (m Model) checkDesignedObjects(ids map[string]bool) error {
	for _, issue := range m.Validate() {
		if issue.Severity == "error" && ids[issue.ObjectID] {
			return fmt.Errorf("%s", issue.Message)
		}
	}
	return nil
}

func (m *Model) designLinks(kind string, projections []tableProjection) {
	code := map[string]string{"horizontal": "水平拆分", "vertical": "垂直拆分", "collapse": "表合并"}[kind]
	for _, p := range projections {
		m.designLink(p.source, p.table.ID, code)
		for old, id := range p.fields {
			m.designLink(old, id, code)
		}
	}
}

func (m *Model) recordDenormalization(kind, discriminant string, projections []tableProjection) {
	first := projections[0]
	class := map[string]string{"horizontal": "HorizontalPartitioning", "vertical": "VerticalPartitioning", "collapse": "TableCollapsing"}[kind]
	object := Object{ID: NewID(), Class: class, ParentID: first.table.PackageID, Collection: "Transformations",
		Attributes: map[string]string{"Name": first.table.Name, "Code": first.table.Code, "KeepOriginalTables": "1"},
		References: map[string][]ObjectReference{}}
	if kind == "collapse" {
		for _, p := range projections {
			object.References["Sources"] = append(object.References["Sources"], ObjectReference{Class: "Table", ID: p.source})
		}
		object.References["TargetTable"] = []ObjectReference{{Class: "Table", ID: first.table.ID}}
	} else {
		object.References["PartitionedTable"] = []ObjectReference{{Class: "Table", ID: first.source}}
		if discriminant != "" && kind == "horizontal" {
			object.References["DiscriminantColumns"] = []ObjectReference{{Class: "Column", ID: discriminant}}
		}
		for _, p := range projections {
			object.References["Partitions"] = append(object.References["Partitions"], ObjectReference{Class: "Table", ID: p.table.ID})
		}
	}
	m.PhysicalObjects = append(slices.Clone(m.PhysicalObjects), object)
}

func (m *Model) designLink(from, to, kind string) {
	m.Traces = append(m.Traces, TraceLink{ID: NewID(), From: ObjectLocation{m.DocumentID, from}, To: ObjectLocation{m.DocumentID, to}, Kind: kind})
}

func (m *Model) replicateFields(source Table, targetID string, ids []string) error {
	target := m.Table(targetID)
	if target == nil || target.ID == source.ID || len(ids) == 0 {
		return fmt.Errorf("请选择不同的目标表和要复制的源字段")
	}
	target.Columns = slices.Clone(target.Columns)
	codes := make(map[string]bool, len(target.Columns)+len(ids))
	for _, column := range target.Columns {
		codes[strings.ToLower(column.Code)] = true
	}
	for _, id := range ids {
		column := source.Column(id)
		if column == nil || codes[strings.ToLower(column.Code)] {
			return fmt.Errorf("源字段不存在或与目标表字段同名")
		}
		copy := *column
		copy.ID = NewID()
		copy.Identity, copy.SequenceID = false, ""
		target.Columns = append(target.Columns, copy)
		codes[strings.ToLower(copy.Code)] = true
		m.designLink(column.ID, copy.ID, "冗余列")
	}
	return nil
}

func projectTable(source Table, code string, include map[string]bool) tableProjection {
	table := Table{ID: NewID(), Code: code, Name: code, Owner: source.Owner, PackageID: source.PackageID,
		Comment: source.Comment, PhysicalOptions: source.PhysicalOptions}
	fields := make(map[string]string, len(source.Columns))
	for _, column := range source.Columns {
		if include != nil && !include[column.ID] {
			continue
		}
		columnID := column.ID
		column.ID = NewID()
		fields[columnID] = column.ID
		table.Columns = append(table.Columns, column)
	}
	table.PrimaryKey, _ = projectedColumns(source.PrimaryKey, fields)
	if source.PrimaryKeyName != "" && len(table.PrimaryKey) > 0 {
		table.PrimaryKeyName = code + "_pk"
	}
	keys := map[string]string{}
	if len(table.PrimaryKey) > 0 {
		keys["primary"] = "primary"
	}
	for _, key := range source.Keys {
		if ids, ok := projectedColumns(key.ColumnIDs, fields); ok {
			old := key.ID
			key.ID, key.Code, key.ColumnIDs = NewID(), code+"_"+key.Code, ids
			keys[old] = key.ID
			table.Keys = append(table.Keys, key)
		}
	}
	for _, index := range source.Indexes {
		if ids, ok := projectedColumns(IndexColumns(index), fields); ok {
			index.ID, index.Code, index.KeyID = NewID(), code+"_"+index.Code, keys[index.KeyID]
			index.Terms = slices.Clone(index.Terms)
			for i := range index.Terms {
				index.Terms[i].ColumnID = ids[i]
			}
			table.Indexes = append(table.Indexes, index)
		}
	}
	return tableProjection{source: source.ID, table: table, fields: fields}
}

func projectedColumns(ids []string, fields map[string]string) ([]string, bool) {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = fields[id]
		if out[i] == "" {
			return nil, false
		}
	}
	return out, true
}

func (m *Model) partitionTable(source Table, spec PhysicalDesign) ([]tableProjection, error) {
	if len(spec.Partitions) < 2 {
		return nil, fmt.Errorf("至少定义两个目标表")
	}
	if spec.DiscriminantID == "" && slices.ContainsFunc(spec.Partitions, func(part PartitionSpec) bool {
		return part.Lower != "" || part.Upper != ""
	}) {
		return nil, fmt.Errorf("配置整数范围时请选择分区字段")
	}
	if len(source.Columns) == 0 {
		return nil, fmt.Errorf("源表必须包含字段")
	}
	vertical := spec.Kind == "vertical"
	allocated := map[string]bool{}
	for _, id := range source.PrimaryKey {
		allocated[id] = true
	}
	if vertical && len(allocated) == 0 {
		return nil, fmt.Errorf("垂直拆分需要主键来连接各分表")
	}
	var projections []tableProjection
	for _, part := range spec.Partitions {
		var include map[string]bool
		if vertical {
			if len(part.ColumnIDs) == 0 {
				return nil, fmt.Errorf("目标表 %q 需要至少一个非主键字段", part.Code)
			}
			include = map[string]bool{}
			for _, id := range source.PrimaryKey {
				include[id] = true
			}
			for _, id := range part.ColumnIDs {
				if source.Column(id) == nil || allocated[id] {
					return nil, fmt.Errorf("请将每个非主键字段分配到一个目标表")
				}
				include[id], allocated[id] = true, true
			}
		}
		projections = append(projections, projectTable(source, strings.TrimSpace(part.Code), include))
	}
	if vertical && len(allocated) != len(source.Columns) {
		return nil, fmt.Errorf("仍有非主键字段需要分配")
	}
	before := len(m.References)
	for _, original := range m.References[:before] {
		if original.Child != source.ID {
			continue
		}
		projected := false
		for _, p := range projections {
			newRef, ok := projectOutgoing(original, p, p)
			if ok {
				m.References = append(m.References, newRef)
				projected = true
			}
		}
		if !projected {
			return nil, fmt.Errorf("外键 %q 的字段需要在同一个分表", original.Code)
		}
	}
	if vertical {
		root := projections[0].table
		for i := 1; i < len(projections); i++ {
			p := &projections[i].table
			ref := Reference{ID: NewID(), Code: p.Code + "_partition_fk", Parent: root.ID, Child: p.ID, PackageID: p.PackageID, Cardinality: "0..1"}
			for j, id := range p.PrimaryKey {
				column := p.Column(id)
				fixed := m.EffectiveColumn(*column)
				fixed.Identity, fixed.SequenceID, fixed.Default, fixed.DomainValuesFixed = false, "", "", true
				*column = fixed
				ref.Pairs = append(ref.Pairs, Pair{Child: id, Parent: root.PrimaryKey[j]})
			}
			m.References = append(m.References, ref)
		}
	}
	return projections, nil
}

func projectOutgoing(ref Reference, child, parent tableProjection) (Reference, bool) {
	pairs := make([]Pair, len(ref.Pairs))
	for i, pair := range ref.Pairs {
		pair.Child = child.fields[pair.Child]
		if ref.Parent == parent.source {
			pair.Parent = parent.fields[pair.Parent]
		}
		if pair.Child == "" || pair.Parent == "" {
			return Reference{}, false
		}
		pairs[i] = pair
	}
	if ref.Parent == parent.source {
		ref.Parent = parent.table.ID
	}
	ref.ID, ref.Code, ref.Child, ref.Pairs = NewID(), child.table.Code+"_"+ref.Code, child.table.ID, pairs
	return ref, true
}

func (m *Model) collapseTables(child Table, spec PhysicalDesign) ([]tableProjection, error) {
	var joinPairs []Pair
	parent := m.Table(spec.TargetID)
	if spec.ReferenceID != "" {
		i := slices.IndexFunc(m.References, func(ref Reference) bool { return ref.ID == spec.ReferenceID })
		if i < 0 || m.References[i].Child != child.ID {
			return nil, fmt.Errorf("请选择源表指向另一张表的外键")
		}
		join := m.References[i]
		parent = m.Table(join.Parent)
		joinPairs = join.Pairs
		if len(joinPairs) == 0 {
			return nil, fmt.Errorf("连接外键需要有效的字段映射")
		}
	}
	if parent == nil || parent.ID == child.ID {
		return nil, fmt.Errorf("请选择要合并的另一张表")
	}
	if len(joinPairs) == 0 {
		if len(child.PrimaryKey) == 0 || len(child.PrimaryKey) != len(parent.PrimaryKey) {
			return nil, fmt.Errorf("没有外键时，两张表需要相同的主键")
		}
		for i, key := range child.PrimaryKey {
			a, b := child.Column(key), parent.Column(parent.PrimaryKey[i])
			if a == nil || b == nil || !strings.EqualFold(a.Code, b.Code) || !strings.EqualFold(m.EffectiveColumn(*a).Type, m.EffectiveColumn(*b).Type) {
				return nil, fmt.Errorf("两张表的主键字段或类型不匹配")
			}
			joinPairs = append(joinPairs, Pair{Child: a.ID, Parent: b.ID})
		}
	}
	p := projectTable(child, strings.TrimSpace(spec.Code), nil)
	other := tableProjection{source: parent.ID, fields: map[string]string{}}
	codes := map[string]bool{}
	for _, column := range p.table.Columns {
		codes[strings.ToLower(column.Code)] = true
	}
	var parentKey []string
	optional := false
	for _, pair := range joinPairs {
		field := child.Column(pair.Child)
		if field == nil || parent.Column(pair.Parent) == nil {
			return nil, fmt.Errorf("两张表的连接字段已失效")
		}
		parentKey = append(parentKey, pair.Parent)
		other.fields[pair.Parent] = p.fields[pair.Child]
		if !m.EffectiveColumn(*field).Required && !slices.Contains(child.PrimaryKey, field.ID) {
			optional = true
		}
	}
	if !hasUniqueKey(*parent, parentKey) {
		return nil, fmt.Errorf("合并只能从唯一的父表行取得字段")
	}
	for _, original := range parent.Columns {
		if other.fields[original.ID] != "" {
			continue
		}
		column := m.EffectiveColumn(original)
		column.ID, column.Identity, column.SequenceID = NewID(), false, ""
		base := column.Code
		if codes[strings.ToLower(base)] {
			base = parent.Code + "_" + base
			column.Code = base
		}
		for i := 2; codes[strings.ToLower(column.Code)]; i++ {
			column.Code = fmt.Sprintf("%s_%d", base, i)
		}
		if optional {
			column.Required, column.Default, column.DomainValuesFixed = false, "", true
		}
		codes[strings.ToLower(column.Code)] = true
		other.fields[original.ID] = column.ID
		p.table.Columns = append(p.table.Columns, column)
	}
	other.table = p.table
	for _, original := range m.References {
		from := p
		var to tableProjection
		if original.ID == spec.ReferenceID {
			continue
		}
		if original.Child == parent.ID {
			from = other
			original.Code = parent.Code + "_" + original.Code
		} else if original.Child != child.ID {
			continue
		} else if original.Parent == child.ID {
			to = p
		}
		newRef, ok := projectOutgoing(original, from, to)
		if !ok {
			return nil, fmt.Errorf("无法映射外键 %q", original.Code)
		}
		m.References = append(m.References, newRef)
	}
	return []tableProjection{p, other}, nil
}
