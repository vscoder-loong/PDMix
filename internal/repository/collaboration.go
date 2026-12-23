package repository

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type Role string

const (
	Read   Role = "Read"
	Submit Role = "Submit"
	Write  Role = "Write"
	Full   Role = "Full"
)

var ErrPermission = errors.New("当前仓库权限不允许执行此操作")

func (r Role) permits(operation string) bool {
	switch operation {
	case "catalog", "checkout", "glossary", "library", "libraryHistory", "readLibrary":
		return r == Read || r == Submit || r == Write || r == Full
	case "stage", "submit", "review":
		return r == Submit || r == Write || r == Full
	case "audit", "publishGlossary", "publishLibrary":
		return r == Full
	default:
		return r == Write || r == Full
	}
}

type PublishedGlossary struct {
	ID       string          `json:"id"`
	Author   string          `json:"author"`
	When     time.Time       `json:"when"`
	Glossary schema.Glossary `json:"glossary"`
}

func (s *index) publishGlossary(a Action, author string) error {
	if a.Glossary == nil || len(a.Glossary.Terms) == 0 {
		return fmt.Errorf("请先在当前模型中配置要发布的术语表")
	}
	if err := a.Glossary.Check(); err != nil {
		return err
	}
	if s.Glossary != nil && s.Glossary.ID != a.Base {
		return fmt.Errorf("仓库术语表已有更新，请刷新并核对后再发布")
	}
	s.Glossary = &PublishedGlossary{ID: schema.NewID(), Author: author, When: time.Now().UTC(), Glossary: *a.Glossary}
	return nil
}

type Event struct {
	When       time.Time `json:"when"`
	Author     string    `json:"author"`
	Operation  string    `json:"operation"`
	ModelID    string    `json:"modelID,omitempty"`
	Branch     string    `json:"branch,omitempty"`
	Revision   string    `json:"revision,omitempty"`
	Target     string    `json:"target,omitempty"`
	ChangeList string    `json:"changeList,omitempty"`
}

type VersionRef struct {
	ModelID  string `json:"modelID"`
	Branch   string `json:"branch"`
	Revision string `json:"revision"`
}

type Configuration struct {
	Name     string       `json:"name"`
	Comment  string       `json:"comment,omitempty"`
	Author   string       `json:"author"`
	When     time.Time    `json:"when"`
	Versions []VersionRef `json:"versions"`
}

type ChangeList struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Author   string     `json:"author"`
	When     time.Time  `json:"when"`
	Status   string     `json:"status"`
	Comment  string     `json:"comment,omitempty"`
	Reviewer string     `json:"reviewer,omitempty"`
	Decision string     `json:"decision,omitempty"`
	Versions []Revision `json:"versions"`
}

