package sqlmodel

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

var damengIdentity = regexp.MustCompile(`(?i)^(?:AUTO_INCREMENT|IDENTITY(?:\s*\(\s*[+-]?\d+\s*,\s*[+-]?\d+\s*\))?)$`)

const damengDDLHeader = "-- PDMix SQL dialect: dameng"

func damengIndexPrefix(idx schema.Index) (string, error) {
	modifier := idx.SQLModifier
	switch modifier {
	case "", "CLUSTER", "NOT PARTIAL":
		if idx.Unique {
			return strings.TrimSpace(modifier+" UNIQUE") + " ", nil
		}
	case "BITMAP", "SPATIAL", "CLUSTER BITMAP", "CLUSTER SPATIAL", "NOT PARTIAL BITMAP", "NOT PARTIAL SPATIAL":
		if idx.Unique {
			return "", fmt.Errorf("索引 %s 的达梦索引类型不能同时指定 UNIQUE", idx.Code)
		}
	default:
		return "", fmt.Errorf("索引 %s 的达梦索引类型无效", idx.Code)
	}
	if modifier != "" {
		modifier += " "
	}
	return modifier, nil
}

func isDamengScript(statements [][]token, detected string) bool {
	hasIdentity, hasCommentOn := false, false
	for _, statement := range statements {
		c := cursor{tokens: statement}
		// A DIsql separator can precede the next statement during detection.
		for c.take("/") {
		}
		if c.takeWords("COMMENT", "ON") {
			hasCommentOn = hasCommentOn || c.at("TABLE") || c.at("COLUMN")
			continue
		}
		create := c.take("CREATE")
		if create {
			c.takeWords("OR", "REPLACE")
			if c.takeWords("HUGE", "TABLE") {
				return true
			}
		} else if !c.take("ALTER") {
			continue
		}
		table := c.take("TABLE") || (create && (c.takeWords("GLOBAL", "TEMPORARY", "TABLE") || c.takeWords("TEMPORARY", "TABLE")))
		if !table {
			special := c.take("CLUSTER") || c.takeWords("NOT", "PARTIAL")
			readDamengIndexType(&c)
			if !c.take("INDEX") {
				continue
			}
			if create && special {
				return true
			}
		}
		for c.i < len(c.tokens) {
			if table && (c.takeWords("CLUSTER", "PRIMARY", "KEY") || c.takeWords("CLUSTER", "UNIQUE", "KEY") ||
				c.takeWords("CLUSTER", "KEY") || c.takeWords("WITH", "ADVANCED", "LOG")) {
				return true
			}
			// Bare IDENTITY is shared with SQL Server, but COMMENT ON
			// is not. DM8 supports both in the same script.
			if create && table && detected == "postgres" && looksLikeDamengIdentity(c) {
				hasIdentity = true
			}
			if c.take("STORAGE") {
				items, ok := c.content()
				if ok && slices.ContainsFunc(items, func(t token) bool {
					return t.is("ON") || t.is("FILLFACTOR") || t.is("CLUSTERBTR")
				}) {
					return true
				}
				continue
			}
			c.i++
		}
	}
	return hasIdentity && hasCommentOn
}

func looksLikeDamengIdentity(c cursor) bool {
	start := c.i
	if !c.take("IDENTITY") || start == 0 {
		return false
	}
	previous := c.tokens[start-1]
	if previous.is("AS") || previous.is("DEFAULT") || previous.is("(") || previous.is(",") || previous.is(".") {
		return false
	}
	if c.at("(") {
		_, ok := c.content()
		return ok && damengIdentity.MatchString(damengSQL(c.tokens[start:c.i]))
	}
	return c.at("PRIMARY")
}

func damengBlock(tokens []token) bool {
	c := cursor{tokens: tokens}
	if c.take("BEGIN") || c.take("DECLARE") {
		return true
	}
	if !c.take("CREATE") {
		return false
	}
	c.takeWords("OR", "REPLACE")
	return c.at("PROCEDURE") || c.at("PROC") || c.at("FUNCTION") || c.at("TRIGGER") || c.at("PACKAGE")
}

func damengSchemaStatement(tokens []token) bool {
	c := cursor{tokens: tokens}
	return c.takeWords("CREATE", "SCHEMA")
}

// Keep adjacent tokens together in literals and expressions, for example 1e-6.
func damengSQL(tokens []token) string {
	var out strings.Builder
	for i, t := range tokens {
		if i > 0 && tokens[i-1].end != t.start {
			out.WriteByte(' ')
		}
		out.WriteString(t.text)
	}
	return out.String()
}

