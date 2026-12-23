package repository

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const (
	indexName = ".schemastudio-repository.json"
	limit     = 64 << 20
)

type Revision struct {
	ID         string    `json:"id"`
	ModelID    string    `json:"modelID"`
	Parent     string    `json:"parent,omitempty"`
	Integrated string    `json:"integrated,omitempty"`
	Branch     string    `json:"branch"`
	Name       string    `json:"name"`
	Author     string    `json:"author"`
	Message    string    `json:"message"`
	When       time.Time `json:"when"`
	Blob       string    `json:"blob"`
	Frozen     bool      `json:"frozen,omitempty"`
}

type Branch struct {
	Head     string `json:"head"`
	LockedBy string `json:"lockedBy,omitempty"`
}

type Document struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Branches map[string]Branch `json:"branches"`
}

type index struct {
	Glossary       *PublishedGlossary       `json:"glossary,omitempty"`
	Library        map[string][]LibraryItem `json:"library,omitempty"`
	Version        int                      `json:"version"`
	Documents      map[string]Document      `json:"documents"`
	Revisions      map[string]Revision      `json:"revisions"`
	Configurations map[string]Configuration `json:"configurations,omitempty"`
	ChangeLists    map[string]ChangeList    `json:"changeLists,omitempty"`
	Events         []Event                  `json:"events,omitempty"`
}

type Action struct {
	Glossary   *schema.Glossary `json:"glossary,omitempty"`
	Library    *LibraryKey      `json:"library,omitempty"`
	Data       []byte           `json:"data,omitempty"`
	Operation  string           `json:"operation"`
	Path       string           `json:"path"`
	ModelID    string           `json:"modelID"`
	Branch     string           `json:"branch"`
	Base       string           `json:"base"`
	Target     string           `json:"target"`
	Revision   string           `json:"revision"`
	Message    string           `json:"message"`
	ChangeList string           `json:"changeList"`
	Versions   []VersionRef     `json:"versions"`
}

type Result struct {
	Glossary       *PublishedGlossary `json:"glossary,omitempty"`
	GlossaryID     string             `json:"glossaryID,omitempty"`
	Documents      []Document         `json:"documents,omitempty"`
	History        []Revision         `json:"history,omitempty"`
	Revision       *Revision          `json:"revision,omitempty"`
	Model          *schema.Model      `json:"model,omitempty"`
	Configurations []Configuration    `json:"configurations,omitempty"`
	ChangeLists    []ChangeList       `json:"changeLists,omitempty"`
	ChangeList     *ChangeList        `json:"changeList,omitempty"`
	Events         []Event            `json:"events,omitempty"`
	Role           Role               `json:"role,omitempty"`
	Library        []LibraryItem      `json:"library,omitempty"`
	LibraryHistory []LibraryItem      `json:"libraryHistory,omitempty"`
	Item           *LibraryItem       `json:"item,omitempty"`
	Data           []byte             `json:"data,omitempty"`
}

func Run(action Action, model *schema.Model, author string) (Result, error) {
	if action.Operation == "publishGlossary" || action.Operation == "publishLibrary" {
		return run(action, model, author, Full)
	}
	return run(action, model, author, Write)
}

