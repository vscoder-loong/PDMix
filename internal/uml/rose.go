package uml

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type roseValue struct {
	value string
	node  *roseNode
}

type roseNode struct {
	kind, name string
	qualified  string
	props      map[string]roseValue
	children   []*roseNode
}

func (n *roseNode) value(keys ...string) string {
	for _, key := range keys {
		if v := n.props[key].value; v != "" {
			return v
		}
	}
	return ""
}

func (n *roseNode) list(keys ...string) []*roseNode {
	var rows []*roseNode
	for _, key := range keys {
		if node := n.props[key].node; node != nil {
			if node.kind == "list" {
				rows = append(rows, node.children...)
			} else {
				rows = append(rows, node)
			}
		}
	}
	return rows
}

type roseToken struct {
	value  string
	kind   byte
	offset int
}

type roseParser struct {
	input  string
	cursor int
	count  int
	token  roseToken
	err    error
}

func (p *roseParser) next() {
	if p.err != nil {
		return
	}
	for p.cursor < len(p.input) && strings.ContainsRune(" \t\n\r,", rune(p.input[p.cursor])) {
		p.cursor++
	}
	start := p.cursor
	p.token = roseToken{offset: start}
	if start == len(p.input) {
		return
	}
	ch := p.input[start]
	p.cursor++
	switch ch {
	case '(', ')':
		p.token.kind = ch
	case '"':
		p.token.kind = '"'
		var value strings.Builder
		for p.cursor < len(p.input) {
			ch = p.input[p.cursor]
			p.cursor++
			if ch == '"' {
				p.token.value = value.String()
				return
			}
			if ch == '\\' && p.cursor < len(p.input) {
				switch p.input[p.cursor] {
				case '"', '\\':
					ch = p.input[p.cursor]
					p.cursor++
				}
			}
			value.WriteByte(ch)
		}
		p.err = p.failure("字符串未闭合")
	case '|':
		p.token.kind = '|'
		end := strings.IndexAny(p.input[p.cursor:], "\r\n")
		if end < 0 {
			end = len(p.input) - p.cursor
		}
		p.token.value = p.input[p.cursor : p.cursor+end]
		p.cursor += end
	default:
		p.token.kind = 'w'
		for p.cursor < len(p.input) && !strings.ContainsRune("() \t\n\r,", rune(p.input[p.cursor])) {
			p.cursor++
		}
		p.token.value = p.input[start:p.cursor]
	}
}

func (p *roseParser) failure(reason string) error {
	return fmt.Errorf("Rational Rose 第 %d 行：%s", 1+strings.Count(p.input[:p.token.offset], "\n"), reason)
}

func (p *roseParser) group(depth int) roseValue {
	p.count++
	if depth >= 128 || p.count > 250000 {
		p.err = p.failure("对象过多或嵌套过深")
		return roseValue{}
	}
	p.next()
	kind := strings.ToLower(p.token.value)
	if kind != "object" && kind != "list" {
		// Rose stores points and other coordinates as positional tuples.
		var values []string
		for p.err == nil && (p.token.kind == 'w' || p.token.kind == '"') {
			values = append(values, p.token.value)
			p.next()
		}
		p.close()
		return roseValue{value: strings.Join(values, " ")}
	}
	p.next()
	node := &roseNode{props: map[string]roseValue{}}
	if kind == "list" {
		node.kind = "list"
		if p.token.kind == 'w' || p.token.kind == '"' {
			p.next()
		}
	} else if p.token.kind == 'w' || p.token.kind == '"' {
		node.kind = strings.ToLower(p.token.value)
		p.next()
	} else {
		if p.err == nil {
			p.err = p.failure("对象或列表缺少类型")
		}
		return roseValue{}
	}
	if kind == "object" && p.token.kind == '"' {
		node.name = p.token.value
		p.next()
		if p.token.kind == '"' {
			node.qualified = p.token.value
			p.next()
		}
	}
	for p.err == nil && p.token.kind != ')' && p.token.kind != 0 {
		if p.token.kind == '(' {
			if value := p.group(depth + 1); value.node != nil {
				node.children = append(node.children, value.node)
			}
			continue
		}
		if kind == "list" || strings.HasPrefix(p.token.value, "@") {
			p.next()
			continue
		}
		key := strings.ToLower(p.token.value)
		p.next()
		var value roseValue
		switch p.token.kind {
		case '(':
			value = p.group(depth + 1)
		case '|':
			var lines []string
			for p.token.kind == '|' && p.err == nil {
				lines = append(lines, p.token.value)
				p.next()
			}
			value.value = strings.Join(lines, "\n")
		case 'w', '"':
			value.value = p.token.value
			p.next()
		default:
			if p.err == nil {
				p.err = p.failure("属性 " + key + " 缺少值")
			}
		}
		node.props[key] = value
	}
	p.close()
	return roseValue{node: node}
}

