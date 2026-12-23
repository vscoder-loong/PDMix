package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

type PropertyChange struct {
	Property string `json:"property"`
	Before   string `json:"before"`
	After    string `json:"after"`
}

type Change struct {
	ID         string           `json:"id"`
	ObjectID   string           `json:"objectID"`
	Kind       string           `json:"kind"`
	Code       string           `json:"code"`
	Operation  string           `json:"operation"`
	Collection string           `json:"collection,omitempty"`
	Properties []PropertyChange `json:"properties"`
}

// CompareOptions limits comparison to selected object kinds, collections, and
// properties. Empty lists keep the corresponding scope unfiltered.
type CompareOptions struct {
	Kinds       []string `json:"kinds,omitempty"`
	Collections []string `json:"collections,omitempty"`
	Properties  []string `json:"properties,omitempty"`
}

func (o CompareOptions) matches(kind, collection string) bool {
	contains := func(values []string, value string) bool {
		if len(values) == 0 {
			return true
		}
		for _, candidate := range values {
			if strings.EqualFold(strings.TrimSpace(candidate), strings.TrimSpace(value)) {
				return true
			}
		}
		return false
	}
	return contains(o.Kinds, kind) && contains(o.Collections, collection)
}

func (o CompareOptions) propertySelected(property string) bool {
	if len(o.Properties) == 0 {
		return true
	}
	for _, candidate := range o.Properties {
		candidate = strings.TrimSpace(candidate)
		if strings.EqualFold(candidate, property) || strings.HasPrefix(strings.ToLower(property), strings.ToLower(candidate)+".") {
			return true
		}
	}
	return false
}

func (o CompareOptions) filter(change Change) (Change, bool) {
	if !o.matches(change.Kind, change.Collection) {
		return Change{}, false
	}
	if len(o.Properties) == 0 {
		return change, true
	}
	filtered := make([]PropertyChange, 0, len(change.Properties))
	for _, property := range change.Properties {
		if o.propertySelected(property.Property) {
			filtered = append(filtered, property)
		}
	}
	change.Properties = filtered
	if len(filtered) == 0 && change.Operation == "update" {
		return Change{}, false
	}
	if len(filtered) == 0 && (change.Operation == "add" || change.Operation == "delete") {
		return Change{}, false
	}
	return change, true
}

type objectIdentity struct {
	id, code, origin string
}

func identity(m Model, key, id, code string) objectIdentity {
	return objectIdentity{id, m.identifierKey(code), m.Source.ObjectIDs[key+id]}
}

func objectIdentities[T any](objects []T, get func(T) objectIdentity) []objectIdentity {
	result := make([]objectIdentity, 0, len(objects))
	for _, object := range objects {
		result = append(result, get(object))
	}
	return result
}

type alignment struct {
	sameDocument bool
	reserved     map[string]bool
	ids          map[string]string
}

func (a alignment) align(current, incoming []objectIdentity) {
	byOrigin, byCode, byID := map[string]string{}, map[string]string{}, map[string]string{}
	seenIncoming := map[string]int{}
	for _, object := range current {
		byID[object.id] = object.id
		if object.origin != "" {
			insertUnique(byOrigin, object.origin, object.id)
		}
		if object.code != "" {
			insertUnique(byCode, object.code, object.id)
		}
	}
	for _, object := range incoming {
		seenIncoming[object.code]++
	}
	used := map[string]bool{}
	for _, object := range incoming {
		id := byOrigin[object.origin]
		if id == "" && a.sameDocument {
			id = byID[object.id]
		}
		if id != "" && !used[id] {
			a.ids[object.id], used[id] = id, true
		}
	}
	for _, object := range incoming {
		if a.ids[object.id] != "" {
			continue
		}
		id := byCode[object.code]
		if id != "" && !used[id] && seenIncoming[object.code] == 1 {
			a.ids[object.id], used[id] = id, true
			continue
		}
		id = object.id
		for n := 2; a.reserved[id]; n++ {
			id = fmt.Sprintf("%s~%d", object.id, n)
		}
		a.reserved[id], a.ids[object.id] = true, id
	}
}

func insertUnique(index map[string]string, key, id string) {
	if _, exists := index[key]; exists {
		index[key] = ""
	} else {
		index[key] = id
	}
}

func alignObjects[T any](a alignment, current, incoming []T, identify func(T) (string, string), before, after Model, prefix string) {
	a.align(objectIdentities(current, func(o T) objectIdentity {
		id, code := identify(o)
		return identity(before, prefix, id, code)
	}), objectIdentities(incoming, func(o T) objectIdentity {
		id, code := identify(o)
		return identity(after, prefix, id, code)
	}))
}

