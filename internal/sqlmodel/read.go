package sqlmodel

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const maxSQLSize = 16 << 20

func FromSQL(path string) (schema.Model, error) {
	return FromSQLWithDialect(path, "")
}

func FromSQLWithDialect(path, dialect string) (schema.Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.Model{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSQLSize+1))
	if err != nil {
		return schema.Model{}, err
	}
	return ParseWithDialect(string(data), strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)), dialect)
}

type token struct {
	text  string
	value string
	kind  byte
	start int
	end   int
}

func (t token) is(s string) bool { return t.kind == 0 && strings.EqualFold(t.text, s) }

func tokenize(input string) ([][]token, string, error) {
	return scanSQL(input, false)
}

func scanSQL(input string, dameng bool) ([][]token, string, error) {
	statements := [][]token{}
	var current []token
	dialect := "postgres"
	emit := func(t token) { current = append(current, t) }
	flush := func() {
		if len(current) > 0 {
			statements = append(statements, current)
			current = nil
		}
	}
	for offset := 0; offset < len(input); {
		start := offset
		r, n := utf8.DecodeRuneInString(input[offset:])
		offset += n
		if unicode.IsSpace(r) || r == 0xfeff {
			continue
		}
		if strings.HasPrefix(input[start:], "--") || (r == '#' && !dameng) {
			if n := strings.IndexByte(input[start:], '\n'); n >= 0 {
				offset = start + n + 1
			} else {
				break
			}
			continue
		}
		if strings.HasPrefix(input[start:], "/*") {
			end := strings.Index(input[offset+1:], "*/")
			if end < 0 {
				return nil, "", fmt.Errorf("SQL 文件含有未闭合的注释")
			}
			offset += end + 3
			continue
		}
		if dameng && r == '/' && (len(current) == 0 || damengBlock(current) || damengSchemaStatement(current)) &&
			aloneOnLine(input, start, offset) {
			flush()
			continue
		}
		if r == ';' {
			if dameng && damengBlock(current) {
				emit(token{text: ";", value: ";", start: start, end: offset})
				continue
			}
			flush()
			continue
		}
		if r == '\'' || r == '"' || r == '`' || r == '[' {
			close := byte(r)
			kind := byte('i')
			if r == '\'' {
				kind = 's'
			} else if r == '`' {
				dialect = "mysql"
			} else if r == '[' {
				// PostgreSQL array type suffixes are punctuation.
				if strings.HasPrefix(input[start:], "[]") {
					emit(token{text: "[]", value: "[]", start: start, end: offset + 1})
					offset++
					continue
				}
				close, dialect = ']', "sqlserver"
			}
			var value strings.Builder
			ok := false
			for offset < len(input) {
				c := input[offset]
				offset++
				if c != close {
					value.WriteByte(c)
				} else if offset < len(input) && input[offset] == close {
					value.WriteByte(close)
					offset++
				} else {
					ok = true
					break
				}
			}
			if !ok {
				return nil, "", fmt.Errorf("SQL 文件含有未闭合的引号或标识符")
			}
			emit(token{text: input[start:offset], value: value.String(), kind: kind, start: start, end: offset})
			continue
		}
		if r == '$' && !dameng {
			// Treat a PostgreSQL dollar-quoted block as a single value.
			end := strings.IndexByte(input[offset:], '$')
			if end >= 0 {
				bound := offset + end + 1
				tag := input[start:bound]
				if !strings.ContainsAny(tag, " \t\n\r(),;") {
					close := strings.Index(input[bound:], tag)
					if close < 0 {
						return nil, "", fmt.Errorf("SQL 文件含有未闭合的美元引用")
					}
					offset = bound + close + len(tag)
					emit(token{text: input[start:offset], value: input[bound : bound+close], kind: 's', start: start, end: offset})
					continue
				}
			}
		}
		if !strings.ContainsRune("(),.=+-*/:<>", r) {
			for offset < len(input) {
				r, n = utf8.DecodeRuneInString(input[offset:])
				if unicode.IsSpace(r) || strings.ContainsRune("(),.=+-*/:<>;\x27\x22\x60[", r) {
					break
				}
				offset += n
			}
		}
		value := input[start:offset]
		if !dameng && strings.EqualFold(value, "GO") && len(current) > 0 && aloneOnLine(input, start, offset) {
			dialect = "sqlserver"
			flush()
			continue
		}
		emit(token{text: value, value: value, start: start, end: offset})
	}
	flush()
	return statements, dialect, nil
}

