// Package dmm contains Data Movement Model (DMM) helpers that are independent
// of the PowerDesigner XML serializer. The Replication Server exchange here is
// intentionally text based so it can be reviewed, versioned and tested on
// macOS without a Replication Server installation.
package dmm

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

// ReplicationScriptOptions controls Replication Server SQL generation.
type ReplicationScriptOptions struct {
	DropBeforeCreate         bool `json:"dropBeforeCreate"`
	MaterializeSubscriptions bool `json:"materializeSubscriptions"`
	IncludeComments          bool `json:"includeComments"`
}

// ValidateReplicationModel performs the DMM checks that are specific to a
// Replication Server environment. It complements the generic graph checks and
// returns the same issue shape used by the rest of PDMix.
func ValidateReplicationModel(model schema.Model) []schema.Issue {
	issues := []schema.Issue{}
	if model.Graph == nil || model.Graph.Kind != "dmm" {
		return []schema.Issue{{Severity: "error", Message: "请选择数据移动模型（DMM）"}}
	}
	children := map[string][]schema.Object{}
	for _, object := range model.Graph.Objects {
		children[object.ParentID] = append(children[object.ParentID], object)
	}
	add := func(severity, id, message string) {
		issues = append(issues, schema.Issue{Severity: severity, ObjectID: id, Message: message})
	}
	for _, object := range model.Graph.Objects {
		if object.Class == "ReplicationProcess" {
			connections := 0
			for _, child := range children[object.ID] {
				if child.Class == "DataConnection" || child.Class == "ProcessConnection" {
					connections++
				}
			}
			if connections == 0 {
				add("error", object.ID, fmt.Sprintf("复制过程 %s 至少需要一个数据连接或过程连接", object.Name()))
			}
		}
		if object.Class == "Publication" {
			if object.Link("DataConnection") == "" && object.Link("Connection") == "" {
				add("error", object.ID, fmt.Sprintf("发布 %s 必须链接数据连接", object.Name()))
			}
			articles, subscriptions := 0, 0
			for _, child := range children[object.ID] {
				switch child.Class {
				case "Article":
					articles++
				case "Subscription":
					subscriptions++
				}
			}
			if subscriptions == 0 {
				for _, candidate := range model.Graph.Objects {
					if candidate.Class == "Subscription" && candidate.Link("Publication") == object.ID {
						subscriptions++
					}
				}
			}
			if articles == 0 {
				add("warning", object.ID, fmt.Sprintf("发布 %s 没有文章或复制定义", object.Name()))
			}
			if subscriptions == 0 {
				add("warning", object.ID, fmt.Sprintf("发布 %s 没有订阅", object.Name()))
			}
		}
		if object.Class == "Subscription" {
			if object.Link("Publication") == "" {
				add("error", object.ID, fmt.Sprintf("订阅 %s 必须链接发布", object.Name()))
			}
			if object.Link("DataConnection") == "" && object.Link("Connection") == "" {
				add("error", object.ID, fmt.Sprintf("订阅 %s 必须链接数据连接", object.Name()))
			}
		}
		if object.Class == "Article" {
			if strings.TrimSpace(object.Attributes["PrimaryTableName"]) == "" && strings.TrimSpace(object.Attributes["SourceObjectCode"]) == "" {
				add("error", object.ID, fmt.Sprintf("文章 %s 缺少主表名称", object.Name()))
			}
			columns := 0
			for _, child := range children[object.ID] {
				if child.Class == "ArticleColumn" {
					columns++
				}
			}
			if strings.EqualFold(object.Attributes["ColumnReplication"], "minimal columns") && columns == 0 {
				add("error", object.ID, fmt.Sprintf("文章 %s 使用最小列复制时必须定义文章列", object.Name()))
			}
		}
		if object.Class == "DataConnectionGroup" {
			if len(object.References["Connections"]) < 2 {
				add("error", object.ID, fmt.Sprintf("连接组 %s 至少需要主连接和备用连接", object.Name()))
			}
		}
	}
	return issues
}

// ReverseReplicationServerFile is the file-oriented counterpart of
// ReverseReplicationServer.
func ReverseReplicationServerFile(path string) (schema.Model, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return schema.Model{}, err
	}
	name := filepathBase(path)
	extension := filepath.Ext(name)
	if strings.EqualFold(extension, ".sql") || strings.EqualFold(extension, ".txt") {
		name = strings.TrimSuffix(name, extension)
	}
	return ReverseReplicationServer(string(data), name)
}

func filepathBase(path string) string {
	for index := len(path) - 1; index >= 0; index-- {
		if path[index] == '/' || path[index] == '\\' {
			return path[index+1:]
		}
	}
	return path
}

// ReadLines is a small helper used by command-line integrations that want to
// stream a script while keeping one parser implementation.
func ReadLines(text string) []string {
	scanner := bufio.NewScanner(strings.NewReader(text))
	lines := []string{}
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	return lines
}
