package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type LibraryKey struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type LibraryItem struct {
	LibraryKey
	Revision string    `json:"revision"`
	Author   string    `json:"author"`
	Message  string    `json:"message"`
	When     time.Time `json:"when"`
	Blob     string    `json:"blob"`
}

func libraryKey(key *LibraryKey) (string, error) {
	if key == nil {
		return "", fmt.Errorf("请选择企业模型库中的资源")
	}
	switch key.Kind {
	case "reference", "template", "file":
	default:
		return "", fmt.Errorf("未知的库资源类型 %q", key.Kind)
	}
	name := key.Name
	if name != strings.TrimSpace(name) || name == "" || name == "." || name == ".." ||
		len(name) > 240 || strings.ContainsAny(name, "/\\") || strings.ContainsFunc(name, unicode.IsControl) {
		return "", fmt.Errorf("请输入有效的库资源名称")
	}
	return key.Kind + ":" + strings.ToLower(name), nil
}

func (s index) libraryCatalog() []LibraryItem {
	var entries []LibraryItem
	for _, versions := range s.Library {
		if len(versions) > 0 {
			entries = append(entries, versions[len(versions)-1])
		}
	}
	slices.SortFunc(entries, func(a, b LibraryItem) int {
		return strings.Compare(a.Kind+":"+a.Name, b.Kind+":"+b.Name)
	})
	return entries
}

func libraryFilePath(dir, digest string) string {
	return filepath.Join(dir, ".schemastudio-models", digest+".resource")
}

func (s *index) publishLibrary(a Action, model *schema.Model, author string) (*LibraryItem, error) {
	key, err := libraryKey(a.Library)
	if err != nil {
		return nil, err
	}
	message := strings.TrimSpace(a.Message)
	if message == "" || len(message) > 4096 {
		return nil, fmt.Errorf("请填写发布说明（最多 4096 字节）")
	}
	versions := s.Library[key]
	if len(versions) == 0 {
		if a.Base != "" {
			return nil, fmt.Errorf("模型库中没有要更新的资源")
		}
	} else if versions[len(versions)-1].Revision != a.Base {
		return nil, fmt.Errorf("资源已经有新版本，请刷新模型库后再发布")
	}
	var digest string
	if a.Library.Kind == "file" {
		if model != nil || len(a.Data) == 0 || len(a.Data) > 8<<20 {
			return nil, fmt.Errorf("请选择大小在 8 MB 以内的资源文件")
		}
		digest = hash(a.Data)
		err = storeBlob(libraryFilePath(a.Path, digest), a.Data, digest)
	} else {
		if model == nil || model.DocumentID == "" || len(a.Data) != 0 {
			return nil, fmt.Errorf("请选择要发布的模型")
		}
		if model.Graph != nil && model.Graph.Kind == "prj" {
			return nil, fmt.Errorf("企业模型库仅接受模型和资源文件")
		}
		if err := model.CheckShape(); err != nil {
			return nil, err
		}
		digest, err = storeSnapshot(a.Path, model)
	}
	if err != nil {
		return nil, err
	}
	if len(versions) > 0 && versions[len(versions)-1].Blob == digest {
		return nil, fmt.Errorf("内容与当前发布版本相同")
	}
	item := LibraryItem{LibraryKey: *a.Library, Revision: schema.NewID(), Author: author, Message: message, When: time.Now().UTC(), Blob: digest}
	if s.Library == nil {
		s.Library = map[string][]LibraryItem{}
	}
	s.Library[key] = append(versions, item)
	return &item, nil
}

func (s index) libraryVersions(resource *LibraryKey) ([]LibraryItem, error) {
	key, err := libraryKey(resource)
	if err != nil {
		return nil, err
	}
	versions := s.Library[key]
	if len(versions) == 0 {
		return nil, fmt.Errorf("模型库中没有此资源")
	}
	return versions, nil
}

func (s index) readLibrary(a Action) (Result, error) {
	versions, err := s.libraryVersions(a.Library)
	if err != nil {
		return Result{}, err
	}
	item := versions[len(versions)-1]
	if a.Revision != "" {
		i := slices.IndexFunc(versions, func(entry LibraryItem) bool { return entry.Revision == a.Revision })
		if i < 0 {
			return Result{}, fmt.Errorf("模型库中没有此资源版本")
		}
		item = versions[i]
	}
	if item.Kind == "file" {
		digest, err := hex.DecodeString(item.Blob)
		if err != nil || len(digest) != sha256.Size {
			return Result{}, fmt.Errorf("库文件的内容标识无效")
		}
		data, err := readFile(libraryFilePath(a.Path, item.Blob))
		if err != nil {
			return Result{}, err
		}
		if hash(data) != item.Blob {
			return Result{}, fmt.Errorf("库文件内容校验失败")
		}
		return Result{Item: &item, Data: data}, nil
	}
	model, err := readSnapshot(a.Path, item.Blob)
	if err != nil {
		return Result{}, err
	}
	if item.Kind == "template" {
		model.InstantiateTemplate()
	}
	return Result{Item: &item, Model: &model}, nil
}
