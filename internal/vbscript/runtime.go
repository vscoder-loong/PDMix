package vbscript

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const maxSteps = 5_000_000

type Result struct {
	ChangedProperties int      `json:"changedProperties"`
	Output            []string `json:"output,omitempty"`
	Warnings          []string `json:"warnings,omitempty"`
}

type propertyKey struct {
	object *modelObject
	name   string
}

type runtime struct {
	program
	model           *schema.Model
	root            *modelObject
	global          *scope
	validationMode  bool
	interactiveMode int64
	steps           int
	depth           int
	changes         map[propertyKey]string
	result          Result
}

type binding struct {
	value any
}

type scope struct {
	parent *scope
	names  map[string]*binding
	resume bool
}

func newScope(parent *scope, locals map[string]bool) *scope {
	s := &scope{parent: parent, names: make(map[string]*binding, len(locals))}
	for name := range locals {
		s.names[name] = &binding{}
	}
	return s
}

func (s *scope) lookup(name string) *binding {
	if local := s.names[name]; local != nil {
		return local
	}
	if s.parent != nil {
		return s.parent.names[name]
	}
	return nil
}

func (r *runtime) assignable(s *scope, name string) (*binding, error) {
	if _, reserved := r.builtin(name); reserved {
		return nil, fmt.Errorf("%q 为只读", name)
	}
	if b := s.lookup(name); b != nil {
		return b, nil
	}
	if r.explicit {
		return nil, fmt.Errorf("变量 %q 尚未声明", name)
	}
	b := &binding{}
	s.names[name] = b
	return b, nil
}

type pdpdmNamespace struct{}

const (
	imBatch int64 = iota
	imDialog
	imAbort
)

func (r *runtime) builtin(name string) (any, bool) {
	switch name {
	case "activemodel":
		return r.root, true
	case "pdpdm":
		return pdpdmNamespace{}, true
	case "nothing":
		return (*modelObject)(nil), true
	case "true":
		return true, true
	case "false":
		return false, true
	case "empty":
		return nil, true
	case "vbcrlf":
		return "\r\n", true
	case "vbnewline", "vblf":
		return "\n", true
	case "vbtab":
		return "\t", true
	case "validationmode":
		return r.validationMode, true
	case "interactivemode":
		return r.interactiveMode, true
	case "im_batch":
		return imBatch, true
	case "im_dialog":
		return imDialog, true
	case "im_abort":
		return imAbort, true
	default:
		return nil, false
	}
}

// Run applies a script to a detached copy. An unhandled error returns the original model.
func Run(original schema.Model, source string) (schema.Model, Result, error) {
	if original.Graph != nil || original.Version == 0 {
		return original, Result{}, fmt.Errorf("请先打开物理数据模型（PDM）")
	}
	if err := original.CheckShape(); err != nil {
		return original, Result{}, err
	}
	p, err := compile(source)
	if err != nil {
		return original, Result{}, err
	}
	next := original
	r := runtime{program: p, model: &next, root: bindModel(&next), global: newScope(nil, p.main.locals),
		validationMode: true, interactiveMode: imBatch, changes: make(map[propertyKey]string)}
	if err := r.execute(p.main.body, r.global); err != nil {
		return original, r.result, err
	}
	if err := next.CheckShape(); err != nil {
		return original, r.result, err
	}
	r.result.ChangedProperties = len(r.changes)
	if len(r.changes) == 0 {
		return original, r.result, nil
	}
	return next, r.result, nil
}

var errExecutionLimit = errors.New("脚本超过执行步数或过程递归上限")
var errInteractionAborted = errors.New("脚本在 im_Abort 模式下请求显示消息")

func withLine(line int, err error) error {
	var location *lineError
	if errors.As(err, &location) {
		return err
	}
	return &lineError{line, err}
}

func (r *runtime) spend() error {
	r.steps++
	if r.steps > maxSteps {
		return errExecutionLimit
	}
	return nil
}

func (r *runtime) execute(body []statement, s *scope) error {
	for _, stmt := range body {
		if err := r.spend(); err != nil {
			return withLine(stmt.line, err)
		}
		if err := r.step(s, stmt); err != nil {
			err = withLine(stmt.line, err)
			if !s.resume || errors.Is(err, errExecutionLimit) || errors.Is(err, errInteractionAborted) {
				return err
			}
			appendMessage(&r.result.Warnings, err.Error())
		}
	}
	return nil
}

