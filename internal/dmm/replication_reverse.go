package dmm

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

type reverseReplicationDefinition struct {
	name             string
	kind             string
	primaryTable     string
	replicateTable   string
	primaryKey       string
	searchable       string
	columnMode       string
	functionName     string
	primaryFunction  string
	parameters       string
	searchableParams string
	columns          []reverseReplicationColumn
}

type reverseReplicationColumn struct {
	name          string
	replicateName string
	dataType      string
}

// ReverseReplicationServer reads Replication Server RCL into an editable DMM.
func ReverseReplicationServer(script, name string) (schema.Model, error) {
	if strings.TrimSpace(script) == "" {
		return schema.Model{}, fmt.Errorf("Replication Server 脚本为空")
	}
	modelName := strings.TrimSpace(name)
	if modelName == "" {
		modelName = "Replication Server 逆向模型"
	}
	model, err := schema.NewGraph(modelName, "dmm")
	if err != nil {
		return schema.Model{}, err
	}
	model.Graph.Target = "Data Movement Model"
	model.Graph.Header = map[string]string{"DMM": "1", "Replication": "1", "Transformation": "1"}
	model.Source = schema.Source{Format: "Replication Server SQL", Target: "Data Movement Model", Warnings: []string{}}
	graph := model.Graph
	root := graph.RootID
	used := map[string]bool{}
	for _, object := range graph.Objects {
		used[reverseObjectKey(object.Class, object.ParentID, object.Code())] = true
	}
	newObject := func(class, collection, parent, code string) schema.Object {
		base := strings.TrimSpace(code)
		if base == "" {
			base = class
		}
		candidate := base
		for suffix := 2; used[reverseObjectKey(class, parent, candidate)]; suffix++ {
			candidate = fmt.Sprintf("%s_%d", base, suffix)
		}
		used[reverseObjectKey(class, parent, candidate)] = true
		return schema.Object{ID: schema.NewID(), Class: class, Collection: collection, ParentID: parent,
			Attributes: map[string]string{"Name": candidate, "Code": candidate, "ObjectID": strings.ToUpper(schema.NewID())},
			References: map[string][]schema.ObjectReference{}}
	}
	appendObject := func(object schema.Object) schema.Object {
		graph.Objects = append(graph.Objects, object)
		return object
	}
	find := func(class, parent, code string) schema.Object {
		for _, object := range graph.Objects {
			if object.Class == class && object.ParentID == parent && strings.EqualFold(object.Code(), code) {
				return object
			}
		}
		return schema.Object{}
	}
	processes := map[string]schema.Object{}
	publications := map[string]schema.Object{}
	definitions := map[string]reverseReplicationDefinition{}
	usedDefinitions := map[string]bool{}
	currentProcess := schema.Object{}
	currentPublication := schema.Object{}
	processKey := func(process schema.Object, name string) string {
		return process.ID + "\x00" + strings.ToLower(strings.TrimSpace(name))
	}
	ensureProcess := func(code string) schema.Object {
		code = strings.TrimSpace(code)
		if code == "" {
			code = "ReplicationProcess"
		}
		if process := processes[strings.ToLower(code)]; process.ID != "" {
			return process
		}
		server := newObject("Server", "Servers", root, code+"_server")
		server.Attributes["ServerType"] = "Replication Server"
		server = appendObject(server)
		process := newObject("ReplicationProcess", "ReplicationProcesses", root, code)
		process.Attributes["ReplicationType"] = "Replication Server"
		process.References["Server"] = []schema.ObjectReference{{Class: server.Class, ID: server.ID}}
		process = appendObject(process)
		processes[strings.ToLower(code)] = process
		return process
	}
	ensureDatabase := func(code, role string) schema.Object {
		if object := find("Database", root, code); object.ID != "" {
			if object.Attributes["Role"] == "" {
				object.Attributes["Role"] = role
				for index := range graph.Objects {
					if graph.Objects[index].ID == object.ID {
						graph.Objects[index] = object
						break
					}
				}
			}
			return object
		}
		object := newObject("Database", "Databases", root, code)
		object.Attributes["Role"] = role
		return appendObject(object)
	}
	ensureDataServer := func(code, role string) schema.Object {
		for _, object := range graph.Objects {
			if object.Class == "Server" && strings.EqualFold(object.Code(), code) && object.Attributes["ServerType"] == "Database Server" {
				return object
			}
		}
		object := newObject("Server", "Servers", root, code)
		object.Attributes["ServerType"] = "Database Server"
		object.Attributes["InstanceName"] = code
		object.Attributes["Role"] = role
		return appendObject(object)
	}
	ensureConnection := func(process, database, server schema.Object, role string) schema.Object {
		for _, object := range graph.Objects {
			if object.Class == "DataConnection" && object.ParentID == process.ID && strings.EqualFold(object.Attributes["Role"], role) &&
				object.Link("Database") == database.ID && object.Link("Server") == server.ID {
				return object
			}
		}
		connection := newObject("DataConnection", "DataConnections", process.ID, database.Code()+"_"+role+"_connection")
		connection.Attributes["Role"] = role
		connection.Attributes["AccessType"] = "Replication Server"
		connection.References["Database"] = []schema.ObjectReference{{Class: database.Class, ID: database.ID}}
		connection.References["Server"] = []schema.ObjectReference{{Class: server.Class, ID: server.ID}}
		connection.References["Process"] = []schema.ObjectReference{{Class: process.Class, ID: process.ID}}
		return appendObject(connection)
	}
	connectionAt := func(process schema.Object, endpoint string, role string) schema.Object {
		serverName, databaseName, found := strings.Cut(strings.TrimSpace(endpoint), ".")
		if !found || serverName == "" || databaseName == "" {
			return schema.Object{}
		}
		serverName = parseRCLName(serverName)
		databaseName = parseRCLName(databaseName)
		database := ensureDatabase(databaseName, role)
		server := ensureDataServer(serverName, role)
		return ensureConnection(process, database, server, role)
	}
	ensurePublication := func(process schema.Object, code, kind string, connection schema.Object) schema.Object {
		key := processKey(process, code)
		if publication := publications[key]; publication.ID != "" {
			return publication
		}
		publication := newObject("Publication", "Publications", process.ID, code)
		publication.Attributes["PublicationType"] = kind
		if connection.ID != "" {
			publication.References["DataConnection"] = []schema.ObjectReference{{Class: connection.Class, ID: connection.ID}}
		}
		publication = appendObject(publication)
		publications[key] = publication
		return publication
	}
	cleanName := func(value string) string {
		value = strings.TrimSpace(value)
		if value == "" {
			return ""
		}
		if strings.HasPrefix(value, "'") || strings.HasPrefix(value, `"`) {
			return parseRCLName(value)
		}
		if index := strings.IndexAny(value, " \t\r\n"); index >= 0 {
			value = value[:index]
		}
		return strings.Trim(value, "`[]\"'")
	}
	rclName := `("[^"]+"|'(?:''|[^'])*'|[^\s;]+)`
	rclEndpoint := `((?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*)\.(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*))`
	patterns := map[string]*regexp.Regexp{
		"process":                  regexp.MustCompile(`(?im)^\s*create\s+replication\s+process\s+` + rclName),
		"database_def":             regexp.MustCompile(`(?im)^\s*create\s+database\s+replication\s+definition\s+` + rclName),
		"applied_function_def":     regexp.MustCompile(`(?im)^\s*create\s+applied\s+function\s+replication\s+definition\s+` + rclName),
		"function_def":             regexp.MustCompile(`(?im)^\s*create\s+function\s+replication\s+definition\s+` + rclName),
		"replication_def":          regexp.MustCompile(`(?im)^\s*create\s+replication\s+definition\s+` + rclName),
		"publication":              regexp.MustCompile(`(?im)^\s*create\s+publication\s+` + rclName),
		"article":                  regexp.MustCompile(`(?im)^\s*create\s+article\s+` + rclName),
		"subscription":             regexp.MustCompile(`(?im)^\s*create\s+subscription\s+` + rclName),
		"primary_at":               regexp.MustCompile(`(?im)^\s*with\s+primary\s+at\s+` + rclEndpoint),
		"replicate_at":             regexp.MustCompile(`(?im)^\s*with\s+replicate\s+at\s+` + rclEndpoint),
		"for_publication":          regexp.MustCompile(`(?im)^\s*for\s+(?:publication\s+)?` + rclName),
		"for_database":             regexp.MustCompile(`(?im)^\s*for\s+database\s+replication\s+definition\s+` + rclName),
		"replication_name":         regexp.MustCompile(`(?im)^\s*with\s+replication\s+definition\s+` + rclName),
		"all_tables":               regexp.MustCompile(`(?im)^\s*with\s+all\s+tables\s+named\s+(.+?)\s*$`),
		"primary_table":            regexp.MustCompile(`(?im)^\s*with\s+primary\s+table\s+named\s+(.+?)\s*$`),
		"replicate_table":          regexp.MustCompile(`(?im)^\s*with\s+replicate\s+table\s+named\s+(.+?)\s*$`),
		"primary_key":              regexp.MustCompile(`(?im)^\s*primary\s+key\s*\(([^)]*)\)`),
		"searchable_columns":       regexp.MustCompile(`(?im)^\s*searchable\s+columns\s*\(([^)]*)\)`),
		"column_mode":              regexp.MustCompile(`(?im)^\s*replicate\s+(all|minimal)\s+columns\s*$`),
		"deliver_as":               regexp.MustCompile(`(?im)^\s*deliver\s+as\s+(.+?)\s*$`),
		"primary_function_named":   regexp.MustCompile(`(?im)^\s*with\s+primary\s+function\s+named\s+(.+?)\s*$`),
		"replicate_function_named": regexp.MustCompile(`(?im)^\s*with\s+replicate\s+function\s+named\s+(.+?)\s*$`),
		"all_functions_named":      regexp.MustCompile(`(?im)^\s*with\s+all\s+functions\s+named\s+(.+?)\s*$`),
		"searchable_params":        regexp.MustCompile(`(?im)^\s*searchable\s+parameters\s*\(([^)]*)\)`),
	}
	matchValue := func(pattern, block string) string {
		match := patterns[pattern].FindStringSubmatch(block)
		if len(match) != 2 {
			return ""
		}
		return cleanName(match[1])
	}
	parseDefinition := func(block, kind, defName string) reverseReplicationDefinition {
		definition := reverseReplicationDefinition{name: defName, kind: kind}
		definition.primaryTable = matchValue("all_tables", block)
		if definition.primaryTable == "" {
			definition.primaryTable = matchValue("primary_table", block)
			definition.replicateTable = matchValue("replicate_table", block)
		}
		if definition.replicateTable == "" {
			definition.replicateTable = definition.primaryTable
		}
		if match := patterns["primary_key"].FindStringSubmatch(block); len(match) == 2 {
			definition.primaryKey = strings.TrimSpace(match[1])
		}
		if match := patterns["searchable_columns"].FindStringSubmatch(block); len(match) == 2 {
			definition.searchable = strings.TrimSpace(match[1])
		}
		if match := patterns["column_mode"].FindStringSubmatch(block); len(match) == 2 {
			definition.columnMode = strings.ToLower(match[1]) + " columns"
		}
		definition.functionName = matchValue("deliver_as", block)
		definition.primaryFunction = matchValue("primary_function_named", block)
		if name := matchValue("replicate_function_named", block); name != "" {
			definition.functionName = name
		}
		if name := matchValue("all_functions_named", block); name != "" {
			definition.primaryFunction = name
			definition.functionName = name
		}
		if match := patterns["searchable_params"].FindStringSubmatch(block); len(match) == 2 {
			definition.searchableParams = strings.TrimSpace(match[1])
		}
		if kind == "function" {
			for _, line := range strings.Split(block, "\n") {
				trimmed := strings.TrimSpace(line)
				if !strings.HasPrefix(trimmed, "(") || strings.HasPrefix(strings.ToLower(trimmed), "(searchable") {
					continue
				}
				definition.parameters = readRCLParenthesized(trimmed, 0)
				break
			}
		}
		if kind == "table" {
			if match := patterns["all_tables"].FindStringIndex(block); match != nil {
				open := strings.Index(block[match[1]:], "(")
				if open >= 0 {
					open += match[1]
					if body := readRCLParenthesized(block, open); body != "" {
						for _, line := range strings.Split(body, "\n") {
							columnName, replicateName, dataType := parseRCLColumn(line)
							if columnName != "" {
								definition.columns = append(definition.columns, reverseReplicationColumn{name: columnName, replicateName: replicateName, dataType: dataType})
							}
						}
					}
				}
			}
		}
		return definition
	}
	blocks := splitRCLStatements(script)
	for _, rawBlock := range blocks {
		block := stripRCLComments(rawBlock)
		if strings.TrimSpace(block) == "" {
			continue
		}
		if match := patterns["process"].FindStringSubmatch(block); len(match) == 2 {
			currentProcess = ensureProcess(cleanName(match[1]))
			currentPublication = schema.Object{}
			continue
		}
		if currentProcess.ID == "" {
			currentProcess = ensureProcess("ReplicationProcess")
		}
		primaryEndpoint := matchValue("primary_at", block)
		primaryConnection := schema.Object{}
		if primaryEndpoint != "" {
			primaryConnection = connectionAt(currentProcess, primaryEndpoint, "source")
		}
		if match := patterns["database_def"].FindStringSubmatch(block); len(match) == 2 {
			definitionName := cleanName(match[1])
			currentPublication = ensurePublication(currentProcess, definitionName, "Database", primaryConnection)
			continue
		}
		functionDefinitionMatch := patterns["applied_function_def"].FindStringSubmatch(block)
		if len(functionDefinitionMatch) != 2 {
			functionDefinitionMatch = patterns["function_def"].FindStringSubmatch(block)
		}
		if len(functionDefinitionMatch) == 2 {
			definitionName := cleanName(functionDefinitionMatch[1])
			definitions[processKey(currentProcess, definitionName)] = parseDefinition(block, "function", definitionName)
			continue
		}
		if match := patterns["replication_def"].FindStringSubmatch(block); len(match) == 2 {
			definitionName := cleanName(match[1])
			definitions[processKey(currentProcess, definitionName)] = parseDefinition(block, "table", definitionName)
			continue
		}
		if match := patterns["publication"].FindStringSubmatch(block); len(match) == 2 {
			publicationName := cleanName(match[1])
			currentPublication = ensurePublication(currentProcess, publicationName, "Publication", primaryConnection)
			continue
		}
		if match := patterns["article"].FindStringSubmatch(block); len(match) == 2 {
			articleName := cleanName(match[1])
			publicationName := matchValue("for_publication", block)
			if publicationName == "" {
				if currentPublication.ID != "" {
					publicationName = currentPublication.Code()
				} else {
					publicationName = "Reverse Publication"
				}
			}
			publication := publications[processKey(currentProcess, publicationName)]
			if publication.ID == "" {
				publication = ensurePublication(currentProcess, publicationName, "Publication", primaryConnection)
			}
			definitionName := matchValue("replication_name", block)
			definition := definitions[processKey(currentProcess, definitionName)]
			if definition.kind == "function" {
				procedure := newObject("Procedure", "Procedures", publication.ID, articleName)
				procedure.Attributes["FunctionReplicationDefinitionName"] = definition.name
				procedure.Attributes["PrimaryFunctionName"] = definition.primaryFunction
				procedure.Attributes["ReplicateFunctionName"] = definition.functionName
				procedure.Attributes["Parameters"] = definition.parameters
				procedure.Attributes["SearchableParameters"] = definition.searchableParams
				if where := rclWhereClause(block); where != "" {
					procedure.Attributes["WhereClause"] = where
				}
				procedure.References["Publication"] = []schema.ObjectReference{{Class: publication.Class, ID: publication.ID}}
				appendObject(procedure)
			} else {
				article := newObject("Article", "Articles", publication.ID, articleName)
				article.Attributes["ReplicationDefinitionName"] = definitionName
				article.Attributes["PrimaryTableName"] = definition.primaryTable
				article.Attributes["RemoteTableName"] = definition.replicateTable
				article.Attributes["PrimaryKey"] = definition.primaryKey
				article.Attributes["SearchableColumns"] = definition.searchable
				article.Attributes["ColumnReplication"] = definition.columnMode
				if article.Attributes["ColumnReplication"] == "" {
					article.Attributes["ColumnReplication"] = "all columns"
				}
				if where := rclWhereClause(block); where != "" {
					article.Attributes["WhereClause"] = where
				}
				article.References["Publication"] = []schema.ObjectReference{{Class: publication.Class, ID: publication.ID}}
				article = appendObject(article)
				for _, definitionColumn := range definition.columns {
					column := newObject("ArticleColumn", "ArticleColumns", article.ID, definitionColumn.name)
					column.Attributes["ReplicationColumnName"] = definitionColumn.name
					column.Attributes["SourceColumnCode"] = definitionColumn.name
					if definitionColumn.replicateName != "" {
						column.Attributes["ReplicationColumnName"] = definitionColumn.replicateName
					}
					column.Attributes["DataType"] = definitionColumn.dataType
					column.References["Article"] = []schema.ObjectReference{{Class: article.Class, ID: article.ID}}
					appendObject(column)
				}
			}
			usedDefinitions[processKey(currentProcess, definitionName)] = true
			continue
		}
		if match := patterns["subscription"].FindStringSubmatch(block); len(match) == 2 {
			subscriptionName := cleanName(match[1])
			publicationName := matchValue("for_database", block)
			publicationKind := "Database"
			if publicationName == "" {
				publicationName = matchValue("for_publication", block)
				publicationKind = "Publication"
			}
			if publicationName == "" && currentPublication.ID != "" {
				publicationName = currentPublication.Code()
				publicationKind = currentPublication.Attributes["PublicationType"]
			}
			publication := publications[processKey(currentProcess, publicationName)]
			if publication.ID == "" && publicationName != "" {
				publication = ensurePublication(currentProcess, publicationName, publicationKind, primaryConnection)
			}
			subscription := newObject("Subscription", "Subscriptions", currentProcess.ID, subscriptionName)
			if publication.ID != "" {
				subscription.References["Publication"] = []schema.ObjectReference{{Class: publication.Class, ID: publication.ID}}
			}
			replicateEndpoint := matchValue("replicate_at", block)
			if connection := connectionAt(currentProcess, replicateEndpoint, "target"); connection.ID != "" {
				subscription.References["DataConnection"] = []schema.ObjectReference{{Class: connection.Class, ID: connection.ID}}
			}
			if strings.Contains(strings.ToLower(block), "without materialization") {
				subscription.Attributes["Materialize"] = "0"
			} else if strings.Contains(strings.ToLower(block), "with materialization") {
				subscription.Attributes["Materialize"] = "1"
			}
			appendObject(subscription)
		}
	}
	for _, definition := range definitions {
		if usedDefinitions[processKey(currentProcess, definition.name)] || definition.kind != "table" {
			continue
		}
		publication := currentPublication
		if publication.ID == "" || publication.Attributes["PublicationType"] != "Publication" {
			publication = ensurePublication(currentProcess, "Reverse Publication", "Publication", schema.Object{})
		}
		article := newObject("Article", "Articles", publication.ID, definition.name)
		article.Attributes["ReplicationDefinitionName"] = definition.name
		article.Attributes["PrimaryTableName"] = definition.primaryTable
		article.Attributes["RemoteTableName"] = definition.replicateTable
		article.Attributes["PrimaryKey"] = definition.primaryKey
		article.Attributes["SearchableColumns"] = definition.searchable
		article.Attributes["ColumnReplication"] = definition.columnMode
		if article.Attributes["ColumnReplication"] == "" {
			article.Attributes["ColumnReplication"] = "all columns"
		}
		article.References["Publication"] = []schema.ObjectReference{{Class: publication.Class, ID: publication.ID}}
		article = appendObject(article)
		for _, definitionColumn := range definition.columns {
			column := newObject("ArticleColumn", "ArticleColumns", article.ID, definitionColumn.name)
			column.Attributes["ReplicationColumnName"] = definitionColumn.name
			column.Attributes["DataType"] = definitionColumn.dataType
			column.References["Article"] = []schema.ObjectReference{{Class: article.Class, ID: article.ID}}
			appendObject(column)
		}
	}
	if len(processes) == 0 {
		return schema.Model{}, fmt.Errorf("脚本中未找到 Replication Server 对象")
	}
	model.Normalize()
	return model, model.CheckShape()
}

