package schema

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// Integrate merges changes made against the same model revision. Objects and
// their properties merge independently. It returns the property path when
// both versions change the same value in incompatible ways.
func Integrate(base, current, incoming Model) (Model, error) {
	if base.DocumentID == "" || base.DocumentID != current.DocumentID || base.DocumentID != incoming.DocumentID {
		return Model{}, fmt.Errorf("分支版本必须来自同一个模型")
	}
	var versions [3]any
	for i, model := range []Model{base, current, incoming} {
		data, err := json.Marshal(model)
		if err != nil {
			return Model{}, err
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&versions[i]); err != nil {
			return Model{}, err
		}
	}
	joined, err := integrateValue("模型", versions[0], versions[1], versions[2])
	if err != nil {
		return Model{}, err
	}
	data, err := json.Marshal(joined)
	if err != nil {
		return Model{}, err
	}
	result, err := Decode(data)
	if err != nil {
		return Model{}, err
	}
	for _, issue := range result.Validate() {
		if issue.Severity == "error" {
			return Model{}, fmt.Errorf("合并后需要处理模型问题：%s", issue.Message)
		}
	}
	return result, nil
}

func integrateValue(path string, base, local, incoming any) (any, error) {
	switch {
	case reflect.DeepEqual(local, incoming), reflect.DeepEqual(base, incoming):
		return local, nil
	case reflect.DeepEqual(base, local):
		return incoming, nil
	}
	left, lok := local.(map[string]any)
	right, rok := incoming.(map[string]any)
	original, ook := base.(map[string]any)
	if lok && rok && (ook || base == nil) {
		return integrateProperties(path, original, left, right)
	}
	leftList, llok := local.([]any)
	rightList, rlok := incoming.([]any)
	baseList, blok := base.([]any)
	if llok && rlok && (blok || base == nil) {
		if values, ok, err := integrateObjects(path, baseList, leftList, rightList); ok {
			return values, err
		}
	}
	return nil, fmt.Errorf("分支已分别修改 %s，需要选择要保留的值", path)
}

func integrateProperties(path string, base, local, incoming map[string]any) (map[string]any, error) {
	keys := map[string]bool{}
	for _, obj := range []map[string]any{base, local, incoming} {
		for key := range obj {
			keys[key] = true
		}
	}
	result := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		value, err := integrateValue(path+"."+key, base[key], local[key], incoming[key])
		if err != nil {
			return nil, err
		}
		if value != nil {
			result[key] = value
		}
	}
	return result, nil
}

func indexObjects(rows []any) (map[string]any, []string, bool) {
	objects := make(map[string]any, len(rows))
	order := make([]string, 0, len(rows))
	for _, value := range rows {
		object, ok := value.(map[string]any)
		id, valid := object["id"].(string)
		if !ok || !valid || id == "" || objects[id] != nil {
			return nil, nil, false
		}
		objects[id] = value
		order = append(order, id)
	}
	return objects, order, true
}

func integrateObjects(path string, base, left, right []any) ([]any, bool, error) {
	baseRows, baseOrder, a := indexObjects(base)
	leftRows, leftOrder, b := indexObjects(left)
	rightRows, rightOrder, c := indexObjects(right)
	if !a || !b || !c {
		return nil, false, nil
	}
	rows, err := integrateProperties(path, baseRows, leftRows, rightRows)
	if err != nil {
		return nil, true, err
	}
	baseShared := sharedOrder(baseOrder, leftRows, rightRows)
	leftShared := sharedOrder(leftOrder, baseRows, rightRows)
	rightShared := sharedOrder(rightOrder, baseRows, leftRows)
	preferred, alternative, preferredRows := leftOrder, rightOrder, leftRows
	if !slices.Equal(leftShared, rightShared) {
		if slices.Equal(baseShared, leftShared) {
			preferred, alternative, preferredRows = rightOrder, leftOrder, rightRows
		} else if !slices.Equal(baseShared, rightShared) {
			return nil, true, fmt.Errorf("分支分别重排了 %s 中的对象", path)
		}
	}
	// Insert additions next to the nearest object still present in the
	// alternative branch.
	after := map[string][]string{}
	previous := ""
	for _, id := range alternative {
		if rows[id] == nil {
			continue
		}
		if preferredRows[id] != nil {
			previous = id
		} else {
			after[previous] = append(after[previous], id)
		}
	}
	result := make([]any, 0, len(rows))
	for _, id := range after[""] {
		result = append(result, rows[id])
	}
	for _, id := range preferred {
		if value := rows[id]; value != nil {
			result = append(result, value)
			for _, added := range after[id] {
				result = append(result, rows[added])
			}
		}
	}
	return result, true, nil
}

func sharedOrder(order []string, first, second map[string]any) []string {
	var result []string
	for _, id := range order {
		if first[id] != nil && second[id] != nil {
			result = append(result, id)
		}
	}
	return result
}
