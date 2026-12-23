package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/user"
	"slices"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/bpel"
	"github.com/vscoder-loong/PDMix/internal/bpmn"
	"github.com/vscoder-loong/PDMix/internal/dmm"
	"github.com/vscoder-loong/PDMix/internal/erwin"
	"github.com/vscoder-loong/PDMix/internal/javamodel"
	"github.com/vscoder-loong/PDMix/internal/modelio"
	"github.com/vscoder-loong/PDMix/internal/pdm"
	"github.com/vscoder-loong/PDMix/internal/repository"
	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/simul8"
	"github.com/vscoder-loong/PDMix/internal/sqlmodel"
	"github.com/vscoder-loong/PDMix/internal/uml"
	"github.com/vscoder-loong/PDMix/internal/wordrqm"
	"github.com/vscoder-loong/PDMix/internal/workitems"
	"github.com/vscoder-loong/PDMix/internal/xmlmodel"
)

const usage = `PDMix 辅助工具 pdmixctl

用法：pdmixctl <命令> [参数]

  demo                                输出示例模型
  inspect FILE [DIALECT]               读取模型并输出 JSON，可指定 SQL 脚本的源方言
  ddl FILE [DIALECT]                   生成数据库 DDL
  pdm FILE                             导出 PowerDesigner XML
  generate FILE cdm|ldm|pdm|dmm [DIALECT]
  compare CURRENT SOURCE
  migration BEFORE AFTER               生成 SQLite 迁移脚本
  dmm-sql DMM [OUT.sql]
  dmm-reverse SCRIPT [NAME]
  dmm-validate DMM
  xml FILE [xsd|dtd|xdr]
  bpmn FILE | bpel FILE | xmi FILE | xs8 FILE
  word FILE [headings|tables]
  rules FILE
  erwin FILE [cdm|ldm|pdm|all]
  erwin-batch DESTINATION FILE_OR_DIR...
  eclipse MODEL NEW_DIR
  java SOURCE_DIR [OOM] | java-sync SOURCE_DIR [OOM]
  repository --help
  ado --help`