func run(action Action, model *schema.Model, author string, role Role) (Result, error) {
	if !role.permits(action.Operation) {
		return Result{}, ErrPermission
	}
	if action.Path == "" {
		return Result{}, fmt.Errorf("请选择模型仓库目录")
	}
	info, err := os.Stat(action.Path)
	if err != nil {
		return Result{}, err
	}
	if !info.IsDir() {
		return Result{}, fmt.Errorf("请选择模型仓库目录")
	}
	if action.Branch == "" {
		action.Branch = "main"
	}
	if !validBranch(action.Branch) {
		return Result{}, fmt.Errorf("分支名称无效")
	}
	switch action.Operation {
	case "catalog", "checkout", "review", "audit", "glossary", "library", "libraryHistory", "readLibrary":
		state, err := load(action.Path)
		if err != nil {
			return Result{}, err
		}
		if action.Operation == "catalog" {
			result := state.catalog(action.ModelID, action.Branch)
			state.catalogCollaboration(&result, author, role)
			return result, nil
		}
		if action.Operation == "audit" {
			return Result{Events: state.Events}, nil
		}
		if action.Operation == "library" {
			return Result{Library: state.libraryCatalog(), Role: role}, nil
		}
		if action.Operation == "libraryHistory" {
			history, err := state.libraryVersions(action.Library)
			return Result{LibraryHistory: history}, err
		}
		if action.Operation == "readLibrary" {
			return state.readLibrary(action)
		}
		if action.Operation == "glossary" {
			if state.Glossary == nil {
				return Result{}, fmt.Errorf("仓库还没有发布企业术语表")
			}
			return Result{Glossary: state.Glossary}, nil
		}
		if action.Operation == "review" {
			return state.review(action, author, role)
		}
		v, err := state.revision(action)
		if err != nil {
			return Result{}, err
		}
		m, err := readModel(action.Path, v)
		return Result{Revision: &v, Model: &m}, err
	case "init", "commit", "branch", "merge", "lock", "unlock", "freeze", "configure", "stage", "submit", "approve", "return", "reject", "publishGlossary", "publishLibrary":
	default:
		return Result{}, fmt.Errorf("未知的仓库操作 %q", action.Operation)
	}
	if strings.TrimSpace(author) == "" {
		return Result{}, fmt.Errorf("无法确定当前系统用户")
	}
	lock, err := os.OpenFile(filepath.Join(action.Path, ".schemastudio-repository.lock"), os.O_RDWR|os.O_CREATE, 0660)
	if err != nil {
		return Result{}, err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return Result{}, fmt.Errorf("另一个进程正在写入模型仓库，请重试")
		}
		return Result{}, err
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	state, err := load(action.Path)
	if action.Operation == "init" {
		if errors.Is(err, os.ErrNotExist) {
			state = index{Version: 1, Documents: map[string]Document{}, Revisions: map[string]Revision{}}
			if err := os.MkdirAll(filepath.Join(action.Path, ".schemastudio-models"), 0770); err != nil {
				return Result{}, err
			}
			return Result{}, state.save(action.Path)
		}
		return Result{}, err
	}
	if err != nil {
		return Result{}, err
	}
	var result Result
	switch action.Operation {
	case "commit":
		result.Revision, err = state.commit(action, model, author)
	case "merge":
		result.Revision, err = state.merge(action, author)
	case "configure":
		err = state.configure(action, author)
	case "publishGlossary":
		err = state.publishGlossary(action, author)
		result.Glossary = state.Glossary
	case "publishLibrary":
		result.Item, err = state.publishLibrary(action, model, author)
	case "stage", "submit", "approve", "return", "reject":
		result.ChangeList, err = state.change(action, model, author)
	default:
		err = state.update(action, author, role)
	}
	if err == nil {
		state.Events = append(state.Events, Event{When: time.Now().UTC(), Author: author, Operation: action.Operation, ModelID: action.ModelID, Branch: action.Branch,
			Target: action.Target, ChangeList: action.ChangeList})
		if result.Revision != nil {
			state.Events[len(state.Events)-1].ModelID = result.Revision.ModelID
			state.Events[len(state.Events)-1].Revision = result.Revision.ID
		}
		if result.ChangeList != nil {
			state.Events[len(state.Events)-1].ChangeList = result.ChangeList.ID
		}
		if result.Item != nil {
			event := &state.Events[len(state.Events)-1]
			event.Target, event.Revision = result.Item.Name, result.Item.Revision
		}
		err = state.save(action.Path)
	}
	if err != nil {
		return Result{}, err
	}
	return result, nil
}

func load(dir string) (index, error) {
	var state index
	data, err := readFile(filepath.Join(dir, indexName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("目录里没有 PDMix 仓库：%w", err)
		}
		return state, err
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, fmt.Errorf("仓库索引无法解析：%w", err)
	}
	if state.Version != 1 || state.Documents == nil || state.Revisions == nil {
		return state, fmt.Errorf("仓库索引版本或结构无效")
	}
	if state.Configurations == nil {
		state.Configurations = map[string]Configuration{}
	}
	if state.ChangeLists == nil {
		state.ChangeLists = map[string]ChangeList{}
	}
	return state, nil
}

func readFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	result, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err == nil && len(result) > limit {
		err = fmt.Errorf("仓库文件超出 64 MB 上限")
	}
	return result, err
}

func (s index) save(dir string) error {
	content, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return replaceFile(filepath.Join(dir, indexName), content)
}

func replaceFile(path string, content []byte) error {
	return replaceFileWithMode(path, content, 0660)
}

