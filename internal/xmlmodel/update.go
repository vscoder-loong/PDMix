package xmlmodel

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const schemaTraceKind = "XML 模式引用"

// PrepareUpdate represents incoming definitions in the current XSM's object
// IDs and keeps the workspace objects available for selective merge.
func PrepareUpdate(current, imported schema.Model) (schema.Model, error) {
	if current.Graph == nil || imported.Graph == nil || current.Graph.Kind != "xsm" || imported.Graph.Kind != "xsm" {
		return schema.Model{}, fmt.Errorf("请选择要更新的 XML 模型")
	}
	if !strings.EqualFold(strings.TrimSpace(current.Graph.Target), strings.TrimSpace(imported.Graph.Target)) {
		return schema.Model{}, fmt.Errorf("当前 XML 模型的目标语言是 %s，请选择同一格式的定义文件", current.Graph.Target)
	}
	if err := current.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	if err := imported.CheckShape(); err != nil {
		return schema.Model{}, err
	}
	before, incoming := current.Graph, imported.Graph
	root, inputRoot := *before.Object(before.RootID), *incoming.Object(incoming.RootID)
	beforeChildren, inputChildren := childrenByParent(before), childrenByParent(incoming)
	oldDefinitions, retained, removed := map[string]bool{}, map[string]bool{}, map[string]bool{}
	priorObjects := make(map[string]schema.Object, len(before.Objects))
	for _, object := range before.Objects {
		priorObjects[object.ID] = object
	}
	oldBindings := namespaceBindings(root)
	if root.Attributes[xmlTag] == "" {
		for _, object := range beforeChildren[before.RootID] {
			if object.Class == "XmlNamespace" && object.Attributes["Uri"] != "" {
				name := "xmlns"
				if prefix := object.Attributes["Prefix"]; prefix != "" {
					name += ":" + prefix
				}
				oldBindings[name] = object.Attributes["Uri"]
			}
		}
		if current.Graph.Target == targets["xsd"] {
			oldBindings["xmlns:xs"] = xsdNS
		}
	}
	newBindings := namespaceBindings(inputRoot)
	for key, value := range oldBindings {
		if newBindings[key] == value {
			delete(newBindings, key)
		}
	}
	ids := map[string]string{incoming.RootID: before.RootID}
	var definitions []schema.Object
	var addedDeclarations []string
	var collect func(string, string, string)
	collect = func(oldParent, newParent, targetParent string) {
		old := map[definitionIdentity][]schema.Object{}
		for _, child := range beforeChildren[oldParent] {
			if isDefinition(child) {
				key := identityForDefinition(child)
				old[key] = append(old[key], child)
			}
		}
		for _, object := range inputChildren[newParent] {
			if !isDefinition(object) {
				continue
			}
			child := object
			key := identityForDefinition(child)
			previousID := ""
			if matches := old[key]; len(matches) > 0 {
				previous := matches[0]
				previousID = previous.ID
				old[key] = matches[1:]
				child = updateDefinition(previous, child)
				retained[previous.ID] = true
			} else {
				child.Attributes = maps.Clone(child.Attributes)
				if child.Attributes == nil {
					child.Attributes = map[string]string{}
				}
				if priorObjects[child.ID].ID != "" {
					child.ID = schema.NewID()
				}
			}
			ids[object.ID] = child.ID
			child.ParentID = targetParent
			if newParent == incoming.RootID {
				// A selected declaration subtree can be merged with the old root.
				addNamespaceBindings(&child, newBindings, false)
				if previousID == "" && child.Collection == "Model.Items" && child.IsNavigatorObject() && !child.IsDiagram() {
					addedDeclarations = append(addedDeclarations, child.ID)
				}
			}
			definitions = append(definitions, child)
			collect(previousID, object.ID, child.ID)
		}
	}
	collect(before.RootID, incoming.RootID, before.RootID)
	queue := []string{before.RootID}
	for len(queue) != 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range beforeChildren[parent] {
			if !isDefinition(child) {
				continue
			}
			oldDefinitions[child.ID] = true
			if !retained[child.ID] {
				removed[child.ID] = true
			}
			queue = append(queue, child.ID)
		}
	}
	for _, object := range before.Objects {
		for parent := object.ParentID; parent != ""; parent = priorObjects[parent].ParentID {
			if removed[parent] {
				removed[object.ID] = true
				break
			}
		}
		if object.Collection == "Symbols" && slices.ContainsFunc(object.References["Object"], func(ref schema.ObjectReference) bool {
			return removed[ref.ID]
		}) {
			removed[object.ID] = true
		}
	}
	diagramID := before.DefaultDiagram()
	diagramHasSymbols := false
	for _, object := range before.Objects {
		if object.ParentID == diagramID && object.Collection == "Symbols" && !removed[object.ID] {
			diagramHasSymbols = true
			break
		}
	}

	next := *before
	updatedRoot := updateDefinition(root, inputRoot)
	addNamespaceBindings(&updatedRoot, oldBindings, false)
	next.Objects = []schema.Object{updatedRoot}
	for _, object := range before.Objects {
		if object.ID == before.RootID || oldDefinitions[object.ID] || removed[object.ID] {
			continue
		}
		next.Objects = append(next.Objects, object)
	}
	next.Objects = append(next.Objects, definitions...)
	for i := range next.Objects {
		object := &next.Objects[i]
		object.References = maps.Clone(object.References)
		for role, refs := range object.References {
			remapped := make([]schema.ObjectReference, 0, len(refs))
			for _, ref := range refs {
				if id := ids[ref.ID]; id != "" {
					ref.ID = id
				}
				if !removed[ref.ID] {
					remapped = append(remapped, ref)
				}
			}
			object.References[role] = remapped
		}
	}
	if diagramHasSymbols && len(addedDeclarations) > 0 {
		canvas := next.Canvas(diagramID)
		position := canvas.NextPosition()
		for _, id := range addedDeclarations {
			if err := next.SetGraphPosition(id, diagramID, position); err != nil {
				return schema.Model{}, err
			}
			position.Y += 160
		}
	}
	result := current
	result.Graph = &next
	result.Traces = nil
	for _, trace := range imported.Traces {
		if trace.Kind == schemaTraceKind && trace.To.DocumentID == imported.DocumentID && ids[trace.To.ObjectID] != "" {
			trace.To = schema.ObjectLocation{DocumentID: current.DocumentID, ObjectID: ids[trace.To.ObjectID]}
			result.Traces = append(result.Traces, trace)
		}
	}
	return result, result.CheckShape()
}