func wantsHelp(args []string) bool {
	return len(args) == 1 && slices.Contains([]string{"help", "-h", "--help"}, args[0])
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 || wantsHelp(args) {
		_, err := fmt.Println(usage)
		return err
	}
	if args[0] == "ado" {
		return workItemCommand(args[1:])
	}
	if len(args) >= 2 && args[0] == "dmm-sql" {
		model, err := modelio.Open(args[1])
		if err != nil {
			return err
		}
		text, err := dmm.GenerateReplicationScript(model, dmm.ReplicationScriptOptions{MaterializeSubscriptions: true, IncludeComments: true})
		if err != nil {
			return err
		}
		if len(args) >= 3 {
			return os.WriteFile(args[2], []byte(text), 0600)
		}
		_, err = fmt.Print(text)
		return err
	}
	if len(args) >= 2 && args[0] == "dmm-reverse" {
		data, err := os.ReadFile(args[1])
		if err != nil {
			return err
		}
		name := "Reverse DMM"
		if len(args) >= 3 {
			name = args[2]
		}
		model, err := dmm.ReverseReplicationServer(string(data), name)
		if err != nil {
			return err
		}
		return writeJSON(model)
	}
	if len(args) == 2 && args[0] == "dmm-validate" {
		model, err := modelio.Open(args[1])
		if err != nil {
			return err
		}
		return writeJSON(dmm.ValidateReplicationModel(model))
	}
	if (len(args) == 2 || len(args) == 3) && args[0] == "erwin" {
		models, err := erwin.Open(args[1], erwin.Options{Kinds: args[2:]})
		if err != nil {
			return err
		}
		if len(models) == 1 {
			return writeJSON(models[0])
		}
		return writeJSON(models)
	}
	if len(args) >= 3 && args[0] == "erwin-batch" {
		names, warnings, err := erwin.Batch(args[2:], args[1], erwin.Options{Kinds: []string{"all"}})
		for _, warning := range warnings {
			fmt.Fprintln(os.Stderr, warning)
		}
		if err != nil {
			return err
		}
		return writeJSON(names)
	}
	if len(args) == 3 && args[0] == "eclipse" {
		model, err := modelio.Open(args[1])
		if err != nil {
			return err
		}
		warnings, err := javamodel.Generate(model, args[2])
		for _, warning := range warnings {
			fmt.Fprintln(os.Stderr, warning)
		}
		return err
	}
	if (len(args) == 2 || len(args) == 3) && args[0] == "java" {
		var current *schema.Model
		if len(args) == 3 {
			model, err := modelio.Open(args[2])
			if err != nil {
				return err
			}
			current = &model
		}
		model, err := javamodel.Reverse(args[1], "", current)
		if err != nil {
			return err
		}
		return writeJSON(model)
	}
	if (len(args) == 2 || len(args) == 3) && args[0] == "java-sync" {
		var current *schema.Model
		if len(args) == 3 {
			model, err := modelio.Open(args[2])
			if err != nil {
				return err
			}
			current = &model
		}
		model, err := javamodel.Sync(args[1], "", current)
		if err != nil {
			return err
		}
		return writeJSON(model)
	}
	if len(args) > 0 && args[0] == "repository" {
		return repositoryCommand(args[1:])
	}
	if len(args) == 2 && args[0] == "rules" {
		rules, err := pdm.OpenAnalysisRules(args[1])
		if err != nil {
			return err
		}
		return writeJSON(rules)
	}
	if (len(args) == 3 || len(args) == 4) && args[0] == "generate" {
		source, err := modelio.Open(args[1])
		if err != nil {
			return err
		}
		options := schema.GenerationOptions{Kind: args[2]}
		if len(args) == 4 {
			options.Dialect = args[3]
		}
		target, err := schema.GenerateDataModel(source, options)
		if err != nil {
			return err
		}
		return writeJSON(target)
	}
	if len(args) == 3 && (args[0] == "compare" || args[0] == "migration") {
		before, err := modelio.Open(args[1])
		if err != nil {
			return err
		}
		after, err := modelio.Open(args[2])
		if err != nil {
			return err
		}
		if args[0] == "compare" {
			diff, err := schema.CompareModels(before, after)
			if err != nil {
				return err
			}
			return writeJSON(diff)
		}
		plan, err := sqlmodel.PlanSQLite(before, after)
		if err != nil {
			return err
		}
		_, err = fmt.Print(plan.Script)
		return err
	}
	if args[0] == "demo" && len(args) == 1 {
		return writeJSON(schema.Demo())
	}
	if len(args) < 2 || !slices.Contains([]string{"inspect", "ddl", "pdm", "bpmn", "bpel", "word", "xml", "xmi", "xs8"}, args[0]) {
		return fmt.Errorf("%s", usage)
	}
	if args[0] == "inspect" {
		var m schema.Model
		var err error
		switch len(args) {
		case 2:
			m, err = modelio.Open(args[1])
		case 3:
			m, err = sqlmodel.FromSQLWithDialect(args[1], args[2])
		default:
			return fmt.Errorf("%s", usage)
		}
		if err != nil {
			return err
		}
		return writeJSON(m)
	}
	m, err := modelio.Open(args[1])
	if err != nil {
		return err
	}
	if args[0] == "xmi" || args[0] == "xs8" || args[0] == "bpel" {
		if len(args) != 2 {
			return fmt.Errorf("%s", usage)
		}
		var value string
		var warnings []string
		if args[0] == "xmi" {
			value, warnings, err = uml.Write(m)
		} else if args[0] == "xs8" {
			value, warnings, err = simul8.Write(m, "")
		} else {
			value, err = bpel.Write(m)
		}
		if err == nil {
			for _, warning := range warnings {
				fmt.Fprintln(os.Stderr, warning)
			}
			_, err = fmt.Print(value)
		}
		return err
	}
	if args[0] == "xml" {
		format := ""
		if len(args) > 3 {
			return fmt.Errorf("%s", usage)
		}
		if len(args) == 3 {
			format = args[2]
		}
		text, err := xmlmodel.Write(m, format)
		if err == nil {
			_, err = fmt.Print(text)
		}
		return err
	}
	if args[0] == "bpmn" {
		text, err := bpmn.Write(m)
		if err == nil {
			_, err = fmt.Print(text)
		}
		return err
	}
	if args[0] == "word" {
		mode := "headings"
		if len(args) == 3 {
			mode = args[2]
		}
		data, err := wordrqm.Write(m, mode)
		if err == nil {
			_, err = os.Stdout.Write(data)
		}
		return err
	}
	if args[0] == "pdm" {
		var text string
		if m.Graph == nil {
			text, err = pdm.Write(m)
		} else {
			text, err = pdm.WriteGraph(m)
		}
		if err == nil {
			_, err = fmt.Print(text)
		}
		return err
	}
	dialect := ""
	if len(args) > 2 {
		dialect = args[2]
	}
	sql, err := sqlmodel.DDL(m, dialect)
	if err == nil {
		_, err = fmt.Print(sql)
	}
	return err
}

