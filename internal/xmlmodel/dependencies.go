package xmlmodel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// OpenSet opens the selected definition and its related XSD files.
func OpenSet(path string) ([]schema.Model, error) {
	parsed, parseErr := url.Parse(path)
	if parseErr != nil {
		return nil, fmt.Errorf("无效的 XML 模式地址：%w", parseErr)
	}
	if parsed.Scheme != "" {
		return OpenURL(path)
	}
	if !strings.EqualFold(filepath.Ext(path), ".xsd") {
		model, err := Open(path)
		if err != nil {
			return nil, err
		}
		return []schema.Model{model}, nil
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	models := []schema.Model{}
	loaded := map[string]int{}
	direct := map[int][]int{}
	const maxSetBytes = 64 << 20
	var totalBytes int64
	var visit func(string, int) (int, error)
	visit = func(name string, depth int) (int, error) {
		if index, ok := loaded[name]; ok {
			return index, nil
		}
		if len(models) >= 64 || depth > 24 {
			return -1, fmt.Errorf("关联 XSD 的数量或深度超出范围")
		}
		info, err := root.Stat(name)
		if err != nil {
			return -1, err
		}
		if !info.Mode().IsRegular() || info.Size() > min(maxBytes, maxSetBytes-totalBytes) {
			return -1, fmt.Errorf("关联 XSD 文件类型或大小超出范围")
		}
		file, err := root.Open(name)
		if err != nil {
			return -1, err
		}
		model, err := Read(file, strings.TrimSuffix(filepath.Base(name), filepath.Ext(name)), "xsd")
		file.Close()
		totalBytes += info.Size()
		if err != nil {
			return -1, err
		}
		index := len(models)
		loaded[name] = index
		models = append(models, model)
		for _, object := range model.Graph.Objects {
			if !slices.Contains([]string{"Import", "Include", "Redefine"}, object.Class) {
				continue
			}
			location := object.Attributes["SchemaLocation"]
			if location == "" {
				continue
			}
			reference, parseErr := url.Parse(location)
			if parseErr != nil || reference.Scheme != "" || reference.Host != "" || reference.RawQuery != "" ||
				reference.Fragment != "" || filepath.IsAbs(reference.Path) {
				models[index].Source.Warnings = append(models[index].Source.Warnings, fmt.Sprintf("保留关联地址 %s，请在文件中定位此模式", location))
				continue
			}
			target := filepath.Clean(filepath.Join(filepath.Dir(name), filepath.FromSlash(reference.Path)))
			other, err := visit(target, depth+1)
			if err != nil {
				models[index].Source.Warnings = append(models[index].Source.Warnings, fmt.Sprintf("%s：%s", location, err))
				continue
			}
			namespace := models[other].Graph.Object(models[other].Graph.RootID).Attributes["Model.TargetNamespace"]
			targetNamespace := model.Graph.Object(model.Graph.RootID).Attributes["Model.TargetNamespace"]
			if object.Class == "Import" && object.Attributes["Import.Namespace"] != namespace ||
				object.Class != "Import" && namespace != "" && namespace != targetNamespace {
				models[index].Source.Warnings = append(models[index].Source.Warnings, "关联模式的目标命名空间不匹配："+location)
				continue
			}
			direct[index] = append(direct[index], other)
		}
		return index, nil
	}
	if _, err := visit(filepath.Base(path), 0); err != nil {
		return nil, err
	}
	for i := range models {
		linkRelatedSchemas(models, i, direct)
	}
	return models, nil
}

// OpenURL opens a remote XSD and follows its import, include, and redefine
// references. HTTP access is bounded by the same document, depth, and byte
// limits as local schema sets.
func OpenURL(source string) ([]schema.Model, error) {
	rootURL, err := parseSchemaURL(source)
	if err != nil {
		return nil, err
	}
	return openRemoteXSDSet(rootURL, remoteSchemaHTTPClient())
}

func remoteSchemaHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(request *http.Request, previous []*http.Request) error {
			if len(previous) >= 5 {
				return fmt.Errorf("远程 XSD 重定向次数超出范围")
			}
			if len(previous) > 0 && previous[len(previous)-1].URL.Scheme == "https" && request.URL.Scheme != "https" {
				return fmt.Errorf("远程 XSD 重定向不能从 HTTPS 降级到 HTTP")
			}
			_, err := parseSchemaURL(request.URL.String())
			return err
		},
	}
}

