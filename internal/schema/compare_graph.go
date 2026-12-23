package schema

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

const graphObject = "graphObject"

func CompareModels(current, incoming Model) ([]Change, error) {
	return CompareModelsWithOptions(current, incoming, CompareOptions{})
}

func CompareModelsWithOptions(current, incoming Model, options CompareOptions) ([]Change, error) {
	if current.Graph == nil && incoming.Graph == nil {
		return ComparePhysicalWithOptions(current, incoming, options)
	}
	next, _, err := alignGraph(current, incoming)
	if err != nil {
		return nil, err
	}
	return graphChangesWithOptions(*current.Graph, next, options), nil
}

func MergeModels(current, incoming Model, ids []string) (Model, error) {
	if current.Graph == nil && incoming.Graph == nil {
		return MergePhysical(current, incoming, ids)
	}
	next, alignmentIDs, err := alignGraph(current, incoming)
	if err != nil {
		return Model{}, err
	}
	if err := requireSameMergeTarget(current, incoming); err != nil {
		return Model{}, err
	}
	incoming.Generation = remapGeneratedTargets(incoming.Generation, alignmentIDs)
	changes := map[string]string{}
	for _, change := range graphChanges(*current.Graph, next) {
		changes[change.ID] = change.Operation
	}
	selected := map[string]string{}
	for _, id := range ids {
		if changes[id] == "" {
			return Model{}, fmt.Errorf("模型已变更，找不到差异 %q", id)
		}
		selected[id] = changes[id]
	}
	merged, err := current.clone()
	if err != nil {
		return Model{}, err
	}
	oldIDs := map[string]bool{}
	for _, o := range current.Graph.Objects {
		oldIDs[o.ID] = true
	}
	for _, o := range next.Objects {
		oldIDs[o.ID] = true
	}
	merged.Graph.Objects = mergeRows(merged.Graph.Objects, next.Objects, func(o Object) string { return o.ID }, graphObject, selected)
	if err := merged.CheckShape(); err != nil {
		return Model{}, fmt.Errorf("请选中所需的父级和关联差异：%w", err)
	}
	remaining := map[string]bool{}
	for _, o := range merged.Graph.Objects {
		remaining[o.ID] = true
	}
	for _, o := range merged.Graph.Objects {
		for role, refs := range o.References {
			for _, ref := range refs {
				if oldIDs[ref.ID] && !remaining[ref.ID] {
					return Model{}, fmt.Errorf("请补齐对象 %s 的 %s 引用变更", o.Name(), role)
				}
			}
		}
	}
	for _, issue := range merged.Validate() {
		if issue.Severity == "error" {
			return Model{}, fmt.Errorf("合并后的模型需要补齐关联变更：%s", issue.Message)
		}
	}
	merged.Name = merged.Graph.Object(merged.Graph.RootID).Name()
	merged.Generation = mergeGeneratedMappings(current.Generation, incoming.Generation, merged)
	return merged, nil
}

func requireSameMergeTarget(current, incoming Model) error {
	if current.Graph != nil && incoming.Graph != nil {
		left, right := normalizedTarget(current.Graph.Target), normalizedTarget(incoming.Graph.Target)
		if left == right {
			return nil
		}
		switch current.Graph.Kind {
		case "bpm", "oom", "xsm":
			return fmt.Errorf("合并 %s 模型需要相同的目标语言（%s 与 %s）", current.Graph.Kind, displayTarget(current.Graph.Target), displayTarget(incoming.Graph.Target))
		}
		return fmt.Errorf("合并模型需要相同的目标设置（%s 与 %s）", displayTarget(current.Graph.Target), displayTarget(incoming.Graph.Target))
	}
	if current.Graph != nil || incoming.Graph != nil {
		return fmt.Errorf("请选择两个相同类型的模型")
	}
	if !samePhysicalTarget(current, incoming) {
		return fmt.Errorf("合并物理模型需要相同的目标 DBMS（%s 与 %s）", physicalTarget(current), physicalTarget(incoming))
	}
	return nil
}

