package schema

import (
	"fmt"
	"regexp"
	"strings"
)

// Each token is a number, SQL string, identifier, or operator. Identifiers
// become mapped columns or known scalar functions before reaching the query.
var formulaToken = regexp.MustCompile(`^(?:((?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?)|('(?:[^']|'')*')|("[^"]*(?:""[^"]*)*"|[\pL_][\pL\pN_]*)|(<>|!=|<=|>=|[()+*/%,<>=-]))`)

type measureFormula struct {
	input   string
	value   string
	kind    int
	dialect string
	resolve func(string) (string, error)
}

func renderMeasureFormula(input, dialect string, resolve func(string) (string, error)) (string, error) {
	if len(input) > maxMeasureExpression {
		return "", fmt.Errorf("计算度量公式过长")
	}
	formula := measureFormula{input: input, dialect: dialect, resolve: resolve}
	formula.advance()
	result, err := formula.expression(1, 0)
	if err != nil {
		return "", err
	}
	if formula.value != "" {
		return "", fmt.Errorf("公式中有意外的标记 %q", formula.value)
	}
	return "(" + result + ")", nil
}

func (p *measureFormula) advance() {
	p.input = strings.TrimSpace(p.input)
	p.value, p.kind = "", 0
	if p.input == "" {
		return
	}
	parts := formulaToken.FindStringSubmatch(p.input)
	if parts == nil {
		p.value = string([]rune(p.input)[0])
		p.kind = -1
		return
	}
	p.value = parts[0]
	p.input = p.input[len(p.value):]
	for index, part := range parts[1:] {
		if part != "" {
			p.kind = index + 1
			return
		}
	}
}

func (p *measureFormula) take(value string) bool {
	if p.kind <= 0 || !strings.EqualFold(p.value, value) {
		return false
	}
	p.advance()
	return true
}

func (p *measureFormula) expect(value string) error {
	if !p.take(value) {
		return fmt.Errorf("公式需要 %s", value)
	}
	return nil
}

var formulaPrecedence = map[string]int{
	"OR": 1, "AND": 2, "=": 4, "<>": 4, "!=": 4, "<": 4, ">": 4, "<=": 4, ">=": 4,
	"+": 5, "-": 5, "*": 6, "/": 6, "%": 6,
}

func (p *measureFormula) expression(minPrecedence, depth int) (string, error) {
	if depth >= 64 {
		return "", fmt.Errorf("计算度量公式嵌套层数超过上限")
	}
	left, err := p.term(depth)
	if err != nil {
		return "", err
	}
	for p.kind > 0 {
		operator := strings.ToUpper(p.value)
		precedence := formulaPrecedence[operator]
		if precedence < minPrecedence {
			break
		}
		p.advance()
		right, err := p.expression(precedence+1, depth+1)
		if err != nil {
			return "", err
		}
		if len(left)+len(right) > maxMeasureExpression {
			return "", fmt.Errorf("展开后的计算度量公式过长")
		}
		left += " " + operator + " " + right
	}
	return left, nil
}

// Bounds are the minimum and maximum argument counts of supported functions.
var formulaFunctions = map[string][2]int{
	"ABS": {1, 1}, "ROUND": {1, 2}, "COALESCE": {2, 64}, "NULLIF": {2, 2},
	"FLOOR": {1, 1}, "CEIL": {1, 1}, "POWER": {2, 2}, "SQRT": {1, 1},
	"LOWER": {1, 1}, "UPPER": {1, 1}, "TRIM": {1, 1},
}

func (p *measureFormula) term(depth int) (string, error) {
	value, kind := p.value, p.kind
	if kind <= 0 {
		return "", fmt.Errorf("公式需要数值、事实字段或标量函数")
	}
	p.advance()
	switch strings.ToUpper(value) {
	case "+", "-", "NOT":
		precedence := 7
		if strings.EqualFold(value, "NOT") {
			precedence = 3
		}
		expression, err := p.expression(precedence, depth+1)
		return "(" + strings.ToUpper(value) + " " + expression + ")", err
	case "(":
		expression, err := p.expression(1, depth+1)
		if err != nil {
			return "", err
		}
		return "(" + expression + ")", p.expect(")")
	case "CASE":
		return p.caseExpression(depth)
	case "NULL":
		return "NULL", nil
	}
	switch kind {
	case 1:
		return value, nil
	case 2:
		return measureLiteral(strings.ReplaceAll(value[1:len(value)-1], "''", "'"), "", p.dialect)
	case 3:
		if value[0] == '"' {
			return p.resolve(strings.ReplaceAll(value[1:len(value)-1], `""`, `"`))
		}
		if p.take("(") {
			return p.function(value, depth)
		}
		return p.resolve(value)
	}
	return "", fmt.Errorf("公式中有意外的标记 %q", value)
}

func (p *measureFormula) function(name string, depth int) (string, error) {
	name = strings.ToUpper(name)
	bounds, ok := formulaFunctions[name]
	if !ok {
		return "", fmt.Errorf("公式函数 %q 不受支持", name)
	}
	var args []string
	size := 0
	for {
		arg, err := p.expression(1, depth+1)
		if err != nil {
			return "", err
		}
		size += len(arg) + 2
		args = append(args, arg)
		if size > maxMeasureExpression || len(args) > bounds[1] {
			return "", fmt.Errorf("函数 %s 的参数过多或过长", name)
		}
		if !p.take(",") {
			break
		}
	}
	if len(args) < bounds[0] {
		return "", fmt.Errorf("函数 %s 缺少参数", name)
	}
	if err := p.expect(")"); err != nil {
		return "", err
	}
	if name == "CEIL" && p.dialect == "sqlserver" {
		name = "CEILING"
	}
	if name == "ROUND" && p.dialect == "sqlserver" && len(args) == 1 {
		args = append(args, "0")
	}
	return name + "(" + strings.Join(args, ", ") + ")", nil
}

func (p *measureFormula) caseExpression(depth int) (string, error) {
	var output strings.Builder
	output.WriteString("CASE")
	if !strings.EqualFold(p.value, "WHEN") {
		return "", fmt.Errorf("公式中的 CASE 需要 WHEN 条件")
	}
	for p.take("WHEN") {
		condition, err := p.expression(1, depth+1)
		if err != nil {
			return "", err
		}
		if err := p.expect("THEN"); err != nil {
			return "", err
		}
		result, err := p.expression(1, depth+1)
		if err != nil {
			return "", err
		}
		if output.Len()+len(condition)+len(result) > maxMeasureExpression {
			return "", fmt.Errorf("展开后的 CASE 表达式过长")
		}
		output.WriteString(" WHEN " + condition + " THEN " + result)
	}
	if p.take("ELSE") {
		result, err := p.expression(1, depth+1)
		if err != nil {
			return "", err
		}
		if output.Len()+len(result) > maxMeasureExpression {
			return "", fmt.Errorf("展开后的 CASE 表达式过长")
		}
		output.WriteString(" ELSE " + result)
	}
	if err := p.expect("END"); err != nil {
		return "", err
	}
	output.WriteString(" END")
	return output.String(), nil
}