func (r *runtime) step(s *scope, stmt statement) error {
	switch stmt.kind {
	case assignment, objectAssignment:
		value, err := r.evaluate(s, stmt.value)
		if err != nil {
			return err
		}
		switch value.(type) {
		case *modelObject, collection:
			if stmt.kind != objectAssignment {
				return fmt.Errorf("对象赋值需要 Set")
			}
		default:
			if stmt.kind == objectAssignment {
				return fmt.Errorf("Set 需要对象或集合")
			}
		}
		return r.assign(s, stmt.target, value)
	case procedureCall:
		return r.call(s, stmt.name, stmt.args)
	case condition:
		for _, branch := range stmt.branches {
			if branch.test != nil {
				value, err := r.evaluate(s, branch.test)
				if err != nil {
					return withLine(branch.line, err)
				}
				ok, err := asBool(value)
				if err != nil {
					return withLine(branch.line, err)
				}
				if !ok {
					continue
				}
			}
			return r.execute(branch.body, s)
		}
	case iteration:
		value, err := r.evaluate(s, stmt.value)
		if err != nil {
			return err
		}
		items, ok := value.(collection)
		if !ok {
			return fmt.Errorf("For Each 需要模型对象集合")
		}
		loop, err := r.assignable(s, stmt.name)
		if err != nil {
			return err
		}
		for _, item := range items {
			if err := r.spend(); err != nil {
				return err
			}
			loop.value = item
			if err := r.execute(stmt.body, s); err != nil {
				return err
			}
		}
		loop.value = nil
	case resumeNext:
		s.resume = true
	case stopOnError:
		s.resume = false
	}
	return nil
}

func (r *runtime) assign(s *scope, target *expression, value any) error {
	if target.kind == variable {
		switch target.name {
		case "validationmode":
			enabled, err := asBool(value)
			if err == nil {
				r.validationMode = enabled
			}
			return err
		case "interactivemode":
			mode, ok := value.(int64)
			if !ok || mode < imBatch || mode > imAbort {
				return fmt.Errorf("InteractiveMode 需要 im_Batch、im_Dialog 或 im_Abort")
			}
			r.interactiveMode = mode
			return nil
		}
		b, err := r.assignable(s, target.name)
		if err == nil {
			b.value = value
		}
		return err
	}
	receiver, err := r.evaluate(s, target.left)
	if err != nil {
		return err
	}
	obj, ok := receiver.(*modelObject)
	if !ok || obj == nil {
		return fmt.Errorf("属性 %q 需要有效的模型对象", target.name)
	}
	text, err := asString(value)
	if err != nil {
		return err
	}
	name := target.name
	if obj.column != nil && name == "type" {
		name = "datatype"
	}
	old, changed, err := obj.set(*r.model, name, text, r.validationMode)
	if err != nil || !changed {
		return err
	}
	key := propertyKey{obj, name}
	if original, exists := r.changes[key]; !exists {
		r.changes[key] = old
	} else if original == text {
		delete(r.changes, key)
	}
	return nil
}

func (r *runtime) evaluate(s *scope, node *expression) (any, error) {
	switch node.kind {
	case literal:
		return node.value, nil
	case variable:
		if v, ok := r.builtin(node.name); ok {
			return v, nil
		}
		if b := s.lookup(node.name); b != nil {
			return b.value, nil
		}
		if r.explicit {
			return nil, fmt.Errorf("变量 %q 尚未声明", node.name)
		}
		return nil, nil
	case property:
		receiver, err := r.evaluate(s, node.left)
		if err != nil {
			return nil, err
		}
		switch v := receiver.(type) {
		case *modelObject:
			return v.get(*r.model, node.name)
		case collection:
			if node.name == "count" {
				return int64(len(v)), nil
			}
		case pdpdmNamespace:
			for _, class := range []modelClass{"Model", "Package", "Table", "View", "Column", "Sequence"} {
				if node.name == "cls_"+strings.ToLower(string(class)) {
					return class, nil
				}
			}
		}
		return nil, fmt.Errorf("无法读取属性 %q", node.name)
	case invocation:
		return r.invoke(s, node)
	case unary:
		value, err := r.evaluate(s, node.right)
		if err != nil {
			return nil, err
		}
		b, err := asBool(value)
		return !b, err
	case binary:
		left, err := r.evaluate(s, node.left)
		if err != nil {
			return nil, err
		}
		right, err := r.evaluate(s, node.right)
		if err != nil {
			return nil, err
		}
		return binaryValue(node.name, left, right)
	}
	return nil, fmt.Errorf("无法读取表达式")
}

func (r *runtime) invoke(s *scope, node *expression) (any, error) {
	callee := node.left
	if callee.kind == variable {
		return r.function(s, callee.name, node.args)
	}
	if callee.kind != property {
		return nil, fmt.Errorf("需要函数或方法名")
	}
	receiver, err := r.evaluate(s, callee.left)
	if err != nil {
		return nil, err
	}
	switch value := receiver.(type) {
	case *modelObject:
		if value == nil {
			return nil, fmt.Errorf("对象为 Nothing")
		}
		if callee.name == "iskindof" && len(node.args) == 1 {
			arg, err := r.evaluate(s, node.args[0])
			if err != nil {
				return nil, err
			}
			if class, ok := arg.(modelClass); ok {
				return value.class == class, nil
			}
			return nil, fmt.Errorf("IsKindOf 需要 PdPDM 类常量")
		}
	case collection:
		if callee.name == "item" && len(node.args) == 1 {
			arg, err := r.evaluate(s, node.args[0])
			if err != nil {
				return nil, err
			}
			if index, ok := arg.(int64); ok && index >= 0 && index < int64(len(value)) {
				return value[index], nil
			}
			return nil, fmt.Errorf("Item 的集合索引无效")
		}
	}
	return nil, fmt.Errorf("不支持的方法或参数 %q", callee.name)
}