func (m Model) clone() (Model, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return Model{}, err
	}
	return Decode(b)
}

func (m Model) DiagramPackagePath(id string) string {
	var codes []string
	for depth := 0; id != "" && depth < 24; depth++ {
		i := slices.IndexFunc(m.Packages, func(p Package) bool { return p.ID == id })
		if i == -1 {
			break
		}
		p := m.Packages[i]
		codes = append(codes, p.Code)
		id = p.ParentID
	}
	slices.Reverse(codes)
	return strings.Join(codes, "/")
}

// AlignPhysical matches shared identities first and qualified object codes for
// independently imported models. It returns a copy with links remapped.
func AlignPhysical(current, incoming Model) (Model, error) {
	if current.Graph != nil || incoming.Graph != nil {
		return Model{}, fmt.Errorf("请选择两个物理数据模型")
	}
	if err := current.CheckShape(); err != nil {
		return Model{}, err
	}
	next, err := incoming.clone()
	if err != nil {
		return Model{}, err
	}
	a := alignment{sameDocument: current.DocumentID != "" && current.DocumentID == incoming.DocumentID,
		reserved: map[string]bool{}, ids: map[string]string{}}
	for _, rec := range physicalRecords(current) {
		a.reserved[rec.id] = true
	}
	for _, t := range current.Tables {
		for _, c := range t.Columns {
			a.reserved[c.ID] = true
		}
		for _, i := range t.Indexes {
			a.reserved[i.ID] = true
		}
		for _, k := range t.Keys {
			a.reserved[k.ID] = true
		}
	}
	for _, v := range current.Views {
		for _, c := range v.Columns {
			a.reserved[c.ID] = true
		}
	}
	packages := func(m Model) []objectIdentity {
		return objectIdentities(m.Packages, func(p Package) objectIdentity {
			return identity(m, "package:", p.ID, m.DiagramPackagePath(p.ID))
		})
	}
	a.align(packages(current), packages(next))
	domains := func(m Model) []objectIdentity {
		return objectIdentities(m.Domains, func(d Domain) objectIdentity {
			return identity(m, "domain:", d.ID, m.DiagramPackagePath(d.PackageID)+"\x00"+d.Code)
		})
	}
	a.align(domains(current), domains(next))
	alignObjects(a, current.Tables, next.Tables, func(t Table) (string, string) { return t.ID, t.Label() }, current, next, "t:")
	alignObjects(a, current.Views, next.Views, func(v View) (string, string) { return v.ID, v.Label() }, current, next, "view:")
	diagrams := func(m Model) []objectIdentity {
		return objectIdentities(m.DiagramList(), func(d Diagram) objectIdentity {
			if len(m.Diagrams) == 0 {
				return objectIdentity{d.ID, strings.ToLower(d.Code), m.Source.ObjectIDs["diagram"]}
			}
			return identity(m, "diagram:", d.ID, m.DiagramPackagePath(d.PackageID)+"\x00"+d.Code)
		})
	}
	a.align(diagrams(current), diagrams(next))
	mapRef := func(m Model, incoming bool) []objectIdentity {
		return objectIdentities(m.References, func(r Reference) objectIdentity {
			child, parent := r.Child, r.Parent
			if incoming {
				child, parent = a.ids[child], a.ids[parent]
			}
			return identity(m, "r:", r.ID, child+"\x00"+parent+"\x00"+r.Code)
		})
	}
	a.align(mapRef(current, false), mapRef(next, true))
	columnName := func(c Column) (string, string) { return c.ID, c.Code }
	for _, t := range next.Tables {
		before := Table{}
		if table := current.Table(a.ids[t.ID]); table != nil {
			before = *table
		}
		alignObjects(a, before.Columns, t.Columns, columnName, current, next, "c:")
		alignObjects(a, before.Indexes, t.Indexes, func(i Index) (string, string) { return i.ID, i.Code }, current, next, "i:")
		alignObjects(a, before.Keys, t.Keys, func(k Key) (string, string) { return k.ID, k.Code }, current, next, "key:")
	}
	for _, v := range next.Views {
		var before []Column
		if previous := current.View(a.ids[v.ID]); previous != nil {
			before = previous.Columns
		}
		alignObjects(a, before, v.Columns, columnName, current, next, "c:")
	}
	advanced := func(m Model) []objectIdentity {
		parents := make(map[string]string, len(m.Tables)+len(m.Views)+len(m.Packages)+len(m.PhysicalObjects))
		for _, t := range m.Tables {
			parents[t.ID] = "table:" + t.Label()
		}
		for _, v := range m.Views {
			parents[v.ID] = "view:" + v.Label()
		}
		for _, p := range m.Packages {
			parents[p.ID] = "package:" + m.DiagramPackagePath(p.ID)
		}
		objects := make(map[string]Object, len(m.PhysicalObjects))
		for _, o := range m.PhysicalObjects {
			objects[o.ID] = o
		}
		return objectIdentities(m.PhysicalObjects, func(o Object) objectIdentity {
			path := []string{o.Collection, o.Class, o.Code()}
			for id, depth := o.ParentID, 0; id != "" && depth <= 32; depth++ {
				parent, found := objects[id]
				if !found {
					path = append(path, parents[id])
					break
				}
				path = append(path, parent.Collection, parent.Class, parent.Code())
				id = parent.ParentID
			}
			return objectIdentity{o.ID, strings.ToLower(strings.Join(path, "\x00")), o.Attributes["ObjectID"]}
		})
	}
	a.align(advanced(current), advanced(next))
	next.ensureDiagrams()
	a.remap(&next)
	return next, next.CheckShape()
}

