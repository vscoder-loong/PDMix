package jdbc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

type CubeDataOptions struct {
	Header        bool   `json:"header"`
	Separator     string `json:"separator"`
	Delimiter     string `json:"delimiter"`
	Encoding      string `json:"encoding"`
	CharacterCase string `json:"characterCase"`
	NoAccent      bool   `json:"noAccent"`
}

func (options CubeDataOptions) normalized() (CubeDataOptions, error) {
	separator, err := singleRune(options.Separator, ",", "字段分隔符")
	if err != nil {
		return options, err
	}
	delimiter, err := singleRune(options.Delimiter, `"`, "文本限定符")
	if err != nil {
		return options, err
	}
	if separator == delimiter || (unicode.IsControl(separator) && separator != '\t') || unicode.IsControl(delimiter) {
		return options, fmt.Errorf("字段分隔符与文本限定符必须是不同的有效字符")
	}
	options.Separator, options.Delimiter = string(separator), string(delimiter)
	options.Encoding = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(options.Encoding), "_", "-"))
	if options.Encoding == "" {
		options.Encoding = "UTF-8"
	}
	if options.Encoding != "UTF-8" && options.Encoding != "UTF-16LE" {
		return options, fmt.Errorf("数据文件编码只支持 UTF-8 或 UTF-16LE")
	}
	options.CharacterCase = strings.ToLower(strings.TrimSpace(options.CharacterCase))
	switch options.CharacterCase {
	case "", "preserve", "upper", "lower":
	default:
		return options, fmt.Errorf("字符大小写选项无效")
	}
	return options, nil
}

// ExportCubeData runs a cube extraction query and returns its delimited data.
func ExportCubeData(connection Connection, query string, options CubeDataOptions) ([]byte, error) {
	if strings.TrimSpace(query) == "" {
		return nil, fmt.Errorf("立方体数据查询不能为空")
	}
	options, err := options.normalized()
	if err != nil {
		return nil, err
	}
	records, err := run(connection, "export", query, options.CharacterCase, fmt.Sprint(options.NoAccent))
	if err != nil {
		return nil, err
	}
	return formatCubeData(records, options)
}

// ExportCubeFile writes one result using the requested fact/source filename.
// A repeated export receives a numeric suffix if a file already exists.
func ExportCubeFile(connection Connection, query, directory, name, extension string, options CubeDataOptions) (string, error) {
	extension = strings.ToLower(strings.TrimPrefix(extension, "."))
	if extension != "csv" && extension != "txt" {
		return "", fmt.Errorf("数据文件扩展名需要为 CSV 或 TXT")
	}
	info, err := os.Stat(directory)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("请选择有效的 Cube 数据输出文件夹")
	}
	name = strings.Trim(strings.Map(func(character rune) rune {
		if strings.ContainsRune("/:\\", character) || unicode.IsControl(character) {
			return '_'
		}
		return character
	}, name), ". ")
	if name == "" {
		name = "Cube"
	}
	data, err := ExportCubeData(connection, query, options)
	if err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, ".schemastudio-cube-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return "", err
	}
	stem := name
	for n := 2; ; n++ {
		path := filepath.Join(directory, stem+"."+extension)
		err := os.Link(file.Name(), path)
		if errors.Is(err, os.ErrExist) {
			stem = fmt.Sprintf("%s_%d", name, n)
			continue
		}
		if err != nil {
			// Some filesystems, including FAT/exFAT, have no hard-link support.
			// A separate exclusive create still protects earlier exports.
			target, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if errors.Is(openErr, os.ErrExist) {
				stem = fmt.Sprintf("%s_%d", name, n)
				continue
			}
			if openErr != nil {
				return "", openErr
			}
			_, writeErr := target.Write(data)
			if err := errors.Join(writeErr, target.Close()); err != nil {
				return "", errors.Join(err, os.Remove(path))
			}
		}
		return path, nil
	}
}

func formatCubeData(records []record, options CubeDataOptions) ([]byte, error) {
	var output strings.Builder
	options, err := options.normalized()
	if err != nil {
		return nil, err
	}
	separator, _ := utf8.DecodeRuneInString(options.Separator)
	delimiter, _ := utf8.DecodeRuneInString(options.Delimiter)
	wroteHeader := false
	headerWidth := 0
	for _, row := range records {
		switch row.kind {
		case "headers":
			headerWidth = len(row.fields)
			if options.Header {
				used := make(map[string]bool)
				for i, label := range row.fields {
					base := label
					for n := 2; used[strings.ToLower(label)]; n++ {
						label = fmt.Sprintf("%s_%d", base, n)
					}
					used[strings.ToLower(label)] = true
					row.fields[i] = label
				}
				writeDelimitedRecord(&output, row.fields, separator, delimiter)
			}
			wroteHeader = true
		case "row":
			if !wroteHeader || len(row.fields) != headerWidth {
				return nil, fmt.Errorf("数据库返回的立方体数据字段数量不一致")
			}
			for index := range row.fields {
				if row.nulls[index] {
					row.fields[index] = ""
				}
			}
			writeDelimitedRecord(&output, row.fields, separator, delimiter)
		}
	}
	if !wroteHeader {
		return nil, fmt.Errorf("数据库没有返回立方体数据字段")
	}
	data := []byte(output.String())
	if options.Encoding == "UTF-16LE" {
		words := utf16.Encode([]rune(string(data)))
		encoded := make([]byte, 2+2*len(words))
		encoded[0], encoded[1] = 0xff, 0xfe
		for index, word := range words {
			binary.LittleEndian.PutUint16(encoded[2+index*2:], word)
		}
		return encoded, nil
	}
	if !utf8.Valid(data) {
		return nil, fmt.Errorf("查询结果包含无效的 UTF-8 数据")
	}
	return data, nil
}

func singleRune(value, fallback, label string) (rune, error) {
	if value == "" {
		value = fallback
	}
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) != 1 {
		return 0, fmt.Errorf("%s必须是一个字符", label)
	}
	for _, character := range value {
		return character, nil
	}
	return 0, fmt.Errorf("%s不能为空", label)
}

func writeDelimitedRecord(output *strings.Builder, fields []string, separator, delimiter rune) {
	for index, field := range fields {
		if index > 0 {
			output.WriteRune(separator)
		}
		if strings.ContainsRune(field, separator) || strings.ContainsRune(field, delimiter) ||
			strings.ContainsAny(field, "\r\n") {
			output.WriteRune(delimiter)
			for _, character := range field {
				output.WriteRune(character)
				if character == delimiter {
					output.WriteRune(delimiter)
				}
			}
			output.WriteRune(delimiter)
		} else {
			output.WriteString(field)
		}
	}
	output.WriteByte('\n')
}