func (p *roseParser) close() {
	if p.err == nil {
		if p.token.kind != ')' {
			p.err = p.failure("对象未闭合")
		} else {
			p.next()
		}
	}
}

func roseText(data []byte) (string, error) {
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("请选择文本 Petal 格式的 Rational Rose .mdl 文件")
	}
	if utf8.Valid(data) {
		return string(data), nil
	}
	const cp1252 = "€�‚ƒ„…†‡ˆ‰Š‹Œ�Ž��‘’“”•–—˜™š›œ�žŸ"
	replacements := []rune(cp1252)
	var text strings.Builder
	for _, b := range data {
		if b >= 128 && b <= 159 {
			text.WriteRune(replacements[b-128])
		} else {
			text.WriteRune(rune(b))
		}
	}
	return text.String(), nil
}

func OpenRose(path string) (schema.Model, error) {
	data, name, err := readFile(path)
	if err != nil {
		return schema.Model{}, err
	}
	return ReadRose(data, name)
}

func ReadRose(data []byte, name string) (schema.Model, error) {
	if len(data) > fileLimit {
		return schema.Model{}, fmt.Errorf("Rational Rose 文件超过 64 MB")
	}
	input, err := roseText(data)
	if err != nil {
		return schema.Model{}, err
	}
	p := roseParser{input: input}
	p.next()
	var design *roseNode
	version := ""
	for p.token.kind == '(' && p.err == nil {
		node := p.group(0).node
		if node != nil {
			switch node.kind {
			case "petal":
				version = node.value("_written", "version")
			case "design", "class_category", "subsystem":
				design = node
			}
		}
	}
	if p.err != nil {
		return schema.Model{}, p.err
	}
	if design == nil || p.token.kind != 0 {
		return schema.Model{}, fmt.Errorf("文件中找不到 Rational Rose Petal 模型")
	}
	r := roseConverter{byID: map[string]*element{}, byName: map[string]*element{}, ambiguous: map[string]bool{}}
	root := newElement("Model", "Model", "_rose_model")
	modelName := first(design.name, name)
	if modelName == "Logical View File" || modelName == "Logical View" {
		modelName = first(name, modelName)
	}
	root.set("name", modelName)
	r.common(root, design)
	if design.kind == "design" {
		for _, view := range design.list("root_category", "root_usecase_package", "root_subsystem", "root_deployment", "process_structure") {
			r.contents(root, view, view.name)
		}
		r.contents(root, design, "")
	} else {
		r.contents(root, design, design.name)
	}
	for _, link := range r.links {
		r.convertLink(link)
	}
	for _, typed := range r.typed {
		if value := r.resolve(typed.name, "", typed.scope); value != nil {
			typed.node.set("type", value.attrs["xmi:id"])
		} else {
			if r.primitives == nil {
				r.primitives = map[string]*element{}
			}
			typ := r.primitives[typed.name]
			if typ == nil {
				typ = root.add("packagedElement", "PrimitiveType", stableXMLID("rose-type:"+typed.name))
				typ.set("name", typed.name)
				r.primitives[typed.name] = typ
			}
			typed.node.set("type", typ.attrs["xmi:id"])
		}
	}
	m, err := toModel(root, name, "Rational Rose", version, r.diagramHints(), r.notes)
	if err == nil {
		m.Graph.Target = roseLanguage(first(design.value("language"), r.language))
		m.Source.Target = m.Graph.Target
	}
	return m, err
}

