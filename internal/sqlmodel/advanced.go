package sqlmodel

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func AdvancedDefinition(o schema.Object) string {
	for _, property := range []string{"SQLDefinition", "Procedure.Text", "Trigger.Text", "Trigger.Script", "Definition"} {
		if text := strings.TrimSpace(o.Attributes[property]); text != "" {
			return text
		}
	}
	return ""
}

func advancedStage(o schema.Object) int {
	switch o.Class {
	case "User", "Role", "Group", "Sequence", "Tablespace":
		return 0
	case "Procedure", "Function", "Synonym", "DatabasePackage":
		return 1
	case "Trigger", "Permission":
		return 2
	default:
		return -1
	}
}

func SQLObjects(m schema.Model) []schema.Object {
	var objects []schema.Object
	for _, o := range m.PhysicalObjects {
		if advancedStage(o) < 0 {
			continue
		}
		if AdvancedDefinition(o) != "" || o.Class == "Sequence" || (o.Class == "Synonym" && o.Link("TargetObject") != "") {
			objects = append(objects, o)
		}
	}
	return objects
}

func qualifiedName(owner, name, dialect string) string {
	if owner != "" && dialect != "sqlite" {
		return quoteIdentifier(owner, dialect) + "." + quoteIdentifier(name, dialect)
	}
	return quoteIdentifier(name, dialect)
}

func advancedOwner(m schema.Model, o schema.Object) string {
	for _, key := range []string{"SQL.Qualifier", "SQL.Owner", "Owner"} {
		if v := o.Attributes[key]; v != "" {
			return v
		}
	}
	if owner := m.PhysicalObject(o.Link("Owner")); owner != nil {
		return owner.Code()
	}
	return ""
}

func physicalTail(text, dialect, label string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", nil
	}
	lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	if strings.Contains(text, "=") && strings.Contains(text, "\n") && dialect == "sqlite" {
		return "", fmt.Errorf("%s 的存储选项与 SQLite 不兼容", label)
	}
	text = strings.Join(lines, " ")
	if !singleFragment(text, dialect) {
		return "", fmt.Errorf("%s 的物理选项包含无效的 SQL 片段", label)
	}
	return " " + text, nil
}

func advancedDDL(m schema.Model, o schema.Object, dialect string) (string, error) {
	definition := AdvancedDefinition(o)
	name := qualifiedName(advancedOwner(m, o), o.Code(), dialect)
	if strings.EqualFold(dialect, "sqlite") && o.Class != "Trigger" {
		return "", fmt.Errorf("SQLite 不支持 %s %q", o.Class, o.Code())
	}
	source := o.Attributes["SQL.Dialect"]
	if source != "" && source != dialect && definition != "" {
		return "", fmt.Errorf("%s %q 的定义面向 %s，请改写为 %s 后再生成", o.Class, o.Code(), source, dialect)
	}
	if definition == "" {
		switch o.Class {
		case "Sequence":
			switch dialect {
			case "postgres", "oracle", "sqlserver", "hana", "ansi", "dameng":
			default:
				return "", fmt.Errorf("%s 不支持序列 %q", dialect, o.Code())
			}
			tail, err := physicalTail(o.Attributes["PhysicalOptions"], dialect, o.Code())
			if err != nil {
				return "", err
			}
			if m.DBMS != nil && m.DBMS.Dialect == dialect && m.DBMSValue("Script/Objects/Sequence/Create") != "" {
				stmt, err := xdbCreate(m.DBMSValue("Script/Objects/Sequence/Create"), map[string]string{
					"SQNC": name, "OPTIONS": strings.TrimSpace(tail),
				})
				return stmt + ";", err
			}
			return "CREATE SEQUENCE " + name + tail + ";", err
		case "Synonym":
			var target string
			id := o.Link("TargetObject")
			if t := m.Table(id); t != nil {
				target = qualifiedName(t.Owner, t.Code, dialect)
			} else if v := m.View(id); v != nil {
				target = qualifiedName(v.Owner, v.Code, dialect)
			}
			if target == "" || (dialect != "oracle" && dialect != "sqlserver" && dialect != "hana") {
				return "", fmt.Errorf("无法为 %s 生成同义词 %q，请检查目标及方言", dialect, o.Code())
			}
			return "CREATE SYNONYM " + name + " FOR " + target + ";", nil
		}
	}
	tokens := []string{"%PROC%", name, "%FUNC%", name, "%TRIGGER%", name, "%SQNC%", name, "%TABLESPACE%", name}
	if t := m.Table(o.ParentID); t != nil {
		tokens = append(tokens, "%TABLE%", qualifiedName(t.Owner, t.Code, dialect))
	} else if view := m.View(o.ParentID); view != nil {
		tokens = append(tokens, "%TABLE%", qualifiedName(view.Owner, view.Code, dialect))
	}
	definition = strings.NewReplacer(tokens...).Replace(definition)
	fields := strings.Fields(strings.ToUpper(definition))
	if len(fields) < 2 {
		return "", fmt.Errorf("%s %q 缺少 SQL 定义", o.Class, o.Code())
	}
	first, second := fields[0], fields[1]
	if first == "CREATE" && slices.Contains([]string{"OR", "TEMP", "TEMPORARY", "PUBLIC"}, second) && len(fields) >= 3 {
		second = fields[2]
		if (second == "REPLACE" || second == "ALTER") && len(fields) >= 4 {
			second = fields[3]
		}
	}
	class := strings.ToUpper(o.Class)
	if class == "DATABASEPACKAGE" {
		class = "PACKAGE"
	}
	if (class == "PERMISSION" && first != "GRANT" && first != "REVOKE") ||
		(class != "PERMISSION" && (first != "CREATE" || (second != class && !(class == "PROCEDURE" && (second == "FUNCTION" || second == "PROC"))))) {
		return "", fmt.Errorf("%s %q 的 SQL 定义必须以对应的 CREATE、GRANT 或 REVOKE 开头", o.Class, o.Code())
	}
	return strings.TrimRight(definition, "; \n\t\r") + ";", nil
}

func appendAdvancedSQL(out *strings.Builder, m schema.Model, objects []schema.Object, dialect string, stage int) error {
	for _, o := range objects {
		if advancedStage(o) != stage {
			continue
		}
		stmt, err := advancedDDL(m, o, dialect)
		if err != nil {
			return err
		}
		routine := o.Class == "Trigger" || o.Class == "Procedure" || o.Class == "Function" || o.Class == "DatabasePackage"
		switch {
		case routine && dialect == "sqlserver":
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "GO\n\n") {
				out.WriteString("GO\n\n")
			}
			out.WriteString(stmt + "\nGO\n\n")
		case routine && dialect == "mysql":
			appendMySQLRoutine(out, stmt)
		case routine && (dialect == "oracle" || dialect == "dameng"):
			out.WriteString(stmt + "\n/\n\n")
		default:
			out.WriteString(stmt + "\n\n")
		}
	}
	return nil
}

func appendMySQLRoutine(out *strings.Builder, statement string) {
	delimiter := "$$"
	for strings.Contains(statement, delimiter) {
		delimiter += "$"
	}
	fmt.Fprintf(out, "DELIMITER %s\n%s%s\nDELIMITER ;\n\n", delimiter, statement, delimiter)
}
