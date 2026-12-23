// Package workitems links requirements to Azure DevOps work items.
package workitems

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type Connection struct {
	Endpoint string `json:"endpoint"`
	Token    string `json:"token"`
	Version  string `json:"version"`
}

// FieldMapping maps an RQM attribute name to an Azure DevOps field reference name.
type FieldMapping map[string]string

type item struct {
	ID     int            `json:"id"`
	Rev    int            `json:"rev"`
	Values map[string]any `json:"fields"`
	Links  []struct {
		Kind string `json:"rel"`
		URL  string `json:"url"`
	} `json:"relations"`
}

func (i item) text(name string) string {
	if value, ok := i.Values["System."+name].(string); ok {
		return value
	}
	return ""
}

const prefix = "AzureDevOps."

var apiVersion = regexp.MustCompile("^[0-9]+\\.[0-9]+$")
var mappingKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)
var fieldReference = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

func DefaultMapping() FieldMapping {
	return FieldMapping{"Requirement.Title": "System.Title", "Description": "System.Description"}
}

// ParseMapping reads one RQM attribute = Azure DevOps field reference per line.
func ParseMapping(text string) (FieldMapping, error) {
	mapping := FieldMapping{}
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	for lineNumber, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		attribute, field, ok := strings.Cut(line, "=")
		attribute, field = strings.TrimSpace(attribute), strings.TrimSpace(field)
		if !ok || !mappingKey.MatchString(attribute) || !fieldReference.MatchString(field) {
			return nil, fmt.Errorf("第 %d 行的字段映射无效，请使用 RQM属性=Azure字段引用名", lineNumber+1)
		}
		if _, exists := mapping[attribute]; exists {
			return nil, fmt.Errorf("字段映射中重复出现 RQM 属性 %s", attribute)
		}
		for existing, mapped := range mapping {
			if mapped == field && existing != attribute {
				return nil, fmt.Errorf("Azure DevOps 字段 %s 被映射了多次", field)
			}
		}
		mapping[attribute] = field
	}
	if mapping["Requirement.Title"] == "" {
		return nil, fmt.Errorf("字段映射必须包含 Requirement.Title 对应的 Azure DevOps 字段")
	}
	return mapping, nil
}

func mappingOrDefault(mapping FieldMapping) (FieldMapping, error) {
	if len(mapping) == 0 {
		return DefaultMapping(), nil
	}
	var text strings.Builder
	for attribute, field := range mapping {
		fmt.Fprintf(&text, "%s=%s\n", attribute, field)
	}
	return ParseMapping(text.String())
}

func mappingText(mapping FieldMapping) string {
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	var text strings.Builder
	for _, key := range keys {
		fmt.Fprintf(&text, "%s=%s\n", key, mapping[key])
	}
	return text.String()
}

func endpoint(c Connection) (string, error) {
	base, err := url.Parse(strings.TrimSpace(c.Endpoint))
	if err != nil || base.Scheme != "https" || base.Hostname() == "" || base.User != nil ||
		base.RawQuery != "" || base.Fragment != "" || strings.Contains(strings.ToLower(base.Path), "/_") {
		return "", fmt.Errorf("请输入 Azure DevOps 项目的 HTTPS 地址")
	}
	if len(strings.FieldsFunc(base.Path, func(r rune) bool { return r == '/' })) < 1 {
		return "", fmt.Errorf("项目地址需要包含组织和项目路径")
	}
	if strings.EqualFold(base.Hostname(), "dev.azure.com") &&
		len(strings.FieldsFunc(base.Path, func(r rune) bool { return r == '/' })) != 2 {
		return "", fmt.Errorf("云端项目地址格式为 https://dev.azure.com/组织/项目")
	}
	if c.Version != "" && !apiVersion.MatchString(c.Version) {
		return "", fmt.Errorf("Azure DevOps REST 版本无效")
	}
	if strings.TrimSpace(c.Token) == "" {
		return "", fmt.Errorf("请输入用于该项目的个人访问令牌")
	}
	base.Host = strings.ToLower(base.Host)
	return strings.TrimRight(base.String(), "/"), nil
}

func client() *http.Client {
	return &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
}

