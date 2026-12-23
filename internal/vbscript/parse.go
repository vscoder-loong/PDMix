// Package vbscript interprets a subset of PowerDesigner VBScript against an editable PDM.
package vbscript

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxSource = 1 << 20
const maxNesting = 64

type lineError struct {
	line int
	err  error
}

func (e *lineError) Error() string { return fmt.Sprintf("第 %d 行：%s", e.line, e.err) }
func (e *lineError) Unwrap() error { return e.err }

type tokenKind uint8

const (
	wordToken tokenKind = iota + 1
	stringToken
	numberToken
	symbolToken
)

type token struct {
	kind tokenKind
	text string
}

type scriptLine struct {
	number int
	tokens []token
}

func scan(source string) ([]scriptLine, error) {
	if len(source) > maxSource || !utf8.ValidString(source) {
		return nil, fmt.Errorf("脚本需为有效文本且不能超过 1 MB")
	}
	source = strings.TrimPrefix(source, "\uFEFF")
	source = strings.ReplaceAll(strings.ReplaceAll(source, "\r\n", "\n"), "\r", "\n")
	var lines []scriptLine
	var pending scriptLine
	for i, raw := range strings.Split(source, "\n") {
		if pending.number == 0 {
			pending.number = i + 1
		}
		tokens, continued, err := scanLine(raw)
		if err != nil {
			return nil, &lineError{i + 1, err}
		}
		pending.tokens = append(pending.tokens, tokens...)
		if len(pending.tokens) > 512 {
			return nil, &lineError{pending.number, fmt.Errorf("语句过长")}
		}
		if continued {
			continue
		}
		if len(pending.tokens) != 0 {
			lines = append(lines, pending)
		}
		pending = scriptLine{}
	}
	if pending.number != 0 {
		return nil, &lineError{pending.number, fmt.Errorf("续行缺少下一行")}
	}
	return lines, nil
}

func scanLine(raw string) (tokens []token, continued bool, err error) {
	for i := 0; i < len(raw); {
		start := i
		r, size := utf8.DecodeRuneInString(raw[i:])
		i += size
		switch {
		case unicode.IsSpace(r):
		case r == '\'':
			return tokens, false, nil
		case r == '"':
			var value strings.Builder
			closed := false
			for i < len(raw) {
				b := raw[i]
				i++
				if b == '"' {
					if i == len(raw) || raw[i] != '"' {
						closed = true
						break
					}
					i++
				}
				value.WriteByte(b)
			}
			if !closed {
				return nil, false, fmt.Errorf("字符串缺少结束引号")
			}
			tokens = append(tokens, token{stringToken, value.String()})
		case r == '_' && start > 0 && len(tokens) > 0 && strings.TrimSpace(raw[i:]) == "":
			if previous, _ := utf8.DecodeLastRuneInString(raw[:start]); unicode.IsSpace(previous) {
				return tokens, true, nil
			}
			return nil, false, fmt.Errorf("续行符前需要空格")
		case unicode.IsLetter(r) || r == '_':
			for i < len(raw) {
				next, width := utf8.DecodeRuneInString(raw[i:])
				if !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '_' {
					break
				}
				i += width
			}
			word := strings.ToLower(raw[start:i])
			if word == "rem" && len(tokens) == 0 {
				return nil, false, nil
			}
			tokens = append(tokens, token{wordToken, word})
		case r >= '0' && r <= '9':
			for i < len(raw) && raw[i] >= '0' && raw[i] <= '9' {
				i++
			}
			tokens = append(tokens, token{numberToken, raw[start:i]})
		case strings.ContainsRune("().,=&<>+-", r):
			if r == '<' && i < len(raw) && raw[i] == '>' {
				i++
			}
			tokens = append(tokens, token{symbolToken, raw[start:i]})
		default:
			return nil, false, fmt.Errorf("暂不支持字符 %q", r)
		}
	}
	return tokens, false, nil
}

type cursor []token

func (c cursor) keyword() string {
	if len(c) > 0 && c[0].kind != stringToken {
		return c[0].text
	}
	return ""
}

func (c *cursor) take(key string) bool {
	if c.keyword() != key {
		return false
	}
	*c = (*c)[1:]
	return true
}

func (c *cursor) expect(key string) error {
	if !c.take(key) {
		return fmt.Errorf("此处需要 %s", key)
	}
	return nil
}

