package javamodel

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const syncStateVersion = 1

// SyncState is the durable baseline used by Java/OOM synchronization.
// It records the source file fingerprints and the last successfully synchronized model.
type SyncState struct {
	Version         int               `json:"version"`
	SourceDirectory string            `json:"sourceDirectory"`
	SourceFiles     map[string]string `json:"sourceFiles"`
	Baseline        schema.Model      `json:"baseline"`
}

// ConflictError reports source and model edits that touch the same declaration.
type ConflictError struct {
	Conflicts []string
}

func (e *ConflictError) Error() string {
	if len(e.Conflicts) == 0 {
		return "Java 源码与模型存在冲突，请先解决后再同步"
	}
	return "Java 源码与模型存在冲突：" + strings.Join(e.Conflicts, "；")
}

// Sync performs a two-way Java/OOM synchronization using <source>/.pdsync.
// A missing state file is initialized from the current model and source declarations.
// If both sides changed since the last successful sync, overlapping edits are rejected.
func Sync(directory, jdk string, current *schema.Model) (schema.Model, error) {
	dir, err := filepath.Abs(directory)
	if err != nil {
		return schema.Model{}, err
	}
	if current != nil && (current.Graph == nil || current.Graph.Kind != "oom") {
		return schema.Model{}, fmt.Errorf("Java 源码只能更新面向对象模型")
	}
	fingerprints, err := sourceFingerprints(dir)
	if err != nil {
		return schema.Model{}, err
	}
	fresh, err := freshModel(dir, jdk)
	if err != nil {
		return schema.Model{}, err
	}
	statePath := filepath.Join(dir, ".pdsync")
	state, exists, err := readSyncState(statePath)
	if err != nil {
		return schema.Model{}, err
	}
	if !exists {
		if current == nil {
			if err := fresh.Apply(schema.Edit{Operation: "layout"}); err != nil {
				return schema.Model{}, err
			}
			if err := writeSyncState(statePath, SyncState{Version: syncStateVersion, SourceDirectory: dir,
				SourceFiles: fingerprints, Baseline: fresh}); err != nil {
				return schema.Model{}, err
			}
			return fresh, nil
		}
		merged, err := mergeDeclarations(*current, fresh)
		if err != nil {
			return schema.Model{}, err
		}
		if err := writeSyncState(statePath, SyncState{Version: syncStateVersion, SourceDirectory: dir,
			SourceFiles: fingerprints, Baseline: merged}); err != nil {
			return schema.Model{}, err
		}
		return merged, nil
	}
	if state.Version != syncStateVersion || state.SourceDirectory != dir || state.Baseline.Graph == nil {
		return schema.Model{}, fmt.Errorf("无法读取 Java 同步状态：版本或源码目录不匹配")
	}
	if current == nil {
		baseline := state.Baseline
		current = &baseline
	}
	sourceChanged := !sameFingerprints(state.SourceFiles, fingerprints)
	modelChanged := modelFingerprint(current) != modelFingerprint(&state.Baseline)
	if !sourceChanged && !modelChanged {
		return *current, nil
	}
	if sourceChanged && modelChanged {
		if conflicts := syncConflicts(state.Baseline, *current, fresh); len(conflicts) > 0 {
			return schema.Model{}, &ConflictError{Conflicts: conflicts}
		}
	}
	result := *current
	if sourceChanged {
		result, err = mergeDeclarations(*current, fresh)
		if err != nil {
			return schema.Model{}, err
		}
	}
	modelCodeChanged := javaDeclarationsChanged(state.Baseline, result)
	if modelCodeChanged {
		latest, fingerprintErr := sourceFingerprints(dir)
		if fingerprintErr != nil {
			return schema.Model{}, fingerprintErr
		}
		if !sameFingerprints(fingerprints, latest) {
			return schema.Model{}, fmt.Errorf("同步期间 Java 源码已修改，请重新同步")
		}
		if err := writeModelChangesToJava(dir, state.Baseline, result); err != nil {
			return schema.Model{}, err
		}
		fresh, err = freshModel(dir, jdk)
		if err != nil {
			return schema.Model{}, err
		}
		result, err = mergeDeclarations(result, fresh)
		if err != nil {
			return schema.Model{}, err
		}
	}
	fingerprints, err = sourceFingerprints(dir)
	if err != nil {
		return schema.Model{}, err
	}
	if err := writeSyncState(statePath, SyncState{Version: syncStateVersion, SourceDirectory: dir,
		SourceFiles: fingerprints, Baseline: result}); err != nil {
		return schema.Model{}, err
	}
	return result, nil
}

