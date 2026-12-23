package schema

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Term struct {
	Name        string   `json:"name"`
	Code        string   `json:"code,omitempty"`
	Category    string   `json:"category,omitempty"`
	Description string   `json:"description,omitempty"`
	URL         string   `json:"url,omitempty"`
	Synonyms    []string `json:"synonyms,omitempty"`
	Related     []string `json:"related,omitempty"`
}

type Glossary struct {
	Name  string `json:"name"`
	Terms []Term `json:"terms"`
}

type termMatch struct {
	text    string
	term    Term
	synonym bool
}

func normalizeTerm(s string) string {
	return strings.ToLower(strings.Join(strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	}), " "))
}

func (g Glossary) termIndex() (map[string]termMatch, error) {
	if strings.TrimSpace(g.Name) == "" || len(g.Terms) > 10000 {
		return nil, fmt.Errorf("术语表需要名称，最多包含 10000 条术语")
	}
	entries := map[string]termMatch{}
	approved := map[string]bool{}
	for _, t := range g.Terms {
		name := normalizeTerm(t.Name)
		if name == "" || len(t.Name) > 1024 || len(t.Synonyms) > 100 || len(t.Related) > 100 || approved[name] {
			return nil, fmt.Errorf("术语名称 %q 无效或重复", t.Name)
		}
		approved[name] = true
		names := []string{t.Name}
		if t.Code != "" {
			names = append(names, t.Code)
		}
		for _, entry := range append(names, t.Synonyms...) {
			key := normalizeTerm(entry)
			existing, ok := entries[key]
			if key == "" || (ok && existing.term.Name != t.Name) {
				return nil, fmt.Errorf("名称或同义词 %q 重复或无效", entry)
			}
			if !ok {
				entries[key] = termMatch{entry, t, entry != t.Name && entry != t.Code}
			}
		}
	}
	for _, t := range g.Terms {
		for _, other := range t.Related {
			if !approved[normalizeTerm(other)] {
				return nil, fmt.Errorf("术语 %q 引用的相关术语 %q 不存在", t.Name, other)
			}
		}
	}
	return entries, nil
}

func (g Glossary) Check() error {
	_, err := g.termIndex()
	return err
}

func (g Glossary) Suggest(prefix string) ([]Term, error) {
	entries, err := g.termIndex()
	if err != nil {
		return nil, err
	}
	var matches []Term
	seen := map[string]bool{}
	query := normalizeTerm(prefix)
	for key, entry := range entries {
		if strings.HasPrefix(key, query) && !seen[entry.term.Name] {
			seen[entry.term.Name] = true
			matches = append(matches, entry.term)
		}
	}
	slices.SortFunc(matches, func(a, b Term) int {
		return strings.Compare(a.Name, b.Name)
	})
	return matches[:min(50, len(matches))], nil
}

func (m Model) validateGlossary() []Issue {
	if m.Glossary == nil || len(m.Glossary.Terms) == 0 {
		return nil
	}
	entries, err := m.Glossary.termIndex()
	if err != nil {
		return []Issue{{Severity: "error", Message: err.Error()}}
	}
	firstRune := map[rune][]termMatch{}
	for key, match := range entries {
		match.text = key
		initial, _ := utf8.DecodeRuneInString(key)
		firstRune[initial] = append(firstRune[initial], match)
	}
	for key, group := range firstRune {
		slices.SortFunc(group, func(a, b termMatch) int {
			if diff := len(b.text) - len(a.text); diff != 0 {
				return diff
			}
			return strings.Compare(a.text, b.text)
		})
		firstRune[key] = group
	}
	var issues []Issue
	check := func(id, label string) {
		for _, problem := range glossaryProblems(label, firstRune) {
			issues = append(issues, Issue{Severity: "warning", ObjectID: id, Message: fmt.Sprintf("%s：%s", label, problem)})
		}
	}
	if m.Graph != nil {
		for _, o := range m.Graph.Objects {
			if o.IsNavigatorObject() && !o.IsDiagram() {
				check(o.ID, o.Name())
			}
		}
	} else {
		for _, t := range m.Tables {
			check(t.ID, t.Name)
			for _, c := range t.Columns {
				check(c.ID, c.Name)
			}
		}
		for _, v := range m.Views {
			check(v.ID, v.Name)
		}
		for _, d := range m.Domains {
			check(d.ID, d.Name)
		}
		for _, o := range m.PhysicalObjects {
			if o.IsNavigatorObject() {
				check(o.ID, o.Name())
			}
		}
	}
	return issues
}

func glossaryProblems(label string, index map[rune][]termMatch) []string {
	label = normalizeTerm(label)
	var problems []string
	var missing strings.Builder
	flush := func() {
		if term := strings.TrimSpace(missing.String()); term != "" {
			problems = append(problems, fmt.Sprintf("术语表缺少 %q", term))
		}
		missing.Reset()
	}
	for label != "" {
		initial, size := utf8.DecodeRuneInString(label)
		if initial == ' ' {
			flush()
			label = label[1:]
			continue
		}
		found := false
		for _, match := range index[initial] {
			remainder, prefix := strings.CutPrefix(label, match.text)
			if !prefix || (!unicode.Is(unicode.Han, initial) && remainder != "" && !strings.HasPrefix(remainder, " ")) {
				continue
			}
			flush()
			if match.synonym {
				problems = append(problems, fmt.Sprintf("用标准术语 %q 替换同义词 %q", match.term.Name, match.text))
			}
			label, found = remainder, true
			break
		}
		if found {
			continue
		}
		if !unicode.Is(unicode.Han, initial) {
			word, rest, _ := strings.Cut(label, " ")
			missing.WriteString(word)
			flush()
			label = rest
		} else {
			missing.WriteRune(initial)
			label = label[size:]
		}
	}
	flush()
	return problems
}
