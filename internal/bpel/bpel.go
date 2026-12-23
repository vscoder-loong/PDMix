// Package bpel exchanges WS-BPEL 2.0 process definitions with editable BPM
// graphs.
package bpel

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const namespace = "http://docs.oasis-open.org/wsbpel/2.0/process/executable"
const fileLimit = 32 << 20

type attribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type node struct {
	Name     xml.Name
	Attrs    []xml.Attr
	Children []*node
	Text     string
}

func (n *node) local() string { return n.Name.Local }

func (n *node) attr(name string) string {
	for _, attr := range n.Attrs {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func Open(path string) (schema.Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.Model{}, err
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return schema.Model{}, err
	}
	if stat.Size() > fileLimit {
		return schema.Model{}, fmt.Errorf("BPEL 文件超过 32 MB")
	}
	return Read(io.LimitReader(file, fileLimit), strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

func Read(input io.Reader, fallbackName string) (schema.Model, error) {
	root, err := parse(input)
	if err != nil {
		return schema.Model{}, err
	}
	if root.local() != "process" || (root.Name.Space != "" && root.Name.Space != namespace) {
		return schema.Model{}, fmt.Errorf("请选择 WS-BPEL 2.0 process 文档")
	}
	name := root.attr("name")
	if name == "" {
		name = fallbackName
	}
	m, err := schema.NewGraph(name, "bpm")
	if err != nil {
		return schema.Model{}, err
	}
	m.Source.Format, m.Source.Target = "WS-BPEL", "WS-BPEL 2.0"
	m.Graph.Target = "WS-BPEL 2.0"
	m.Graph.Header = map[string]string{"BPEL": "1", "Namespace": namespace}
	rootObject := m.Graph.Object(m.Graph.RootID)
	rootObject.Attributes["BPELTag"] = "process"
	rootObject.Attributes["BPELNamespace"] = root.Name.Space
	rootObject.Attributes["BPELAttributes"] = encodeAttributes(root.Attrs)
	rootObject.Attributes["Name"] = name
	rootObject.Attributes["Code"] = name
	index := map[string]string{}
	objects := map[string]schema.Object{}
	for _, child := range root.Children {
		if child.local() == "partnerLinks" {
			for _, item := range child.Children {
				if item.local() != "partnerLink" {
					continue
				}
				object := graphObject("OrganizationUnit", "OrganizationUnits", m.Graph.RootID, item)
				object.Attributes["BPELTag"] = "partnerLink"
				m.Graph.Objects = append(m.Graph.Objects, object)
				objects[object.ID] = object
				index[item.attr("name")] = object.ID
			}
			continue
		}
		if child.local() == "variables" {
			for _, item := range child.Children {
				if item.local() != "variable" {
					continue
				}
				object := graphObject("Variable", "Variables", m.Graph.RootID, item)
				object.Attributes["BPELTag"] = "variable"
				m.Graph.Objects = append(m.Graph.Objects, object)
				objects[object.ID] = object
				index[item.attr("name")] = object.ID
			}
			continue
		}
		if isMetadata(child.local()) {
			object := graphObject("BPELDetail", "BPMNDetails", m.Graph.RootID, child)
			m.Graph.Objects = append(m.Graph.Objects, object)
			objects[object.ID] = object
			continue
		}
		if isActivity(child.local()) {
			readActivity(m.Graph, child, m.Graph.RootID, 0, index, objects)
		}
	}
	resolveLinks(m.Graph, index)
	addSymbols(m.Graph)
	m.Normalize()
	return m, m.CheckShape()
}

func parse(input io.Reader) (*node, error) {
	decoder := xml.NewDecoder(io.LimitReader(input, fileLimit+1))
	var root *node
	stack := []*node{}
	count := 0
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("无法解析 BPEL XML：%w", err)
		}
		switch item := token.(type) {
		case xml.StartElement:
			count++
			if count > 100000 || len(stack) >= 64 {
				return nil, fmt.Errorf("BPEL 文件的元素数量或嵌套深度超出范围")
			}
			current := &node{Name: item.Name, Attrs: slices.Clone(item.Attr)}
			if len(stack) == 0 {
				if root != nil {
					return nil, fmt.Errorf("BPEL XML 含有多个根元素")
				}
				root = current
			} else {
				stack[len(stack)-1].Children = append(stack[len(stack)-1].Children, current)
			}
			stack = append(stack, current)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1].Name != item.Name {
				return nil, fmt.Errorf("BPEL XML 元素未闭合")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) > 0 {
				stack[len(stack)-1].Text += string(item)
			} else if strings.TrimSpace(string(item)) != "" {
				return nil, fmt.Errorf("BPEL 根元素外含有文本")
			}
		case xml.Directive:
			return nil, fmt.Errorf("BPEL XML 不接受 DTD 声明")
		}
	}
	if root == nil || len(stack) != 0 {
		return nil, fmt.Errorf("BPEL 文档缺少完整根元素")
	}
	return root, nil
}

