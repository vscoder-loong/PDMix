// Package javamodel exchanges Java declarations and Eclipse projects with OOMs.
package javamodel

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

//go:embed SchemaStudioJava.java
var parser []byte

type declaration struct {
	kind   string
	values []string
}

func parse(dir, jdk string) ([]declaration, error) {
	var input strings.Builder
	var count int
	var size int64
	err := filepath.WalkDir(dir, func(path string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if item.IsDir() {
			if path != dir && strings.HasPrefix(item.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if !item.Type().IsRegular() || !strings.HasSuffix(item.Name(), ".java") {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		count++
		size += info.Size()
		if count > 4000 || size > 32<<20 {
			return fmt.Errorf("Java 源码超过 4000 个文件或 32 MB，请选择更小的源码目录")
		}
		input.WriteString(base64.StdEncoding.EncodeToString([]byte(path)))
		input.WriteByte('\n')
		return nil
	})
	if err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("所选目录没有 Java 源码")
	}
	java := "java"
	if jdk != "" {
		java = filepath.Join(jdk, "bin", "java")
	} else if home := os.Getenv("JAVA_17_HOME"); home != "" {
		java = filepath.Join(home, "bin", "java")
	} else if home := os.Getenv("JAVA_HOME"); home != "" {
		java = filepath.Join(home, "bin", "java")
	}
	temp, err := os.MkdirTemp("", "schema-studio-java-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	helper := filepath.Join(temp, "SchemaStudioJava.java")
	if err := os.WriteFile(helper, parser, 0600); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, java, "--source", "17", helper)
	cmd.Dir = temp
	cmd.Stdin = strings.NewReader(input.String())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动 Java 解析需要 JDK 17 或更高版本：%w", err)
	}
	rows, err := readDeclarations(pipe)
	if err != nil {
		cancel()
		_ = cmd.Wait()
		return nil, err
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("Java 源码解析超时")
		}
		return nil, fmt.Errorf("JDK 解析失败：%s", strings.TrimSpace(stderr.String()))
	}
	return rows, nil
}

func readDeclarations(reader io.Reader) ([]declaration, error) {
	lengths := map[string]int{"type": 11, "field": 5, "method": 7, "parameter": 4, "warning": 1, "error": 1}
	var result []declaration
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	total := 0
	for scanner.Scan() {
		total += len(scanner.Bytes()) + 1
		if total > 64<<20 {
			return nil, fmt.Errorf("Java 解析结果超过 64 MB")
		}
		parts := strings.Split(scanner.Text(), "\t")
		if expected := lengths[parts[0]]; expected == 0 || len(parts) != expected+1 {
			return nil, fmt.Errorf("JDK 返回了无效的声明记录")
		}
		for i := 1; i < len(parts); i++ {
			raw, err := base64.StdEncoding.DecodeString(parts[i])
			if err != nil {
				return nil, err
			}
			parts[i] = string(raw)
		}
		if parts[0] == "error" {
			return nil, fmt.Errorf("Java 语法错误：%s", parts[1])
		}
		result = append(result, declaration{parts[0], parts[1:]})
	}
	return result, scanner.Err()
}