func (c *cursor) identifier() (string, error) {
	if len(*c) == 0 || (*c)[0].kind != wordToken {
		return "", fmt.Errorf("此处需要变量、属性或过程名")
	}
	word := (*c)[0].text
	*c = (*c)[1:]
	return word, nil
}

func (c cursor) done() error {
	if len(c) != 0 {
		return fmt.Errorf("无法识别语句中的 %q", c[0].text)
	}
	return nil
}

type expressionKind uint8

const (
	literal expressionKind = iota
	variable
	property
	invocation
	unary
	binary
)

type expression struct {
	kind  expressionKind
	name  string
	value any
	left  *expression
	right *expression
	args  []*expression
}

func precedence(operator string) int {
	switch operator {
	case "or":
		return 1
	case "and":
		return 2
	case "=", "<>", "is":
		return 4
	case "&", "+":
		return 5
	default:
		return 0
	}
}

func (c *cursor) expression(minimum, depth int) (*expression, error) {
	if depth > maxNesting {
		return nil, fmt.Errorf("表达式嵌套过深")
	}
	if len(*c) == 0 {
		return nil, fmt.Errorf("此处需要表达式")
	}
	first := (*c)[0]
	var node *expression
	var err error
	switch {
	case c.take("not"):
		node = &expression{kind: unary, name: "not"}
		node.right, err = c.expression(4, depth+1)
	case c.take("("):
		node, err = c.expression(1, depth+1)
		if err == nil {
			err = c.expect(")")
		}
	case first.kind == stringToken:
		*c = (*c)[1:]
		node = &expression{kind: literal, value: first.text}
	case first.kind == numberToken || c.take("-"):
		number, sign := first.text, int64(1)
		if first.text == "-" {
			if len(*c) == 0 || (*c)[0].kind != numberToken {
				return nil, fmt.Errorf("负号后需要整数")
			}
			number, sign = (*c)[0].text, -1
		}
		*c = (*c)[1:]
		var value int64
		value, err = strconv.ParseInt(number, 10, 64)
		node = &expression{kind: literal, value: sign * value}
	default:
		var name string
		name, err = c.identifier()
		node = &expression{kind: variable, name: name}
	}
	if err != nil {
		return nil, err
	}
	for {
		switch {
		case c.take("."):
			name, err := c.identifier()
			if err != nil {
				return nil, err
			}
			node = &expression{kind: property, name: name, left: node}
		case c.take("("):
			var args []*expression
			if !c.take(")") {
				args, err = c.arguments(depth + 1)
				if err == nil {
					err = c.expect(")")
				}
				if err != nil {
					return nil, err
				}
			}
			node = &expression{kind: invocation, left: node, args: args}
		default:
			operator := c.keyword()
			level := precedence(operator)
			if level < minimum {
				return node, nil
			}
			c.take(operator)
			right, err := c.expression(level+1, depth+1)
			if err != nil {
				return nil, err
			}
			node = &expression{kind: binary, name: operator, left: node, right: right}
		}
	}
}

func (c *cursor) arguments(depth int) ([]*expression, error) {
	var args []*expression
	for {
		value, err := c.expression(1, depth)
		if err != nil {
			return nil, err
		}
		args = append(args, value)
		if !c.take(",") {
			return args, nil
		}
	}
}

type statementKind uint8

const (
	assignment statementKind = iota
	objectAssignment
	procedureCall
	condition
	iteration
	resumeNext
	stopOnError
)

type statement struct {
	line     int
	kind     statementKind
	target   *expression
	value    *expression
	name     string
	args     []*expression
	body     []statement
	branches []branch
}

type branch struct {
	line int
	test *expression
	body []statement
}

type parameter struct {
	name  string
	byVal bool
}

type procedure struct {
	params []parameter
	locals map[string]bool
	body   []statement
}

type program struct {
	main       procedure
	procedures map[string]procedure
	explicit   bool
}

type parser struct {
	lines  []scriptLine
	offset int
	locals map[string]bool
}

