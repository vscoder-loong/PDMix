package schema

import (
	"fmt"
	"maps"
)

// PrepareGeneratedModelUpdate builds a comparable target model for a source
// document that already has generation records in the target.
func PrepareGeneratedModelUpdate(target, source Model, options GenerationOptions) (Model, []Change, error) {
	if source.DocumentID == "" {
		return Model{}, nil, fmt.Errorf("源模型缺少稳定的文档标识")
	}
	if err := target.CheckShape(); err != nil {
		return Model{}, nil, err
	}
	generatedFromSource := false
	for _, record := range target.Generation {
		if record.SourceDocument == source.DocumentID {
			generatedFromSource = true
			break
		}
	}
	if !generatedFromSource {
		return Model{}, nil, fmt.Errorf("目标模型没有此源模型的生成记录。请打开保留生成元数据的 PDMix 模型文件")
	}
	if target.Graph != nil {
		if options.Kind != target.Graph.Kind {
			return Model{}, nil, fmt.Errorf("更新目标需要保持为 %s 模型", ModelKinds[target.Graph.Kind].Label)
		}
	} else if options.Kind != "pdm" {
		return Model{}, nil, fmt.Errorf("物理模型更新需要保留 PDM 类型")
	}
	if options.Kind == "pdm" && options.Dialect != "" && options.Dialect != target.Dialect {
		return Model{}, nil, fmt.Errorf("更新 PDM 需要保持现有 SQL 方言 %q", target.Dialect)
	}
	if options.Kind == "pdm" {
		options.Dialect = target.Dialect
	}
	updated, err := GenerateDataModel(source, options)
	if err != nil {
		return Model{}, nil, err
	}
	if (target.Graph == nil) != (updated.Graph == nil) ||
		(target.Graph != nil && target.Graph.Kind != updated.Graph.Kind) {
		return Model{}, nil, fmt.Errorf("生成结果与现有目标模型类型不同")
	}
	updated.DocumentID = target.DocumentID
	updated.Name = target.Name
	if target.Graph != nil {
		currentRoot := target.Graph.Object(target.Graph.RootID)
		generatedRootID := updated.Graph.RootID
		updatedRoot := updated.Graph.Object(generatedRootID)
		if currentRoot == nil || updatedRoot == nil {
			return Model{}, nil, fmt.Errorf("目标模型根对象无效")
		}
		updatedRoot.Attributes = maps.Clone(updatedRoot.Attributes)
		updatedRoot.Attributes["ObjectID"] = currentRoot.Attributes["ObjectID"]
		for index := range updated.Graph.Objects {
			object := &updated.Graph.Objects[index]
			if object.ID == generatedRootID {
				object.ID = target.Graph.RootID
			}
			if object.ParentID == generatedRootID {
				object.ParentID = target.Graph.RootID
			}
			for role, references := range object.References {
				for referenceIndex := range references {
					if references[referenceIndex].ID == generatedRootID {
						references[referenceIndex].ID = target.Graph.RootID
					}
				}
				object.References[role] = references
			}
		}
		updated.Graph.RootID = target.Graph.RootID
		updated.Graph.Target = target.Graph.Target
	} else {
		updated.Source.DBMSFile = target.Source.DBMSFile
		updated.Source.DBMSID = target.Source.DBMSID
		updated.Source.DBMSCode = target.Source.DBMSCode
		updated.DBMS = target.DBMS
	}
	changes, err := CompareModels(target, updated)
	if err != nil {
		return Model{}, nil, err
	}
	return updated, changes, nil
}

func remapGeneratedTargets(records []GeneratedObject, ids map[string]string) []GeneratedObject {
	updated := append([]GeneratedObject(nil), records...)
	for index := range updated {
		if id := ids[updated[index].TargetObject]; id != "" {
			updated[index].TargetObject = id
		}
	}
	return updated
}

func mergeGeneratedMappings(current, incoming []GeneratedObject, merged Model) []GeneratedObject {
	contains := generatedTargetIDs(merged)
	seen := make(map[GeneratedObject]bool, len(current)+len(incoming))
	result := make([]GeneratedObject, 0, len(current)+len(incoming))
	appendRecord := func(record GeneratedObject) {
		if !contains[record.TargetObject] || seen[record] {
			return
		}
		seen[record] = true
		result = append(result, record)
	}
	for _, record := range current {
		appendRecord(record)
	}
	for _, record := range incoming {
		appendRecord(record)
	}
	return result
}

func generatedTargetIDs(model Model) map[string]bool {
	ids := make(map[string]bool)
	if model.Graph != nil {
		for _, object := range model.Graph.Objects {
			ids[object.ID] = true
		}
		return ids
	}
	for _, object := range model.Packages {
		ids[object.ID] = true
	}
	for _, object := range model.Domains {
		ids[object.ID] = true
	}
	for _, object := range model.Tables {
		ids[object.ID] = true
		for _, column := range object.Columns {
			ids[column.ID] = true
		}
		for _, index := range object.Indexes {
			ids[index.ID] = true
		}
		for _, key := range object.Keys {
			ids[key.ID] = true
		}
	}
	for _, object := range model.Views {
		ids[object.ID] = true
		for _, column := range object.Columns {
			ids[column.ID] = true
		}
	}
	for _, object := range model.References {
		ids[object.ID] = true
	}
	for _, object := range model.Diagrams {
		ids[object.ID] = true
	}
	for _, object := range model.PhysicalObjects {
		ids[object.ID] = true
	}
	return ids
}