func MergeUpdate(current, candidate schema.Model, changes []string) (schema.Model, error) {
	if current.Graph == nil || candidate.Graph == nil || current.Graph.Kind != "xsm" || candidate.Graph.Kind != "xsm" {
		return schema.Model{}, fmt.Errorf("请选择要更新的 XML 模型")
	}
	changes = completeSymbolSelection(current, candidate, changes)
	merged, err := schema.MergeModels(current, candidate, changes)
	if err != nil {
		return schema.Model{}, err
	}
	active, changed := map[string]schema.Object{}, map[string]bool{}
	for _, object := range merged.Graph.Objects {
		active[object.ID] = object
	}
	for _, change := range changes {
		if id, ok := strings.CutPrefix(change, "graphObject:"); ok {
			changed[id] = true
		}
	}
	// An updated child may be selected without its declaration or document
	// root. Carry the inherited bindings needed by that selected subtree.
	candidateObjects := make(map[string]schema.Object, len(candidate.Graph.Objects))
	for _, object := range candidate.Graph.Objects {
		candidateObjects[object.ID] = object
	}
	if len(changed) > 0 {
		for i, object := range merged.Graph.Objects {
			if object.ID == merged.Graph.RootID || !changed[object.ID] || !isDefinition(object) {
				continue
			}
			mergedBindings := inheritedNamespaceBindings(active, object.ParentID)
			required := inheritedNamespaceBindings(candidateObjects, object.ID)
			for key, value := range required {
				if mergedBindings[key] == value {
					delete(required, key)
				}
			}
			addNamespaceBindings(&merged.Graph.Objects[i], required, true)
		}
	}
	replaced := map[traceKey]bool{}
	for _, trace := range candidate.Traces {
		owner := active[trace.To.ObjectID]
		if trace.Kind == schemaTraceKind && trace.To.DocumentID == current.DocumentID && owner.ID != "" && hasTraceReference(owner, trace.Detail) {
			replaced[traceKey{trace.To.ObjectID, trace.Detail}] = true
		}
	}
	merged.Traces = nil
	for _, trace := range current.Traces {
		owner := active[trace.To.ObjectID]
		if trace.From.DocumentID == current.DocumentID && active[trace.From.ObjectID].ID == "" ||
			trace.To.DocumentID == current.DocumentID && (owner.ID == "" ||
				trace.Kind == schemaTraceKind && (replaced[traceKey{owner.ID, trace.Detail}] || !hasTraceReference(owner, trace.Detail))) {
			continue
		}
		merged.Traces = append(merged.Traces, trace)
	}
	for _, trace := range candidate.Traces {
		owner := active[trace.To.ObjectID]
		if trace.Kind == schemaTraceKind && trace.To.DocumentID == current.DocumentID && owner.ID != "" && hasTraceReference(owner, trace.Detail) {
			merged.Traces = append(merged.Traces, trace)
		}
	}
	definition, err := Write(merged, "")
	if err == nil {
		for format, target := range targets {
			if strings.EqualFold(target, merged.Graph.Target) {
				_, err = Read(strings.NewReader(definition), merged.Name, format)
				break
			}
		}
	}
	if err != nil {
		return schema.Model{}, fmt.Errorf("合并后的 XML 定义无法生成，请同时选择相关定义：%w", err)
	}
	return merged, nil
}

