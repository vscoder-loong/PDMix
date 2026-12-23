package pdm

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func OpenAnalysisRules(path string) (schema.AnalysisRules, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.AnalysisRules{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, (16<<20)+1))
	if err != nil {
		return schema.AnalysisRules{}, err
	}
	if len(data) > 16<<20 {
		return schema.AnalysisRules{}, fmt.Errorf("规则集文件超过 16 MB")
	}
	return ReadAnalysisRules(data)
}

func ReadAnalysisRules(input []byte) (schema.AnalysisRules, error) {
	data, err := powerXMLBytes(input)
	if err != nil {
		return schema.AnalysisRules{}, err
	}
	root, _, header, err := parseXML(data)
	if err != nil {
		return schema.AnalysisRules{}, err
	}
	if root == nil || root.tag.Local != "ANALYSISRULE" || header["signature"] != "ANALYSISRULE_XML" {
		return schema.AnalysisRules{}, fmt.Errorf("请选择 PowerDesigner 的影响或血缘分析规则集 (.rul)")
	}
	resource := root.first("object", "AnalysisRule")
	if resource == nil {
		return schema.AnalysisRules{}, fmt.Errorf("规则集缺少 AnalysisRule 节点")
	}
	rules := schema.AnalysisRules{Name: resource.value("Name"), Family: resource.value("Family"), Code: resource.value("Code")}
	if rules.Family != "Impact" && rules.Family != "Lineage" {
		return schema.AnalysisRules{}, fmt.Errorf("未知的分析规则集类别 %q", rules.Family)
	}
	for _, category := range resource.collection("Categories") {
		for _, class := range category.collection("Categories") {
			if class.tag.Space != "object" || class.tag.Local != "AnalysisMetaClassTargetItem" {
				continue
			}
			code := class.value("Code")
			if code == "" {
				return schema.AnalysisRules{}, fmt.Errorf("规则集包含无标识的元类")
			}
			rules.ClassCount++
			for _, line := range strings.Split(class.value("Rules"), "\n") {
				if line = strings.TrimSpace(line); line == "" {
					continue
				}
				parts := strings.Split(line, ";")
				if len(parts) != 7 || parts[1] == "" || parts[2] == "" || parts[3] == "" ||
					!ruleFlag(parts[0]) || !ruleFlag(parts[4]) || !ruleFlag(parts[5]) || !ruleFlag(parts[6]) {
					return schema.AnalysisRules{}, fmt.Errorf("元类 %s 中的分析规则无效", code)
				}
				rules.Rules = append(rules.Rules, schema.AnalysisRule{
					Class: code, Action: parts[1], Collection: parts[2], Effect: parts[3],
					Enabled: parts[0] == "TRUE", ReplaceLink: parts[4] == "TRUE", Recursive: parts[5] == "TRUE", ResourceFlag: parts[6] == "TRUE",
				})
			}
		}
	}
	return rules, nil
}

func ruleFlag(value string) bool {
	return value == "TRUE" || value == "FALSE"
}
