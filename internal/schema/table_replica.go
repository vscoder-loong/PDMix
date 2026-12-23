package schema

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

type TableReplica struct {
	SourceModelID string `json:"sourceModelID"`
	SourceTableID string `json:"sourceTableID"`
	Namespace     string `json:"namespace"`
	Baseline      Table  `json:"baseline"`
}

type TableReuseOptions struct {
	Operation string         `json:"operation"`
	Source    ObjectLocation `json:"source"`
	SourceURL string         `json:"sourceURL"`
	ID        string         `json:"id"`
	Code      string         `json:"code"`
	PackageID string         `json:"packageID"`
	DiagramID string         `json:"diagramID"`
}

type TableReuseItem struct {
	ID         string         `json:"id"`
	Kind       string         `json:"kind"`
	Name       string         `json:"name"`
	Code       string         `json:"code"`
	Status     string         `json:"status,omitempty"`
	SourceName string         `json:"sourceName"`
	SourceURL  string         `json:"sourceURL,omitempty"`
	Source     ObjectLocation `json:"source"`
}

func (m Model) TableReuseItems(models []Model) []TableReuseItem {
	var items []TableReuseItem
	targets := m.shortcutTargetModels()
	for _, o := range m.PhysicalObjects {
		if !o.IsTableShortcut() {
			continue
		}
		target := targets[o.ID]
		modelID := target.Attributes["TargetModelID"]
		if modelID == "" {
			modelID = m.PowerDesignerID("model")
		}
		item := TableReuseItem{ID: o.ID, Kind: "shortcut", Name: o.Name(), Code: o.Code(),
			SourceName: target.Name(), SourceURL: target.Attributes["TargetModelURL"]}
		if source, table := findReuseSource(models, modelID, o.Attributes["TargetID"]); table != nil {
			item.Name, item.Code, item.SourceName = table.Name, table.Code, source.Name
			item.Source = ObjectLocation{source.DocumentID, table.ID}
			if item.Name == o.Attributes["Name"] && item.Code == o.Attributes["Code"] {
				item.Status = "已同步"
			} else {
				item.Status = "有更新"
			}
		} else {
			item.Status = "源表未打开"
		}
		items = append(items, item)
	}
	for _, t := range m.Tables {
		if t.Replica == nil {
			continue
		}
		r := t.Replica
		item := TableReuseItem{ID: t.ID, Kind: "replica", Name: t.Name, Code: t.Code}
		if source, table := findReuseSource(models, r.SourceModelID, r.SourceTableID); table != nil {
			item.SourceName, item.Source = source.Name, ObjectLocation{source.DocumentID, table.ID}
			fresh := replicaSnapshot(*source, *table, t.ID, t.Code, r.Namespace)
			if reflect.DeepEqual(r.Baseline, fresh) {
				item.Status = "已同步"
			} else {
				item.Status = "有更新"
			}
		} else {
			item.Status = "源表未打开"
		}
		items = append(items, item)
	}
	return items
}

func (m Model) ReuseTable(models []Model, options TableReuseOptions) (Model, error) {
	if m.Graph != nil {
		return m, fmt.Errorf("请选择接收快捷方式或副本的物理模型")
	}
	var source *Model
	var table *Table
	var replica TableReplica
	var destination Table
	if options.Operation == "sync" {
		current := m.Table(options.ID)
		if current == nil || current.Replica == nil {
			return m, fmt.Errorf("请选择可同步的表副本")
		}
		replica = *current.Replica
		source, table = findReuseSource(models, replica.SourceModelID, replica.SourceTableID)
		if table == nil {
			return m, fmt.Errorf("打开副本的源模型后即可同步")
		}
		destination = *current
	} else {
		i := slices.IndexFunc(models, func(model Model) bool { return model.DocumentID == options.Source.DocumentID })
		if i < 0 || models[i].Graph != nil {
			return m, fmt.Errorf("请选择已打开的物理源模型")
		}
		source = &models[i]
		table = source.Table(options.Source.ObjectID)
		if table == nil {
			return m, fmt.Errorf("请选择源模型中的表")
		}
		switch options.Operation {
		case "shortcut":
			if source.DocumentID == m.DocumentID && table.PackageID == options.PackageID {
				return m, fmt.Errorf("请为内部快捷方式选择不同于源表的包")
			}
			return m.addTableShortcut(*source, *table, options.PackageID, options.DiagramID, options.SourceURL)
		case "replica":
			if table.Replica != nil {
				return m, fmt.Errorf("请选择副本所引用的原始表")
			}
			code := strings.TrimSpace(options.Code)
			if !identifier(code) {
				return m, fmt.Errorf("请输入副本的表标识")
			}
			destination.ID, destination.Code, destination.PackageID = NewID(), code, options.PackageID
			replica.SourceModelID = source.PowerDesignerID("model")
			replica.SourceTableID = source.PowerDesignerID("t:" + table.ID)
			replica.Namespace = destination.ID
		default:
			return m, fmt.Errorf("未知的表复用操作 %q", options.Operation)
		}
	}
	if m.Dialect != source.Dialect {
		return m, fmt.Errorf("表副本要求源模型与当前模型使用同一种数据库方言")
	}
	fresh := replicaSnapshot(*source, *table, destination.ID, destination.Code, replica.Namespace)
	if options.Operation == "sync" {
		destination = mergeReplicaTable(replica.Baseline, destination, fresh)
	} else {
		fresh.PackageID = destination.PackageID
		destination = fresh
	}
	replica.Baseline = fresh
	destination.Replica = &replica
	next := m
	if err := next.Apply(Edit{Operation: "table", Table: &destination, DiagramID: options.DiagramID}); err != nil {
		return m, err
	}
	affected := map[string]bool{destination.ID: true}
	for _, r := range next.References {
		if r.Parent == destination.ID || r.Child == destination.ID {
			affected[r.ID] = true
		}
	}
	if err := next.checkDesignedObjects(affected); err != nil {
		return m, err
	}
	return next, nil
}