func call(ctx context.Context, h *http.Client, c Connection, base, method, route, contentType string, data, target any) error {
	version := c.Version
	if version == "" {
		version = "7.1"
	}
	address := base + "/_apis/wit/" + route + "?api-version=" + version
	raw, err := json.Marshal(data)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.SetBasicAuth("", c.Token)
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	res, err := h.Do(req)
	if err != nil {
		return fmt.Errorf("连接 Azure DevOps 失败：%w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		switch res.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			return fmt.Errorf("Azure DevOps 拒绝访问，请检查令牌和项目权限（HTTP %d）", res.StatusCode)
		case http.StatusConflict, http.StatusPreconditionFailed:
			return fmt.Errorf("Azure DevOps 上的工作项已更新，请先重新导入（HTTP %d）", res.StatusCode)
		default:
			return fmt.Errorf("Azure DevOps 请求失败（HTTP %d）", res.StatusCode)
		}
	}
	const limit = 16 << 20
	body, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if len(body) > limit {
		return fmt.Errorf("Azure DevOps 返回数据超过 16 MB")
	}
	if err := json.Unmarshal(body, target); err != nil {
		return fmt.Errorf("Azure DevOps 返回了无法读取的数据：%w", err)
	}
	return nil
}

func ParseIDs(value string) ([]int, error) {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return strings.ContainsRune(" ,，;\n\r\t", r)
	})
	seen := map[int]bool{}
	var ids []int
	for _, part := range parts {
		id, err := strconv.Atoi(part)
		if err != nil || id < 1 {
			return nil, fmt.Errorf("无效的工作项编号 %q", part)
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > 200 {
		return nil, fmt.Errorf("请输入 1 至 200 个工作项编号")
	}
	return ids, nil
}

func Import(ctx context.Context, c Connection, ids []int, into *schema.Model) (schema.Model, error) {
	return ImportWithMapping(ctx, c, ids, into, nil)
}

func ImportWithMapping(ctx context.Context, c Connection, ids []int, into *schema.Model, mapping FieldMapping) (schema.Model, error) {
	return importItems(ctx, client(), c, ids, into, mapping)
}

func importItems(ctx context.Context, h *http.Client, c Connection, ids []int, into *schema.Model, configured ...FieldMapping) (schema.Model, error) {
	base, err := endpoint(c)
	if err != nil {
		return schema.Model{}, err
	}
	var mapping FieldMapping
	if len(configured) > 0 {
		mapping, err = mappingOrDefault(configured[0])
	} else {
		mapping, err = mappingOrDefault(nil)
	}
	if err != nil {
		return schema.Model{}, err
	}
	if len(ids) == 0 || len(ids) > 200 || slices.ContainsFunc(ids, func(n int) bool { return n <= 0 }) {
		return schema.Model{}, fmt.Errorf("请选择 1 至 200 个有效的工作项编号")
	}
	m, err := cloneRQM(into)
	if err != nil {
		return m, err
	}
	var received struct {
		Items []item `json:"value"`
	}
	body := map[string]any{"ids": ids, "$expand": "Relations", "errorPolicy": "Fail"}
	if err := call(ctx, h, c, base, http.MethodPost, "workitemsbatch", "application/json", body, &received); err != nil {
		return m, err
	}
	if len(received.Items) != len(ids) {
		return m, fmt.Errorf("部分工作项不可读取")
	}
	const idKey = prefix + "ID"
	selected := map[int]item{}
	for _, i := range received.Items {
		if !slices.Contains(ids, i.ID) || i.Rev < 1 || strings.TrimSpace(i.text("Title")) == "" || selected[i.ID].ID != 0 {
			return m, fmt.Errorf("收到无效的工作项记录")
		}
		selected[i.ID] = i
	}
	g := m.Graph
	bound := map[int]int{}
	codes := map[string]bool{}
	for index, o := range g.Objects {
		if o.Class != "Requirement" {
			continue
		}
		codes[strings.ToLower(o.Code())] = true
		if o.Attributes[prefix+"Project"] == base {
			boundID, parseErr := strconv.Atoi(o.Attributes[idKey])
			if parseErr == nil && boundID > 0 {
				if _, exists := bound[boundID]; exists {
					return m, fmt.Errorf("模型中有重复绑定的工作项 %d", boundID)
				}
				bound[boundID] = index
			}
		}
	}
	for _, id := range ids {
		i := selected[id]
		index, exists := bound[id]
		if !exists {
			objectID := schema.NewID()
			baseCode := "ADO-" + strconv.Itoa(id)
			code := baseCode
			for suffix := 2; codes[strings.ToLower(code)]; suffix++ {
				code = fmt.Sprintf("%s-%d", baseCode, suffix)
			}
			codes[strings.ToLower(code)] = true
			index = len(g.Objects)
			bound[id] = index
			g.Objects = append(g.Objects, schema.Object{ID: objectID, Class: "Requirement", ParentID: g.RootID,
				Collection: "Requirements", Attributes: map[string]string{"Code": code, "ObjectID": strings.ToUpper(objectID)}})
		}
		link(&g.Objects[index], i, base, c.Version, mapping)
	}
	for _, id := range ids {
		if parent, ok := bound[selected[id].parentID()]; ok {
			g.Objects[bound[id]].ParentID = g.Objects[parent].ID
		}
	}
	return m, m.CheckShape()
}

func (i item) parentID() int {
	for _, link := range i.Links {
		if link.Kind == "System.LinkTypes.Hierarchy-Reverse" {
			if u, err := url.Parse(link.URL); err == nil {
				id, _ := strconv.Atoi(u.Path[strings.LastIndex(u.Path, "/")+1:])
				return id
			}
		}
	}
	return 0
}

func cloneRQM(source *schema.Model) (schema.Model, error) {
	if source == nil {
		return schema.NewGraph("Azure DevOps 需求", "rqm")
	}
	if source.Graph == nil || source.Graph.Kind != "rqm" {
		return schema.Model{}, fmt.Errorf("请选择需求模型")
	}
	raw, err := json.Marshal(source)
	if err != nil {
		return schema.Model{}, err
	}
	return schema.Decode(raw)
}

func link(o *schema.Object, i item, project, version string, mapping FieldMapping) {
	a := o.Attributes
	if a == nil {
		a = map[string]string{}
		o.Attributes = a
	}
	titleField := mapping["Requirement.Title"]
	if titleField == "" {
		titleField = "System.Title"
	}
	title := itemText(i.Values[titleField])
	if title == "" {
		title = i.text("Title")
	}
	a["Requirement.Title"], a["Description"] = title, description(i.text("Description"))
	for attribute, field := range mapping {
		value := itemText(i.Values[field])
		if attribute == "Requirement.Title" {
			value = title
		} else if attribute == "Description" {
			value = description(value)
		}
		a[attribute] = value
		a[prefix+"Mapped."+attribute] = value
		a[prefix+"Field."+attribute] = field
	}
	a[prefix+"ID"], a[prefix+"Revision"] = strconv.Itoa(i.ID), strconv.Itoa(i.Rev)
	a[prefix+"URL"] = project + "/_workitems/edit/" + strconv.Itoa(i.ID)
	a[prefix+"Project"], a[prefix+"Version"] = project, version
	a[prefix+"State"], a[prefix+"Type"] = i.text("State"), i.text("WorkItemType")
	a[prefix+"Title"], a[prefix+"Description"] = a["Requirement.Title"], a["Description"]
	a[prefix+"Mapping"] = mappingText(mapping)
}

func itemText(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

var block = regexp.MustCompile("(?i)<(?:br\\b[^>]*|/(?:p|div|li|tr|h[1-6])\\s*)>")
var tag = regexp.MustCompile("(?is)</?[a-z][^>]*>|<!--.*?-->")

func description(raw string) string {
	return strings.TrimSpace(html.UnescapeString(tag.ReplaceAllString(block.ReplaceAllString(raw, "\n"), "")))
}

type patch struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value"`
}

func Push(ctx context.Context, c Connection, m schema.Model, requirement string) (schema.Model, error) {
	return PushWithMapping(ctx, c, m, requirement, nil)
}

func PushWithMapping(ctx context.Context, c Connection, m schema.Model, requirement string, mapping FieldMapping) (schema.Model, error) {
	return pushItem(ctx, client(), c, m, requirement, mapping)
}

func pushItem(ctx context.Context, h *http.Client, c Connection, source schema.Model, requirement string, configured ...FieldMapping) (schema.Model, error) {
	m, err := cloneRQM(&source)
	if err != nil {
		return m, err
	}
	o := m.Graph.Object(requirement)
	if o == nil || o.Class != "Requirement" {
		return m, fmt.Errorf("请选择已关联的需求")
	}
	base, err := endpoint(c)
	if err != nil {
		return m, err
	}
	a := o.Attributes
	var selected FieldMapping
	if len(configured) > 0 {
		selected = configured[0]
	}
	mapping, err := mappingForObject(selected, a)
	if err != nil {
		return m, err
	}
	id, _ := strconv.Atoi(a[prefix+"ID"])
	rev, _ := strconv.Atoi(a[prefix+"Revision"])
	if a[prefix+"Project"] != base || rev < 1 || id < 1 {
		return m, fmt.Errorf("当前需求没有关联到该项目的工作项")
	}
	ops := []patch{{"test", "/rev", rev}}
	for attribute, field := range mapping {
		value := a[attribute]
		if attribute == "Requirement.Title" {
			value = o.Name()
		}
		if value == a[prefix+"Mapped."+attribute] {
			continue
		}
		if attribute == "Description" {
			value = strings.ReplaceAll(html.EscapeString(value), "\n", "<br/>")
		}
		ops = append(ops, patch{"add", "/fields/" + escapePointer(field), value})
	}
	if len(ops) == 1 {
		return m, nil
	}
	var updated item
	if err := call(ctx, h, c, base, http.MethodPatch, "workitems/"+strconv.Itoa(id), "application/json-patch+json", ops, &updated); err != nil {
		return m, err
	}
	if updated.ID != id || updated.Rev <= rev || updated.text("Title") == "" {
		return m, fmt.Errorf("Azure DevOps 返回了无法确认的工作项版本")
	}
	link(o, updated, base, c.Version, mapping)
	return m, nil
}

func mappingForObject(configured FieldMapping, attributes map[string]string) (FieldMapping, error) {
	if len(configured) > 0 {
		return mappingOrDefault(configured)
	}
	stored := FieldMapping{}
	for key, field := range attributes {
		if strings.HasPrefix(key, prefix+"Field.") {
			stored[strings.TrimPrefix(key, prefix+"Field.")] = field
		}
	}
	if len(stored) == 0 {
		return mappingOrDefault(nil)
	}
	return mappingOrDefault(stored)
}

func escapePointer(value string) string {
	return strings.ReplaceAll(strings.ReplaceAll(value, "~", "~0"), "/", "~1")
}

// Create publishes one unlinked RQM requirement and binds it to the created work item.
func Create(ctx context.Context, c Connection, source schema.Model, requirement, workItemType string, mapping FieldMapping) (schema.Model, error) {
	return createItem(ctx, client(), c, source, requirement, workItemType, mapping)
}

func createItem(ctx context.Context, h *http.Client, c Connection, source schema.Model, requirement, workItemType string, configured FieldMapping) (schema.Model, error) {
	m, err := cloneRQM(&source)
	if err != nil {
		return m, err
	}
	o := m.Graph.Object(requirement)
	if o == nil || o.Class != "Requirement" {
		return m, fmt.Errorf("请选择要发布的需求")
	}
	if o.Attributes[prefix+"ID"] != "" {
		return m, fmt.Errorf("该需求已经关联工作项")
	}
	workItemType = strings.TrimSpace(workItemType)
	if workItemType == "" || len(workItemType) > 128 || strings.ContainsAny(workItemType, "/\\?#") {
		return m, fmt.Errorf("请输入有效的 Azure DevOps 工作项类型")
	}
	base, err := endpoint(c)
	if err != nil {
		return m, err
	}
	mapping, err := mappingForObject(configured, o.Attributes)
	if err != nil {
		return m, err
	}
	fields := map[string]string{}
	for attribute, field := range mapping {
		value := o.Attributes[attribute]
		if attribute == "Requirement.Title" {
			value = o.Name()
		}
		if attribute == "Description" {
			value = strings.ReplaceAll(html.EscapeString(value), "\n", "<br/>")
		}
		if value != "" {
			fields["/fields/"+escapePointer(field)] = value
		}
	}
	if fields["/fields/"+escapePointer(mapping["Requirement.Title"])] == "" {
		return m, fmt.Errorf("需求标题不能为空")
	}
	operations := make([]patch, 0, len(fields)+1)
	for path, value := range fields {
		operations = append(operations, patch{"add", path, value})
	}
	var created item
	route := "workitems/$" + url.PathEscape(workItemType)
	if err := call(ctx, h, c, base, http.MethodPost, route, "application/json-patch+json", operations, &created); err != nil {
		return m, err
	}
	if created.ID < 1 || created.Rev < 1 {
		return m, fmt.Errorf("Azure DevOps 返回了无法确认的新工作项")
	}
	if created.Values == nil {
		created.Values = map[string]any{}
	}
	for attribute, field := range mapping {
		if _, exists := created.Values[field]; !exists {
			value := o.Attributes[attribute]
			if attribute == "Requirement.Title" {
				value = o.Name()
			}
			created.Values[field] = value
		}
	}
	link(o, created, base, c.Version, mapping)
	return m, m.CheckShape()
}