func replaceFileWithMode(path string, content []byte, mode os.FileMode) error {
	if len(content) > limit {
		return fmt.Errorf("仓库文件超出 64 MB 上限")
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".schemastudio-tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if _, err := file.Write(content); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (s index) catalog(modelID, branch string) Result {
	result := Result{}
	for _, doc := range s.Documents {
		result.Documents = append(result.Documents, doc)
	}
	slices.SortFunc(result.Documents, func(a, b Document) int {
		if order := strings.Compare(a.Name, b.Name); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	result.History = s.history(modelID, branch)
	return result
}

func (s index) revision(a Action) (Revision, error) {
	id := a.Revision
	if id == "" {
		id = s.Documents[a.ModelID].Branches[a.Branch].Head
	}
	head := s.Documents[a.ModelID].Branches[a.Branch].Head
	if _, reachable := s.ancestors(a.ModelID, head)[id]; reachable {
		return s.Revisions[id], nil
	}
	return Revision{}, fmt.Errorf("所选版本不在该分支")
}

func blobPath(dir, key string) string {
	return filepath.Join(dir, ".schemastudio-models", key+".schema")
}

func hash(content []byte) string {
	digest := sha256.Sum256(content)
	return hex.EncodeToString(digest[:])
}

func readModel(dir string, revision Revision) (schema.Model, error) {
	model, err := readSnapshot(dir, revision.Blob)
	if err == nil && model.DocumentID != revision.ModelID {
		err = fmt.Errorf("版本与仓库模型的标识不一致")
	}
	return model, err
}

func readSnapshot(dir, blob string) (schema.Model, error) {
	digest, err := hex.DecodeString(blob)
	if err != nil || len(digest) != sha256.Size {
		return schema.Model{}, fmt.Errorf("仓库版本的内容标识无效")
	}
	data, err := readFile(blobPath(dir, blob))
	if err != nil {
		return schema.Model{}, err
	}
	if hash(data) != blob {
		return schema.Model{}, fmt.Errorf("仓库版本内容校验失败")
	}
	return schema.Decode(data)
}

func (s *index) commit(a Action, model *schema.Model, author string) (*Revision, error) {
	if model == nil || model.DocumentID == "" || (a.ModelID != "" && a.ModelID != model.DocumentID) {
		return nil, fmt.Errorf("请选择要签入的模型")
	}
	if err := model.CheckShape(); err != nil {
		return nil, err
	}
	message := strings.TrimSpace(a.Message)
	if message == "" || len(message) > 4096 {
		return nil, fmt.Errorf("请输入版本说明（最多 4096 字节）")
	}
	doc, exists := s.Documents[model.DocumentID]
	if !exists {
		if a.Branch != "main" {
			return nil, fmt.Errorf("先将新模型签入 main 分支")
		}
		doc = Document{ID: model.DocumentID, Branches: map[string]Branch{"main": {}}}
	}
	branch, exists := doc.Branches[a.Branch]
	if !exists {
		return nil, fmt.Errorf("仓库中没有所选分支")
	}
	if err := branch.canUpdate(a.Base, author); err != nil {
		return nil, err
	}
	digest, err := storeSnapshot(a.Path, model)
	if err != nil {
		return nil, err
	}
	if current, ok := s.Revisions[branch.Head]; ok && current.Blob == digest {
		return nil, fmt.Errorf("模型内容与当前版本一致")
	}
	v := Revision{ID: schema.NewID(), ModelID: model.DocumentID, Parent: branch.Head, Branch: a.Branch,
		Name: model.Name, Author: author, Message: message, When: time.Now().UTC(), Blob: digest}
	s.publish(doc, branch, v)
	return &v, nil
}

func storeSnapshot(dir string, model *schema.Model) (string, error) {
	data, err := json.Marshal(model)
	if err != nil {
		return "", err
	}
	digest := hash(data)
	return digest, storeBlob(blobPath(dir, digest), data, digest)
}

func storeBlob(target string, data []byte, digest string) error {
	if existing, err := readFile(target); errors.Is(err, os.ErrNotExist) {
		if err := replaceFile(target, data); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if hash(existing) != digest {
		return fmt.Errorf("仓库中已有同名文件，但内容不符")
	}
	return nil
}

func (s *index) publish(doc Document, branch Branch, v Revision) {
	branch.Head = v.ID
	if v.Branch == "main" || doc.Name == "" {
		doc.Name = v.Name
	}
	doc.Branches[v.Branch] = branch
	s.Documents[doc.ID], s.Revisions[v.ID] = doc, v
}

func (s *index) update(a Action, author string, role Role) error {
	doc := s.Documents[a.ModelID]
	branch, exists := doc.Branches[a.Branch]
	if !exists {
		return fmt.Errorf("仓库中没有所选分支")
	}
	if a.Operation != "branch" && a.Operation != "unlock" {
		if err := branch.canUpdate(a.Base, author); err != nil {
			return err
		}
	}
	switch a.Operation {
	case "branch":
		v, err := s.revision(a)
		if err != nil {
			return err
		}
		target := strings.TrimSpace(a.Target)
		if !validBranch(target) {
			return fmt.Errorf("请输入有效的分支名称")
		}
		if _, exists := doc.Branches[target]; exists {
			return fmt.Errorf("分支 %q 已存在", target)
		}
		doc.Branches[target] = Branch{Head: v.ID}
		return nil
	case "lock":
		branch.LockedBy = author
	case "unlock":
		if branch.LockedBy != author && role != Full {
			return fmt.Errorf("需要由加锁用户解除锁定")
		}
		branch.LockedBy = ""
	case "freeze":
		v, err := s.revision(a)
		if err != nil {
			return err
		}
		v.Frozen = true
		s.Revisions[v.ID] = v
		return nil
	}
	doc.Branches[a.Branch] = branch
	s.Documents[doc.ID] = doc
	return nil
}

func (b Branch) canUpdate(expected, author string) error {
	if b.Head != expected {
		return fmt.Errorf("分支已有其他版本，请刷新仓库并比较变更")
	}
	if b.LockedBy != "" && b.LockedBy != author {
		return fmt.Errorf("分支已由 %s 锁定", b.LockedBy)
	}
	return nil
}

func validBranch(name string) bool {
	return len(name) > 0 && len(name) <= 80 && !strings.ContainsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_' && r != '-' && r != '.'
	})
}