func (a alignment) remap(m *Model) {
	ids := a.ids
	rewrite := func(values []string) {
		for i, id := range values {
			if target := ids[id]; target != "" {
				values[i] = target
			}
		}
	}
	for i := range m.Packages {
		p := &m.Packages[i]
		p.ID, p.ParentID = ids[p.ID], ids[p.ParentID]
	}
	for i := range m.Domains {
		d := &m.Domains[i]
		d.ID, d.PackageID = ids[d.ID], ids[d.PackageID]
	}
	for i := range m.Tables {
		t := &m.Tables[i]
		t.ID, t.PackageID = ids[t.ID], ids[t.PackageID]
		if p := t.RowPartition; p != nil {
			if id := ids[p.SourceTableID]; id != "" {
				p.SourceTableID = id
			}
			if id := ids[p.DiscriminantID]; id != "" {
				p.DiscriminantID = id
			}
			for j := range p.Columns {
				pair := &p.Columns[j]
				if id := ids[pair.Parent]; id != "" {
					pair.Parent = id
				}
				if id := ids[pair.Child]; id != "" {
					pair.Child = id
				}
			}
		}
		rewrite(t.PrimaryKey)
		for j := range t.Columns {
			c := &t.Columns[j]
			c.ID, c.DomainID = ids[c.ID], ids[c.DomainID]
			if id := ids[c.SequenceID]; id != "" {
				c.SequenceID = id
			}
		}
		for j := range t.Indexes {
			index := &t.Indexes[j]
			index.ID = ids[index.ID]
			if index.KeyID != "primary" {
				index.KeyID = ids[index.KeyID]
			}
			for n := range index.Terms {
				term := &index.Terms[n]
				term.ColumnID = ids[term.ColumnID]
			}
		}
		for j := range t.Keys {
			t.Keys[j].ID = ids[t.Keys[j].ID]
			rewrite(t.Keys[j].ColumnIDs)
		}
	}
	for i := range m.Views {
		v := &m.Views[i]
		v.ID, v.PackageID = ids[v.ID], ids[v.PackageID]
		rewrite(v.Dependencies)
		for j := range v.Columns {
			v.Columns[j].ID = ids[v.Columns[j].ID]
		}
	}
	for i := range m.References {
		r := &m.References[i]
		r.ID, r.Child, r.Parent, r.PackageID = ids[r.ID], ids[r.Child], ids[r.Parent], ids[r.PackageID]
		for j := range r.Pairs {
			p := &r.Pairs[j]
			p.Child, p.Parent = ids[p.Child], ids[p.Parent]
		}
	}
	for i := range m.Diagrams {
		d := &m.Diagrams[i]
		d.ID, d.PackageID = ids[d.ID], ids[d.PackageID]
		rewrite(d.ReferenceIDs)
		for j := range d.Symbols {
			d.Symbols[j].ObjectID = ids[d.Symbols[j].ObjectID]
		}
	}
	for i := range m.PhysicalObjects {
		o := &m.PhysicalObjects[i]
		o.ID, o.ParentID = ids[o.ID], ids[o.ParentID]
		for _, links := range o.References {
			for j := range links {
				if id := ids[links[j].ID]; id != "" {
					links[j].ID = id
				}
			}
		}
	}
	m.DefaultDiagramID = ids[m.DefaultDiagramID]
	for i := range m.Generation {
		if id := ids[m.Generation[i].TargetObject]; id != "" {
			m.Generation[i].TargetObject = id
		}
	}
	objectIDs := make(map[string]string, len(m.Source.ObjectIDs))
	for key, value := range m.Source.ObjectIDs {
		prefix, id, found := strings.Cut(key, ":")
		if found && ids[id] != "" {
			key = prefix + ":" + ids[id]
		} else if key == "diagram" && ids["main-diagram"] != "" {
			key = "diagram:" + ids["main-diagram"]
		}
		objectIDs[key] = value
	}
	m.Source.ObjectIDs = objectIDs
	m.syncDefaultDiagram()
}