func encodeAttributes(attrs []xml.Attr) string {
	values := make([]attribute, 0, len(attrs))
	for _, attr := range attrs {
		values = append(values, attribute{Name: qualified(attr.Name), Value: attr.Value})
	}
	data, _ := json.Marshal(values)
	return string(data)
}

func decodeAttributes(value string) []attribute {
	var attrs []attribute
	if err := json.Unmarshal([]byte(value), &attrs); err != nil {
		return nil
	}
	return attrs
}

func qualified(name xml.Name) string {
	if name.Space == "" {
		return name.Local
	}
	return name.Space + ":" + name.Local
}

func graphObject(class, collection, parent string, item *node) schema.Object {
	code := item.attr("name")
	if code == "" {
		code = item.local()
	}
	attrs := map[string]string{"Name": item.attr("name"), "Code": code, "ObjectID": strings.ToUpper(schema.NewID()),
		"BPELTag": item.local(), "BPELNamespace": item.Name.Space, "BPELAttributes": encodeAttributes(item.Attrs)}
	if attrs["Name"] == "" {
		attrs["Name"] = code
	}
	for _, attr := range item.Attrs {
		if attr.Name.Local == "name" || strings.HasPrefix(attr.Name.Local, "xmlns") {
			continue
		}
		attrs["BPEL."+attr.Name.Local] = attr.Value
	}
	return schema.Object{ID: schema.NewID(), Class: class, ParentID: parent, Collection: collection, Attributes: attrs,
		References: map[string][]schema.ObjectReference{}}
}

var activityNames = map[string]bool{
	"sequence": true, "flow": true, "scope": true, "if": true, "switch": true, "pick": true, "while": true,
	"repeatUntil": true, "forEach": true, "receive": true, "reply": true, "invoke": true, "assign": true,
	"wait": true, "throw": true, "rethrow": true, "exit": true, "empty": true, "compensate": true,
	"compensateScope": true, "validate": true, "extensionActivity": true, "onMessage": true, "onAlarm": true,
}

func isActivity(name string) bool { return activityNames[name] }

func isMetadata(name string) bool {
	switch name {
	case "partnerLinks", "variables", "correlationSets", "faultHandlers", "eventHandlers", "terminationHandler", "compensationHandler", "links":
		return true
	}
	return false
}

func activityClass(name string) (string, string) {
	if name == "if" || name == "switch" || name == "pick" {
		return "Decision", "Decisions"
	}
	return "Process", "Processes"
}

func readActivity(g *schema.Graph, item *node, parent string, order int, index map[string]string, objects map[string]schema.Object) string {
	class, collection := activityClass(item.local())
	object := graphObject(class, collection, parent, item)
	object.Attributes["BPELOrder"] = strconv.Itoa(order)
	g.Objects = append(g.Objects, object)
	objects[object.ID] = object
	for _, attr := range item.Attrs {
		if id := index[attr.Value]; id != "" {
			switch attr.Name.Local {
			case "partnerLink":
				object.References["PartnerLink"] = []schema.ObjectReference{{Class: "OrganizationUnit", ID: id}}
			case "variable", "inputVariable", "outputVariable":
				object.References["Variable"] = append(object.References["Variable"], schema.ObjectReference{Class: "Variable", ID: id})
			}
		}
	}
	// Update the stored object after adding references.
	g.Objects[len(g.Objects)-1] = object
	objects[object.ID] = object
	childOrder := 0
	for _, child := range item.Children {
		if isActivity(child.local()) {
			readActivity(g, child, object.ID, childOrder, index, objects)
			childOrder++
		} else if isMetadata(child.local()) {
			detail := graphObject("BPELDetail", "BPMNDetails", object.ID, child)
			g.Objects = append(g.Objects, detail)
			objects[detail.ID] = detail
		}
	}
	return object.ID
}