func openRemoteXSDSet(rootURL *url.URL, client *http.Client) ([]schema.Model, error) {
	fetchContext, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	models := []schema.Model{}
	loaded := map[string]int{}
	direct := map[int][]int{}
	const maxSetBytes = 64 << 20
	var totalBytes int64
	var visit func(*url.URL, int) (int, error)
	visit = func(requested *url.URL, depth int) (int, error) {
		key := requested.String()
		if index, ok := loaded[key]; ok {
			return index, nil
		}
		if len(models) >= 64 || depth > 24 {
			return -1, fmt.Errorf("关联 XSD 的数量或深度超出范围")
		}
		request, err := http.NewRequestWithContext(fetchContext, http.MethodGet, key, nil)
		if err != nil {
			return -1, err
		}
		request.Header.Set("Accept", "application/xml, text/xml, application/xsd+xml, */*;q=0.1")
		response, err := client.Do(request)
		if err != nil {
			return -1, fmt.Errorf("读取远程 XSD %s：%w", key, err)
		}
		defer response.Body.Close()
		if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
			return -1, fmt.Errorf("读取远程 XSD %s：HTTP %d %s", key, response.StatusCode, http.StatusText(response.StatusCode))
		}
		finalURL, err := parseSchemaURL(response.Request.URL.String())
		if err != nil {
			return -1, err
		}
		finalKey := finalURL.String()
		if index, ok := loaded[finalKey]; ok {
			loaded[key] = index
			return index, nil
		}
		if response.ContentLength > maxBytes || response.ContentLength > maxSetBytes-totalBytes {
			return -1, fmt.Errorf("远程 XSD 文件大小超出范围")
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
		response.Body.Close()
		if err != nil {
			return -1, fmt.Errorf("读取远程 XSD %s：%w", key, err)
		}
		if len(data) > maxBytes || int64(len(data)) > maxSetBytes-totalBytes {
			return -1, fmt.Errorf("关联 XSD 文件类型或大小超出范围")
		}
		totalBytes += int64(len(data))
		model, err := Read(bytes.NewReader(data), remoteSchemaName(finalURL), "xsd")
		if err != nil {
			return -1, fmt.Errorf("%s：%w", remoteSchemaName(finalURL), err)
		}
		index := len(models)
		loaded[key] = index
		loaded[finalKey] = index
		models = append(models, model)
		for _, object := range model.Graph.Objects {
			if !slices.Contains([]string{"Import", "Include", "Redefine"}, object.Class) {
				continue
			}
			location := object.Attributes["SchemaLocation"]
			if location == "" {
				continue
			}
			reference, parseErr := url.Parse(location)
			if parseErr != nil {
				models[index].Source.Warnings = append(models[index].Source.Warnings, fmt.Sprintf("保留关联地址 %s：%s", location, parseErr))
				continue
			}
			resolved, parseErr := parseSchemaURL(finalURL.ResolveReference(reference).String())
			if parseErr != nil {
				models[index].Source.Warnings = append(models[index].Source.Warnings, fmt.Sprintf("保留关联地址 %s：%s", location, parseErr))
				continue
			}
			other, fetchErr := visit(resolved, depth+1)
			if fetchErr != nil {
				models[index].Source.Warnings = append(models[index].Source.Warnings, fmt.Sprintf("%s：%s", location, fetchErr))
				continue
			}
			namespace := models[other].Graph.Object(models[other].Graph.RootID).Attributes["Model.TargetNamespace"]
			targetNamespace := models[index].Graph.Object(models[index].Graph.RootID).Attributes["Model.TargetNamespace"]
			if object.Class == "Import" && object.Attributes["Import.Namespace"] != namespace ||
				object.Class != "Import" && namespace != "" && namespace != targetNamespace {
				models[index].Source.Warnings = append(models[index].Source.Warnings, "关联模式的目标命名空间不匹配："+location)
				continue
			}
			direct[index] = append(direct[index], other)
		}
		return index, nil
	}
	if _, err := visit(rootURL, 0); err != nil {
		return nil, err
	}
	for i := range models {
		linkRelatedSchemas(models, i, direct)
	}
	return models, nil
}

