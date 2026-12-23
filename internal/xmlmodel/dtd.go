package xmlmodel

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const dtdDetails = "DTDDeclarations"

func readDTD(g *schema.Graph, input string) error {
	var tokens []dtdDeclaration
	if !utf8.ValidString(input) {
		return fmt.Errorf("DTD 定义需要 UTF-8 或带 BOM 的 UTF-16 编码")
	}
	for input = strings.TrimSpace(input); input != ""; input = strings.TrimSpace(input) {
		if len(tokens) >= maxNodes {
			return fmt.Errorf("DTD 声明数量超出范围")
		}
		var declaration dtdDeclaration
		var err error
		declaration, input, err = nextDeclaration(input)
		if err != nil {
			return err
		}
		tokens = append(tokens, declaration)
	}
	elements := map[string]int{}
	for _, d := range tokens {
		if d.kind != "ELEMENT" {
			continue
		}
		name, content := dtdWord(d.body)
		if !qname.MatchString(name) || !validContent(content) {
			return fmt.Errorf("DTD 元素 %q 的内容模型无效", name)
		}
		if _, exists := elements[name]; exists {
			return fmt.Errorf("DTD 元素 %q 重复声明", name)
		}
		elements[name] = len(g.Objects)
		addObject(g, "Element", "Model.Items", g.RootID, map[string]string{"Name": name, "Code": name, "DTDContent": content})
	}
	for index, d := range tokens {
		order := fmt.Sprintf("%d", index+1)
		name, rest := dtdWord(d.body)
		switch d.kind {
		case "ELEMENT":
			g.Objects[elements[name]].Attributes[xmlOrder] = order
		case "ATTLIST":
			elem, exists := elements[name]
			if !exists {
				addObject(g, "DTDDeclaration", dtdDetails, g.RootID, map[string]string{"DTDSource": d.raw, xmlOrder: order})
				continue
			}
			group := addObject(g, "DTDAttributeList", dtdDetails, g.Objects[elem].ID, map[string]string{xmlOrder: order})
			for rest != "" {
				if len(g.Objects) >= maxNodes {
					return fmt.Errorf("DTD 属性数量超出范围")
				}
				attribute, tail, err := dtdAttribute(rest)
				if err != nil {
					return fmt.Errorf("DTD 元素 %s：%w", name, err)
				}
				if attribute == nil {
					addObject(g, "DTDDeclaration", dtdDetails, group, map[string]string{"DTDSource": rest})
					break
				}
				addObject(g, "Attribute", "Element.Attributes", group, attribute)
				rest = tail
			}
		case "ENTITY", "NOTATION":
			if name == "%" {
				entity, value := dtdWord(rest)
				name, rest = "% "+entity, value
			}
			addObject(g, map[string]string{"ENTITY": "Entity", "NOTATION": "Notation"}[d.kind],
				"Model.Items", g.RootID, map[string]string{"Name": name, "Code": name, "DTDDefinition": rest, xmlOrder: order})
		default:
			addObject(g, "DTDDeclaration", dtdDetails, g.RootID, map[string]string{"DTDSource": d.raw, xmlOrder: order})
		}
	}
	return nil
}

type dtdDeclaration struct {
	kind string
	body string
	raw  string
}