func resolveLinks(g *schema.Graph, index map[string]string) {
	for i := range g.Objects {
		object := &g.Objects[i]
		for _, role := range []string{"PartnerLink", "Variable"} {
			for j, ref := range object.References[role] {
				if ref.ID == "" {
					continue
				}
				if target := g.Object(ref.ID); target != nil {
					object.References[role][j].Class = target.Class
				}
			}
		}
	}
	// Add order edges to make sequence and flow relationships visible in the BPM canvas.
	for _, parent := range g.Objects {
		children := make([]schema.Object, 0)
		for _, object := range g.Objects {
			if object.ParentID == parent.ID && object.Class == "Process" || object.ParentID == parent.ID && object.Class == "Decision" {
				children = append(children, object)
			}
		}
		sort.SliceStable(children, func(i, j int) bool {
			a, _ := strconv.Atoi(children[i].Attributes["BPELOrder"])
			b, _ := strconv.Atoi(children[j].Attributes["BPELOrder"])
			return a < b
		})
		for i := 1; i < len(children); i++ {
			flow := schema.Object{ID: schema.NewID(), Class: "Flow", ParentID: parent.ID, Collection: "Flows",
				Attributes: map[string]string{"Name": children[i-1].Name() + " → " + children[i].Name(), "Code": "Flow_" + children[i].ID, "ObjectID": strings.ToUpper(schema.NewID()), "BPELGenerated": "1"},
				References: map[string][]schema.ObjectReference{"Object1": {{ID: children[i-1].ID, Class: children[i-1].Class}}, "Object2": {{ID: children[i].ID, Class: children[i].Class}}}}
			g.Objects = append(g.Objects, flow)
		}
	}
}

func addSymbols(g *schema.Graph) {
	diagram := g.DefaultDiagram()
	row := 0
	for _, object := range g.Objects {
		if object.Class != "Process" && object.Class != "Decision" {
			continue
		}
		_ = g.SetGraphPosition(object.ID, diagram, schema.Point{X: float64(row%4) * 340, Y: float64(row/4) * 180})
		row++
	}
}

// Write serializes a BPM graph as WS-BPEL. The generated process keeps the
// activity hierarchy and all BPEL attributes retained during import. BPMN
// definitions are converted to one BPEL process and a sequence activity.
func Write(m schema.Model) (string, error) {
	if m.Graph == nil || m.Graph.Kind != "bpm" {
		return "", fmt.Errorf("请选择业务流程模型")
	}
	if err := m.CheckShape(); err != nil {
		return "", err
	}
	modelRoot := m.Graph.Object(m.Graph.RootID)
	if modelRoot == nil {
		return "", fmt.Errorf("BPEL 模型缺少 process")
	}
	processObject := bpelProcessObject(*m.Graph)
	if processObject == nil {
		return "", fmt.Errorf("BPEL 模型缺少 process")
	}
	attrs := decodeAttributes(processObject.Attributes["BPELAttributes"])
	attrs = setAttribute(attrs, "name", first(processObject.Attributes["Name"], m.Name))
	if value := attrValue(attrs, "targetNamespace"); value == "" {
		attrs = append(attrs, attribute{Name: "targetNamespace", Value: "urn:schemastudio:bpel:" + m.DocumentID})
	}
	attrs = ensureNamespace(attrs)
	process := &node{Name: xml.Name{Local: "bpel:process"}}
	process.Attrs = toXMLAttributes(attrs)
	objects := map[string]schema.Object{}
	children := map[string][]schema.Object{}
	for _, object := range m.Graph.Objects {
		objects[object.ID] = object
		children[object.ParentID] = append(children[object.ParentID], object)
	}
	processChildren := children[processObject.ID]
	if processObject.ID == m.Graph.RootID {
		processChildren = children[m.Graph.RootID]
	}
	if links := writePartnerLinks(processChildren); links != nil {
		process.Children = append(process.Children, links)
	}
	if variables := writeVariables(processChildren); variables != nil {
		process.Children = append(process.Children, variables)
	}
	activities := activityChildren(processChildren)
	if len(activities) == 0 {
		return serialize(process)
	}
	if isStructuredActivity(activities) {
		for _, object := range sortedActivities(activities) {
			process.Children = append(process.Children, writeActivity(object, children, objects))
		}
	} else {
		sequence := &node{Name: xml.Name{Local: "bpel:sequence"}, Attrs: []xml.Attr{{Name: xml.Name{Local: "name"}, Value: "Main"}}}
		for _, object := range orderedActivities(*m.Graph, processObject.ID, activities) {
			sequence.Children = append(sequence.Children, writeActivity(object, children, objects))
		}
		process.Children = append(process.Children, sequence)
	}
	return serialize(process)
}