func compile(source string) (program, error) {
	lines, err := scan(source)
	if err != nil {
		return program{}, err
	}
	p := parser{lines: lines, locals: make(map[string]bool)}
	t := program{main: procedure{locals: p.locals}, procedures: make(map[string]procedure)}
	if c := p.current(); c.take("option") {
		if !c.take("explicit") || c.done() != nil {
			return program{}, &lineError{p.lineNumber(), fmt.Errorf("此处支持 Option Explicit")}
		}
		t.explicit = true
		p.offset++
	}
	for p.offset < len(p.lines) {
		c := p.current()
		line := p.lineNumber()
		if c.take("private") || c.take("public") || c.keyword() == "sub" {
			name, proc, err := p.parseProcedure(c)
			if err != nil {
				return program{}, withLine(line, err)
			}
			if _, exists := t.procedures[name]; exists {
				return program{}, &lineError{line, fmt.Errorf("过程 %q 已定义", name)}
			}
			t.procedures[name] = proc
			continue
		}
		s, hasStatement, err := p.statement(0)
		if err != nil {
			return program{}, err
		}
		if hasStatement {
			t.main.body = append(t.main.body, s)
		}
	}
	return t, nil
}

func (p *parser) current() cursor {
	if p.offset == len(p.lines) {
		return nil
	}
	return p.lines[p.offset].tokens
}

func (p *parser) lineNumber() int {
	if p.offset == len(p.lines) {
		return p.lines[p.offset-1].number
	}
	return p.lines[p.offset].number
}

func (p *parser) parseProcedure(c cursor) (string, procedure, error) {
	if err := c.expect("sub"); err != nil {
		return "", procedure{}, err
	}
	name, err := c.identifier()
	if err != nil {
		return "", procedure{}, err
	}
	proc := procedure{locals: make(map[string]bool)}
	if c.take("(") && !c.take(")") {
		for {
			byVal := c.take("byval")
			if !byVal {
				c.take("byref")
			}
			param, err := c.identifier()
			if err != nil {
				return "", procedure{}, err
			}
			if proc.locals[param] {
				return "", procedure{}, fmt.Errorf("参数 %q 重复", param)
			}
			proc.locals[param] = true
			proc.params = append(proc.params, parameter{param, byVal})
			if !c.take(",") {
				break
			}
		}
		if err := c.expect(")"); err != nil {
			return "", procedure{}, err
		}
	}
	if err := c.done(); err != nil {
		return "", procedure{}, err
	}
	p.offset++
	outer := p.locals
	p.locals = proc.locals
	proc.body, err = p.block(1)
	p.locals = outer
	if err != nil {
		return "", procedure{}, err
	}
	if err := p.end("sub"); err != nil {
		return "", procedure{}, err
	}
	return name, proc, nil
}

func (p *parser) block(depth int) ([]statement, error) {
	var body []statement
	for p.offset < len(p.lines) {
		switch p.current().keyword() {
		case "else", "elseif", "end", "next":
			return body, nil
		}
		s, hasStatement, err := p.statement(depth)
		if err != nil {
			return nil, err
		}
		if hasStatement {
			body = append(body, s)
		}
	}
	return body, nil
}

func (p *parser) end(block string) error {
	c := p.current()
	if !c.take("end") || !c.take(block) {
		return fmt.Errorf("缺少 End %s", block)
	}
	if err := c.done(); err != nil {
		return err
	}
	p.offset++
	return nil
}

func (p *parser) statement(depth int) (statement, bool, error) {
	line := p.lineNumber()
	c := p.current()
	p.offset++
	if depth >= maxNesting {
		return statement{}, false, &lineError{line, fmt.Errorf("语句嵌套过深")}
	}
	var s statement
	var err error
	switch {
	case c.take("dim"):
		err = p.declare(c)
		if err == nil {
			return statement{}, false, nil
		}
	case c.take("if"):
		s, err = p.parseCondition(c, line, depth)
	case c.take("for"):
		s, err = p.parseIteration(c, depth)
	case c.keyword() == "else" || c.keyword() == "elseif" || c.keyword() == "end" || c.keyword() == "next":
		err = fmt.Errorf("未匹配的 %s", c.keyword())
	default:
		s, err = simpleStatement(c)
	}
	if err != nil {
		if _, nested := err.(*lineError); nested {
			return statement{}, false, err
		}
		return statement{}, false, &lineError{line, err}
	}
	s.line = line
	return s, true, nil
}

func (p *parser) declare(c cursor) error {
	for {
		name, err := c.identifier()
		if err != nil {
			return err
		}
		if p.locals[name] {
			return fmt.Errorf("变量 %q 已声明", name)
		}
		p.locals[name] = true
		if !c.take(",") {
			return c.done()
		}
	}
}