func aloneOnLine(input string, start, end int) bool {
	lineStart := strings.LastIndexByte(input[:start], '\n') + 1
	lineEnd := strings.IndexByte(input[end:], '\n')
	if lineEnd < 0 {
		lineEnd = len(input) - end
	}
	return strings.TrimSpace(input[lineStart:start]) == "" && strings.TrimSpace(input[end:end+lineEnd]) == ""
}

type cursor struct {
	tokens []token
	i      int
	dameng bool
}

func (c *cursor) take(s string) bool {
	if c.i < len(c.tokens) && c.tokens[c.i].is(s) {
		c.i++
		return true
	}
	return false
}

func (c *cursor) takeWords(words ...string) bool {
	if len(c.tokens)-c.i < len(words) {
		return false
	}
	for i, word := range words {
		if !c.tokens[c.i+i].is(word) {
			return false
		}
	}
	c.i += len(words)
	return true
}

func (c *cursor) name() string {
	if c.i == len(c.tokens) {
		return ""
	}
	t := c.tokens[c.i]
	if t.kind == 's' || strings.Contains("(),.=+-*/:<>;", t.text) {
		return ""
	}
	c.i++
	if c.dameng && t.kind == 0 {
		return strings.ToUpper(t.value)
	}
	return t.value
}
func (c *cursor) path() (string, string) {
	first := c.name()
	if first != "" && c.take(".") {
		return first, c.name()
	}
	return "", first
}
func (c *cursor) content() ([]token, bool) {
	if !c.take("(") {
		return nil, false
	}
	start, depth := c.i, 1
	for c.i < len(c.tokens) {
		index := c.i
		c.i++
		switch {
		case c.tokens[index].is("("):
			depth++
		case c.tokens[index].is(")"):
			depth--
		}
		if depth == 0 {
			return c.tokens[start:index], true
		}
	}
	return nil, false
}

func lists(ts []token) [][]token {
	var groups [][]token
	depth, start := 0, 0
	for i, t := range ts {
		switch {
		case t.is("("):
			depth++
		case t.is(")"):
			depth--
		case t.is(",") && depth == 0:
			groups = append(groups, ts[start:i])
			start = i + 1
		}
	}
	if start < len(ts) {
		groups = append(groups, ts[start:])
	}
	return groups
}

type term struct {
	name       string
	descending bool
}

func terms(ts []token, dameng bool) []term {
	var result []term
	for _, group := range lists(ts) {
		c := cursor{tokens: group, dameng: dameng}
		name := c.name()
		desc := c.take("DESC")
		if !desc {
			c.take("ASC")
		}
		if name == "" || c.i != len(c.tokens) {
			return nil
		}
		result = append(result, term{name, desc})
	}
	return result
}

type pending struct {
	table         string
	code          string
	kind          string
	fields        []term
	targetOwner   string
	target        string
	otherFields   []term
	onUpdate      string
	onDelete      string
	reviewOptions bool
	modifier      string
	physical      string
}

type importer struct {
	model         schema.Model
	tableIndex    map[string]int
	keys          []pending
	input         string
	currentSchema string
}

func Parse(input, name string) (schema.Model, error) {
	return ParseWithDialect(input, name, "")
}

func ParseWithDialect(input, name, dialect string) (schema.Model, error) {
	if len(input) > maxSQLSize || !utf8.ValidString(input) || strings.ContainsRune(input, 0) {
		return schema.Model{}, fmt.Errorf("请选择 16 MB 以内的 UTF-8 SQL 文件")
	}
	dialect = strings.ToLower(strings.TrimSpace(dialect))
	if dialect != "" && !supportedDialect(dialect) {
		return schema.Model{}, fmt.Errorf("未知的 SQL 方言 %q", dialect)
	}
	if dialect == "" {
		firstLine, _, _ := strings.Cut(strings.TrimPrefix(input, "\ufeff"), "\n")
		if strings.TrimSpace(firstLine) == damengDDLHeader {
			dialect = "dameng"
		}
	}
	statements, detected, err := scanSQL(input, dialect == "dameng")
	if err != nil {
		if dialect == "" {
			alternative, _, damengErr := scanSQL(input, true)
			if damengErr == nil && isDamengScript(alternative, "postgres") {
				return importStatements(input, name, "dameng", alternative)
			}
		}
		return schema.Model{}, err
	}
	if dialect == "" {
		dialect = detected
		if isDamengScript(statements, detected) {
			dialect = "dameng"
			statements, _, err = scanSQL(input, true)
			if err != nil {
				return schema.Model{}, err
			}
		}
	}
	return importStatements(input, name, dialect, statements)
}

