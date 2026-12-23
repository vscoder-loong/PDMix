package schema

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const (
	PDMModelClass = "CDE44E21-9669-11D1-9914-006097355D9B"
	PDMTableClass = "380BAA40-0042-11D2-BD28-00A02478ECC9"
)

func (m Model) PowerDesignerID(key string) string {
	if id := m.Source.ObjectIDs[key]; id != "" {
		return id
	}
	digest := sha256.Sum256([]byte("Schema Studio\x00" + m.DocumentID + "\x00" + key))
	digest[6] = (digest[6] & 0x0f) | 0x50
	digest[8] = (digest[8] & 0x3f) | 0x80
	return fmt.Sprintf("%X-%X-%X-%X-%X", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}

func (o Object) IsTableShortcut() bool {
	return o.Class == "Shortcut" && o.Collection == "Tables" &&
		strings.EqualFold(strings.Trim(o.Attributes["TargetClassID"], "{}"), PDMTableClass)
}

func (m Model) shortcutTargetModels() map[string]Object {
	targets := map[string]Object{}
	for _, obj := range m.PhysicalObjects {
		if obj.Class != "TargetModel" {
			continue
		}
		for _, shortcut := range obj.References["SessionShortcuts"] {
			targets[shortcut.ID] = obj
		}
	}
	return targets
}

func findReuseSource(models []Model, modelID, tableID string) (*Model, *Table) {
	modelID = strings.Trim(modelID, "{}")
	tableID = strings.Trim(tableID, "{}")
	for i := range models {
		source := &models[i]
		if source.Graph != nil || (!strings.EqualFold(source.DocumentID, modelID) &&
			!strings.EqualFold(source.PowerDesignerID("model"), modelID)) {
			continue
		}
		for j := range source.Tables {
			if strings.EqualFold(source.PowerDesignerID("t:"+source.Tables[j].ID), tableID) {
				return source, &source.Tables[j]
			}
		}
	}
	return nil, nil
}

func (m Model) addTableShortcut(source Model, table Table, packageID, diagramID, sourceURL string) (Model, error) {
	targetID, modelID := source.PowerDesignerID("t:"+table.ID), source.PowerDesignerID("model")
	targets := m.shortcutTargetModels()
	for _, obj := range m.PhysicalObjects {
		if obj.IsTableShortcut() && obj.ParentID == packageID && strings.EqualFold(obj.Attributes["TargetID"], targetID) &&
			strings.EqualFold(targets[obj.ID].Attributes["TargetModelID"], modelID) {
			return m, fmt.Errorf("所选包已有该表的快捷方式")
		}
	}
	path := []string{"<Model>"}
	for id := table.PackageID; id != ""; {
		i := slices.IndexFunc(source.Packages, func(p Package) bool { return p.ID == id })
		if i < 0 {
			break
		}
		path = append(path, source.Packages[i].Name)
		id = source.Packages[i].ParentID
	}
	slices.Reverse(path[1:])
	item := Object{ID: NewID(), Class: "Shortcut", Collection: "Tables", ParentID: packageID, Attributes: map[string]string{
		"Name": table.Name, "Code": table.Code, "TargetID": targetID, "TargetClassID": PDMTableClass,
		"TargetPackagePath": strings.Join(path, "::"),
	}}
	next := m
	next.PhysicalObjects = slices.Clone(m.PhysicalObjects)
	targetIndex := slices.IndexFunc(next.PhysicalObjects, func(o Object) bool {
		return o.Class == "TargetModel" && strings.EqualFold(o.Attributes["TargetModelID"], modelID)
	})
	if targetIndex < 0 {
		targetIndex = len(next.PhysicalObjects)
		next.PhysicalObjects = append(next.PhysicalObjects, Object{ID: NewID(), Class: "TargetModel", Collection: "TargetModels",
			Attributes: map[string]string{"Name": source.Name, "Code": source.Name, "TargetModelID": modelID,
				"TargetModelClassID": PDMModelClass, "TargetModelURL": sourceURL}})
	}
	ref := &next.PhysicalObjects[targetIndex]
	ref.References = maps.Clone(ref.References)
	if ref.References == nil {
		ref.References = map[string][]ObjectReference{}
	}
	ref.References["SessionShortcuts"] = append(slices.Clone(ref.References["SessionShortcuts"]), ObjectReference{Class: item.Class, ID: item.ID})
	next.PhysicalObjects = append(next.PhysicalObjects, item)
	if err := next.Apply(Edit{Operation: "showSymbol", ID: item.ID, DiagramID: diagramID}); err != nil {
		return m, err
	}
	return next, nil
}

func (m *Model) deleteTableShortcut(id string) error {
	item := m.PhysicalObject(id)
	if item == nil || !item.IsTableShortcut() {
		return fmt.Errorf("表快捷方式不存在")
	}
	removed := map[string]bool{id: true}
	for added := true; added; {
		added = false
		for _, o := range m.PhysicalObjects {
			if removed[o.ParentID] && !removed[o.ID] {
				removed[o.ID], added = true, true
			}
		}
	}
	m.PhysicalObjects = slices.Clone(m.PhysicalObjects)
	for i := range m.PhysicalObjects {
		o := &m.PhysicalObjects[i]
		if removed[o.ID] {
			continue
		}
		for role, references := range o.References {
			usesShortcut := slices.ContainsFunc(references, func(link ObjectReference) bool { return removed[link.ID] })
			if !usesShortcut {
				continue
			}
			if o.Class != "TargetModel" || role != "SessionShortcuts" {
				return fmt.Errorf("快捷方式正在被 %s 使用", o.Name())
			}
			o.References = maps.Clone(o.References)
			o.References[role] = slices.DeleteFunc(slices.Clone(references), func(link ObjectReference) bool { return removed[link.ID] })
		}
	}
	m.PhysicalObjects = slices.DeleteFunc(m.PhysicalObjects, func(o Object) bool { return removed[o.ID] })
	m.pruneSymbols()
	return nil
}