func replicaSnapshot(source Model, table Table, id, code, namespace string) Table {
	identity := Model{DocumentID: namespace}
	localID := func(typeKey, object string) string {
		return identity.PowerDesignerID(typeKey + strings.ToUpper(source.PowerDesignerID(typeKey+object)))
	}
	next := Table{ID: id, Code: code, Name: table.Name, Owner: table.Owner, Comment: table.Comment,
		PhysicalOptions: table.PhysicalOptions, SQLModifier: table.SQLModifier, PrimaryKeyClustering: table.PrimaryKeyClustering,
		Columns: []Column{}, PrimaryKey: []string{}, Indexes: []Index{}}
	columns := map[string]string{}
	for _, column := range table.Columns {
		c := source.EffectiveColumn(column)
		c.ID = localID("c:", column.ID)
		c.DomainID, c.SequenceID, c.Statistics = "", "", nil
		c.DomainValuesFixed = false
		columns[column.ID] = c.ID
		next.Columns = append(next.Columns, c)
	}
	if key, ok := projectedColumns(table.PrimaryKey, columns); ok {
		next.PrimaryKey = key
	}
	if len(next.PrimaryKey) > 0 && table.PrimaryKeyName != "" {
		next.PrimaryKeyName = code + "_pk"
	}
	keys := map[string]string{"primary": "primary"}
	for _, key := range table.Keys {
		if ids, ok := projectedColumns(key.ColumnIDs, columns); ok {
			old := key.ID
			key.ID, key.Code, key.ColumnIDs = localID("key:", old), code+"_"+key.Code, ids
			next.Keys = append(next.Keys, key)
			keys[old] = key.ID
		}
	}
	for _, index := range table.Indexes {
		if ids, ok := projectedColumns(IndexColumns(index), columns); ok {
			index.ID, index.Code, index.KeyID = localID("i:", index.ID), code+"_"+index.Code, keys[index.KeyID]
			index.Terms = slices.Clone(index.Terms)
			for i := range index.Terms {
				index.Terms[i].ColumnID = ids[i]
			}
			next.Indexes = append(next.Indexes, index)
		}
	}
	return next
}

func mergeReplicaTable(base, local, source Table) Table {
	next := local
	next.Name = inherit(base.Name, local.Name, source.Name)
	next.Owner = inherit(base.Owner, local.Owner, source.Owner)
	next.Comment = inherit(base.Comment, local.Comment, source.Comment)
	next.PhysicalOptions = inherit(base.PhysicalOptions, local.PhysicalOptions, source.PhysicalOptions)
	next.SQLModifier = inherit(base.SQLModifier, local.SQLModifier, source.SQLModifier)
	next.Columns = make([]Column, 0, len(source.Columns))
	localColumns, original := map[string]Column{}, map[string]Column{}
	for _, column := range local.Columns {
		localColumns[column.ID] = column
	}
	for _, column := range base.Columns {
		original[column.ID] = column
	}
	incoming := map[string]bool{}
	for _, c := range source.Columns {
		incoming[c.ID] = true
		if before, existed := original[c.ID]; existed {
			current, kept := localColumns[c.ID]
			if !kept {
				continue
			}
			c.Name = inherit(before.Name, current.Name, c.Name)
			c.Code = inherit(before.Code, current.Code, c.Code)
			c.Type = inherit(before.Type, current.Type, c.Type)
			c.Comment = inherit(before.Comment, current.Comment, c.Comment)
			c.Default = inherit(before.Default, current.Default, c.Default)
			c.DefaultOnNull = inherit(before.DefaultOnNull, current.DefaultOnNull, c.DefaultOnNull)
			c.Required = inherit(before.Required, current.Required, c.Required)
			c.Identity = inherit(before.Identity, current.Identity, c.Identity)
			c.IdentityClause = inherit(before.IdentityClause, current.IdentityClause, c.IdentityClause)
			c.DomainID, c.SequenceID = current.DomainID, current.SequenceID
			c.DomainValuesFixed, c.Statistics = current.DomainValuesFixed, current.Statistics
		}
		next.Columns = append(next.Columns, c)
	}
	for _, c := range local.Columns {
		if !incoming[c.ID] && c != original[c.ID] {
			next.Columns = append(next.Columns, c)
		}
	}
	if slices.Equal(base.PrimaryKey, local.PrimaryKey) {
		next.PrimaryKey = source.PrimaryKey
	}
	next.PrimaryKeyName = inherit(base.PrimaryKeyName, local.PrimaryKeyName, source.PrimaryKeyName)
	next.PrimaryKeyClustering = inherit(base.PrimaryKeyClustering, local.PrimaryKeyClustering, source.PrimaryKeyClustering)
	if reflect.DeepEqual(base.Keys, local.Keys) {
		next.Keys = source.Keys
	}
	if slices.EqualFunc(base.Indexes, local.Indexes, func(a, b Index) bool { return reflect.DeepEqual(a, b) }) {
		next.Indexes = source.Indexes
	}
	return next
}

func inherit[T comparable](base, local, source T) T {
	if local == base {
		return source
	}
	return local
}