func samePhysicalTarget(current, incoming Model) bool {
	for _, pair := range [][2]string{
		{current.Source.DBMSID, incoming.Source.DBMSID},
		{current.Source.DBMSCode, incoming.Source.DBMSCode},
		{current.Dialect, incoming.Dialect},
	} {
		left, right := normalizedTarget(pair[0]), normalizedTarget(pair[1])
		if left != "" && right != "" {
			return left == right
		}
	}
	return physicalTarget(current) == "" && physicalTarget(incoming) == ""
}

func physicalTarget(model Model) string {
	for _, target := range []string{model.Source.DBMSCode, model.Source.DBMSID, model.Dialect} {
		if strings.TrimSpace(target) != "" {
			return strings.TrimSpace(target)
		}
	}
	return "未指定"
}

func normalizedTarget(target string) string {
	return strings.ToLower(strings.TrimSpace(target))
}

func displayTarget(target string) string {
	if strings.TrimSpace(target) == "" {
		return "未指定"
	}
	return strings.TrimSpace(target)
}

func alignGraph(current, incoming Model) (Graph, map[string]string, error) {
	if current.Graph == nil || incoming.Graph == nil || current.Graph.Kind != incoming.Graph.Kind {
		return Graph{}, nil, fmt.Errorf("请选择相同类型的两个模型")
	}
	if err := current.CheckShape(); err != nil {
		return Graph{}, nil, err
	}
	if err := incoming.CheckShape(); err != nil {
		return Graph{}, nil, err
	}
	left, right := *current.Graph, *incoming.Graph
	next := right
	a := alignment{sameDocument: current.DocumentID == incoming.DocumentID && current.DocumentID != "", reserved: map[string]bool{}, ids: map[string]string{}}
	type graphFingerprint struct{ class, collection, code string }
	identities := func(g Graph) []objectIdentity {
		objects := make(map[string]Object, len(g.Objects))
		for _, o := range g.Objects {
			objects[o.ID] = o
		}
		var result []objectIdentity
		for _, o := range g.Objects {
			if o.ID == g.RootID {
				continue
			}
			var scope []graphFingerprint
			for p := o; p.ID != g.RootID; p = objects[p.ParentID] {
				scope = append(scope, graphFingerprint{p.Class, p.Collection, p.Code()})
			}
			key := ""
			if o.Code() != "" {
				key = fmt.Sprintf("%q", scope)
			}
			result = append(result, objectIdentity{id: o.ID, origin: o.Attributes["ObjectID"], code: key})
		}
		return result
	}
	for _, o := range left.Objects {
		a.reserved[o.ID] = true
	}
	a.align(identities(left), identities(right))
	a.ids[right.RootID] = left.RootID
	next.RootID = left.RootID
	next.Objects = make([]Object, 0, len(right.Objects))
	for _, o := range right.Objects {
		o.ID = a.ids[o.ID]
		if o.ParentID != "" {
			o.ParentID = a.ids[o.ParentID]
		}
		o.References = maps.Clone(o.References)
		for role, refs := range o.References {
			o.References[role] = slices.Clone(refs)
			for i, r := range o.References[role] {
				if id := a.ids[r.ID]; id != "" {
					o.References[role][i].ID = id
				}
			}
		}
		next.Objects = append(next.Objects, o)
	}
	return next, a.ids, nil
}

func graphChanges(before, after Graph) []Change {
	return graphChangesWithOptions(before, after, CompareOptions{})
}