func parseSchemaURL(value string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return nil, fmt.Errorf("无效的 XML 模式地址：%w", err)
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, fmt.Errorf("远程 XML 模式只支持不含用户信息的 HTTP 或 HTTPS 地址")
	}
	parsed.Fragment = ""
	return parsed, nil
}

func remoteSchemaName(source *url.URL) string {
	name := filepath.Base(source.Path)
	if name == "." || name == "/" || name == "" {
		return "remote-schema"
	}
	return strings.TrimSuffix(name, filepath.Ext(name))
}

type definitionKey struct {
	namespace string
	class     string
	name      string
}

func linkRelatedSchemas(models []schema.Model, index int, direct map[int][]int) {
	model := &models[index]
	g := model.Graph
	rootNS := g.Object(g.RootID).Attributes["Model.TargetNamespace"]
	seen := map[int]bool{index: true}
	globals := map[definitionKey]schema.ObjectLocation{}
	queue := append([]int(nil), direct[index]...)
	for len(queue) != 0 {
		other := queue[0]
		queue = queue[1:]
		if seen[other] {
			continue
		}
		seen[other] = true
		target := models[other]
		namespace := target.Graph.Object(target.Graph.RootID).Attributes["Model.TargetNamespace"]
		if namespace == "" {
			namespace = rootNS
		}
		for _, o := range target.Graph.Objects {
			if o.ParentID == target.Graph.RootID && o.Collection == "Model.Items" && o.Attributes["Code"] != "" {
				key := definitionKey{namespace, o.Class, o.Code()}
				globals[key] = schema.ObjectLocation{DocumentID: target.DocumentID, ObjectID: o.ID}
			}
		}
		queue = append(queue, direct[other]...)
	}
	objects := make(map[string]schema.Object, len(g.Objects))
	bindings := make(map[string]map[string]string, len(g.Objects))
	for _, o := range g.Objects {
		objects[o.ID] = o
		if raw := o.Attributes[xmlAttrs]; raw != "" {
			var attrs map[string]string
			if json.Unmarshal([]byte(raw), &attrs) == nil {
				bindings[o.ID] = attrs
			}
		}
	}
	for _, o := range g.Objects {
		link := func(attribute, role string, classes ...string) {
			name := o.Attributes[attribute]
			if name == "" || o.Link(role) != "" {
				return
			}
			prefix, local, found := strings.Cut(name, ":")
			key := "xmlns"
			if found {
				key += ":" + prefix
			} else {
				local = name
			}
			namespace := ""
			for parent := o; parent.ID != ""; parent = objects[parent.ParentID] {
				if value, exists := bindings[parent.ID][key]; exists {
					namespace = value
					break
				}
			}
			for _, class := range classes {
				source := globals[definitionKey{namespace, class, local}]
				if source.ObjectID == "" {
					continue
				}
				model.Traces = append(model.Traces, schema.TraceLink{ID: schema.NewID(), From: source,
					To: schema.ObjectLocation{DocumentID: model.DocumentID, ObjectID: o.ID}, Kind: schemaTraceKind, Detail: name})
				return
			}
		}
		link("TypeName", "Type", "SimpleType", "ComplexType")
		link("ReferenceName", "Reference", o.Class)
		link("BaseTypeName", "BaseType", "SimpleType", "ComplexType")
		link("ItemTypeName", "ItemType", "SimpleType")
		link("SubstitutionGroupName", "SubstitutionGroup", "Element")
	}
}

func orderedIndex(value string) int {
	i, err := strconv.Atoi(value)
	if err != nil || i <= 0 || i > maxNodes {
		return maxNodes + 1
	}
	return i
}