func (p *parser) parseCondition(c cursor, line, depth int) (statement, error) {
	s := statement{kind: condition}
	test, err := c.expression(1, 0)
	if err != nil {
		return s, err
	}
	if err := c.expect("then"); err != nil {
		return s, err
	}
	if len(c) > 0 {
		for i := range c {
			if c[i:].keyword() == "else" {
				if err := s.addInline(line, test, c[:i]); err != nil {
					return s, err
				}
				err := s.addInline(line, nil, c[i+1:])
				return s, err
			}
		}
		err := s.addInline(line, test, c)
		return s, err
	}
	body, err := p.block(depth + 1)
	if err != nil {
		return s, err
	}
	s.branches = append(s.branches, branch{line, test, body})
	for p.offset < len(p.lines) {
		c = p.current()
		line = p.lineNumber()
		if c.take("elseif") {
			test, err = c.expression(1, 0)
			if err == nil {
				err = c.expect("then")
			}
		} else if c.take("else") {
			test = nil
		} else {
			break
		}
		if err == nil {
			err = c.done()
		}
		if err != nil {
			return s, &lineError{line, err}
		}
		p.offset++
		body, err = p.block(depth + 1)
		if err != nil {
			return s, err
		}
		s.branches = append(s.branches, branch{line, test, body})
		if test == nil {
			break
		}
	}
	return s, p.end("if")
}

func (s *statement) addInline(line int, test *expression, c cursor) error {
	child, err := simpleStatement(c)
	if err != nil {
		return err
	}
	child.line = line
	s.branches = append(s.branches, branch{line, test, []statement{child}})
	return nil
}

func (p *parser) parseIteration(c cursor, depth int) (statement, error) {
	s := statement{kind: iteration}
	if err := c.expect("each"); err != nil {
		return s, err
	}
	var err error
	s.name, err = c.identifier()
	if err != nil {
		return s, err
	}
	if err := c.expect("in"); err != nil {
		return s, err
	}
	s.value, err = c.expression(1, 0)
	if err == nil {
		err = c.done()
	}
	if err != nil {
		return s, err
	}
	s.body, err = p.block(depth + 1)
	if err != nil {
		return s, err
	}
	c = p.current()
	if !c.take("next") {
		return s, fmt.Errorf("For Each 缺少 Next")
	}
	if len(c) > 0 && !c.take(s.name) {
		return s, &lineError{p.lineNumber(), fmt.Errorf("Next 需要匹配变量 %s", s.name)}
	}
	if err := c.done(); err != nil {
		return s, &lineError{p.lineNumber(), err}
	}
	p.offset++
	return s, nil
}

func simpleStatement(c cursor) (statement, error) {
	var s statement
	if c.take("on") {
		if err := c.expect("error"); err != nil {
			return s, err
		}
		if c.take("resume") && c.take("next") {
			s.kind = resumeNext
		} else if c.take("goto") && c.take("0") {
			s.kind = stopOnError
		} else {
			return s, fmt.Errorf("此处支持 On Error Resume Next 或 On Error GoTo 0")
		}
		return s, c.done()
	}
	explicitCall := c.take("call")
	isObject := !explicitCall && c.take("set")
	isLet := !explicitCall && !isObject && c.take("let")
	name, err := c.identifier()
	if err != nil {
		return s, err
	}
	if !explicitCall {
		remainder := c
		target := &expression{kind: variable, name: name}
		for remainder.take(".") {
			member, err := remainder.identifier()
			if err != nil {
				return s, err
			}
			target = &expression{kind: property, name: member, left: target}
		}
		if remainder.take("=") {
			value, err := remainder.expression(1, 0)
			if err != nil {
				return s, err
			}
			s = statement{kind: assignment, target: target, value: value}
			if isObject {
				s.kind = objectAssignment
			}
			return s, remainder.done()
		}
		if isObject || isLet {
			return s, fmt.Errorf("赋值缺少等号")
		}
	}
	s = statement{kind: procedureCall, name: name}
	if c.take("(") {
		if !c.take(")") {
			s.args, err = c.arguments(0)
			if err == nil {
				err = c.expect(")")
			}
		}
	} else if len(c) > 0 {
		s.args, err = c.arguments(0)
	}
	if err != nil {
		return s, err
	}
	return s, c.done()
}