func nextDeclaration(input string) (dtdDeclaration, string, error) {
	specialEnd := ""
	switch {
	case strings.HasPrefix(input, "<?"):
		specialEnd = "?>"
	case strings.HasPrefix(input, "<!--"):
		specialEnd = "-->"
	case strings.HasPrefix(input, "%"):
		specialEnd = ";"
	}
	if specialEnd != "" {
		if end := strings.Index(input, specialEnd); end >= 0 {
			end += len(specialEnd)
			raw := input[:end]
			if specialEnd == ";" && !qname.MatchString(raw[1:len(raw)-1]) {
				return dtdDeclaration{}, "", fmt.Errorf("DTD 参数实体引用无效")
			}
			if !strings.HasPrefix(raw, "<?xml ") {
				return dtdDeclaration{raw: raw}, input[end:], nil
			}
			return dtdDeclaration{}, input[end:], nil
		}
	}
	if strings.HasPrefix(input, "<![") {
		// Keep conditional sections intact without interpreting parameter entities.
		depth := 1
		for i := 3; i+3 <= len(input); {
			switch input[i : i+3] {
			case "<![":
				depth++
				i += 3
			case "]]>":
				depth--
				i += 3
				if depth == 0 {
					return dtdDeclaration{raw: input[:i]}, input[i:], nil
				}
			default:
				i++
			}
		}
	}
	if strings.HasPrefix(input, "<!") && specialEnd == "" && !strings.HasPrefix(input, "<![") {
		var quote rune
		for i, r := range input[2:] {
			switch {
			case quote != 0:
				if quote == r {
					quote = 0
				}
			case r == '\'' || r == '"':
				quote = r
			case r == '>':
				kind, body := dtdWord(input[2 : i+2])
				if slices.Contains([]string{"ELEMENT", "ATTLIST", "ENTITY", "NOTATION"}, kind) && body != "" {
					return dtdDeclaration{kind, body, input[:i+3]}, input[i+3:], nil
				}
				return dtdDeclaration{}, "", fmt.Errorf("不支持的 DTD 声明 %q", kind)
			}
		}
	}
	return dtdDeclaration{}, "", fmt.Errorf("DTD 包含无法读取或未闭合的声明")
}

func dtdWord(input string) (string, string) {
	if i := strings.IndexFunc(input, unicode.IsSpace); i >= 0 {
		return input[:i], strings.TrimSpace(input[i:])
	}
	return input, ""
}

func dtdType(input string) (string, string) {
	prefix := ""
	if word, rest := dtdWord(input); word == "NOTATION" {
		prefix, input = "NOTATION ", rest
	}
	if strings.HasPrefix(input, "(") {
		if end := strings.IndexByte(input, ')'); end >= 0 {
			return prefix + input[:end+1], strings.TrimSpace(input[end+1:])
		}
		return "", ""
	}
	if prefix != "" {
		return "", ""
	}
	return dtdWord(input)
}

func validDTDType(input string) bool {
	if slices.Contains([]string{"CDATA", "ID", "IDREF", "IDREFS", "ENTITY", "ENTITIES", "NMTOKEN", "NMTOKENS"}, input) {
		return true
	}
	enumeration, notation := strings.CutPrefix(input, "NOTATION ")
	if len(enumeration) < 3 || enumeration[0] != '(' || enumeration[len(enumeration)-1] != ')' {
		return false
	}
	for value := range strings.SplitSeq(enumeration[1:len(enumeration)-1], "|") {
		value = strings.TrimSpace(value)
		if notation && !qname.MatchString(value) || !notation && (value == "" || strings.ContainsFunc(value, func(r rune) bool {
			return !(unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune("_.:-·", r))
		})) {
			return false
		}
	}
	return true
}

func dtdAttribute(input string) (map[string]string, string, error) {
	if strings.HasPrefix(input, "%") {
		return nil, "", nil
	}
	name, rest := dtdWord(input)
	kind, rest := dtdType(rest)
	if !qname.MatchString(name) || !validDTDType(kind) || rest == "" {
		return nil, "", fmt.Errorf("属性 %q 的名称、类型或默认值无效", name)
	}
	use, _ := dtdWord(rest)
	attrs := map[string]string{"Name": name, "Code": name, "TypeName": kind}
	if use == "#REQUIRED" || use == "#IMPLIED" {
		attrs["Use"], rest = use, strings.TrimSpace(rest[len(use):])
		return attrs, rest, nil
	}
	if use == "#FIXED" {
		attrs["Use"], rest = use, strings.TrimSpace(rest[len(use):])
	}
	if len(rest) == 0 || !strings.ContainsRune("\"'", rune(rest[0])) {
		return nil, "", fmt.Errorf("属性 %q 的默认值需要引号", name)
	}
	end := strings.IndexByte(rest[1:], rest[0])
	if end < 0 {
		return nil, "", fmt.Errorf("属性 %q 的默认值未闭合", name)
	}
	attrs["Attribute.DefaultValue"] = rest[1 : end+1]
	return attrs, strings.TrimSpace(rest[end+2:]), nil
}

