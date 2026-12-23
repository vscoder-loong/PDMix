package dmm

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

var replicationTypePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(?: [A-Za-z][A-Za-z0-9_]*){0,3}(?:\(\s*[0-9]+(?:\s*,\s*[0-9]+)?\s*\))?$`)
var replicationParametersPattern = regexp.MustCompile(`^\s*@?[A-Za-z_][A-Za-z0-9_$]*\s+[A-Za-z][A-Za-z0-9_]*(?:\s*\(\s*[0-9]+(?:\s*,\s*[0-9]+)?\s*\))?(?:\s*,\s*@?[A-Za-z_][A-Za-z0-9_$]*\s+[A-Za-z][A-Za-z0-9_]*(?:\s*\(\s*[0-9]+(?:\s*,\s*[0-9]+)?\s*\))?)*\s*$`)
var replicationParameterNamePattern = regexp.MustCompile(`^@?[A-Za-z_][A-Za-z0-9_$]*$`)

// GenerateReplicationScript writes Replication Command Language (RCL) for a
// DMM. Connections are environment-specific and must already exist on the
// source and replicate Replication Servers.
func GenerateReplicationScript(model schema.Model, options ReplicationScriptOptions) (string, error) {
	if model.Graph == nil || model.Graph.Kind != "dmm" {
		return "", fmt.Errorf("请选择数据移动模型（DMM）")
	}
	if err := model.CheckShape(); err != nil {
		return "", err
	}
	for _, issue := range append(model.Validate(), ValidateReplicationModel(model)...) {
		if issue.Severity == "error" {
			return "", fmt.Errorf("DMM 校验失败：%s", issue.Message)
		}
	}

	objects := make(map[string]schema.Object, len(model.Graph.Objects))
	children := make(map[string][]schema.Object)
	processes := make([]schema.Object, 0)
	for _, object := range model.Graph.Objects {
		objects[object.ID] = object
		children[object.ParentID] = append(children[object.ParentID], object)
		if object.Class == "ReplicationProcess" {
			processes = append(processes, object)
		}
	}
	if len(processes) == 0 {
		return "", fmt.Errorf("DMM 中没有 ReplicationProcess")
	}
	byCode := func(items []schema.Object) {
		sort.SliceStable(items, func(i, j int) bool {
			return strings.ToLower(items[i].Code()) < strings.ToLower(items[j].Code())
		})
	}
	byCode(processes)
	for parent := range children {
		byCode(children[parent])
	}
	attr := func(object schema.Object, keys ...string) string {
		for _, key := range keys {
			if value := strings.TrimSpace(object.Attributes[key]); value != "" {
				return value
			}
		}
		return ""
	}
	linked := func(object schema.Object, roles ...string) schema.Object {
		for _, role := range roles {
			if candidate := objects[object.Link(role)]; candidate.ID != "" {
				return candidate
			}
		}
		return schema.Object{}
	}
	childrenOf := func(parent schema.Object, class string) []schema.Object {
		result := make([]schema.Object, 0)
		for _, child := range children[parent.ID] {
			if class == "" || child.Class == class {
				result = append(result, child)
			}
		}
		return result
	}
	identifier := func(kind, value string) (string, error) {
		value = strings.TrimSpace(value)
		if value == "" || strings.ContainsAny(value, "\"\r\n") || len([]byte(value)) > 255 {
			return "", fmt.Errorf("%s %q 不能表示为 Replication Server 标识符", kind, value)
		}
		if validReplicationIdentifier(value) {
			return value, nil
		}
		return `"` + value + `"`, nil
	}
	quotedObjectName := func(value string) (string, bool, error) {
		value = strings.TrimSpace(value)
		if value == "" || strings.ContainsAny(value, "\"\r\n") || len([]byte(value)) > 255 {
			return "", false, fmt.Errorf("表或列名 %q 不能表示为 Replication Server 标识符", value)
		}
		if validReplicationIdentifier(value) {
			return "'" + strings.ReplaceAll(value, "'", "''") + "'", false, nil
		}
		return `"` + value + `"`, true, nil
	}
	tableName := func(owner, value string) (string, bool, error) {
		value = strings.TrimSpace(value)
		if value == "" {
			return "", false, fmt.Errorf("文章缺少主表或远程表名称")
		}
		name, quoted, err := quotedObjectName(value)
		if err != nil {
			return "", false, err
		}
		if owner = strings.TrimSpace(owner); owner != "" {
			validated, err := identifier("表所有者", owner)
			if err != nil {
				return "", false, err
			}
			return validated + "." + name, quoted, nil
		}
		return name, quoted, nil
	}
	type endpoint struct {
		server   string
		database string
	}
	resolveEndpoint := func(connection schema.Object, role string) (endpoint, error) {
		if connection.ID == "" {
			return endpoint{}, fmt.Errorf("%s 数据连接未设置", role)
		}
		database := linked(connection, "Database", "DataStore")
		server := linked(connection, "Server")
		if database.ID == "" {
			return endpoint{}, fmt.Errorf("%s 数据连接 %s 未链接数据库", role, connection.Name())
		}
		if server.ID == "" {
			return endpoint{}, fmt.Errorf("%s 数据连接 %s 未链接数据服务器", role, connection.Name())
		}
		serverName, err := identifier("数据服务器", attr(server, "InstanceName", "ServerName", "Code"))
		if err != nil {
			return endpoint{}, err
		}
		databaseName, err := identifier("数据库", database.Code())
		if err != nil {
			return endpoint{}, err
		}
		return endpoint{server: serverName, database: databaseName}, nil
	}
	location := func(value endpoint) string { return value.server + "." + value.database }
	processConnection := func(process schema.Object, role string) schema.Object {
		for _, connection := range childrenOf(process, "DataConnection") {
			if strings.EqualFold(attr(connection, "Role"), role) {
				return connection
			}
		}
		return schema.Object{}
	}
	publicationConnection := func(publication, process schema.Object) schema.Object {
		if connection := linked(publication, "DataConnection", "Connection"); connection.ID != "" {
			return connection
		}
		return processConnection(process, "source")
	}
	subscriptionConnection := func(subscription, process schema.Object) schema.Object {
		if connection := linked(subscription, "DataConnection", "Connection"); connection.ID != "" {
			return connection
		}
		return processConnection(process, "target")
	}
	articleDefinition := func(article schema.Object) (string, error) {
		return identifier("复制定义", attr(article, "ReplicationDefinitionName", "Code"))
	}
	publicationType := func(publication schema.Object) string {
		if strings.EqualFold(attr(publication, "PublicationType", "Type"), "database") {
			return "database"
		}
		return "publication"
	}
	materialize := func(subscription schema.Object) bool {
		if value := strings.ToLower(attr(subscription, "Materialize")); value != "" {
			return value != "0" && value != "false" && value != "no"
		}
		return options.MaterializeSubscriptions
	}

	var output strings.Builder
	writeComment := func(format string, args ...any) {
		if options.IncludeComments {
			message := fmt.Sprintf(format, args...)
			message = strings.ReplaceAll(strings.ReplaceAll(message, "\r", " "), "\n", " ")
			output.WriteString("-- ")
			output.WriteString(message)
			output.WriteByte('\n')
		}
	}
	writeStatement := func(lines ...string) {
		for _, line := range lines {
			output.WriteString(line)
			output.WriteByte('\n')
		}
		output.WriteString("go\n\n")
	}
	if options.IncludeComments {
		writeComment("PDMix Replication Server command script")
		writeComment("Model: %s", model.Name)
		writeComment("Create Replication Server data-server connections before running these commands.")
	}

	for _, process := range processes {
		publications := childrenOf(process, "Publication")
		subscriptions := childrenOf(process, "Subscription")
		if len(publications) == 0 {
			return "", fmt.Errorf("复制过程 %s 没有发布", process.Name())
		}
		publicationByID := make(map[string]schema.Object, len(publications))
		primaryByPublication := make(map[string]endpoint, len(publications))
		type tableArticle struct {
			object     schema.Object
			definition string
		}
		articleByPublication := make(map[string][]tableArticle)
		for _, publication := range publications {
			publicationByID[publication.ID] = publication
			primary, err := resolveEndpoint(publicationConnection(publication, process), "主端")
			if err != nil {
				return "", fmt.Errorf("发布 %s：%w", publication.Name(), err)
			}
			primaryByPublication[publication.ID] = primary
			if publicationType(publication) == "database" {
				continue
			}
			articles := childrenOf(publication, "Article")
			procedures := childrenOf(publication, "Procedure")
			if len(articles)+len(procedures) == 0 {
				return "", fmt.Errorf("发布 %s 至少需要一个文章或过程", publication.Name())
			}
			for _, article := range articles {
				definition, err := articleDefinition(article)
				if err != nil {
					return "", err
				}
				articleByPublication[publication.ID] = append(articleByPublication[publication.ID], tableArticle{object: article, definition: definition})
			}
		}

		for _, subscription := range subscriptions {
			publication := linked(subscription, "Publication")
			if publication.ID == "" || publicationByID[publication.ID].ID == "" {
				return "", fmt.Errorf("订阅 %s 未链接此复制过程中的发布", subscription.Name())
			}
			primary := primaryByPublication[publication.ID]
			replicate, err := resolveEndpoint(subscriptionConnection(subscription, process), "目标端")
			if err != nil {
				return "", fmt.Errorf("订阅 %s：%w", subscription.Name(), err)
			}
			_, err = identifier("订阅", subscription.Code())
			if err != nil {
				return "", err
			}
			if options.DropBeforeCreate {
				if publicationType(publication) == "database" {
					writeComment("Run at the replicate Replication Server before rebuilding subscriptions.")
					writeStatement("drop subscription "+subscription.Code(),
						"for database replication definition "+publication.Code(),
						"with primary at "+location(primary),
						"with replicate at "+location(replicate),
						"without purge")
				} else {
					writeComment("Run at the replicate Replication Server before rebuilding subscriptions.")
					writeStatement("drop subscription "+subscription.Code(),
						"for publication "+publication.Code(),
						"with primary at "+location(primary),
						"with replicate at "+location(replicate),
						"without purge")
				}
			}
		}

		for _, publication := range publications {
			primary := primaryByPublication[publication.ID]
			publicationName, err := identifier("发布", publication.Code())
			if err != nil {
				return "", err
			}
			if options.DropBeforeCreate {
				if publicationType(publication) == "database" {
					writeComment("Run at the primary Replication Server after dropping its subscriptions.")
					writeStatement("drop database replication definition "+publicationName,
						"with primary at "+location(primary))
				} else {
					writeComment("Run at the primary Replication Server after dropping its subscriptions.")
					writeStatement("drop publication "+publicationName,
						"with primary at "+location(primary), "drop_repdef")
				}
			}
		}

		for _, publication := range publications {
			primary := primaryByPublication[publication.ID]
			if publicationType(publication) == "database" {
				publicationName, err := identifier("数据库复制定义", publication.Code())
				if err != nil {
					return "", err
				}
				writeComment("Run database replication definition commands at the primary Replication Server.")
				lines := []string{"create database replication definition " + publicationName,
					"with primary at " + location(primary)}
				if strings.EqualFold(attr(publication, "ReplicateDDL"), "1") || strings.EqualFold(attr(publication, "ReplicateDDL"), "true") || strings.EqualFold(attr(publication, "ReplicateDDL"), "yes") {
					lines = append(lines, "replicate DDL")
				}
				writeStatement(lines...)
				continue
			}

			for _, item := range articleByPublication[publication.ID] {
				article := item.object
				primaryTable := attr(article, "PrimaryTableName", "SourceObjectCode")
				if primaryTable == "" {
					primaryTable = article.Code()
				}
				replicateTable := attr(article, "RemoteTableName")
				if replicateTable == "" {
					replicateTable = primaryTable
				}
				primaryName, primaryQuoted, err := tableName(attr(article, "PrimaryTableOwner"), primaryTable)
				if err != nil {
					return "", err
				}
				replicateName, replicateQuoted, err := tableName(attr(article, "RemoteTableOwner"), replicateTable)
				if err != nil {
					return "", err
				}
				columns := childrenOf(article, "ArticleColumn")
				where := strings.TrimSpace(attr(article, "WhereClause", "Where"))
				if len(where) > 255 || strings.ContainsAny(where, "\r\n;") || strings.Contains(where, "--") || strings.Contains(where, "/*") {
					return "", fmt.Errorf("文章 %s 的过滤条件超出支持范围", article.Name())
				}
				searchableNames := make([]string, 0)
				for _, value := range strings.Split(attr(article, "SearchableColumns"), ",") {
					value = strings.TrimSpace(value)
					if value == "" {
						continue
					}
					found := false
					for _, column := range columns {
						if strings.EqualFold(attr(column, "SourceColumnCode", "PrimaryColumnName", "Code"), value) {
							found = true
							break
						}
					}
					if !found {
						return "", fmt.Errorf("文章 %s 的可搜索列 %q 未包含在文章列中", article.Name(), value)
					}
					if strings.ContainsAny(value, "\"\r\n") || len([]byte(value)) > 255 {
						return "", fmt.Errorf("文章 %s 的可搜索列名称无效", article.Name())
					}
					searchableNames = append(searchableNames, replicationColumnName(value))
				}
				if where != "" && len(searchableNames) == 0 {
					return "", fmt.Errorf("文章 %s 使用过滤条件时必须设置可搜索列", article.Name())
				}
				lines := []string{"create replication definition " + item.definition,
					"with primary at " + location(primary)}
				if primaryTable == replicateTable && attr(article, "PrimaryTableOwner") == attr(article, "RemoteTableOwner") {
					lines = append(lines, "with all tables named "+primaryName)
					if primaryQuoted {
						lines[len(lines)-1] += " quoted"
					}
				} else {
					if primaryQuoted != replicateQuoted {
						return "", fmt.Errorf("文章 %s 的主表和远程表需要不一致的 quoted 设置", article.Name())
					}
					lines = append(lines, "with primary table named "+primaryName,
						"with replicate table named "+replicateName)
					if primaryQuoted {
						lines[len(lines)-1] += " quoted"
					}
				}
				if len(columns) > 0 {
					lines = append(lines, "(")
					for index, column := range columns {
						primaryColumn := attr(column, "SourceColumnCode", "PrimaryColumnName", "Code")
						replicateColumn := attr(column, "ReplicationColumnName", "ReplicateColumnName", "TargetColumnCode")
						if primaryColumn == "" {
							return "", fmt.Errorf("文章列 %s 缺少主端列名称", column.Name())
						}
						if replicateColumn == "" {
							replicateColumn = primaryColumn
						}
						if strings.ContainsAny(primaryColumn+replicateColumn, "\"\r\n") || len([]byte(primaryColumn)) > 255 || len([]byte(replicateColumn)) > 255 {
							return "", fmt.Errorf("文章列 %s 的列名称不能表示为 Replication Server 标识符", column.Name())
						}
						name := replicationColumnName(primaryColumn)
						if !strings.EqualFold(primaryColumn, replicateColumn) {
							name += " as " + replicationColumnName(replicateColumn)
						}
						line := "    " + name
						dataType := strings.TrimSpace(attr(column, "DataType"))
						if dataType != "" {
							if !replicationTypePattern.MatchString(dataType) {
								return "", fmt.Errorf("文章列 %s 的数据类型 %q 不能直接用于 Replication Server", column.Name(), dataType)
							}
							line += " " + dataType
						}
						if !validReplicationIdentifier(primaryColumn) || !validReplicationIdentifier(replicateColumn) {
							line += " quoted"
						}
						if index < len(columns)-1 {
							line += ","
						}
						lines = append(lines, line)
					}
					lines = append(lines, ")")
				}
				if key := strings.TrimSpace(attr(article, "PrimaryKey")); key != "" {
					keys := strings.Split(key, ",")
					for index := range keys {
						keys[index] = strings.TrimSpace(keys[index])
						if keys[index] == "" || strings.ContainsAny(keys[index], "\"\r\n") || len([]byte(keys[index])) > 255 {
							return "", fmt.Errorf("文章 %s 的主键列名称无效", article.Name())
						}
						keys[index] = replicationColumnName(keys[index])
					}
					lines = append(lines, "primary key ("+strings.Join(keys, ", ")+")")
				}
				if len(searchableNames) > 0 {
					lines = append(lines, "searchable columns ("+strings.Join(searchableNames, ", ")+")")
				}
				switch strings.ToLower(strings.TrimSpace(attr(article, "ColumnReplication"))) {
				case "minimal", "minimal columns":
					lines = append(lines, "replicate minimal columns")
				case "all", "all columns":
					lines = append(lines, "replicate all columns")
				}
				writeComment("Run replication definition commands at the primary Replication Server.")
				writeStatement(lines...)
			}
			for _, procedure := range childrenOf(publication, "Procedure") {
				definition, err := identifier("函数复制定义", attr(procedure, "FunctionReplicationDefinitionName", "Code"))
				if err != nil {
					return "", err
				}
				primaryFunctionName := attr(procedure, "PrimaryFunctionName")
				if primaryFunctionName == "" {
					primaryFunctionName = procedure.Code()
				}
				replicateFunctionName := attr(procedure, "ReplicateFunctionName")
				if replicateFunctionName == "" {
					replicateFunctionName = primaryFunctionName
				}
				functionNameClause := func(role, grammar, value string) (string, error) {
					if strings.TrimSpace(value) == "" || len([]byte(value)) > 255 || strings.ContainsAny(value, "\r\n") {
						return "", fmt.Errorf("过程 %s 的%s函数名无效", procedure.Name(), role)
					}
					return "with " + grammar + " named '" + strings.ReplaceAll(value, "'", "''") + "'", nil
				}
				parameters := strings.TrimSpace(attr(procedure, "Parameters"))
				if parameters != "" && (strings.ContainsAny(parameters, "\r\n;") || !replicationParametersPattern.MatchString(parameters)) {
					return "", fmt.Errorf("过程 %s 的参数定义格式无效", procedure.Name())
				}
				lines := []string{"create applied function replication definition " + definition,
					"with primary at " + location(primary)}
				if primaryFunctionName == replicateFunctionName {
					nameClause, err := functionNameClause("主端和目标端", "all functions", primaryFunctionName)
					if err != nil {
						return "", err
					}
					lines = append(lines, nameClause)
				} else {
					primaryClause, err := functionNameClause("主端", "primary function", primaryFunctionName)
					if err != nil {
						return "", err
					}
					replicateClause, err := functionNameClause("目标端", "replicate function", replicateFunctionName)
					if err != nil {
						return "", err
					}
					lines = append(lines, primaryClause, replicateClause)
				}
				if parameters == "" {
					lines = append(lines, "()")
				} else {
					lines = append(lines, "("+parameters+")")
				}
				if searchable := strings.TrimSpace(attr(procedure, "SearchableParameters")); searchable != "" {
					if strings.ContainsAny(searchable, "\r\n;") {
						return "", fmt.Errorf("过程 %s 的可搜索参数格式无效", procedure.Name())
					}
					parametersByName := map[string]bool{}
					for _, parameter := range strings.Split(parameters, ",") {
						fields := strings.Fields(strings.TrimSpace(parameter))
						if len(fields) > 0 {
							parametersByName[strings.ToLower(fields[0])] = true
						}
					}
					searchableNames := strings.Split(searchable, ",")
					for index := range searchableNames {
						searchableNames[index] = strings.TrimSpace(searchableNames[index])
						if !replicationParameterNamePattern.MatchString(searchableNames[index]) || !parametersByName[strings.ToLower(searchableNames[index])] {
							return "", fmt.Errorf("过程 %s 的可搜索参数 %q 未在参数列表中定义", procedure.Name(), searchableNames[index])
						}
					}
					lines = append(lines, "searchable parameters ("+strings.Join(searchableNames, ", ")+")")
				}
				writeComment("Mark primary stored procedure %s for replication in its database agent.", primaryFunctionName)
				writeComment("Run function replication definition commands at the primary Replication Server.")
				writeStatement(lines...)
			}
		}

		for _, publication := range publications {
			primary := primaryByPublication[publication.ID]
			publicationName, err := identifier("发布", publication.Code())
			if err != nil {
				return "", err
			}
			if publicationType(publication) == "database" {
				continue
			}
			writeComment("Run publication and article commands at the primary Replication Server.")
			writeStatement("create publication "+publicationName,
				"with primary at "+location(primary))
			for _, item := range articleByPublication[publication.ID] {
				articleName, err := identifier("文章", item.object.Code())
				if err != nil {
					return "", err
				}
				where := strings.TrimSpace(attr(item.object, "WhereClause", "Where"))
				if len(where) > 255 || strings.ContainsAny(where, "\r\n;") || strings.Contains(where, "--") || strings.Contains(where, "/*") {
					return "", fmt.Errorf("文章 %s 的过滤条件超出支持范围", item.object.Name())
				}
				lines := []string{"create article " + articleName,
					"for " + publicationName,
					"with primary at " + location(primary),
					"with replication definition " + item.definition}
				if where != "" {
					lines = append(lines, "where "+where)
				}
				writeStatement(lines...)
			}
			for _, procedure := range childrenOf(publication, "Procedure") {
				articleName, err := identifier("函数文章", procedure.Code())
				if err != nil {
					return "", err
				}
				definition, err := identifier("函数复制定义", attr(procedure, "FunctionReplicationDefinitionName", "Code"))
				if err != nil {
					return "", err
				}
				lines := []string{"create article " + articleName,
					"for " + publicationName,
					"with primary at " + location(primary),
					"with replication definition " + definition}
				if where := strings.TrimSpace(attr(procedure, "WhereClause", "Where")); where != "" {
					if len(where) > 255 || strings.ContainsAny(where, "\r\n;") || strings.Contains(where, "--") || strings.Contains(where, "/*") {
						return "", fmt.Errorf("函数文章 %s 的过滤条件超出支持范围", procedure.Name())
					}
					if strings.TrimSpace(attr(procedure, "SearchableParameters")) == "" {
						return "", fmt.Errorf("函数文章 %s 使用过滤条件时必须设置可搜索参数", procedure.Name())
					}
					lines = append(lines, "where "+where)
				}
				writeStatement(lines...)
			}
			writeStatement("validate publication "+publicationName,
				"with primary at "+location(primary))
		}

		for _, publication := range publications {
			if publicationType(publication) != "database" {
				continue
			}
			name, err := identifier("数据库复制定义", publication.Code())
			if err != nil {
				return "", err
			}
			writeComment("Run database subscription commands at the replicate Replication Server.")
			for _, subscription := range subscriptions {
				if subscription.Link("Publication") != publication.ID {
					continue
				}
				subscriptionName, err := identifier("订阅", subscription.Code())
				if err != nil {
					return "", err
				}
				replicate, err := resolveEndpoint(subscriptionConnection(subscription, process), "目标端")
				if err != nil {
					return "", fmt.Errorf("订阅 %s：%w", subscription.Name(), err)
				}
				lines := []string{"create subscription " + subscriptionName,
					"for database replication definition " + name,
					"with primary at " + location(primaryByPublication[publication.ID]),
					"with replicate at " + location(replicate)}
				if materialize(subscription) {
					lines = append(lines, "with materialization")
				} else {
					lines = append(lines, "without materialization")
				}
				writeStatement(lines...)
			}
		}
		for _, publication := range publications {
			if publicationType(publication) == "database" {
				continue
			}
			publicationName, err := identifier("发布", publication.Code())
			if err != nil {
				return "", err
			}
			for _, subscription := range subscriptions {
				if subscription.Link("Publication") != publication.ID {
					continue
				}
				subscriptionName, err := identifier("订阅", subscription.Code())
				if err != nil {
					return "", err
				}
				replicate, err := resolveEndpoint(subscriptionConnection(subscription, process), "目标端")
				if err != nil {
					return "", fmt.Errorf("订阅 %s：%w", subscription.Name(), err)
				}
				lines := []string{"create subscription " + subscriptionName,
					"for publication " + publicationName,
					"with primary at " + location(primaryByPublication[publication.ID]),
					"with replicate at " + location(replicate)}
				hasProcedures := len(childrenOf(publication, "Procedure")) > 0
				if !materialize(subscription) || hasProcedures {
					lines = append(lines, "without materialization")
				}
				writeComment("Run subscription commands at the replicate Replication Server.")
				writeStatement(lines...)
			}
		}
	}
	return output.String(), nil
}

func validReplicationIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for index, character := range value {
		if index == 0 {
			if !((character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z')) {
				return false
			}
			continue
		}
		if character != '_' && character != '$' && !((character >= 'A' && character <= 'Z') || (character >= 'a' && character <= 'z') || (character >= '0' && character <= '9')) {
			return false
		}
	}
	return true
}

func replicationColumnName(value string) string {
	value = strings.TrimSpace(value)
	if validReplicationIdentifier(value) {
		return value
	}
	return `"` + value + `"`
}
