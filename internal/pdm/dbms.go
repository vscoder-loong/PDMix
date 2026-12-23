package pdm

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

func OpenDBMS(path string) (*schema.DBMS, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	return ReadDBMS(data, filepath.Base(path))
}

func ReadDBMS(input []byte, name string) (*schema.DBMS, error) {
	data, err := powerXMLBytes(input)
	if err != nil {
		return nil, err
	}
	root, _, header, err := parseXML(data)
	if err != nil {
		return nil, err
	}
	main := root.first("object", "DBMS")
	if main == nil || root.tag.Local != "DBMS" || header["signature"] != "XDB_XML" {
		return nil, fmt.Errorf("请选择 XML 格式的 PowerDesigner XDB 定义")
	}
	dbms := &schema.DBMS{
		Name: main.value("Name"), Code: objectCode(main), Family: main.value("Family"),
		File: name, ObjectID: main.value("ObjectID"), Items: map[string]schema.DBMSItem{},
	}
	dbms.Dialect = dialect(dbms.Name)
	if strings.Contains(strings.ToLower(dbms.Name), "hana") {
		dbms.Dialect = "hana"
	}
	var visit func(*element, string)
	visit = func(parent *element, prefix string) {
		for _, child := range parent.collection("Categories") {
			name := child.value("Name")
			if name == "" {
				continue
			}
			path := prefix + name
			if child.tag.Local == "TargetCategory" {
				visit(child, path+"/")
				continue
			}
			var value string
			for _, field := range child.children {
				if field.tag.Space == "attribute" && (field.tag.Local == "Value" || strings.HasSuffix(field.tag.Local, ".Value")) {
					value = field.text
					break
				}
			}
			dbms.Items[path] = schema.DBMSItem{ID: child.attr("Id"), Value: value, Comment: child.value("Comment")}
		}
	}
	visit(main, "")
	if dbms.Code == "" || dbms.ObjectID == "" || len(dbms.Items) == 0 {
		return nil, fmt.Errorf("XDB 缺少标识或定义条目")
	}
	return dbms, nil
}