func (r *importer) readDamengCreate(c *cursor, replace bool) {
	switch {
	case c.take("TABLE"):
		r.readTable(c, "")
	case c.takeWords("GLOBAL", "TEMPORARY", "TABLE"), c.takeWords("TEMPORARY", "TABLE"):
		r.readTable(c, "GLOBAL TEMPORARY")
	case c.takeWords("HUGE", "TABLE"):
		r.readTable(c, "HUGE")
	case c.takeWords("EXTERNAL", "TABLE"):
		r.readTable(c, "EXTERNAL")
	case c.take("VIEW"), c.takeWords("FORCE", "VIEW"):
		r.readView(c, false, replace)
	case c.takeWords("MATERIALIZED", "VIEW"):
		if c.takeWords("LOG", "ON") {
			r.warn("跳过物化视图日志")
		} else {
			r.readView(c, true, replace)
		}
	case c.take("SEQUENCE"):
		r.readDamengSequence(c)
	case c.take("SCHEMA"):
		r.readDamengSchema(c)
	default:
		modifiers := []string{}
		if c.take("CLUSTER") {
			modifiers = append(modifiers, "CLUSTER")
		} else if c.takeWords("NOT", "PARTIAL") {
			modifiers = append(modifiers, "NOT PARTIAL")
		}
		unique, kind := readDamengIndexType(c)
		if kind != "" {
			modifiers = append(modifiers, kind)
		}
		if c.take("INDEX") {
			r.readIndex(c, unique, strings.Join(modifiers, " "), replace)
		} else {
			r.warn("跳过未支持的达梦 CREATE 对象")
		}
	}
}

func readDamengIndexType(c *cursor) (unique bool, kind string) {
	switch {
	case c.take("UNIQUE"):
		return true, ""
	case c.take("BITMAP"):
		return false, "BITMAP"
	case c.take("SPATIAL"):
		return false, "SPATIAL"
	default:
		return false, ""
	}
}

func damengKeyKind(c *cursor) (kind, modifier string) {
	switch {
	case c.takeWords("NOT", "CLUSTER", "PRIMARY", "KEY"):
		return "primary", "NOT CLUSTER"
	case c.takeWords("CLUSTER", "PRIMARY", "KEY"):
		return "primary", "CLUSTER"
	case c.takeWords("PRIMARY", "KEY"):
		return "primary", ""
	case c.takeWords("CLUSTER", "UNIQUE", "KEY"):
		return "unique", "CLUSTER"
	case c.takeWords("CLUSTER", "KEY"):
		return "index", "CLUSTER"
	case c.take("UNIQUE"):
		return "candidate", ""
	default:
		return "", ""
	}
}

func startsDamengConstraint(c cursor) bool {
	kind, _ := damengKeyKind(&c)
	return kind != "" || c.at("FOREIGN") || c.at("CHECK") || c.at("REFERENCES") || c.at("NULL") || c.at("NOT")
}

func (r *importer) readDamengConstraintOptions(c *cursor, t schema.Table, p *pending) {
	if c.takeWords("USING", "INDEX") {
		tablespace := c.take("TABLESPACE")
		start := c.i
		if !c.take("DEFAULT") {
			if c.name() != "" && tablespace && p.modifier == "CLUSTER" && p.kind != "primary" {
				p.physical = "TABLESPACE " + damengSQL(c.tokens[start:c.i])
			} else {
				r.warn(fmt.Sprintf("表 %s 的 USING INDEX 约束选项需要复核", t.Label()))
			}
		} else if !tablespace {
			r.warn(fmt.Sprintf("表 %s 的 USING INDEX 约束选项需要复核", t.Label()))
		}
	}
	if p.kind == "foreign" {
		if c.takeWords("NOT", "CHECK") || p.reviewOptions {
			r.warn(fmt.Sprintf("表 %s 的外键 %s 含需要复核的引用选项", t.Label(), p.code))
		}
		if c.i+1 == len(c.tokens) || (c.i+1 < len(c.tokens) && !c.tokens[c.i+1].is("(")) {
			c.take("CHECK")
		}
	}
	if c.take("DISABLE") {
		r.warn(fmt.Sprintf("表 %s 的禁用约束 %s 已按结构导入，请复核约束状态", t.Label(), p.code))
	} else {
		c.take("ENABLE")
	}
	if p.kind == "foreign" && p.targetOwner == "" {
		p.targetOwner = r.currentSchema
	}
}

func readDamengDefault(c *cursor, column *schema.Column) {
	column.DefaultOnNull = c.takeWords("ON", "NULL")
	column.Default = c.columnValue()
}

func (r *importer) finishDamengColumns() {
	sequences := map[string]string{}
	for _, object := range r.model.PhysicalObjects {
		if object.Class == "Sequence" {
			sequences[objectKey(object.Attributes["SQL.Qualifier"], object.Code(), true)] = object.ID
		}
	}
	for i := range r.model.Tables {
		t := &r.model.Tables[i]
		for j := range t.Columns {
			column := &t.Columns[j]
			// Apply the implicit constraint after all ALTER TABLE statements.
			column.Required = column.Required || column.DefaultOnNull
			if len(sequences) == 0 || !strings.HasSuffix(strings.ToUpper(column.Default), "NEXTVAL") {
				continue
			}
			statements, _, err := scanSQL(column.Default, true)
			if err != nil || len(statements) != 1 {
				continue
			}
			tokens := statements[0]
			last := len(tokens) - 1
			if len(tokens) < 3 || !tokens[last-1].is(".") || !tokens[last].is("NEXTVAL") {
				continue
			}
			c := cursor{tokens: tokens[:last-1], dameng: true}
			owner, name := c.path()
			if name == "" || c.i != len(c.tokens) {
				continue
			}
			if owner == "" {
				owner = t.Owner
			}
			if id := sequences[objectKey(owner, name, true)]; id != "" {
				column.SequenceID = id
			}
		}
	}
}

