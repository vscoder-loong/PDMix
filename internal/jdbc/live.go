package jdbc

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vscoder-loong/PDMix/internal/sqlmodel"
)

//go:embed SchemaStudioJDBC.java
var helper []byte

type Connection struct {
	Java     string   `json:"java"`
	Jars     []string `json:"jars"`
	URL      string   `json:"url"`
	User     string   `json:"user"`
	Password string   `json:"password"`
	Scope    string   `json:"scope"`
	Driver   string   `json:"driver"`
}

type record struct {
	kind   string
	fields []string
	nulls  map[int]bool
}

func run(c Connection, mode, sql string, options ...string) ([]record, error) {
	if !strings.HasPrefix(c.URL, "jdbc:") {
		return nil, fmt.Errorf("请输入 jdbc: 开头的数据库连接地址")
	}
	java := c.Java
	if java == "" {
		java = "java"
	}
	for _, jar := range c.Jars {
		if strings.ContainsRune(jar, filepath.ListSeparator) || !strings.EqualFold(filepath.Ext(jar), ".jar") {
			return nil, fmt.Errorf("请选择有效的 JDBC JAR 文件")
		}
		if info, err := os.Stat(jar); err != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("无法读取 JDBC JAR %q", filepath.Base(jar))
		}
	}
	dir, err := os.MkdirTemp("", "schemastudio-jdbc-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "SchemaStudioJDBC.java")
	if err := os.WriteFile(path, helper, 0600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	args := []string{"--source", "17"}
	if len(c.Jars) > 0 {
		args = append([]string{"-cp", strings.Join(c.Jars, string(filepath.ListSeparator))}, args...)
	}
	cmd := exec.CommandContext(ctx, java, append(args, path)...)
	var input strings.Builder
	for _, value := range append([]string{mode, c.URL, c.User, c.Password, c.Scope, c.Driver, sql}, options...) {
		input.WriteString(base64.StdEncoding.EncodeToString([]byte(value)))
		input.WriteByte('\n')
	}
	cmd.Stdin = strings.NewReader(input.String())
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 JDBC 需要可执行的 JDK 17 或更高版本：%w", err)
	}
	var records []record
	scanner := bufio.NewScanner(io.LimitReader(pipe, (64<<20)+1))
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	total := 0
	for scanner.Scan() {
		total += len(scanner.Bytes()) + 1
		if total >= 64<<20 {
			cancel()
			_ = cmd.Wait()
			return nil, fmt.Errorf("JDBC 结果超过 64 MB")
		}
		tokens := strings.Split(scanner.Text(), "\t")
		row := record{kind: tokens[0], fields: make([]string, len(tokens)-1)}
		for i, token := range tokens[1:] {
			if token == "-" {
				if row.nulls == nil {
					row.nulls = map[int]bool{}
				}
				row.nulls[i] = true
				continue
			}
			data, err := base64.StdEncoding.DecodeString(token)
			if err != nil {
				cancel()
				_ = cmd.Wait()
				return nil, fmt.Errorf("JDBC 返回了无效的结果")
			}
			row.fields[i] = string(data)
		}
		records = append(records, row)
	}
	if scanner.Err() != nil {
		cancel()
		_ = cmd.Wait()
		return nil, scanner.Err()
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("JDBC 操作超时")
		}
		return nil, fmt.Errorf("JDBC 助手执行失败，请检查所选 JDK 和驱动：%w", err)
	}
	for _, row := range records {
		if row.kind == "error" && len(row.fields) == 1 {
			return nil, fmt.Errorf("JDBC：%s", row.fields[0])
		}
	}
	return records, nil
}

func Query(c Connection, sql string) (sqlmodel.QueryResult, error) {
	out := sqlmodel.QueryResult{Headers: []string{}, Rows: [][]any{}}
	records, err := run(c, "query", sql)
	if err != nil {
		return out, err
	}
	for _, row := range records {
		switch row.kind {
		case "headers":
			out.Headers = row.fields
		case "row":
			values := make([]any, len(row.fields))
			for i, value := range row.fields {
				if !row.nulls[i] {
					values[i] = value
				}
			}
			out.Rows = append(out.Rows, values)
		case "truncated":
			out.Truncated = true
		}
	}
	return out, nil
}

func Execute(c Connection, sql string) (int64, error) {
	records, err := run(c, "execute", sql)
	if err != nil {
		return 0, err
	}
	if len(records) != 1 || records[0].kind != "affected" || len(records[0].fields) != 1 {
		return 0, fmt.Errorf("JDBC 未返回执行结果")
	}
	return strconv.ParseInt(records[0].fields[0], 10, 64)
}