func (r *runtime) function(s *scope, name string, args []*expression) (any, error) {
	switch name {
	case "ucase", "lcase", "trim", "cstr", "len":
		if len(args) != 1 {
			return nil, fmt.Errorf("函数 %s 需要 1 个参数", name)
		}
	default:
		return nil, fmt.Errorf("不支持的函数 %q", name)
	}
	value, err := r.evaluate(s, args[0])
	if err != nil {
		return nil, err
	}
	text, err := asString(value)
	if err != nil {
		return nil, err
	}
	switch name {
	case "ucase":
		return strings.ToUpper(text), nil
	case "lcase":
		return strings.ToLower(text), nil
	case "trim":
		return strings.Trim(text, " "), nil
	case "len":
		return int64(utf8.RuneCountInString(text)), nil
	default:
		return text, nil
	}
}

func (r *runtime) call(s *scope, name string, args []*expression) error {
	if name == "output" || name == "msgbox" {
		if len(args) != 1 {
			return fmt.Errorf("%s 需要 1 个参数", name)
		}
		value, err := r.evaluate(s, args[0])
		if err != nil {
			return err
		}
		message, err := asString(value)
		if err != nil {
			return err
		}
		if name == "msgbox" && r.interactiveMode == imAbort {
			return errInteractionAborted
		}
		appendMessage(&r.result.Output, message)
		return nil
	}
	proc, ok := r.procedures[name]
	if !ok {
		return fmt.Errorf("不支持的过程 %q", name)
	}
	if len(args) != len(proc.params) {
		return fmt.Errorf("过程 %s 需要 %d 个参数", name, len(proc.params))
	}
	if r.depth >= maxNesting {
		return errExecutionLimit
	}
	called := newScope(r.global, proc.locals)
	for i, param := range proc.params {
		arg := args[i]
		if !param.byVal && arg.kind == variable {
			if b := s.lookup(arg.name); b != nil {
				called.names[param.name] = b
				continue
			}
		}
		value, err := r.evaluate(s, arg)
		if err != nil {
			return err
		}
		called.names[param.name].value = value
	}
	r.depth++
	defer func() { r.depth-- }()
	return r.execute(proc.body, called)
}

func asBool(value any) (bool, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case int64:
		return v != 0, nil
	case nil:
		return false, nil
	default:
		return false, fmt.Errorf("此处需要布尔值")
	}
}

func asString(value any) (string, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case bool:
		if v {
			return "True", nil
		}
		return "False", nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case nil:
		return "", nil
	default:
		return "", fmt.Errorf("此处需要文本或标量值")
	}
}

func binaryValue(operator string, left, right any) (any, error) {
	switch operator {
	case "is":
		a, aOK := left.(*modelObject)
		b, bOK := right.(*modelObject)
		if !aOK || !bOK {
			return nil, fmt.Errorf("Is 两侧需要对象")
		}
		return a == b, nil
	case "=", "<>":
		var equal bool
		if left == nil {
			left, right = right, left
		}
		switch a := left.(type) {
		case string:
			b, ok := right.(string)
			equal = (ok || right == nil) && a == b
		case bool:
			b, ok := right.(bool)
			equal = (ok || right == nil) && a == b
		case int64:
			b, ok := right.(int64)
			equal = (ok || right == nil) && a == b
		case nil:
			equal = true
		default:
			return nil, fmt.Errorf("此处只支持标量值比较")
		}
		return equal == (operator == "="), nil
	case "and", "or":
		a, err := asBool(left)
		if err != nil {
			return nil, err
		}
		b, err := asBool(right)
		if operator == "and" {
			return a && b, err
		}
		return a || b, err
	case "&", "+":
		if operator == "+" {
			if a, ok := left.(int64); ok {
				if b, ok := right.(int64); ok {
					sum := a + b
					if (b > 0 && sum < a) || (b < 0 && sum > a) {
						return nil, fmt.Errorf("整数加法溢出")
					}
					return sum, nil
				}
			}
		}
		a, err := asString(left)
		if err != nil {
			return nil, err
		}
		b, err := asString(right)
		if err != nil {
			return nil, err
		}
		if len(a)+len(b) > maxSource {
			return nil, fmt.Errorf("文本连接结果超过 1 MB")
		}
		return a + b, nil
	}
	return nil, fmt.Errorf("不支持的运算符 %q", operator)
}

func appendMessage(dst *[]string, message string) {
	const maxLines = 200
	const maxMessage = 4096
	if len(*dst) >= maxLines {
		if len(*dst) == maxLines {
			*dst = append(*dst, "其余消息已省略")
		}
		return
	}
	if len(message) > maxMessage {
		message = strings.ToValidUTF8(message[:maxMessage], "") + "…"
	}
	*dst = append(*dst, message)
}