func workItemCommand(args []string) error {
	const usage = `用法：
  pdmixctl ado import [--mapping MAPPING] PROJECT_URL ID[,ID] [RQM]
  pdmixctl ado update [--mapping MAPPING] PROJECT_URL RQM REQUIREMENT_ID
  pdmixctl ado create [--mapping MAPPING] PROJECT_URL RQM REQUIREMENT_ID WORK_ITEM_TYPE

MAPPING 每行填写 RQM属性=Azure字段引用名。令牌从 SS_ADO_TOKEN 读取，API 版本可通过 SS_ADO_API_VERSION 设置。`
	if wantsHelp(args) {
		_, err := fmt.Println(usage)
		return err
	}
	if len(args) == 0 {
		return fmt.Errorf("%s", usage)
	}
	action := args[0]
	if action != "import" && action != "update" && action != "create" {
		return fmt.Errorf("%s", usage)
	}
	flags := flag.NewFlagSet("ado "+action, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	mappingText := flags.String("mapping", "", "RQM 属性到 Azure DevOps 字段映射，每行一项")
	if err := flags.Parse(args[1:]); err != nil {
		return fmt.Errorf("%s", usage)
	}
	positional := flags.Args()
	mapping, err := workitems.ParseMapping(*mappingText)
	if err != nil {
		return err
	}
	if len(positional) < 2 {
		return fmt.Errorf("%s", usage)
	}
	conn := workitems.Connection{Endpoint: positional[0], Token: os.Getenv("SS_ADO_TOKEN"), Version: os.Getenv("SS_ADO_API_VERSION")}
	ctx := context.Background()
	switch action {
	case "import":
		if len(positional) != 2 && len(positional) != 3 {
			return fmt.Errorf("%s", usage)
		}
		ids, err := workitems.ParseIDs(positional[1])
		if err != nil {
			return err
		}
		var current *schema.Model
		if len(positional) == 3 {
			m, err := modelio.Open(positional[2])
			if err != nil {
				return err
			}
			current = &m
		}
		m, err := workitems.ImportWithMapping(ctx, conn, ids, current, mapping)
		if err != nil {
			return err
		}
		return writeJSON(m)
	case "update":
		if len(positional) != 3 {
			return fmt.Errorf("%s", usage)
		}
		current, err := modelio.Open(positional[1])
		if err != nil {
			return err
		}
		m, err := workitems.PushWithMapping(ctx, conn, current, positional[2], mapping)
		if err != nil {
			return err
		}
		return writeJSON(m)
	case "create":
		if len(positional) != 4 {
			return fmt.Errorf("%s", usage)
		}
		current, err := modelio.Open(positional[1])
		if err != nil {
			return err
		}
		m, err := workitems.Create(ctx, conn, current, positional[2], positional[3], mapping)
		if err != nil {
			return err
		}
		return writeJSON(m)
	default:
		return fmt.Errorf("%s", usage)
	}
}

func repositoryCommand(args []string) error {
	const usage = `用法：
  pdmixctl repository init DIR
  pdmixctl repository user DIR NAME Read|Submit|Write|Full
  pdmixctl repository serve DIR [-listen ADDRESS] [-cert FILE -key FILE]

user 子命令从标准输入读取密码。`
	if wantsHelp(args) {
		_, err := fmt.Println(usage)
		return err
	}
	if len(args) == 2 && args[0] == "init" {
		person, err := user.Current()
		if err != nil {
			return err
		}
		if err := os.MkdirAll(args[1], 0700); err != nil {
			return err
		}
		_, err = repository.Run(repository.Action{Operation: "init", Path: args[1]}, nil, person.Username)
		return err
	}
	if len(args) == 4 && args[0] == "user" {
		password, err := io.ReadAll(io.LimitReader(os.Stdin, 4098))
		if err != nil {
			return err
		}
		return repository.SetUser(args[1], args[2], strings.TrimSuffix(strings.TrimSuffix(string(password), "\n"), "\r"), repository.Role(args[3]))
	}
	if len(args) >= 2 && args[0] == "serve" {
		flags := flag.NewFlagSet("repository serve", flag.ContinueOnError)
		address := flags.String("listen", "127.0.0.1:8764", "监听地址")
		certificate := flags.String("cert", "", "TLS 证书文件")
		key := flags.String("key", "", "TLS 私钥文件")
		if err := flags.Parse(args[2:]); err != nil {
			return err
		}
		if flags.NArg() != 0 {
			return fmt.Errorf("未知的仓库参数 %q", flags.Arg(0))
		}
		return repository.Listen(args[1], *address, *certificate, *key)
	}
	return fmt.Errorf("%s", usage)
}

func writeJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