func importStatements(input, name, dialect string, statements [][]token) (schema.Model, error) {
	r := importer{model: schema.New(name, dialect), tableIndex: map[string]int{}, input: input}
	r.model.Source.Format = "SQL DDL"
	for _, ts := range statements {
		r.statement(&cursor{tokens: ts, dameng: dialect == "dameng"})
	}
	if len(r.model.Tables) == 0 && len(r.model.Views) == 0 && len(r.model.PhysicalObjects) == 0 {
		if dialect == "dameng" {
			return schema.Model{}, fmt.Errorf("SQL 文件没有可导入的表、视图或序列")
		}
		return schema.Model{}, fmt.Errorf("SQL 文件没有可导入的表或视图")
	}
	linkViewDependencies(&r.model)
	r.finishKeys()
	if dialect == "dameng" {
		r.finishDamengColumns()
	}
	r.model.Layout()
	r.model.Normalize()
	return r.model, r.model.CheckShape()
}

func objectKey(owner, name string, dameng bool) string {
	k := owner + "\x00" + name
	if dameng {
		return k
	}
	return strings.ToLower(k)
}

func (r *importer) objectPath(c *cursor) (owner, name string) {
	owner, name = c.path()
	if owner == "" {
		owner = r.currentSchema
	}
	return owner, name
}

func (r *importer) table(owner, name string) *schema.Table {
	if idx, ok := r.tableIndex[objectKey(owner, name, r.model.Dialect == "dameng")]; ok {
		return &r.model.Tables[idx]
	}
	return nil
}
func (r *importer) warn(msg string) {
	if len(r.model.Source.Warnings) < 100 {
		r.model.Source.Warnings = append(r.model.Source.Warnings, msg)
	}
}

func (r *importer) statement(c *cursor) {
	switch {
	case c.take("CREATE"):
		replace := c.takeWords("OR", "REPLACE")
		if c.dameng {
			r.readDamengCreate(c, replace)
			return
		}
		c.take("TEMP")
		c.take("TEMPORARY")
		switch {
		case c.take("TABLE"):
			r.readTable(c, "")
		case c.take("VIEW"):
			r.readView(c, false, false)
		case c.take("MATERIALIZED") && c.take("VIEW"):
			r.readView(c, true, false)
		default:
			unique := c.take("UNIQUE")
			if c.take("INDEX") {
				r.readIndex(c, unique, "", replace)
			} else if !c.take("SCHEMA") {
				r.warn("跳过未支持的 CREATE 对象")
			}
		}
	case c.takeWords("ALTER", "TABLE"):
		c.take("ONLY")
		owner, name := r.objectPath(c)
		if t := r.table(owner, name); t != nil {
			if c.dameng {
				r.readDamengAlter(c, t)
				return
			}
			if c.take("ADD") && r.readConstraint(c, *t) {
				return
			}
		}
		if c.dameng {
			r.warn(fmt.Sprintf("ALTER TABLE 引用了尚未导入的表 %s", name))
			return
		}
		r.warn(fmt.Sprintf("跳过表 %s 的 ALTER TABLE，当前支持添加主键、唯一键和外键", name))
	case c.take("COMMENT"):
		r.readComment(c)
	case c.dameng && c.takeWords("SET", "SCHEMA"):
		r.currentSchema = c.name()
	case c.dameng && c.takeWords("ALTER", "SESSION", "SET", "CURRENT_SCHEMA", "="):
		r.currentSchema = c.name()
	}
}