func (s index) catalogCollaboration(result *Result, author string, role Role) {
	result.Role = role
	if s.Glossary != nil {
		result.GlossaryID = s.Glossary.ID
	}
	for _, config := range s.Configurations {
		result.Configurations = append(result.Configurations, config)
	}
	slices.SortFunc(result.Configurations, func(a, b Configuration) int {
		return strings.Compare(a.Name, b.Name)
	})
	for _, list := range s.ChangeLists {
		if list.visible(author, role) {
			result.ChangeLists = append(result.ChangeLists, list)
		}
	}
	slices.SortFunc(result.ChangeLists, func(a, b ChangeList) int {
		if order := b.When.Compare(a.When); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
}

func (s index) configure(a Action, author string) error {
	name := strings.TrimSpace(a.Target)
	if name == "" || len(name) > 256 || len(a.Message) > 4096 {
		return fmt.Errorf("请输入有效的配置名称与说明")
	}
	if _, ok := s.Configurations[name]; ok {
		return fmt.Errorf("已存在同名配置")
	}
	members := slices.Clone(a.Versions)
	if len(members) == 0 {
		for id, doc := range s.Documents {
			if head := doc.Branches[a.Branch].Head; head != "" {
				members = append(members, VersionRef{ModelID: id, Branch: a.Branch, Revision: head})
			}
		}
	}
	if len(members) == 0 {
		return fmt.Errorf("配置至少需要一个模型版本")
	}
	seen := map[string]bool{}
	for i := range members {
		ref := &members[i]
		if ref.Branch == "" {
			ref.Branch = a.Branch
		}
		v, err := s.revision(Action{ModelID: ref.ModelID, Branch: ref.Branch, Revision: ref.Revision})
		if err != nil {
			return err
		}
		if seen[v.ID] {
			return fmt.Errorf("配置里含有重复版本")
		}
		seen[v.ID], ref.Revision = true, v.ID
	}
	slices.SortFunc(members, func(a, b VersionRef) int {
		if order := strings.Compare(a.ModelID, b.ModelID); order != 0 {
			return order
		}
		return strings.Compare(a.Revision, b.Revision)
	})
	s.Configurations[name] = Configuration{Name: name, Comment: strings.TrimSpace(a.Message), Author: author, When: time.Now().UTC(), Versions: members}
	return nil
}

func (l ChangeList) visible(author string, role Role) bool {
	return author != "" && (l.Author == author || (role.permits("approve") && l.Status != "draft"))
}

func (s index) review(a Action, author string, role Role) (Result, error) {
	list, ok := s.ChangeLists[a.ChangeList]
	if !ok || !list.visible(author, role) {
		return Result{}, fmt.Errorf("找不到可查看的变更列表")
	}
	result := Result{ChangeList: &list}
	if a.Revision != "" {
		for _, v := range list.Versions {
			if v.ID == a.Revision && v.ModelID == a.ModelID {
				model, err := readModel(a.Path, v)
				result.Revision = &v
				result.Model = &model
				return result, err
			}
		}
		return Result{}, fmt.Errorf("找不到该变更列表的模型版本")
	}
	return result, nil
}

func (s index) change(a Action, model *schema.Model, author string) (*ChangeList, error) {
	now := time.Now().UTC()
	list, exists := s.ChangeLists[a.ChangeList]
	if !exists {
		if a.Operation != "stage" || a.ChangeList != "" {
			return nil, fmt.Errorf("找不到变更列表")
		}
		title := strings.TrimSpace(a.Target)
		if title == "" || len(title) > 256 {
			return nil, fmt.Errorf("请输入变更列表标题")
		}
		list = ChangeList{ID: schema.NewID(), Author: author, Title: title, Status: "draft"}
	}
	note := strings.TrimSpace(a.Message)
	if len(note) > 4096 {
		return nil, fmt.Errorf("说明超过 4096 字节")
	}
	switch a.Operation {
	case "stage", "submit":
		if list.Author != author || (list.Status != "draft" && list.Status != "returned") {
			return nil, fmt.Errorf("该变更列表当前不可编辑")
		}
		if a.Operation == "stage" {
			if err := s.stage(a, &list, model, author, note, now); err != nil {
				return nil, err
			}
		} else {
			if len(list.Versions) == 0 {
				return nil, fmt.Errorf("请先添加要审查的模型")
			}
			list.Status, list.Comment = "submitted", note
			list.Reviewer, list.Decision = "", ""
		}
	case "approve", "return", "reject":
		if list.Status != "submitted" || list.Author == author {
			return nil, fmt.Errorf("由其他有审核权限的用户处理已提交的变更列表")
		}
		if a.Operation == "approve" {
			if err := s.approve(a.Path, list, now); err != nil {
				return nil, err
			}
		}
		if a.Operation != "approve" && note == "" {
			return nil, fmt.Errorf("请填写审查意见")
		}
		status := map[string]string{"approve": "approved", "return": "returned", "reject": "rejected"}
		list.Status, list.Reviewer, list.Decision = status[a.Operation], author, note
	}
	list.When = now
	s.ChangeLists[list.ID] = list
	return &list, nil
}

func (s index) stage(a Action, list *ChangeList, model *schema.Model, author, note string, now time.Time) error {
	if model == nil || model.DocumentID != a.ModelID || a.ModelID == "" || note == "" {
		return fmt.Errorf("请选择要提交审查的模型并填写版本说明")
	}
	if err := model.CheckShape(); err != nil {
		return err
	}
	branch, err := s.changeBranch(a.ModelID, a.Branch, a.Base, author)
	if err != nil {
		return err
	}
	digest, err := storeSnapshot(a.Path, model)
	if err != nil {
		return err
	}
	if revision, ok := s.Revisions[branch.Head]; ok && revision.Blob == digest {
		return fmt.Errorf("模型内容与当前版本一致")
	}
	v := Revision{ID: schema.NewID(), ModelID: a.ModelID, Parent: a.Base, Branch: a.Branch,
		Name: model.Name, Author: author, Message: note, When: now, Blob: digest}
	i := slices.IndexFunc(list.Versions, func(v Revision) bool { return v.ModelID == a.ModelID && v.Branch == a.Branch })
	if i < 0 {
		list.Versions = append(list.Versions, v)
	} else {
		list.Versions[i] = v
	}
	return nil
}

func (s index) changeBranch(modelID, name, expected, author string) (Branch, error) {
	doc, exists := s.Documents[modelID]
	if !exists && name == "main" && expected == "" {
		return Branch{}, nil
	}
	branch, ok := doc.Branches[name]
	if !ok {
		return Branch{}, fmt.Errorf("找不到待审模型的目标分支")
	}
	return branch, branch.canUpdate(expected, author)
}

func (s index) approve(dir string, list ChangeList, now time.Time) error {
	for _, v := range list.Versions {
		if _, err := s.changeBranch(v.ModelID, v.Branch, v.Parent, list.Author); err != nil {
			return fmt.Errorf("%s：%w", v.Name, err)
		}
		if _, err := readModel(dir, v); err != nil {
			return err
		}
	}
	for _, v := range list.Versions {
		doc, exists := s.Documents[v.ModelID]
		if !exists {
			doc = Document{ID: v.ModelID, Branches: map[string]Branch{}}
		}
		v.When = now
		s.publish(doc, doc.Branches[v.Branch], v)
	}
	return nil
}