func reverseObjectKey(class, parent, code string) string {
	return class + "\x00" + parent + "\x00" + strings.ToLower(code)
}

func splitRCLStatements(script string) []string {
	statements := make([]string, 0)
	var current strings.Builder
	flush := func() {
		if strings.TrimSpace(current.String()) != "" {
			statements = append(statements, current.String())
		}
		current.Reset()
	}
	for _, line := range strings.Split(script, "\n") {
		if strings.EqualFold(strings.TrimSpace(strings.TrimSuffix(line, ";")), "go") {
			flush()
			continue
		}
		current.WriteString(line)
		current.WriteByte('\n')
	}
	flush()
	return statements
}

func stripRCLComments(block string) string {
	lines := strings.Split(block, "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "--") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}

func parseRCLName(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, `"`) {
		if end := strings.Index(value[1:], `"`); end >= 0 {
			return value[1 : end+1]
		}
	}
	if !strings.HasPrefix(value, "'") {
		return strings.Trim(value, "`[]\"'")
	}
	var result strings.Builder
	for index := 1; index < len(value); index++ {
		if value[index] != '\'' {
			result.WriteByte(value[index])
			continue
		}
		if index+1 < len(value) && value[index+1] == '\'' {
			result.WriteByte('\'')
			index++
			continue
		}
		break
	}
	return result.String()
}

func readRCLParenthesized(text string, start int) string {
	if start < 0 || start >= len(text) || text[start] != '(' {
		return ""
	}
	depth := 0
	var quote byte
	for index := start; index < len(text); index++ {
		character := text[index]
		if quote != 0 {
			if character == quote {
				if index+1 < len(text) && text[index+1] == quote {
					index++
					continue
				}
				quote = 0
			}
			continue
		}
		if character == '\'' || character == '"' || character == '`' {
			quote = character
			continue
		}
		if character == '(' {
			depth++
		} else if character == ')' {
			depth--
			if depth == 0 {
				return text[start+1 : index]
			}
		}
	}
	return ""
}

func parseRCLColumn(line string) (string, string, string) {
	line = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(line), ","))
	if line == "" || strings.HasPrefix(line, "--") {
		return "", "", ""
	}
	name := ""
	replicateName := ""
	remainder := ""
	name, remainder = takeRCLName(line)
	if name == "" {
		return "", "", ""
	}
	if strings.HasPrefix(strings.ToLower(remainder), "as ") {
		replicateName, remainder = takeRCLName(strings.TrimSpace(remainder[len("as "):]))
	}
	remainder = strings.TrimSpace(remainder)
	if strings.HasSuffix(strings.ToLower(remainder), " quoted") {
		remainder = strings.TrimSpace(remainder[:len(remainder)-len(" quoted")])
	} else if strings.EqualFold(remainder, "quoted") {
		remainder = ""
	}
	return name, replicateName, remainder
}

func takeRCLName(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", ""
	}
	if value[0] == '\'' || value[0] == '"' {
		quote := value[0]
		for index := 1; index < len(value); index++ {
			if value[index] != quote {
				continue
			}
			if quote == '\'' && index+1 < len(value) && value[index+1] == quote {
				index++
				continue
			}
			return parseRCLName(value), strings.TrimSpace(value[index+1:])
		}
		return "", ""
	}
	fields := strings.Fields(value)
	if len(fields) == 0 {
		return "", ""
	}
	return strings.Trim(fields[0], "`[]\"'"), strings.TrimSpace(strings.TrimPrefix(value, fields[0]))
}

func rclWhereClause(block string) string {
	for _, line := range strings.Split(block, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(trimmed), "where ") {
			return strings.TrimSpace(trimmed[len("where "):])
		}
	}
	return ""
}