func bpelProcessObject(g schema.Graph) *schema.Object {
	root := g.Object(g.RootID)
	if root != nil && (localTag(root.Attributes["BPELTag"]) == "process" || localTag(root.Attributes["BPMNTag"]) == "process") {
		return root
	}
	for i := range g.Objects {
		o := &g.Objects[i]
		if o.Class == "Process" && (localTag(o.Attributes["BPELTag"]) == "process" || localTag(o.Attributes["BPMNTag"]) == "process") {
			return o
		}
	}
	return nil
}

func localTag(value string) string {
	if _, tag, ok := strings.Cut(value, ":"); ok {
		return tag
	}
	return value
}

func activityChildren(objects []schema.Object) []schema.Object {
	items := make([]schema.Object, 0, len(objects))
	for _, object := range objects {
		if object.Class == "Flow" || object.Class == "BPELDetail" || object.Class == "OrganizationUnit" || object.Class == "Variable" || object.IsDiagram() {
			continue
		}
		if object.Class == "Process" || object.Class == "Decision" || object.Class == "ProcessStart" || object.Class == "ProcessEnd" || object.Class == "Event" {
			items = append(items, object)
		}
	}
	return items
}

func isStructuredActivity(objects []schema.Object) bool {
	if len(objects) != 1 {
		return false
	}
	return slices.Contains([]string{"sequence", "flow", "scope", "if", "switch", "pick", "while", "repeatUntil", "forEach", "receive", "reply", "invoke", "assign", "wait", "throw", "rethrow", "exit", "empty", "compensate", "compensateScope", "validate", "extensionActivity", "onMessage", "onAlarm"}, localTag(objects[0].Attributes["BPELTag"]))
}

func orderedActivities(g schema.Graph, parentID string, activities []schema.Object) []schema.Object {
	byID := make(map[string]schema.Object, len(activities))
	for _, object := range activities {
		byID[object.ID] = object
	}
	children := make(map[string][]string, len(activities))
	indegree := make(map[string]int, len(activities))
	for _, object := range g.Objects {
		if object.ParentID != parentID || object.Class != "Flow" {
			continue
		}
		from, to := object.Link("Object1"), object.Link("Object2")
		if byID[from].ID == "" || byID[to].ID == "" || from == to {
			continue
		}
		children[from] = append(children[from], to)
		indegree[to]++
	}
	ready := make([]schema.Object, 0, len(activities))
	for _, object := range activities {
		if indegree[object.ID] == 0 {
			ready = append(ready, object)
		}
	}
	order := func(items []schema.Object) {
		sort.SliceStable(items, func(i, j int) bool {
			a, _ := strconv.Atoi(items[i].Attributes["BPELOrder"])
			b, _ := strconv.Atoi(items[j].Attributes["BPELOrder"])
			if a != b {
				return a < b
			}
			return items[i].ID < items[j].ID
		})
	}
	order(ready)
	result := make([]schema.Object, 0, len(activities))
	for len(ready) > 0 {
		current := ready[0]
		ready = ready[1:]
		result = append(result, current)
		for _, next := range children[current.ID] {
			indegree[next]--
			if indegree[next] == 0 {
				ready = append(ready, byID[next])
				order(ready)
			}
		}
	}
	if len(result) != len(activities) {
		remaining := make([]schema.Object, 0, len(activities)-len(result))
		seen := make(map[string]bool, len(result))
		for _, object := range result {
			seen[object.ID] = true
		}
		for _, object := range activities {
			if !seen[object.ID] {
				remaining = append(remaining, object)
			}
		}
		order(remaining)
		result = append(result, remaining...)
	}
	return result
}

func writePartnerLinks(objects []schema.Object) *node {
	section := &node{Name: xml.Name{Local: "bpel:partnerLinks"}}
	for _, object := range objects {
		if object.Class != "OrganizationUnit" {
			continue
		}
		section.Children = append(section.Children, writeObject("partnerLink", object))
	}
	if len(section.Children) == 0 {
		return nil
	}
	return section
}

func writeVariables(objects []schema.Object) *node {
	section := &node{Name: xml.Name{Local: "bpel:variables"}}
	for _, object := range objects {
		if object.Class != "Variable" {
			continue
		}
		section.Children = append(section.Children, writeObject("variable", object))
	}
	if len(section.Children) == 0 {
		return nil
	}
	return section
}

func writeActivity(object schema.Object, children map[string][]schema.Object, objects map[string]schema.Object) *node {
	tag := activityTag(object)
	n := writeObject(tag, object)
	for _, child := range sortedActivities(children[object.ID]) {
		if child.Class == "Flow" || child.Class == "BPELDetail" || child.IsDiagram() {
			continue
		}
		n.Children = append(n.Children, writeActivity(child, children, objects))
	}
	return n
}