func (r *importer) readTable(c *cursor, modifier string) {
	ifNotExists := c.takeWords("IF", "NOT", "EXISTS")
	owner, name := r.objectPath(c)
	content, ok := c.content()
	if c.dameng && ifNotExists && r.table(owner, name) != nil {
		return
	}
	if name == "" || !ok || r.table(owner, name) != nil {
		r.warn(fmt.Sprintf("跳过重复或无法解析的表 %q", name))
		return
	}
	t := schema.Table{ID: schema.NewID(), Name: name, Code: name, Owner: owner, SQLModifier: modifier}
	pendingStart := len(r.keys)
	for _, entry := range lists(content) {
		part := &cursor{tokens: entry, dameng: c.dameng}
		if !r.readConstraint(part, t) {
			if column, ok := r.readColumn(part, t); ok {
				t.Columns = append(t.Columns, column)
			}
		}
	}
	if c.dameng {
		if len(t.Columns) == 0 {
			r.keys = r.keys[:pendingStart]
			r.warn(fmt.Sprintf("跳过表 %s，未找到可导入的字段定义", t.Label()))
			return
		}
		t.PhysicalOptions = damengSQL(c.tokens[c.i:])
	} else {
		for c.i < len(c.tokens) {
			if c.take("COMMENT") {
				c.take("=")
				if c.i < len(c.tokens) && c.tokens[c.i].kind == 's' {
					t.Comment = c.tokens[c.i].value
				}
				break
			}
			c.i++
		}
	}
	r.tableIndex[objectKey(owner, name, c.dameng)] = len(r.model.Tables)
	r.model.Tables = append(r.model.Tables, t)
}

func (r *importer) readConstraint(c *cursor, t schema.Table) bool {
	start := c.i
	p := pending{table: t.ID}
	named := c.take("CONSTRAINT")
	if named && (!c.dameng || !startsDamengConstraint(*c)) {
		p.code = c.name()
	}
	if c.dameng {
		p.kind, p.modifier = damengKeyKind(c)
	}
	switch {
	case p.kind != "":
	case c.takeWords("PRIMARY", "KEY"):
		p.kind = "primary"
	case c.take("UNIQUE"):
		p.kind = "candidate"
		if c.take("KEY") || c.take("INDEX") {
			if p.code == "" {
				p.code = c.name()
			}
		}
	case c.takeWords("FOREIGN", "KEY"):
		p.kind = "foreign"
	case c.take("CHECK"), c.take("EXCLUDE"), c.take("KEY"), c.take("INDEX"):
		r.warn(fmt.Sprintf("表 %s 有当前未导入的约束或内联索引", t.Code))
		return true
	default:
		if named && c.dameng {
			r.warn(fmt.Sprintf("表 %s 有无法解析的约束 %s", t.Label(), p.code))
			return true
		}
		c.i = start
		return false
	}
	fields, ok := c.content()
	p.fields = terms(fields, c.dameng)
	if !ok || len(p.fields) == 0 || (p.kind == "foreign" && !parseTarget(c, &p)) {
		r.warn(fmt.Sprintf("表 %s 有无法解析的 %s 约束", t.Code, p.kind))
		return true
	}
	if c.dameng {
		r.readDamengConstraintOptions(c, t, &p)
	}
	r.keys = append(r.keys, p)
	return true
}

func clause(t token) bool {
	for _, keyword := range []string{"NOT", "NULL", "DEFAULT", "PRIMARY", "UNIQUE", "REFERENCES", "CHECK", "CONSTRAINT", "COMMENT", "IDENTITY", "GENERATED", "AUTO_INCREMENT", "AUTOINCREMENT", "COLLATE"} {
		if t.is(keyword) {
			return true
		}
	}
	return false
}

func (c *cursor) at(word string) bool {
	return c.i < len(c.tokens) && c.tokens[c.i].is(word)
}

func (c *cursor) columnClause() bool {
	if clause(c.tokens[c.i]) {
		return true
	}
	return c.dameng && (c.at("CLUSTER") || c.at("FOREIGN") || c.at("STORAGE") || c.at("ENCRYPT") || c.at("AS") ||
		c.at("ENABLE") || c.at("DISABLE") || c.at("USING"))
}

func (c *cursor) columnValue() string {
	start := c.i
	caseDepth := 0
	for c.i < len(c.tokens) && (c.i == start || caseDepth > 0 || !c.columnClause()) {
		if c.dameng {
			switch {
			case c.at("CASE"):
				caseDepth++
			case caseDepth > 0 && c.at("END"):
				caseDepth--
			}
		}
		if _, ok := c.content(); !ok && c.i < len(c.tokens) {
			c.i++
		}
	}
	if c.dameng {
		return damengSQL(c.tokens[start:c.i])
	}
	return join(c.tokens[start:c.i])
}