func validContent(input string) bool {
	if input == "EMPTY" || input == "ANY" {
		return true
	}
	if input == "" || strings.ContainsAny(input, "<>\"'") {
		return false
	}
	depth := 0
	for _, r := range input {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		default:
			if !unicode.IsSpace(r) && !unicode.IsLetter(r) && !unicode.IsDigit(r) &&
				!unicode.IsMark(r) && !strings.ContainsRune("#_|,.:-·?*+%&;", r) {
				return false
			}
		}
		if depth < 0 || depth > maxDepth {
			return false
		}
	}
	return depth == 0 && (strings.HasPrefix(input, "(") || strings.HasPrefix(input, "%"))
}

type dtdOutput struct {
	order string
	line  string
}

func writeDTD(g *schema.Graph) (string, error) {
	children := childrenByParent(g)
	outputs := []dtdOutput{}
	add := func(o schema.Object, line string) {
		if line != "" {
			outputs = append(outputs, dtdOutput{o.Attributes[xmlOrder], line})
		}
	}
	for _, o := range children[g.RootID] {
		switch o.Class {
		case "Element":
			content := o.Attributes["DTDContent"]
			if content == "" {
				content = "EMPTY"
			}
			if !qname.MatchString(o.Code()) || !validContent(content) {
				return "", fmt.Errorf("DTD 元素 %q 的名称或内容模型无效", o.Code())
			}
			add(o, "<!ELEMENT "+o.Code()+" "+content+">")
			for _, child := range children[o.ID] {
				var attrs []schema.Object
				switch child.Class {
				case "DTDAttributeList":
					attrs = children[child.ID]
				case "Attribute":
					attrs = []schema.Object{child}
				}
				if len(attrs) == 0 {
					continue
				}
				lines := []string{"<!ATTLIST " + o.Code()}
				for _, a := range attrs {
					line, err := writeDTDAttribute(a)
					if err != nil {
						return "", err
					}
					lines = append(lines, "  "+line)
				}
				add(child, strings.Join(lines, "\n")+"\n>")
			}
		case "Entity", "Notation":
			name := strings.TrimPrefix(o.Code(), "% ")
			value := o.Attributes["DTDDefinition"]
			kind := strings.ToUpper(o.Class)
			line := "<!" + kind + " " + o.Code() + " " + value + ">"
			d, tail, err := nextDeclaration(line)
			if !qname.MatchString(name) || value == "" || err != nil || tail != "" || d.kind != kind {
				return "", fmt.Errorf("DTD 声明 %q 无效", o.Code())
			}
			add(o, line)
		case "DTDDeclaration":
			add(o, o.Attributes["DTDSource"])
		}
	}
	slices.SortStableFunc(outputs, func(a, b dtdOutput) int {
		return orderedIndex(a.order) - orderedIndex(b.order)
	})
	var out strings.Builder
	for _, item := range outputs {
		out.WriteString(item.line)
		out.WriteByte('\n')
	}
	return out.String(), nil
}

func writeDTDAttribute(a schema.Object) (string, error) {
	if a.Class == "DTDDeclaration" {
		return a.Attributes["DTDSource"], nil
	}
	if !qname.MatchString(a.Code()) {
		return "", fmt.Errorf("DTD 属性名 %q 无效", a.Code())
	}
	kind := a.Attributes["TypeName"]
	if kind == "" {
		kind = "CDATA"
	}
	if !validDTDType(kind) {
		return "", fmt.Errorf("DTD 属性 %q 的类型 %q 无效", a.Code(), kind)
	}
	use := a.Attributes["Use"]
	switch use {
	case "#REQUIRED", "#IMPLIED":
		return a.Code() + " " + kind + " " + use, nil
	case "", "#FIXED":
		value, hasValue := a.Attributes["Attribute.DefaultValue"]
		if !hasValue && use == "" {
			return a.Code() + " " + kind + " #IMPLIED", nil
		}
		if use != "" {
			use += " "
		}
		value = strings.ReplaceAll(value, "\"", "&#34;")
		return a.Code() + " " + kind + " " + use + "\"" + value + "\"", nil
	default:
		return "", fmt.Errorf("DTD 属性 %q 的使用方式 %q 无效", a.Code(), use)
	}
}
