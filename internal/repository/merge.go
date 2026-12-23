package repository

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func (s index) ancestors(modelID, head string) map[string]int {
	distances := map[string]int{}
	type node struct {
		id       string
		distance int
	}
	queue := []node{{head, 0}}
	for i := 0; i < len(queue); i++ {
		item := queue[i]
		if _, visited := distances[item.id]; visited {
			continue
		}
		revision, exists := s.Revisions[item.id]
		if !exists || revision.ModelID != modelID {
			continue
		}
		distances[item.id] = item.distance
		if revision.Parent != "" {
			queue = append(queue, node{revision.Parent, item.distance + 1})
		}
		if revision.Integrated != "" {
			queue = append(queue, node{revision.Integrated, item.distance + 1})
		}
	}
	return distances
}

func (s index) history(modelID, branch string) []Revision {
	head := s.Documents[modelID].Branches[branch].Head
	var versions []Revision
	for id := range s.ancestors(modelID, head) {
		versions = append(versions, s.Revisions[id])
	}
	slices.SortFunc(versions, func(a, b Revision) int {
		if a.ID == b.ID {
			return 0
		}
		if a.ID == head {
			return -1
		}
		if b.ID == head {
			return 1
		}
		if order := b.When.Compare(a.When); order != 0 {
			return order
		}
		return strings.Compare(a.ID, b.ID)
	})
	return versions
}

func (s index) merge(a Action, author string) (*Revision, error) {
	doc := s.Documents[a.ModelID]
	branch, exists := doc.Branches[a.Branch]
	if !exists {
		return nil, fmt.Errorf("仓库中没有所选分支")
	}
	if err := branch.canUpdate(a.Base, author); err != nil {
		return nil, err
	}
	source := doc.Branches[a.Target]
	if source.Head == "" || source.Head == branch.Head {
		return nil, fmt.Errorf("请选择包含新版本的来源分支")
	}
	incoming := s.ancestors(a.ModelID, source.Head)
	if _, ok := incoming[branch.Head]; ok {
		revision := s.Revisions[source.Head]
		branch.Head = source.Head
		doc.Branches[a.Branch] = branch
		if a.Branch == "main" {
			doc.Name = revision.Name
		}
		s.Documents[doc.ID] = doc
		return &revision, nil
	}
	current := s.ancestors(a.ModelID, branch.Head)
	if _, ok := current[source.Head]; ok {
		return nil, fmt.Errorf("当前分支已包含来源分支的修改")
	}
	base, shortest, ambiguous := "", len(incoming)+len(current), false
	for id, leftDistance := range current {
		if rightDistance, found := incoming[id]; found {
			if path := leftDistance + rightDistance; path < shortest {
				base, shortest, ambiguous = id, path, false
			} else if path == shortest {
				ambiguous = true
			}
		}
	}
	if base == "" || ambiguous {
		return nil, fmt.Errorf("无法确定唯一的共同版本，请比较后手动整合")
	}
	var models [3]schema.Model
	for i, id := range []string{base, branch.Head, source.Head} {
		model, err := readModel(a.Path, s.Revisions[id])
		if err != nil {
			return nil, err
		}
		models[i] = model
	}
	merged, err := schema.Integrate(models[0], models[1], models[2])
	if err != nil {
		return nil, err
	}
	digest, err := storeSnapshot(a.Path, &merged)
	if err != nil {
		return nil, err
	}
	message := strings.TrimSpace(a.Message)
	if message == "" {
		message = "合并分支 " + a.Target
	}
	if len(message) > 4096 {
		return nil, fmt.Errorf("版本说明超过 4096 字节")
	}
	revision := Revision{ID: schema.NewID(), ModelID: a.ModelID, Parent: branch.Head, Integrated: source.Head, Branch: a.Branch,
		Author: author, Name: merged.Name, Blob: digest, Message: message, When: time.Now().UTC()}
	s.publish(doc, branch, revision)
	return &revision, nil
}