func writeObject(tag string, object schema.Object) *node {
	n := &node{Name: xml.Name{Local: "bpel:" + tag}}
	attrs := decodeAttributes(object.Attributes["BPELAttributes"])
	attrs = setAttribute(attrs, "name", object.Attributes["Name"])
	for key, value := range object.Attributes {
		if strings.HasPrefix(key, "BPEL.") {
			attrs = setAttribute(attrs, strings.TrimPrefix(key, "BPEL."), value)
		}
	}
	n.Attrs = toXMLAttributes(attrs)
	return n
}

func activityTag(object schema.Object) string {
	tag := localTag(object.Attributes["BPELTag"])
	if slices.Contains(activityNamesList(), tag) {
		return tag
	}
	if tag == "process" {
		return "sequence"
	}
	switch strings.ToLower(localTag(object.Attributes["BPMNTag"])) {
	case "startEvent", "endEvent", "boundaryEvent", "intermediateCatchEvent", "intermediateThrowEvent":
		return "empty"
	case "serviceTask", "sendTask", "receiveTask", "callActivity":
		return "invoke"
	case "userTask", "manualTask", "scriptTask", "businessRuleTask", "task", "subProcess", "transaction":
		return "empty"
	case "exclusiveGateway", "parallelGateway", "inclusiveGateway", "eventBasedGateway", "complexGateway":
		return "empty"
	}
	if stereotype := strings.TrimSpace(object.Attributes["Stereotype"]); stereotype != "" {
		if slices.Contains(activityNamesList(), stereotype) {
			return stereotype
		}
	}
	return "empty"
}

func activityNamesList() []string {
	return []string{"sequence", "flow", "scope", "if", "switch", "pick", "while", "repeatUntil", "forEach", "receive", "reply", "invoke", "assign", "wait", "throw", "rethrow", "exit", "empty", "compensate", "compensateScope", "validate", "extensionActivity", "onMessage", "onAlarm"}
}

func sortedActivities(objects []schema.Object) []schema.Object {
	items := activityChildren(objects)
	sort.SliceStable(items, func(i, j int) bool {
		a, _ := strconv.Atoi(items[i].Attributes["BPELOrder"])
		b, _ := strconv.Atoi(items[j].Attributes["BPELOrder"])
		return a < b
	})
	return items
}

func attrValue(attrs []attribute, name string) string {
	for _, attr := range attrs {
		if attr.Name == name || strings.HasSuffix(attr.Name, ":"+name) {
			return attr.Value
		}
	}
	return ""
}

func setAttribute(attrs []attribute, name, value string) []attribute {
	for i := range attrs {
		if attrs[i].Name == name || strings.HasSuffix(attrs[i].Name, ":"+name) {
			attrs[i].Value = value
			return attrs
		}
	}
	if value != "" {
		attrs = append(attrs, attribute{Name: name, Value: value})
	}
	return attrs
}

func ensureNamespace(attrs []attribute) []attribute {
	attrs = setAttribute(attrs, "xmlns:bpel", namespace)
	return attrs
}

func toXMLAttributes(attrs []attribute) []xml.Attr {
	result := make([]xml.Attr, 0, len(attrs))
	for _, attr := range attrs {
		result = append(result, xml.Attr{Name: xml.Name{Local: attr.Name}, Value: attr.Value})
	}
	return result
}

func serialize(root *node) (string, error) {
	var buffer bytes.Buffer
	buffer.WriteString(xml.Header)
	encoder := xml.NewEncoder(&buffer)
	var write func(*node) error
	write = func(item *node) error {
		if item.Name.Local == "" {
			return fmt.Errorf("BPEL 元素名称为空")
		}
		start := xml.StartElement{Name: xml.Name{Local: item.Name.Local}}
		seen := map[string]bool{}
		for _, attr := range item.Attrs {
			if seen[attr.Name.Local] {
				continue
			}
			seen[attr.Name.Local] = true
			start.Attr = append(start.Attr, attr)
		}
		if err := encoder.EncodeToken(start); err != nil {
			return err
		}
		if item.Text != "" {
			if err := encoder.EncodeToken(xml.CharData(item.Text)); err != nil {
				return err
			}
		}
		for _, child := range item.Children {
			if err := write(child); err != nil {
				return err
			}
		}
		return encoder.EncodeToken(start.End())
	}
	if err := write(root); err != nil {
		return "", err
	}
	if err := encoder.Flush(); err != nil {
		return "", err
	}
	return buffer.String() + "\n", nil
}

func first(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