type physicalRecord struct {
	kind, id, code string
	value          any
}

func (r physicalRecord) key() string { return r.kind + ":" + r.id }

func physicalRecords(m Model) []physicalRecord {
	result := make([]physicalRecord, 0, len(m.Tables)+len(m.Views)+len(m.Domains)+len(m.References)+len(m.Packages)+len(m.Diagrams))
	for _, p := range m.Packages {
		result = append(result, physicalRecord{"package", p.ID, p.Code, p})
	}
	for _, d := range m.Domains {
		result = append(result, physicalRecord{"domain", d.ID, d.Code, d})
	}
	for _, t := range m.Tables {
		t.Position = Point{}
		result = append(result, physicalRecord{"table", t.ID, t.Label(), t})
	}
	for _, v := range m.Views {
		result = append(result, physicalRecord{"view", v.ID, v.Label(), v})
	}
	for _, r := range m.References {
		result = append(result, physicalRecord{"reference", r.ID, r.Code, r})
	}
	for _, d := range m.DiagramList() {
		result = append(result, physicalRecord{"diagram", d.ID, d.Name, d})
	}
	for _, o := range m.PhysicalObjects {
		o.Attributes = maps.Clone(o.Attributes)
		for _, name := range []string{"ObjectID", "CreationDate", "ModificationDate", "Creator", "Modifier", "History"} {
			delete(o.Attributes, name)
		}
		result = append(result, physicalRecord{"advanced", o.ID, o.Code(), o})
	}
	return result
}

func ComparePhysical(current, incoming Model) ([]Change, error) {
	return ComparePhysicalWithOptions(current, incoming, CompareOptions{})
}

func ComparePhysicalWithOptions(current, incoming Model, options CompareOptions) ([]Change, error) {
	next, err := AlignPhysical(current, incoming)
	if err != nil {
		return nil, err
	}
	return compareAlignedWithOptions(current, next, options), nil
}

func compareAligned(current, incoming Model) []Change {
	return compareAlignedWithOptions(current, incoming, CompareOptions{})
}

func compareAlignedWithOptions(current, incoming Model, options CompareOptions) []Change {
	left, right := map[string]physicalRecord{}, map[string]physicalRecord{}
	changes := []Change{}
	for _, r := range physicalRecords(current) {
		left[r.key()] = r
	}
	for _, r := range physicalRecords(incoming) {
		right[r.key()] = r
		before, exists := left[r.key()]
		op := "update"
		if !exists {
			op = "add"
		}
		diffs := compareProperties(before.value, r.value)
		if len(diffs) > 0 || !exists {
			change, ok := options.filter(Change{ID: r.key(), ObjectID: r.id, Kind: r.kind, Code: r.code,
				Operation: op, Collection: r.kind, Properties: diffs})
			if ok {
				changes = append(changes, change)
			}
		}
	}
	for _, r := range physicalRecords(current) {
		if _, exists := right[r.key()]; !exists {
			change, ok := options.filter(Change{ID: r.key(), ObjectID: r.id, Kind: r.kind, Code: r.code,
				Operation: "delete", Collection: r.kind, Properties: compareProperties(r.value, nil)})
			if ok {
				changes = append(changes, change)
			}
		}
	}
	beforeTarget, afterTarget := physicalCompareTarget(current), physicalCompareTarget(incoming)
	if !samePhysicalTarget(current, incoming) {
		change, ok := options.filter(Change{ID: "model:target", ObjectID: current.DocumentID, Kind: "Model", Code: current.Name,
			Operation: "update", Properties: []PropertyChange{{Property: "Target", Before: beforeTarget, After: afterTarget}}})
		if ok {
			changes = append(changes, change)
		}
	}
	return changes
}

func physicalCompareTarget(model Model) string {
	code := strings.TrimSpace(model.Source.DBMSCode)
	id := strings.TrimSpace(model.Source.DBMSID)
	if code != "" && id != "" {
		return code + " (" + id + ")"
	}
	for _, target := range []string{code, model.Dialect, id} {
		if strings.TrimSpace(target) != "" {
			return strings.TrimSpace(target)
		}
	}
	return ""
}