func (r *importer) readColumn(c *cursor, t schema.Table) (schema.Column, bool) {
	name := c.name()
	if name == "" {
		return schema.Column{}, false
	}
	f := schema.Column{ID: schema.NewID(), Name: name, Code: name}
	pendingStart := len(r.keys)
	r.readColumnDefinition(c, t, &f)
	if c.dameng && f.Type == "" {
		r.keys = r.keys[:pendingStart]
		r.warn(fmt.Sprintf("跳过 %s.%s，字段缺少可导入的数据类型", t.Label(), name))
		return schema.Column{}, false
	}
	return f, true
}

func (r *importer) readColumnDefinition(c *cursor, t schema.Table, f *schema.Column) {
	if c.i < len(c.tokens) && !c.columnClause() {
		f.Type = c.columnValue()
	}
	name := f.Code
	for c.i < len(c.tokens) {
		p := pending{table: t.ID, fields: []term{{name: name}}}
		if c.take("CONSTRAINT") && (!c.dameng || !startsDamengConstraint(*c)) {
			p.code = c.name()
		}
		if c.dameng {
			p.kind, p.modifier = damengKeyKind(c)
			if p.kind != "" {
				if p.kind == "primary" {
					f.Required = true
				}
				r.readDamengConstraintOptions(c, t, &p)
				r.keys = append(r.keys, p)
				continue
			}
		}
		start := c.i
		switch {
		case c.takeWords("NOT", "NULL"):
			f.Required = true
		case c.dameng && c.take("NULL"):
			f.Required = false
		case c.take("DEFAULT"):
			if c.dameng {
				readDamengDefault(c, f)
			} else {
				f.Default = c.columnValue()
			}
		case c.takeWords("PRIMARY", "KEY"):
			p.kind = "primary"
			r.keys = append(r.keys, p)
			f.Required = true
		case c.take("UNIQUE"):
			p.kind = "unique"
			r.keys = append(r.keys, p)
		case c.at("REFERENCES"), c.dameng && c.takeWords("FOREIGN", "KEY"):
			p.kind = "foreign"
			if parseTarget(c, &p) {
				if c.dameng {
					r.readDamengConstraintOptions(c, t, &p)
				}
				r.keys = append(r.keys, p)
			} else if c.dameng {
				r.warn(fmt.Sprintf("跳过 %s.%s 无法解析的引用约束", t.Label(), name))
			}
		case c.take("AUTO_INCREMENT"), c.take("AUTOINCREMENT"), c.take("IDENTITY"):
			f.Identity = true
			c.content()
			if c.dameng {
				f.IdentityClause = damengSQL(c.tokens[start:c.i])
			}
		case c.take("GENERATED"):
			if (c.take("ALWAYS") || (c.take("BY") && c.take("DEFAULT"))) && c.take("AS") && c.take("IDENTITY") {
				f.Identity = true
				c.content()
			} else {
				r.warn(fmt.Sprintf("%s.%s 的生成表达式需要复核", t.Code, name))
				return
			}
		case c.take("COMMENT"):
			if c.i < len(c.tokens) && c.tokens[c.i].kind == 's' {
				f.Comment = c.tokens[c.i].value
				c.i++
			}
		case c.take("CHECK"):
			c.content()
			r.warn(fmt.Sprintf("%s.%s 的 CHECK 约束需要复核", t.Code, name))
		case c.take("COLLATE"):
			c.name()
			r.warn(fmt.Sprintf("%s.%s 的排序规则需要复核", t.Code, name))
		case c.dameng && c.take("AS"):
			c.content()
			r.warn(fmt.Sprintf("%s.%s 的虚拟列表达式需要复核", t.Code, name))
		case c.dameng && c.take("STORAGE"):
			c.content()
			r.warn(fmt.Sprintf("%s.%s 的列存储选项需要复核", t.Code, name))
		case c.dameng && c.takeWords("NOT", "VISIBLE"):
			r.warn(fmt.Sprintf("%s.%s 的 NOT VISIBLE 需要复核", t.Code, name))
		case c.dameng && c.take("ENCRYPT"):
			r.warn(fmt.Sprintf("%s.%s 的列加密选项需要复核", t.Code, name))
			for c.i < len(c.tokens) && !c.at("COMMENT") {
				if _, ok := c.content(); !ok && c.i < len(c.tokens) {
					c.i++
				}
			}
		default:
			if c.i < len(c.tokens) {
				c.i++
			}
		}
	}
}