func (r *importer) readDamengAlter(c *cursor, t *schema.Table) {
	switch {
	case c.take("ADD"):
		if r.readConstraint(c, *t) {
			return
		}
		if c.takeWords("LOGIC", "LOG") || c.at("PARTITION") {
			break
		}
		c.take("COLUMN")
		conditional := c.takeWords("IF", "NOT", "EXISTS")
		entries := [][]token{c.tokens[c.i:]}
		if columns, ok := c.content(); ok {
			entries = lists(columns)
		}
		for _, entry := range entries {
			part := cursor{tokens: entry, dameng: true}
			name := part.name()
			if existing := findColumn(*t, name, true); existing != nil {
				if part.at("IDENTITY") || part.at("AUTO_INCREMENT") {
					r.readColumnDefinition(&part, *t, existing)
				} else if !conditional {
					r.warn(fmt.Sprintf("表 %s 已有字段 %s", t.Label(), name))
				}
			} else if column, ok := r.readColumn(&cursor{tokens: entry, dameng: true}, *t); ok {
				t.Columns = append(t.Columns, column)
			}
		}
		return
	case c.take("MODIFY"):
		if c.at("CONSTRAINT") || c.at("DISKSPACE") || c.at("PATH") {
			break
		}
		if column := findColumn(*t, c.name(), true); column != nil && c.i < len(c.tokens) {
			r.readColumnDefinition(c, *t, column)
			return
		}
	case c.take("ALTER"):
		c.take("COLUMN")
		column := findColumn(*t, c.name(), true)
		if column == nil {
			break
		}
		switch {
		case c.takeWords("SET", "DEFAULT"):
			readDamengDefault(c, column)
			return
		case c.takeWords("DROP", "DEFAULT"):
			column.Default, column.DefaultOnNull = "", false
			return
		case c.takeWords("SET", "NOT", "NULL"):
			column.Required = true
			return
		case c.takeWords("SET", "NULL"):
			column.Required = false
			return
		}
	}
	r.warn(fmt.Sprintf("跳过表 %s 无法导入的达梦 ALTER TABLE 子句", t.Label()))
}

func (r *importer) readDamengSequence(c *cursor) {
	conditional := c.takeWords("IF", "NOT", "EXISTS")
	owner, name := r.objectPath(c)
	if name == "" {
		r.warn("跳过缺少名称的达梦序列")
		return
	}
	for _, object := range r.model.PhysicalObjects {
		if object.Class == "Sequence" && object.Attributes["SQL.Qualifier"] == owner && object.Code() == name {
			if !conditional {
				r.warn(fmt.Sprintf("跳过重复的序列 %s", name))
			}
			return
		}
	}
	r.model.PhysicalObjects = append(r.model.PhysicalObjects, schema.Object{
		ID: schema.NewID(), Class: "Sequence", Collection: "Sequences",
		Attributes: map[string]string{"Code": name, "Name": name, "SQL.Qualifier": owner,
			"PhysicalOptions": damengSQL(c.tokens[c.i:])},
	})
}

func (r *importer) readDamengSchema(c *cursor) {
	owner := ""
	if !c.at("AUTHORIZATION") {
		owner = c.name()
	}
	if c.take("AUTHORIZATION") {
		user := c.name()
		if owner == "" {
			owner = user
		}
	}
	if owner == "" {
		r.warn("跳过缺少名称的达梦模式")
		return
	}
	// DIsql sends CREATE SCHEMA as one statement. Its leading DDL
	// clauses have no statement terminator between them.
	start := c.i
	previous := r.currentSchema
	r.currentSchema = owner
	for c.i < len(c.tokens) {
		comment := c.at("COMMENT") && c.i+1 < len(c.tokens) && c.tokens[c.i+1].is("ON")
		if c.i > start && (c.at("CREATE") || c.at("ALTER") || c.at("GRANT") || comment) {
			r.statement(&cursor{tokens: c.tokens[start:c.i], dameng: true})
			start = c.i
		}
		if _, ok := c.content(); ok {
			continue
		}
		if c.i >= len(c.tokens) {
			break
		}
		c.i++
	}
	if start < len(c.tokens) {
		r.statement(&cursor{tokens: c.tokens[start:], dameng: true})
	}
	r.currentSchema = previous
}