func completeSymbolSelection(current, candidate schema.Model, selected []string) []string {
	const prefix = "graphObject:"
	existing, next, selection := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, object := range current.Graph.Objects {
		existing[object.ID] = true
	}
	for _, object := range candidate.Graph.Objects {
		next[object.ID] = true
	}
	for _, change := range selected {
		selection[change] = true
	}
	selected = slices.Clone(selected)
	for _, graph := range []*schema.Graph{current.Graph, candidate.Graph} {
		for _, object := range graph.Objects {
			change := prefix + object.ID
			if object.Collection == "Symbols" && existing[object.ID] != next[object.ID] &&
				selection[prefix+object.Link("Object")] && !selection[change] {
				selected = append(selected, change)
				selection[change] = true
			}
		}
	}
	return selected
}

type traceKey struct{ object, name string }

func hasTraceReference(object schema.Object, name string) bool {
	for _, field := range [][2]string{
		{"TypeName", "Type"}, {"ReferenceName", "Reference"}, {"BaseTypeName", "BaseType"},
		{"ItemTypeName", "ItemType"}, {"SubstitutionGroupName", "SubstitutionGroup"},
	} {
		if object.Attributes[field[0]] == name && object.Link(field[1]) == "" {
			return true
		}
	}
	return false
}

type definitionIdentity struct {
	class, collection, name string
}

func identityForDefinition(object schema.Object) definitionIdentity {
	name := object.Attributes["Code"]
	if name == "" {
		name = object.Attributes["ReferenceName"]
	}
	if object.Class == "Import" {
		name = object.Attributes["Import.Namespace"]
	} else if object.Class == "Include" || object.Class == "Redefine" {
		name = object.Attributes["SchemaLocation"]
	} else if name == "" && object.Attributes[xmlTag] != "" {
		name = object.Attributes["TypeName"]
	}
	return definitionIdentity{object.Class, object.Collection, name}
}

func isDefinition(object schema.Object) bool {
	return definitionClasses[object.Class]
}

var definitionClasses = func() map[string]bool {
	classes := map[string]bool{"SchemaExtension": true, "DTDDeclaration": true, "DTDAttributeList": true, "Entity": true}
	for _, vocabulary := range []map[string]string{xsdClasses, xdrClasses} {
		for _, class := range vocabulary {
			classes[class] = true
		}
	}
	return classes
}()

func updateDefinition(previous, incoming schema.Object) schema.Object {
	next := previous
	next.Attributes = maps.Clone(previous.Attributes)
	if next.Attributes == nil {
		next.Attributes = map[string]string{}
	}
	for key := range xmlAttributeNames {
		property := xmlProperty(key, previous.Class)
		if property != "Code" || previous.Class != "Model" {
			delete(next.Attributes, property)
		}
	}
	for _, key := range []string{xmlTag, xmlAttrs, xmlText, xmlTail, xmlOrder, "SchemaName", "AnnotationItem.Content",
		"DTDContent", "DTDDefinition", "DTDSource", "XDRDataType", "XDRDataTypeAttribute"} {
		delete(next.Attributes, key)
	}
	for key, value := range incoming.Attributes {
		if key == "ObjectID" || (previous.Class == "Model" && (key == "Name" || key == "Code")) {
			continue
		}
		next.Attributes[key] = value
	}
	next.References = maps.Clone(previous.References)
	for _, role := range []string{"Type", "Reference", "BaseType", "ItemType", "SubstitutionGroup"} {
		delete(next.References, role)
	}
	if len(incoming.References) != 0 {
		if next.References == nil {
			next.References = make(map[string][]schema.ObjectReference)
		}
		for role, refs := range incoming.References {
			if previous.Class != "Model" || role != "DefaultDiagram" {
				next.References[role] = refs
			}
		}
	}
	return next
}

func namespaceBindings(object schema.Object) map[string]string {
	var attrs map[string]string
	_ = json.Unmarshal([]byte(object.Attributes[xmlAttrs]), &attrs)
	bindings := map[string]string{}
	for key, value := range attrs {
		if key == "xmlns" || strings.HasPrefix(key, "xmlns:") {
			bindings[key] = value
		}
	}
	return bindings
}

func inheritedNamespaceBindings(objects map[string]schema.Object, id string) map[string]string {
	bindings := map[string]string{}
	for object := objects[id]; object.ID != ""; object = objects[object.ParentID] {
		for key, value := range namespaceBindings(object) {
			if _, found := bindings[key]; !found {
				bindings[key] = value
			}
		}
	}
	return bindings
}

func addNamespaceBindings(object *schema.Object, bindings map[string]string, clone bool) {
	if len(bindings) == 0 {
		return
	}
	var attrs map[string]string
	_ = json.Unmarshal([]byte(object.Attributes[xmlAttrs]), &attrs)
	if attrs == nil {
		attrs = make(map[string]string)
	}
	for key, value := range bindings {
		if _, exists := attrs[key]; !exists {
			attrs[key] = value
		}
	}
	if len(attrs) > 0 {
		data, _ := json.Marshal(attrs)
		if clone {
			object.Attributes = maps.Clone(object.Attributes)
		}
		object.Attributes[xmlAttrs] = string(data)
	}
}