type roseTyped struct {
	node        *element
	name, scope string
}

type roseLink struct {
	node          *roseNode
	parent, owner *element
	scope         string
}

type roseConverter struct {
	byID       map[string]*element
	byName     map[string]*element
	ambiguous  map[string]bool
	primitives map[string]*element
	typed      []roseTyped
	links      []roseLink
	diagrams   []*roseNode
	language   string
	notes      []string
}

func (r *roseConverter) common(node *element, rose *roseNode) {
	node.set("stereotype", rose.value("stereotype"))
	access := strings.ToLower(strings.TrimPrefix(rose.value("exportcontrol", "opexportcontrol", "visibility"), "Export"))
	switch access {
	case "public", "private", "protected", "package":
		node.set("visibility", access)
	case "implementation":
		node.set("visibility", "package")
	}
	writeComment(node, rose.value("documentation", "description"))
}

func roseLanguage(language string) string {
	switch strings.ToLower(language) {
	case "java":
		return "Java"
	case "c++", "vc++":
		return "C++"
	case "corba":
		return "IDL-CORBA"
	case "xml-dtd":
		return "XML-DTD"
	case "visual basic":
		return "Visual Basic 6"
	default:
		return "Analysis"
	}
}

func qualified(scope, name string) string {
	if scope == "" {
		return name
	}
	return scope + "::" + name
}

func roseID(quid string) string {
	if quid == "" {
		return "_rose_" + schema.NewID()
	}
	return stableXMLID("rose:" + quid)
}

var roseClasses = map[string]string{
	"class_category": "Package", "usecase_package": "Package", "subsystem": "Package",
	"class": "Class", "interface": "Interface", "usecase": "UseCase", "use_case": "UseCase",
	"actor": "Actor", "component": "Component", "module": "Component", "processor": "Node", "device": "Device",
}

func (r *roseConverter) contents(parent *element, owner *roseNode, scope string) {
	for _, child := range owner.list("logical_models", "physical_models", "usecase_models", "deployment_models",
		"classes", "nested_classes", "nestedclasses", "categories", "modules", "processors") {
		r.convertObject(parent, child, scope)
	}
	for _, diagram := range owner.list("logical_presentations", "physical_presentations", "usecase_presentations", "deployment_presentations", "diagrams", "procsndevs") {
		if strings.Contains(diagram.kind, "diagram") {
			r.diagrams = append(r.diagrams, diagram)
		}
	}
	for _, link := range owner.list("associations", "relationships") {
		r.links = append(r.links, roseLink{link, parent, nil, scope})
	}
}