func graphChangesWithOptions(before, after Graph, options CompareOptions) []Change {
	var changes []Change
	left, right := map[string]Object{}, map[string]bool{}
	for _, o := range before.Objects {
		left[o.ID] = o
	}
	for _, o := range after.Objects {
		right[o.ID] = true
		previous, exists := left[o.ID]
		var change Change
		change.ID, change.ObjectID, change.Kind, change.Code = graphObject+":"+o.ID, o.ID, o.Class, o.Name()
		if exists {
			change.Operation, change.Properties = "update", graphObjectProperties(&previous, &o, before, after)
		} else {
			change.Operation, change.Properties = "add", graphObjectProperties(nil, &o, before, after)
		}
		change.Collection = o.Collection
		if !exists || len(change.Properties) != 0 {
			if filtered, ok := options.filter(change); ok {
				changes = append(changes, filtered)
			}
		}
	}
	for _, o := range before.Objects {
		if !right[o.ID] {
			change := Change{ID: graphObject + ":" + o.ID, ObjectID: o.ID, Kind: o.Class, Code: o.Name(),
				Operation: "delete", Collection: o.Collection, Properties: graphObjectProperties(&o, nil, before, after)}
			if filtered, ok := options.filter(change); ok {
				changes = append(changes, filtered)
			}
		}
	}
	if normalizedTarget(before.Target) != normalizedTarget(after.Target) {
		name := "模型"
		if root := before.Object(before.RootID); root != nil {
			name = root.Name()
		}
		change := Change{ID: "graph:target", ObjectID: before.RootID, Kind: "Model", Code: name,
			Operation: "update", Properties: []PropertyChange{{Property: "Target", Before: before.Target, After: after.Target}}}
		if filtered, ok := options.filter(change); ok {
			changes = append(changes, filtered)
		}
	}
	return changes
}

func graphObjectProperties(before, after *Object, beforeGraph, afterGraph Graph) []PropertyChange {
	values := make(map[string]PropertyChange)
	add := func(property, oldValue, newValue string) {
		if oldValue != newValue {
			values[property] = PropertyChange{Property: property, Before: oldValue, After: newValue}
		}
	}
	if before != nil && after != nil {
		add("Class", before.Class, after.Class)
		add("Collection", before.Collection, after.Collection)
	}
	parentName := func(graph Graph, object *Object) string {
		if object == nil || object.ParentID == "" {
			return ""
		}
		parent := graph.Object(object.ParentID)
		if parent == nil {
			return object.ParentID
		}
		return parent.Name()
	}
	add("Parent", parentName(beforeGraph, before), parentName(afterGraph, after))

	attributes := func(object *Object) map[string]string {
		if object == nil {
			return nil
		}
		return object.Attributes
	}
	oldAttributes, newAttributes := attributes(before), attributes(after)
	attributeNames := make(map[string]bool, len(oldAttributes)+len(newAttributes))
	for name := range oldAttributes {
		attributeNames[name] = true
	}
	for name := range newAttributes {
		attributeNames[name] = true
	}
	for _, name := range slices.Sorted(maps.Keys(attributeNames)) {
		switch name {
		case "ObjectID", "CreationDate", "ModificationDate", "Creator", "Modifier", "History":
			continue
		}
		add(name, oldAttributes[name], newAttributes[name])
	}

	references := func(object *Object) map[string][]ObjectReference {
		if object == nil {
			return nil
		}
		return object.References
	}
	oldReferences, newReferences := references(before), references(after)
	roles := make(map[string]bool, len(oldReferences)+len(newReferences))
	for role := range oldReferences {
		roles[role] = true
	}
	for role := range newReferences {
		roles[role] = true
	}
	formatReferences := func(graph Graph, refs []ObjectReference) string {
		labels := make([]string, 0, len(refs))
		for _, ref := range refs {
			if target := graph.Object(ref.ID); target != nil {
				labels = append(labels, target.Name())
			} else {
				labels = append(labels, ref.Class+" ("+ref.ID+")")
			}
		}
		return strings.Join(labels, ", ")
	}
	for _, role := range slices.Sorted(maps.Keys(roles)) {
		add("References."+role, formatReferences(beforeGraph, oldReferences[role]), formatReferences(afterGraph, newReferences[role]))
	}

	return slices.SortedFunc(maps.Values(values), func(a, b PropertyChange) int {
		return strings.Compare(a.Property, b.Property)
	})
}
