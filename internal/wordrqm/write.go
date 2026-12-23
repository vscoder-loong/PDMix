package wordrqm

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const relationshipsNS = "http://schemas.openxmlformats.org/package/2006/relationships"
const officeRelationships = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
const contentTypes = `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/><Override PartName="/word/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.styles+xml"/></Types>`

func bookmark(o schema.Object) string {
	key := o.Attributes["WordBookmark"]
	if strings.HasPrefix(key, "SSREQ_") && len(key) <= 40 {
		return key
	}
	source := o.Attributes["ObjectID"]
	if source == "" {
		source = o.ID
	}
	hash := sha256.Sum256([]byte(source))
	return "SSREQ_" + hex.EncodeToString(hash[:15])
}

func Write(model schema.Model, mode string) ([]byte, error) {
	if model.Graph == nil || model.Graph.Kind != "rqm" {
		return nil, fmt.Errorf("请选择需求模型")
	}
	if err := model.CheckShape(); err != nil {
		return nil, err
	}
	if mode == "" {
		mode = "headings"
	}
	if mode != "headings" && mode != "tables" {
		return nil, fmt.Errorf("选择按标题或表格导出需求")
	}
	objects := map[string][]schema.Object{}
	for _, o := range model.Graph.Objects {
		if o.Class == "Requirement" || o.Class == "Package" {
			objects[o.ParentID] = append(objects[o.ParentID], o)
		}
	}
	var main bytes.Buffer
	main.WriteString(`<w:document xmlns:w="` + wordNS + `"><w:body>`)
	if mode == "tables" {
		main.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="0" w:type="auto"/></w:tblPr><w:tblGrid><w:gridCol w:w="1000"/><w:gridCol w:w="3000"/><w:gridCol w:w="4200"/><w:gridCol w:w="600"/></w:tblGrid>`)
		tableRow(&main, []string{"编号", "标题", "描述", "层级"}, 0, "")
	}
	count := 0
	seenBookmarks := map[string]bool{}
	var write func(string, int) error
	write = func(parent string, depth int) error {
		for _, o := range objects[parent] {
			if o.Class == "Package" {
				if err := write(o.ID, depth); err != nil {
					return err
				}
				continue
			}
			if depth > 9 {
				return fmt.Errorf("Word 支持 9 级需求标题，请减少 %s 的层级", o.Name())
			}
			count++
			key := bookmark(o)
			if seenBookmarks[key] {
				return fmt.Errorf("需求 %s 的 Word 书签重复", o.Name())
			}
			seenBookmarks[key] = true
			description, err := descriptionText(o.Attributes["Description"])
			if err != nil {
				return fmt.Errorf("需求 %s 的描述无法读取：%w", o.Name(), err)
			}
			if mode == "tables" {
				tableRow(&main, []string{o.Code(), o.Name(), description, fmt.Sprint(depth)}, count, key)
			} else {
				writeParagraph(&main, o.Name(), fmt.Sprintf("Heading%d", depth), count, key)
				for _, line := range strings.Split(description, "\n") {
					if line != "" {
						writeParagraph(&main, line, "", 0, "")
					}
				}
			}
			if err := write(o.ID, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := write(model.Graph.RootID, 1); err != nil {
		return nil, err
	}
	if count == 0 {
		return nil, fmt.Errorf("需求模型里没有可导出的需求")
	}
	if mode == "tables" {
		main.WriteString("</w:tbl>")
	}
	main.WriteString("</w:body></w:document>")

	var styles strings.Builder
	styles.WriteString(`<w:styles xmlns:w="` + wordNS + `">`)
	for i := 1; i <= 9; i++ {
		fmt.Fprintf(&styles, `<w:style w:type="paragraph" w:styleId="Heading%d"><w:name w:val="heading %d"/><w:pPr><w:keepNext/><w:outlineLvl w:val="%d"/></w:pPr><w:rPr><w:b/><w:sz w:val="%d"/></w:rPr></w:style>`, i, i, i-1, max(42-2*i, 22))
	}
	styles.WriteString("</w:styles>")
	return packageWord(main.String(), styles.String())
}

func descriptionText(value string) (string, error) {
	if !strings.HasPrefix(strings.TrimSpace(value), "{\\rtf") {
		return value, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "/usr/bin/textutil", "-convert", "txt", "-format", "rtf", "-stdin", "-stdout")
	command.Stdin = strings.NewReader(value)
	out, err := command.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func tableRow(w *bytes.Buffer, values []string, id int, key string) {
	w.WriteString("<w:tr>")
	for i, text := range values {
		w.WriteString("<w:tc>")
		if i == 1 && key != "" {
			writeParagraph(w, text, "", id, key)
		} else {
			writeParagraph(w, text, "", 0, "")
		}
		w.WriteString("</w:tc>")
	}
	w.WriteString("</w:tr>")
}

func writeParagraph(w *bytes.Buffer, text, style string, id int, key string) {
	w.WriteString("<w:p>")
	if style != "" {
		fmt.Fprintf(w, `<w:pPr><w:pStyle w:val="%s"/></w:pPr>`, style)
	}
	if key != "" {
		fmt.Fprintf(w, `<w:bookmarkStart w:id="%d" w:name="`, id)
		_ = xml.EscapeText(w, []byte(key))
		w.WriteString(`"/>`)
	}
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			w.WriteString("<w:r><w:br/></w:r>")
		}
		w.WriteString(`<w:r><w:t xml:space="preserve">`)
		_ = xml.EscapeText(w, []byte(line))
		w.WriteString("</w:t></w:r>")
	}
	if key != "" {
		fmt.Fprintf(w, `<w:bookmarkEnd w:id="%d"/>`, id)
	}
	w.WriteString("</w:p>")
}

func packageWord(document, styles string) ([]byte, error) {
	rels := func(name, role, target string) string {
		return `<Relationships xmlns="` + relationshipsNS + `"><Relationship Id="` + name + `" Type="` + officeRelationships + "/" + role + `" Target="` + target + `"/></Relationships>`
	}
	parts := []struct{ path, content string }{
		{"[Content_Types].xml", contentTypes},
		{"_rels/.rels", rels("rId1", "officeDocument", "word/document.xml")},
		{"word/document.xml", document},
		{"word/_rels/document.xml.rels", rels("rId1", "styles", "styles.xml")},
		{"word/styles.xml", styles},
	}
	var payload bytes.Buffer
	archive := zip.NewWriter(&payload)
	for _, part := range parts {
		w, err := archive.Create(part.path)
		if err != nil {
			return nil, err
		}
		if _, err := fmt.Fprint(w, xml.Header, part.content); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	return payload.Bytes(), nil
}