func (r *roseConverter) convertObject(parent *element, rose *roseNode, scope string) {
	kind := roseClasses[rose.kind]
	if kind == "" {
		switch rose.kind {
		case "association", "inheritance_relationship", "uses_relationship", "dependency", "realize_relationship", "realization_relationship":
			r.links = append(r.links, roseLink{rose, parent, nil, scope})
		default:
			r.notes = append(r.notes, "未转换的 Rose 对象类型："+rose.kind)
		}
		return
	}
	qu := rose.value("quid")
	if qu != "" && r.byID[strings.ToLower(qu)] != nil {
		r.notes = append(r.notes, "已跳过重复的 Rose 对象："+rose.name)
		return
	}
	stereotype := strings.Trim(strings.ToLower(rose.value("stereotype")), "<> ")
	if kind == "Class" {
		switch stereotype {
		case "actor", "business actor", "business worker":
			kind = "Actor"
		case "interface":
			kind = "Interface"
		}
	}
	tag := "packagedElement"
	if parent.kind() == "Class" || parent.kind() == "Interface" || parent.kind() == "Component" {
		tag = "nestedClassifier"
	}
	n := parent.add(tag, kind, roseID(qu))
	n.set("name", rose.name)
	r.common(n, rose)
	n.set("isAbstract", xmlBool(strings.ToLower(rose.value("abstract", "is_abstract"))))
	r.language = first(r.language, rose.value("language"))
	if qu != "" {
		r.byID[strings.ToLower(qu)] = n
	}
	path := qualified(scope, rose.name)
	for _, alias := range []string{path, rose.name} {
		if previous := r.byName[alias]; previous != nil && previous != n {
			r.ambiguous[alias] = true
		}
		r.byName[alias] = n
	}
	if strings.EqualFold(rose.value("is_unit"), "TRUE") && strings.EqualFold(rose.value("is_loaded"), "FALSE") {
		r.notes = append(r.notes, "模型引用了独立的 Rose 受控单元："+path)
	}
	r.contents(n, rose, path)
	for _, attr := range rose.list("class_attributes", "attributes") {
		field := n.add("ownedAttribute", "Property", roseID(attr.value("quid")))
		field.set("name", attr.name)
		r.common(field, attr)
		field.set("isStatic", xmlBool(strings.ToLower(attr.value("class_level", "static"))))
		field.set("isDerived", xmlBool(strings.ToLower(attr.value("derived"))))
		roseBounds(field, attr.value("cardinality", "multiplicity"))
		writeDefault(field, attr.value("initv", "initial_value", "default"))
		r.typeFor(field, attr.value("type"), path)
	}
	for _, op := range rose.list("operations") {
		method := n.add("ownedOperation", "Operation", roseID(op.value("quid")))
		method.set("name", op.name)
		r.common(method, op)
		method.set("isStatic", xmlBool(strings.ToLower(op.value("class_level", "static"))))
		method.set("isAbstract", xmlBool(strings.ToLower(op.value("abstract", "is_abstract"))))
		for _, param := range op.list("parameters") {
			part := method.add("ownedParameter", "Parameter", roseID(param.value("quid")))
			part.set("name", param.name)
			part.set("direction", strings.ToLower(param.value("direction")))
			writeDefault(part, param.value("default", "initv"))
			r.typeFor(part, param.value("type"), path)
		}
		if result := op.value("result", "return_type"); result != "" {
			ret := method.add("ownedParameter", "Parameter", method.attrs["xmi:id"]+"_return")
			ret.set("direction", "return")
			r.typeFor(ret, result, path)
		}
	}
	for _, link := range rose.list("superclasses", "used_nodes", "realized_interfaces", "dependencies") {
		r.links = append(r.links, roseLink{link, parent, n, path})
	}
}

func (r *roseConverter) typeFor(node *element, name, scope string) {
	if name != "" {
		r.typed = append(r.typed, roseTyped{node, name, scope})
	}
}

func roseBounds(node *element, value string) {
	if lower, upper, ok := parseBounds(strings.ReplaceAll(value, " ", "")); ok {
		node.set("lower", lower)
		node.set("upper", upper)
	}
}

func (r *roseConverter) resolve(name, quid, scope string) *element {
	if n := r.byID[strings.ToLower(quid)]; n != nil {
		return n
	}
	if name == "" {
		return nil
	}
	for path := scope; path != ""; {
		alias := qualified(path, name)
		if n := r.byName[alias]; n != nil && !r.ambiguous[alias] {
			return n
		}
		i := strings.LastIndex(path, "::")
		if i < 0 {
			break
		}
		path = path[:i]
	}
	if !r.ambiguous[name] {
		return r.byName[name]
	}
	return nil
}