func compareProperties(before, after any) []PropertyChange {
	properties := func(data any) map[string]json.RawMessage {
		b, _ := json.Marshal(data)
		values := map[string]json.RawMessage{}
		_ = json.Unmarshal(b, &values)
		return values
	}
	left, right := properties(before), properties(after)
	delete(left, "id")
	delete(right, "id")
	seen := make(map[string]bool, len(left)+len(right))
	for key := range left {
		seen[key] = true
	}
	for key := range right {
		seen[key] = true
	}
	var differences []PropertyChange
	display := func(b json.RawMessage) string {
		var s string
		if len(b) > 0 && b[0] == '"' && json.Unmarshal(b, &s) == nil {
			return s
		}
		return string(b)
	}
	for _, key := range slices.Sorted(maps.Keys(seen)) {
		if !bytes.Equal(left[key], right[key]) {
			differences = append(differences, PropertyChange{key, display(left[key]), display(right[key])})
		}
	}
	return differences
}

func mergeRows[T any](current, incoming []T, id func(T) string, kind string, selected map[string]string) []T {
	values := make(map[string]T, len(incoming))
	for _, row := range incoming {
		values[id(row)] = row
	}
	result := make([]T, 0, len(current))
	for _, row := range current {
		key := id(row)
		switch selected[kind+":"+key] {
		case "delete":
			continue
		case "update":
			row = values[key]
		}
		result = append(result, row)
	}
	for _, row := range incoming {
		if selected[kind+":"+id(row)] == "add" {
			result = append(result, row)
		}
	}
	return result
}

func MergePhysical(current, incoming Model, changeIDs []string) (Model, error) {
	if err := requireSameMergeTarget(current, incoming); err != nil {
		return Model{}, err
	}
	next, err := AlignPhysical(current, incoming)
	if err != nil {
		return Model{}, err
	}
	merged, err := current.clone()
	if err != nil {
		return Model{}, err
	}
	merged.ensureDiagrams()
	available := map[string]string{}
	for _, change := range compareAligned(merged, next) {
		available[change.ID] = change.Operation
	}
	selected := map[string]string{}
	for _, id := range changeIDs {
		if available[id] == "" {
			return Model{}, fmt.Errorf("模型已变更，找不到差异 %q", id)
		}
		selected[id] = available[id]
	}
	merged.Packages = mergeRows(merged.Packages, next.Packages, func(p Package) string { return p.ID }, "package", selected)
	merged.Domains = mergeRows(merged.Domains, next.Domains, func(d Domain) string { return d.ID }, "domain", selected)
	merged.Tables = mergeRows(merged.Tables, next.Tables, func(t Table) string { return t.ID }, "table", selected)
	merged.Views = mergeRows(merged.Views, next.Views, func(v View) string { return v.ID }, "view", selected)
	merged.References = mergeRows(merged.References, next.References, func(r Reference) string { return r.ID }, "reference", selected)
	merged.Diagrams = mergeRows(merged.Diagrams, next.Diagrams, func(d Diagram) string { return d.ID }, "diagram", selected)
	merged.PhysicalObjects = mergeRows(merged.PhysicalObjects, next.PhysicalObjects, func(o Object) string { return o.ID }, "advanced", selected)
	for i := range merged.Diagrams {
		d := &merged.Diagrams[i]
		for _, t := range merged.Tables {
			if selected["table:"+t.ID] == "add" && (d.ID == merged.DefaultDiagramID && selected["diagram:"+d.ID] == "") {
				d.show(t.ID)
			}
		}
		for _, v := range merged.Views {
			if selected["view:"+v.ID] == "add" && (d.ID == merged.DefaultDiagramID && selected["diagram:"+d.ID] == "") {
				d.show(v.ID)
			}
		}
		if selected["diagram:"+d.ID] == "" {
			merged.addVisibleReferences(d)
		}
	}
	if len(merged.Diagrams) == 0 {
		merged.DefaultDiagramID = ""
		merged.ensureDiagrams()
	} else if merged.DiagramByID("") == nil {
		merged.DefaultDiagramID = merged.Diagrams[0].ID
	}
	merged.pruneSymbols()
	merged.syncDefaultDiagram()
	if err := merged.CheckShape(); err != nil {
		return Model{}, err
	}
	for _, issue := range merged.Validate() {
		if issue.Severity == "error" {
			return Model{}, fmt.Errorf("合并后的模型需要补齐关联变更：%s", issue.Message)
		}
	}
	merged.Generation = mergeGeneratedMappings(current.Generation, next.Generation, merged)
	return merged, nil
}