func join(ts []token) string {
	var result strings.Builder
	for i, t := range ts {
		if i > 0 && !slices.Contains([]string{"(", "[", "[]", ")", ",", ".", "::", ":"}, t.text) &&
			!slices.Contains([]string{"(", ".", ":", "-", "+"}, ts[i-1].text) {
			result.WriteByte(' ')
		}
		result.WriteString(t.text)
	}
	return result.String()
}

func parseTarget(c *cursor, p *pending) bool {
	if !c.take("REFERENCES") {
		return false
	}
	p.reviewOptions = c.dameng && c.take("PENDANT")
	p.targetOwner, p.target = c.path()
	if p.target == "" {
		return false
	}
	if c.at("(") {
		fields, ok := c.content()
		p.otherFields = terms(fields, c.dameng)
		if c.dameng && (!ok || len(p.otherFields) == 0) {
			return false
		}
	}
	if c.dameng && c.take("MATCH") {
		switch {
		case c.take("SIMPLE"):
		case c.take("FULL"), c.take("PARTIAL"):
			p.reviewOptions = true
		default:
			return false
		}
	}
	p.onDelete, p.onUpdate = "NO ACTION", "NO ACTION"
	for c.take("ON") {
		d := c.take("DELETE")
		if !d && !c.take("UPDATE") {
			return false
		}
		var action string
		switch {
		case c.take("CASCADE"):
			action = "CASCADE"
		case c.take("RESTRICT"):
			action = "RESTRICT"
		case c.takeWords("SET", "NULL"):
			action = "SET NULL"
		case c.takeWords("SET", "DEFAULT"):
			action = "SET DEFAULT"
		case c.takeWords("NO", "ACTION"):
			action = "NO ACTION"
		default:
			return false
		}
		if d {
			p.onDelete = action
		} else {
			p.onUpdate = action
		}
	}
	if c.dameng && c.takeWords("WITH", "INDEX") {
		p.reviewOptions = true
	}
	return true
}

func (r *importer) readIndex(c *cursor, unique bool, modifier string, replace bool) {
	c.take("CONCURRENTLY")
	conditional := c.takeWords("IF", "NOT", "EXISTS")
	_, name := c.path()
	if !c.take("ON") {
		return
	}
	owner, table := r.objectPath(c)
	if c.take("USING") {
		c.name()
	}
	fields, ok := c.content()
	t := r.table(owner, table)
	parts := terms(fields, c.dameng)
	if name == "" || !ok || t == nil || len(parts) == 0 || (!c.dameng && c.i != len(c.tokens)) || c.at("WHERE") {
		r.warn(fmt.Sprintf("跳过表达式、部分或无法关联到表的索引 %s", name))
		return
	}
	kind := "index"
	if unique {
		kind = "unique"
	}
	p := pending{table: t.ID, code: name, kind: kind, fields: parts, modifier: modifier}
	if c.dameng {
		p.physical = damengSQL(c.tokens[c.i:])
		prior := slices.IndexFunc(r.keys, func(k pending) bool {
			return k.table == t.ID && k.code == name && (k.kind == "index" || k.kind == "unique")
		})
		if prior >= 0 {
			if replace {
				r.keys[prior] = p
			} else if !conditional {
				r.warn(fmt.Sprintf("跳过重复的索引 %s", name))
			}
			return
		}
	}
	r.keys = append(r.keys, p)
}

func (r *importer) readComment(c *cursor) {
	if !c.take("ON") {
		return
	}
	isColumn := c.take("COLUMN")
	isView := !isColumn && c.dameng && c.take("VIEW")
	if !isColumn && !isView && !c.take("TABLE") {
		return
	}
	owner, name := c.path()
	field := ""
	if isColumn {
		if c.take(".") {
			field = c.name()
		} else {
			field, name, owner = name, owner, ""
		}
	}
	if owner == "" {
		owner = r.currentSchema
	}
	if !c.take("IS") || c.i == len(c.tokens) {
		return
	}
	comment := c.tokens[c.i].value
	if c.dameng && c.at("NULL") {
		comment = ""
	} else if c.tokens[c.i].kind != 's' {
		return
	}
	t := r.table(owner, name)
	// Some exports qualify CREATE TABLE but leave its comments unqualified.
	if c.dameng && !isView && t == nil && owner == "" && (!isColumn || r.findView(owner, name) == nil) {
		for i := range r.model.Tables {
			if r.model.Tables[i].Code == name {
				if t != nil {
					r.warn(fmt.Sprintf("备注目标 %s 出现在多个模式中", name))
					return
				}
				t = &r.model.Tables[i]
			}
		}
	}
	if !isView && t != nil {
		if !isColumn {
			t.Comment = comment
		} else if col := findColumn(*t, field, c.dameng); col != nil {
			col.Comment = comment
		}
		return
	}
	if c.dameng && (isView || isColumn) {
		if v := r.findView(owner, name); v != nil {
			if isView {
				v.Comment = comment
			} else {
				commentDamengViewColumn(v, field, comment)
			}
		}
	}
}

