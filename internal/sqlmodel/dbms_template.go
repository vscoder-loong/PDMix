package sqlmodel

import (
	"fmt"
	"strings"
	"unicode"
)

// xdbCreate expands the placeholders and optional groups used by XDB create commands.
func xdbCreate(template string, values map[string]string) (string, error) {
	template = strings.TrimSpace(template)
	for _, line := range strings.Split(template, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), ".") {
			return "", fmt.Errorf("当前 XDB 生成命令包含未支持的 GTL 指令")
		}
	}
	var expand func(int, bool, int) (string, int, bool, error)
	expand = func(start int, optional bool, depth int) (string, int, bool, error) {
		if depth > 30 {
			return "", 0, false, fmt.Errorf("XDB 可选组嵌套过深")
		}
		var out strings.Builder
		valid := true
		for i := start; i < len(template); {
			switch template[i] {
			case '%':
				end := strings.IndexByte(template[i+1:], '%')
				if end < 0 {
					return "", 0, false, fmt.Errorf("XDB 占位符未闭合")
				}
				end += i + 1
				key := strings.ToUpper(strings.TrimSpace(template[i+1 : end]))
				value, exists := values[key]
				if !exists {
					return "", 0, false, fmt.Errorf("XDB 生成命令包含未支持的变量 %s", key)
				}
				out.WriteString(value)
				valid = valid && value != ""
				i = end + 1
			case '[':
				result, end, keep, err := expand(i+1, true, depth+1)
				if err != nil {
					return "", 0, false, err
				}
				if keep {
					out.WriteString(result)
				}
				i = end
			case ']':
				if !optional {
					return "", 0, false, fmt.Errorf("XDB 可选组括号不匹配")
				}
				return out.String(), i + 1, valid, nil
			default:
				out.WriteByte(template[i])
				i++
			}
		}
		if optional {
			return "", 0, false, fmt.Errorf("XDB 可选组未闭合")
		}
		return out.String(), len(template), valid, nil
	}
	out, _, valid, err := expand(0, false, 0)
	if err != nil {
		return "", err
	}
	if !valid || strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("XDB 生成命令缺少必填变量")
	}
	return strings.TrimRightFunc(out, func(r rune) bool { return r == ';' || unicode.IsSpace(r) }), nil
}