func (r *roseConverter) convertLink(link roseLink) {
	rose, parent, owner := link.node, link.parent, link.owner
	id := roseID(rose.value("quid"))
	if rose.kind == "association" {
		var endpoints []*element
		roles := rose.list("roles")
		for _, role := range roles {
			target := r.resolve(role.value("supplier", "type"), role.value("quidu", "supplier_quid"), link.scope)
			if target != nil {
				endpoints = append(endpoints, target)
			}
		}
		if len(endpoints) == 2 && len(roles) == 2 {
			association := parent.add("packagedElement", "Association", id)
			association.set("name", rose.name)
			r.common(association, rose)
			var members, navigable []string
			for i, role := range roles {
				key := fmt.Sprintf("%s_role%d", id, i)
				end := association.add("ownedEnd", "Property", key)
				end.set("type", endpoints[i].attrs["xmi:id"])
				end.set("association", id)
				end.set("name", role.name)
				r.common(end, role)
				roseBounds(end, role.value("client_cardinality", "supplier_cardinality", "cardinality"))
				if strings.EqualFold(role.value("is_navigable", "navigable"), "TRUE") {
					navigable = append(navigable, key)
				}
				if strings.EqualFold(role.value("is_aggregate"), "TRUE") {
					end.set("aggregation", "shared")
					if strings.EqualFold(role.value("is_composite", "containment"), "TRUE") || role.value("containment") == "By Value" {
						end.set("aggregation", "composite")
					}
				}
				members = append(members, key)
			}
			association.set("memberEnd", strings.Join(members, " "))
			association.set("navigableOwnedEnd", strings.Join(navigable, " "))
			return
		}
	} else {
		supplier := r.resolve(rose.value("supplier"), rose.value("quidu", "supplier_quid"), link.scope)
		if owner == nil {
			owner = r.resolve(rose.value("client"), rose.value("client_quid"), link.scope)
		}
		if supplier != nil && owner != nil {
			var node *element
			switch rose.kind {
			case "inheritance_relationship":
				node = owner.add("generalization", "Generalization", id)
				node.set("general", supplier.attrs["xmi:id"])
			case "realize_relationship", "realization_relationship":
				node = owner.add("interfaceRealization", "InterfaceRealization", id)
				node.set("contract", supplier.attrs["xmi:id"])
				node.set("implementingClassifier", owner.attrs["xmi:id"])
			default:
				node = parent.add("packagedElement", "Dependency", id)
				node.set("client", owner.attrs["xmi:id"])
				node.set("supplier", supplier.attrs["xmi:id"])
			}
			node.set("name", rose.name)
			r.common(node, rose)
			return
		}
	}
	r.notes = append(r.notes, "未找到 Rose 关系端点："+first(rose.name, rose.value("quid")))
}

func (r *roseConverter) diagramHints() []diagramHint {
	hints := []diagramHint{}
	for _, rose := range r.diagrams {
		kind := map[string]string{"classdiagram": "Class", "usecasediagram": "UseCase",
			"componentdiagram": "Component", "module_diagram": "Component",
			"deploymentdiagram": "Deployment", "process_diagram": "Deployment"}[rose.kind]
		if kind == "" {
			r.notes = append(r.notes, "未转换的 Rose 图类型："+rose.kind)
			continue
		}
		hint := diagramHint{name: first(rose.name, rose.kind), nodes: map[*element]schema.Point{}}
		for _, view := range rose.list("items", "views") {
			target := r.resolve(first(view.qualified, view.value("name")), view.value("quidu", "model_quid"), "")
			if target == nil {
				if ref := view.props["model"].node; ref != nil {
					target = r.resolve(ref.name, ref.value("quidu", "quid"), "")
				}
			}
			xy := strings.Fields(view.value("location"))
			if target == nil || len(xy) != 2 {
				continue
			}
			x, xerr := strconv.ParseFloat(xy[0], 64)
			y, yerr := strconv.ParseFloat(xy[1], 64)
			if xerr != nil || yerr != nil {
				continue
			}
			if _, shown := hint.nodes[target]; !shown {
				hint.nodes[target] = schema.Point{X: x / 4, Y: y / 4}
			}
			if kind == "Class" && target.kind() == "UseCase" {
				kind = "UseCase"
			}
		}
		if len(hint.nodes) != 0 && len(hints) < 128 {
			hint.class, hint.collection = kind+"Diagram", kind+"Diagrams"
			hints = append(hints, hint)
		}
	}
	return hints
}