func (r *importer) finishKeys() {
	dameng := r.model.Dialect == "dameng"
	for _, p := range r.keys {
		t := r.model.Table(p.table)
		if t == nil || p.kind == "foreign" {
			continue
		}
		cols := resolveTerms(*t, p.fields, dameng)
		if len(cols) == 0 {
			r.warn(fmt.Sprintf("表 %s 的键 %s 包含未知字段", t.Code, p.code))
			continue
		}
		if p.kind == "primary" {
			t.PrimaryKey = schema.IndexColumns(schema.Index{Terms: cols})
			t.PrimaryKeyName = p.code
			t.PrimaryKeyClustering = p.modifier
			if dameng {
				for _, id := range t.PrimaryKey {
					t.Column(id).Required = true
				}
			}
			continue
		}
		code := p.code
		if code == "" {
			code = "uq_" + t.Code + "_" + p.fields[0].name
		}
		if p.kind == "candidate" {
			t.Keys = append(t.Keys, schema.Key{ID: schema.NewID(), Code: code, ColumnIDs: schema.IndexColumns(schema.Index{Terms: cols})})
			continue
		}
		t.Indexes = append(t.Indexes, schema.Index{ID: schema.NewID(), Code: code, Unique: p.kind == "unique", Terms: cols,
			PhysicalOptions: p.physical, SQLModifier: p.modifier})
	}
	for _, p := range r.keys {
		if p.kind != "foreign" {
			continue
		}
		child := r.model.Table(p.table)
		if child == nil {
			continue
		}
		owner := p.targetOwner
		if owner == "" {
			owner = child.Owner
		}
		parent := r.table(owner, p.target)
		if parent == nil && p.targetOwner == "" {
			parent = r.table("", p.target)
		}
		if parent == nil {
			r.warn(fmt.Sprintf("外键 %s 引用了缺失的表 %s", p.code, p.target))
			continue
		}
		source := resolveTerms(*child, p.fields, dameng)
		target := parent.PrimaryKey
		if len(p.otherFields) > 0 {
			target = schema.IndexColumns(schema.Index{Terms: resolveTerms(*parent, p.otherFields, dameng)})
		}
		if len(source) == 0 || len(source) != len(target) {
			r.warn(fmt.Sprintf("表 %s 的外键 %s 字段映射不完整", child.Code, p.code))
			continue
		}
		code := p.code
		if code == "" {
			code = "fk_" + child.Code + "_" + p.fields[0].name
		}
		ref := schema.Reference{ID: schema.NewID(), Code: code, Child: child.ID, Parent: parent.ID, OnDelete: p.onDelete, OnUpdate: p.onUpdate, Cardinality: "0..*"}
		for i, col := range source {
			ref.Pairs = append(ref.Pairs, schema.Pair{Child: col.ColumnID, Parent: target[i]})
		}
		r.model.References = append(r.model.References, ref)
	}
}

func findColumn(table schema.Table, code string, dameng bool) *schema.Column {
	if !dameng {
		return byCode(table, code)
	}
	for i := range table.Columns {
		if table.Columns[i].Code == code {
			return &table.Columns[i]
		}
	}
	return nil
}

func resolveTerms(table schema.Table, terms []term, dameng bool) []schema.IndexTerm {
	result := make([]schema.IndexTerm, 0, len(terms))
	for _, item := range terms {
		col := findColumn(table, item.name, dameng)
		if col == nil {
			return nil
		}
		result = append(result, schema.IndexTerm{ColumnID: col.ID, Descending: item.descending})
	}
	return result
}
