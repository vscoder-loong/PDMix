package repository

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

//go:embed portal.html
var portalSource string

var portalTemplate = template.Must(template.New("portal").Parse(portalSource))

type portalLink struct {
	Label string
	URL   string
}

type portalPage struct {
	User                 string
	Role                 Role
	Query                string
	Model                *schema.Model
	Selected             *Revision
	Branch               string
	Documents            []portalLink
	Branches             []portalLink
	Versions             []portalLink
	Objects              []portalLink
	Saved                []Configuration
	Changes              []ChangeList
	Audit                []Event
	Comparison           []schema.Change
	CompareTo            string
	Traces               []schema.DependencyNode
	ObjectID             string
	ObjectName           string
	Comment              string
	Description          string
	CanEdit              bool
	MaintainsDescription bool
	Error                string
}

func modelURL(modelID, branch, version string, more ...string) string {
	query := url.Values{"model": {modelID}, "branch": {branch}}
	if version != "" {
		query.Set("version", version)
	}
	for i := 0; i < len(more); i += 2 {
		query.Set(more[i], more[i+1])
	}
	return "/?" + query.Encode()
}

func (s *server) portal(w http.ResponseWriter, r *http.Request, author string, role Role) {
	if r.URL.Path == "/compose" {
		s.compose(w, r, author, role)
		return
	}
	if r.URL.Path != "/" && r.URL.Path != "/download" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "请使用 GET", http.StatusMethodNotAllowed)
		return
	}
	page, err := s.page(r.URL.Query(), author, role)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if r.URL.Path == "/download" {
		if page.Model == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Disposition", `attachment; filename="model.schema"`)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(page.Model)
		return
	}
	var rendered bytes.Buffer
	if err := portalTemplate.Execute(&rendered, page); err != nil {
		http.Error(w, "无法显示模型", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
	_, _ = w.Write(rendered.Bytes())
}

func (s *server) page(query url.Values, author string, role Role) (portalPage, error) {
	page := portalPage{User: author, Role: role, Query: strings.TrimSpace(query.Get("q")), Branch: query.Get("branch")}
	if page.Branch == "" {
		page.Branch = "main"
	}
	state, err := load(s.dir)
	if err != nil {
		return page, fmt.Errorf("无法读取仓库")
	}
	modelID := query.Get("model")
	catalog := state.catalog(modelID, page.Branch)
	state.catalogCollaboration(&catalog, author, role)
	page.Saved, page.Changes = catalog.Configurations, catalog.ChangeLists
	if query.Get("audit") == "1" && role == Full {
		page.Audit = slices.Clone(state.Events)
		slices.Reverse(page.Audit)
		page.Audit = page.Audit[:min(200, len(page.Audit))]
	}
	for _, doc := range catalog.Documents {
		page.Documents = append(page.Documents, portalLink{doc.Name, modelURL(doc.ID, "main", "")})
	}
	a := Action{Path: s.dir, ModelID: modelID, Branch: page.Branch, Revision: query.Get("version")}
	if modelID != "" {
		if err := s.modelPage(&page, query, state, catalog, a); err != nil {
			return page, err
		}
	}
	if page.Query != "" || query.Get("direction") != "" {
		models, err := s.heads(catalog.Documents, page.Model)
		if err != nil {
			return page, err
		}
		graph := schema.Dependencies(models)
		if keyword := strings.ToLower(page.Query); keyword != "" {
			for _, n := range graph.Objects() {
				if strings.Contains(strings.ToLower(n.Name), keyword) {
					branch, version := "main", ""
					if n.Location.DocumentID == modelID && page.Selected != nil {
						branch, version = a.Branch, page.Selected.ID
					}
					page.Objects = append(page.Objects, portalLink{n.Model + " / " + n.Name, modelURL(n.Location.DocumentID, branch, version, "object", n.Location.ObjectID)})
					if len(page.Objects) >= 300 {
						break
					}
				}
			}
		}
		if direction := query.Get("direction"); direction != "" {
			page.Traces, err = graph.Trace(schema.ObjectLocation{DocumentID: modelID, ObjectID: page.ObjectID}, direction, nil)
			if err != nil {
				return page, err
			}
		}
	}
	return page, nil
}

func (s *server) modelPage(page *portalPage, query url.Values, state index, catalog Result, a Action) error {
	rev, err := state.revision(a)
	if err != nil {
		return err
	}
	m, err := readModel(s.dir, rev)
	if err != nil {
		return fmt.Errorf("无法读取所选模型")
	}
	page.Model, page.Selected = &m, &rev
	doc := state.Documents[a.ModelID]
	for branch := range doc.Branches {
		page.Branches = append(page.Branches, portalLink{branch, modelURL(doc.ID, branch, "")})
	}
	slices.SortFunc(page.Branches, func(a, b portalLink) int { return strings.Compare(a.Label, b.Label) })
	for _, v := range catalog.History {
		page.Versions = append(page.Versions, portalLink{v.When.Local().Format("2006-01-02 15:04:05") + " · " + v.Message, modelURL(doc.ID, a.Branch, v.ID)})
	}
	page.ObjectID = query.Get("object")
	for _, n := range schema.Dependencies([]schema.Model{m}).Objects() {
		if page.Query == "" && len(page.Objects) < 300 {
			page.Objects = append(page.Objects, portalLink{n.Name, modelURL(doc.ID, a.Branch, rev.ID, "object", n.Location.ObjectID)})
		}
		if n.Location.ObjectID == page.ObjectID {
			page.ObjectName = n.Name
			comment, description := comments(&m, page.ObjectID)
			if comment != nil {
				page.Comment = *comment
				page.CanEdit = page.Role.permits("commit") && rev.ID == doc.Branches[a.Branch].Head
			}
			if description != nil {
				page.MaintainsDescription = true
				page.Description = *description
			}
		}
	}
	if page.CompareTo = query.Get("compare"); page.CompareTo != "" {
		a.Revision = page.CompareTo
		old, err := state.revision(a)
		if err != nil {
			return err
		}
		before, err := readModel(s.dir, old)
		if err != nil {
			return err
		}
		page.Comparison, err = schema.CompareModels(before, m)
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *server) heads(docs []Document, selected *schema.Model) ([]schema.Model, error) {
	models := make([]schema.Model, 0, len(docs))
	state, err := load(s.dir)
	if err != nil {
		return nil, err
	}
	for _, doc := range docs {
		if selected != nil && selected.DocumentID == doc.ID {
			models = append(models, *selected)
			continue
		}
		revision, ok := state.Revisions[doc.Branches["main"].Head]
		if !ok {
			continue
		}
		model, err := readModel(s.dir, revision)
		if err != nil {
			return nil, err
		}
		models = append(models, model)
	}
	return models, nil
}

func comments(model *schema.Model, id string) (*string, *string) {
	if t := model.Table(id); t != nil {
		return &t.Comment, nil
	}
	for i := range model.Tables {
		if c := model.Tables[i].Column(id); c != nil {
			return &c.Comment, nil
		}
	}
	if v := model.View(id); v != nil {
		return &v.Comment, nil
	}
	for i := range model.Domains {
		if model.Domains[i].ID == id {
			return &model.Domains[i].Comment, nil
		}
	}
	for _, o := range model.PhysicalObjects {
		if o.ID == id && o.IsNavigatorObject() {
			comment, description := o.Attributes["Comment"], o.Attributes["Description"]
			return &comment, &description
		}
	}
	if model.Graph != nil {
		if o := model.Graph.Object(id); o != nil && o.IsNavigatorObject() {
			comment, description := o.Attributes["Comment"], o.Attributes["Description"]
			return &comment, &description
		}
	}
	return nil, nil
}

func (s *server) compose(w http.ResponseWriter, r *http.Request, author string, role Role) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "请使用 POST", http.StatusMethodNotAllowed)
		return
	}
	if !role.permits("commit") || !sameOrigin(r) {
		http.Error(w, ErrPermission.Error(), http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "无法读取对象说明", http.StatusBadRequest)
		return
	}
	a := Action{Operation: "checkout", Path: s.dir, ModelID: r.PostForm.Get("model"), Branch: r.PostForm.Get("branch"), Revision: r.PostForm.Get("version")}
	context, err := run(a, nil, author, role)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	id := r.PostForm.Get("object")
	comment, description := comments(context.Model, id)
	if comment == nil {
		http.Error(w, "该对象没有可编辑的备注", http.StatusBadRequest)
		return
	}
	*comment = r.PostForm.Get("comment")
	if description != nil {
		*description = r.PostForm.Get("description")
		var o *schema.Object
		if context.Model.Graph != nil {
			o = context.Model.Graph.Object(id)
		} else {
			for i := range context.Model.PhysicalObjects {
				if context.Model.PhysicalObjects[i].ID == id {
					o = &context.Model.PhysicalObjects[i]
					break
				}
			}
		}
		if o.Attributes == nil {
			o.Attributes = map[string]string{}
		}
		o.Attributes["Comment"], o.Attributes["Description"] = *comment, *description
	}
	a.Operation, a.Base, a.Message = "commit", context.Revision.ID, r.PostForm.Get("message")
	if _, err := run(a, context.Model, author, role); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, modelURL(a.ModelID, a.Branch, "", "object", id), http.StatusSeeOther)
}

func sameOrigin(r *http.Request) bool {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	origin, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && origin.Scheme == scheme && strings.EqualFold(origin.Host, r.Host)
}