func sourceFingerprints(directory string) (map[string]string, error) {
	result := map[string]string{}
	err := filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != directory && strings.HasPrefix(entry.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || !strings.HasSuffix(entry.Name(), ".java") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		relative, err := filepath.Rel(directory, path)
		if err != nil {
			return err
		}
		result[filepath.ToSlash(relative)] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(result) == 0 {
		return nil, fmt.Errorf("所选目录没有 Java 源码")
	}
	return result, nil
}

func sameFingerprints(left, right map[string]string) bool {
	if len(left) != len(right) {
		return false
	}
	for path, sum := range left {
		if right[path] != sum {
			return false
		}
	}
	return true
}

func modelFingerprint(model *schema.Model) string {
	if model == nil {
		return ""
	}
	raw, err := json.Marshal(model)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func readSyncState(path string) (SyncState, bool, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return SyncState{}, false, nil
	}
	if err != nil {
		return SyncState{}, false, err
	}
	if len(data) > 64<<20 {
		return SyncState{}, false, fmt.Errorf("Java 同步状态超过 64 MB")
	}
	var state SyncState
	if err := json.Unmarshal(data, &state); err != nil {
		return SyncState{}, false, fmt.Errorf("无法读取 Java 同步状态：%w", err)
	}
	return state, true, nil
}

func writeSyncState(path string, state SyncState) error {
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".pdsync-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}

func syncConflicts(base, current, fresh schema.Model) []string {
	baseKeys := declarationKeys(*base.Graph)
	currentKeys := declarationKeys(*current.Graph)
	freshKeys := declarationKeys(*fresh.Graph)
	byKey := func(model schema.Model, keys map[string]string) map[string]schema.Object {
		result := map[string]schema.Object{}
		for _, object := range model.Graph.Objects {
			if key := keys[object.ID]; key != "" {
				result[key] = object
			}
		}
		return result
	}
	baseObjects := byKey(base, baseKeys)
	currentObjects := byKey(current, currentKeys)
	freshObjects := byKey(fresh, freshKeys)
	var conflicts []string
	for key, baseline := range baseObjects {
		before, currentOK := currentObjects[key]
		after, freshOK := freshObjects[key]
		if !currentOK || !freshOK {
			if !currentOK && freshOK && !sourceAttributesEqual(after.Attributes, baseline.Attributes) {
				conflicts = append(conflicts, key+" 已在模型中删除但源码仍有修改")
			} else if currentOK && !freshOK && !sourceAttributesEqual(before.Attributes, baseline.Attributes) {
				conflicts = append(conflicts, key+" 被源码删除或重命名")
			}
			continue
		}
		modelChanged := !sourceAttributesEqual(before.Attributes, baseline.Attributes)
		sourceChanged := !sourceAttributesEqual(after.Attributes, baseline.Attributes)
		if modelChanged && sourceChanged && !sourceAttributesEqual(before.Attributes, after.Attributes) {
			conflicts = append(conflicts, key)
		}
	}
	slices.Sort(conflicts)
	return slices.Compact(conflicts)
}

func javaDeclarationsChanged(base, current schema.Model) bool {
	if base.Graph == nil || current.Graph == nil {
		return false
	}
	baseObjects := declarationObjectMap(base)
	currentObjects := declarationObjectMap(current)
	for key, object := range currentObjects {
		previous := baseObjects[key]
		if previous.ID == "" || !sourceAttributesEqual(previous.Attributes, object.Attributes) {
			return true
		}
	}
	for key := range baseObjects {
		if currentObjects[key].ID == "" {
			return true
		}
	}
	return false
}

func declarationObjectMap(model schema.Model) map[string]schema.Object {
	keys := declarationKeys(*model.Graph)
	objects := make(map[string]schema.Object, len(keys))
	for _, object := range model.Graph.Objects {
		if key := keys[object.ID]; key != "" {
			objects[key] = object
		}
	}
	return objects
}

func sourceAttributesEqual(left, right map[string]string) bool {
	filtered := func(attributes map[string]string) map[string]string {
		result := map[string]string{}
		for key, value := range attributes {
			if strings.HasPrefix(key, "Java.") || slices.Contains([]string{
				"Name", "Code", "DataType", "Parameter.DataType", "ReturnType", "InitialValue", "DefaultValue",
				"Visibility", "Final", "ParameterType", "Multiplicity", "UML.ReturnMultiplicity", "Stereotype",
				"Attribute.Static", "Operation.Static", "Operation.Abstract", "Classifier.Abstract",
			}, key) {
				result[key] = value
			}
		}
		return result
	}
	left, right = filtered(left), filtered(right)
	if len(left) != len(right) {
		return false
	}
	for key, value := range left {
		if right[key] != value {
			return false
		}
	}
	return true
}

func writeModelChangesToJava(directory string, baseline, current schema.Model) error {
	baseObjects := declarationObjectMap(baseline)
	currentObjects := declarationObjectMap(current)
	changedTypes := map[string]bool{}
	markType := func(model schema.Model, object schema.Object) {
		for object.ID != "" {
			if object.Class == "Class" || object.Class == "Interface" {
				if key := object.Attributes[javaKey]; key != "" {
					changedTypes[key] = true
				}
				return
			}
			parent := model.Graph.Object(object.ParentID)
			if parent == nil {
				return
			}
			object = *parent
		}
	}
	for key, object := range currentObjects {
		previous := baseObjects[key]
		if previous.ID == "" || !sourceAttributesEqual(previous.Attributes, object.Attributes) {
			markType(current, object)
		}
	}
	for key, previous := range baseObjects {
		if currentObjects[key].ID == "" {
			markType(baseline, previous)
		}
	}
	temporary, err := os.MkdirTemp("", "schema-studio-java-sync-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temporary)
	project := filepath.Join(temporary, "project")
	if _, err := Generate(current, project); err != nil {
		return err
	}
	generated := map[string]string{}
	err = filepath.WalkDir(filepath.Join(project, "src"), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".java") {
			return nil
		}
		relative, err := filepath.Rel(filepath.Join(project, "src"), path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		generated[filepath.Clean(relative)] = string(data)
		return nil
	})
	if err != nil {
		return err
	}
	for key, object := range currentObjects {
		if object.Class != "Class" && object.Class != "Interface" {
			continue
		}
		if !changedTypes[key] {
			continue
		}
		previous := baseObjects[key]
		packagePath, err := packageName(object, objectMap(current))
		if err != nil {
			return err
		}
		relative := filepath.Join(filepath.FromSlash(strings.ReplaceAll(packagePath, ".", "/")), object.Code()+".java")
		targetPath := filepath.Join(directory, relative)
		if previousPath := previous.Attributes["Java.SourceFile"]; previousPath != "" {
			if absolute, absoluteErr := filepath.Abs(previousPath); absoluteErr == nil {
				targetPath = absolute
			}
		}
		source, ok := generated[filepath.Clean(relative)]
		if !ok {
			continue
		}
		if err := writeSourceFile(targetPath, []byte(source)); err != nil {
			return err
		}
	}
	for key, previous := range baseObjects {
		if (previous.Class != "Class" && previous.Class != "Interface") || currentObjects[key].ID != "" {
			continue
		}
		path := previous.Attributes["Java.SourceFile"]
		if path == "" {
			continue
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(directory, absolute)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			continue
		}
		if err := os.Remove(absolute); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func objectMap(model schema.Model) map[string]schema.Object {
	objects := make(map[string]schema.Object, len(model.Graph.Objects))
	for _, object := range model.Graph.Objects {
		objects[object.ID] = object
	}
	return objects
}

func writeSourceFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".java-sync-*")
	if err != nil {
		return err
	}
	temporaryPath := file.Name()
	defer os.Remove(temporaryPath)
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}
