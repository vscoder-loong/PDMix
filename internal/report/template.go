package report

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
)

type Template struct {
	Version int     `json:"version"`
	Mode    string  `json:"mode"`
	Options Options `json:"options"`
}

func (t Template) validate() error {
	if t.Version != 1 || (t.Mode != "modelReport" && t.Mode != "listReport") {
		return fmt.Errorf("无法识别的报告模板版本或类型")
	}
	if len(t.Options.Filter) > 2000 || (t.Options.Scope != "details" && t.Options.Scope != "objects") {
		return fmt.Errorf("报告模板的筛选或对象范围无效")
	}
	allowedFormats := []string{"html", "rtf"}
	var values, allowed []string
	if t.Mode == "modelReport" {
		values, allowed = t.Options.Sections, []string{"summary", "objects", "dependencies", "diagrams", "charts"}
	} else {
		values, allowed = t.Options.Columns, Objects(nil, Options{}).Headers
		allowedFormats = append(allowedFormats, "csv", "xlsx", "xml")
	}
	if !slices.Contains(allowedFormats, t.Options.Format) {
		return fmt.Errorf("报告模板的导出格式无效")
	}
	seen := map[string]bool{}
	for _, value := range values {
		if !slices.Contains(allowed, value) || seen[value] {
			return fmt.Errorf("报告模板中的章节或列无效")
		}
		seen[value] = true
	}
	if len(values) == 0 {
		return fmt.Errorf("报告模板需要至少一个章节或列")
	}
	return nil
}

func (t Template) Encode() ([]byte, error) {
	if err := t.validate(); err != nil {
		return nil, err
	}
	return json.MarshalIndent(t, "", "  ")
}

func OpenTemplate(path string) (Template, error) {
	var t Template
	file, err := os.Open(path)
	if err != nil {
		return t, err
	}
	defer file.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return t, err
	}
	if len(data) > limit {
		return t, fmt.Errorf("报告模板超过 64 KB")
	}
	if err := json.Unmarshal(data, &t); err != nil {
		return t, fmt.Errorf("无法读取报告模板：%w", err)
	}
	return t, t.validate()
}
