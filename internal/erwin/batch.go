package erwin

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// Batch converts selected files and immediate members of selected directories.
func Batch(paths []string, destination string, options Options) ([]string, []string, error) {
	var sources []string
	seen := map[string]bool{}
	add := func(path string) {
		if !seen[path] && (strings.EqualFold(filepath.Ext(path), ".xml") || strings.EqualFold(filepath.Ext(path), ".erx")) {
			seen[path] = true
			sources = append(sources, path)
		}
	}
	for _, path := range paths {
		full, err := filepath.Abs(path)
		if err != nil {
			return nil, nil, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return nil, nil, err
		}
		if !info.IsDir() {
			add(full)
			continue
		}
		items, err := os.ReadDir(full)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range items {
			if item.Type().IsRegular() {
				add(filepath.Join(full, item.Name()))
			}
		}
	}
	if len(sources) == 0 || len(sources) > 100 {
		return nil, nil, fmt.Errorf("请选择 1 至 100 份 ERwin XML 或 ERX 文件")
	}
	output, err := os.OpenRoot(destination)
	if err != nil {
		return nil, nil, err
	}
	defer output.Close()
	var names, warnings []string
	committed := false
	defer func() {
		if !committed {
			for _, name := range names {
				_ = output.Remove(name)
			}
		}
	}()
	for _, path := range sources {
		models, err := Open(path, options)
		if err != nil {
			return nil, nil, fmt.Errorf("%s：%w", filepath.Base(path), err)
		}
		for _, model := range models {
			data, err := json.MarshalIndent(model, "", "  ")
			if err != nil {
				return nil, nil, err
			}
			name, file, err := createDocument(output, batchName(model))
			if err != nil {
				return nil, nil, err
			}
			names = append(names, name)
			_, writeErr := file.Write(data)
			closeErr := file.Close()
			if writeErr != nil {
				return nil, nil, writeErr
			}
			if closeErr != nil {
				return nil, nil, closeErr
			}
			for _, warning := range model.Source.Warnings {
				warnings = append(warnings, name+" · "+warning)
			}
		}
	}
	committed = true
	for i := range names {
		names[i] = filepath.Join(destination, names[i])
	}
	return names, warnings, nil
}

func createDocument(destination *os.Root, base string) (string, *os.File, error) {
	name := base + ".schema"
	for i := 2; ; i++ {
		file, err := destination.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if !os.IsExist(err) {
			return name, file, err
		}
		name = base + "-" + strconv.Itoa(i) + ".schema"
	}
}

func batchName(m schema.Model) string {
	name := strings.Map(func(r rune) rune {
		if r == '/' || r == ':' || r == '\\' || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, m.Name)
	name = strings.Trim(name, " .")
	runes := []rune(name)
	if len(runes) > 48 {
		name = string(runes[:48])
	}
	kind := "pdm"
	if m.Graph != nil {
		kind = m.Graph.Kind
	}
	return first(name, "ERwin") + "-" + kind
}
