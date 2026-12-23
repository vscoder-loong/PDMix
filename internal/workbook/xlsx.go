package workbook

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	workbookType = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	officeRels   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	packageRels  = "http://schemas.openxmlformats.org/package/2006/relationships"
	contentTypes = "http://schemas.openxmlformats.org/package/2006/content-types"
	maxPart      = 32 << 20
	maxColumns   = 16384
	maxRows      = 1048576
	maxCells     = 300000
)

type Sheet struct {
	Name string     `json:"name"`
	Rows [][]string `json:"rows"`
}

type Workbook struct {
	Sheets []Sheet `json:"sheets"`
}

func Write(name string, header []string, rows [][]string) ([]byte, error) {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune("\\/?*[]:", r) || unicode.IsControl(r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(strings.TrimSpace(name), "'")
	if name == "" {
		name = "报告"
	}
	if runes := []rune(name); len(runes) > 31 {
		name = strings.TrimRight(string(runes[:31]), "'")
	}
	if len(header) == 0 || len(header) > maxColumns || len(rows) >= maxRows {
		return nil, fmt.Errorf("列表超出 Excel 行列限制")
	}

	var buf bytes.Buffer
	book := zip.NewWriter(&buf)
	part := func(filename, contents string) error {
		w, err := book.Create(filename)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, xml.Header+contents)
		return err
	}
	var title strings.Builder
	_ = xml.EscapeText(&title, []byte(name))
	files := [][2]string{
		{"[Content_Types].xml", `<Types xmlns="` + contentTypes + `"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/><Override PartName="/xl/worksheets/sheet1.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/><Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/></Types>`},
		{"_rels/.rels", `<Relationships xmlns="` + packageRels + `"><Relationship Id="rId1" Type="` + officeRels + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="` + workbookType + `" xmlns:r="` + officeRels + `"><bookViews><workbookView/></bookViews><sheets><sheet name="` + title.String() + `" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="` + packageRels + `"><Relationship Id="rId1" Type="` + officeRels + `/worksheet" Target="worksheets/sheet1.xml"/><Relationship Id="rId2" Type="` + officeRels + `/styles" Target="styles.xml"/></Relationships>`},
		{"xl/styles.xml", `<styleSheet xmlns="` + workbookType + `"><fonts count="2"><font><sz val="10"/><name val="Helvetica Neue"/></font><font><b/><sz val="10"/><color rgb="FF1E2D43"/><name val="Helvetica Neue"/></font></fonts><fills count="3"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill><fill><patternFill patternType="solid"><fgColor rgb="FFDEE7F2"/><bgColor indexed="64"/></patternFill></fill></fills><borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders><cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs><cellXfs count="2"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/><xf numFmtId="0" fontId="1" fillId="2" borderId="0" xfId="0" applyFont="1" applyFill="1"/></cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`},
	}
	for _, file := range files {
		if err := part(file[0], file[1]); err != nil {
			return nil, err
		}
	}

	var sheet strings.Builder
	fmt.Fprintf(&sheet, `<worksheet xmlns="%s"><sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/><selection pane="bottomLeft" activeCell="A2" sqref="A2"/></sheetView></sheetViews><sheetFormatPr defaultRowHeight="14"/><cols><col min="1" max="%d" width="25" customWidth="1"/></cols><sheetData>`, workbookType, len(header))
	writeRow := func(row []string, number int, style string) error {
		if len(row) > len(header) {
			return fmt.Errorf("第 %d 行比表头列数多", number)
		}
		fmt.Fprintf(&sheet, `<row r="%d">`, number)
		for i, value := range row {
			if !utf8.ValidString(value) || utf8.RuneCountInString(value) > 32767 {
				return fmt.Errorf("单元格 %s%d 的文本超出 Excel 限制", columnLabel(i), number)
			}
			fmt.Fprintf(&sheet, `<c r="%s%d"%s t="inlineStr"><is><t xml:space="preserve">`, columnLabel(i), number, style)
			_ = xml.EscapeText(&sheet, []byte(value))
			sheet.WriteString("</t></is></c>")
		}
		sheet.WriteString("</row>")
		if sheet.Len() > maxPart {
			return fmt.Errorf("工作表超出 32 MB")
		}
		return nil
	}
	if err := writeRow(header, 1, ` s="1"`); err != nil {
		return nil, err
	}
	for i, row := range rows {
		if err := writeRow(row, i+2, ""); err != nil {
			return nil, err
		}
	}
	fmt.Fprintf(&sheet, `</sheetData><autoFilter ref="A1:%s%d"/></worksheet>`, columnLabel(len(header)-1), len(rows)+1)
	if err := part("xl/worksheets/sheet1.xml", sheet.String()); err != nil {
		return nil, err
	}
	if err := book.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func columnLabel(index int) string {
	var result [3]byte
	position := len(result)
	for n := index + 1; n > 0; n = (n - 1) / 26 {
		position--
		result[position] = byte('A' + (n-1)%26)
	}
	return string(result[position:])
}

func columnIndex(cell string) (int, error) {
	column, n := 0, 0
	for n < len(cell) && cell[n] >= 'A' && cell[n] <= 'Z' {
		column = 26*column + int(cell[n]-'A'+1)
		n++
		if column > maxColumns {
			return 0, fmt.Errorf("Excel 列超出范围：%s", cell)
		}
	}
	if n == 0 || n == len(cell) {
		return 0, fmt.Errorf("Excel 单元格坐标无效：%s", cell)
	}
	row, err := strconv.Atoi(cell[n:])
	if err != nil || row < 1 || row > maxRows {
		return 0, fmt.Errorf("Excel 行超出范围：%s", cell)
	}
	return column - 1, nil
}

type relationships struct {
	Entries []struct {
		ID     string `xml:"Id,attr"`
		Kind   string `xml:"Type,attr"`
		Target string `xml:"Target,attr"`
		Mode   string `xml:"TargetMode,attr"`
	} `xml:"Relationship"`
}

type richText struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (t richText) String() string {
	if len(t.Runs) == 0 {
		return t.Text
	}
	var out strings.Builder
	for _, run := range t.Runs {
		out.WriteString(run.Text)
	}
	return out.String()
}

func partTarget(parent, target string) string {
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(path.Clean(target), "/")
	}
	return path.Join(path.Dir(parent), target)
}

func Open(filename string) (Workbook, error) {
	z, err := zip.OpenReader(filename)
	if err != nil {
		return Workbook{}, fmt.Errorf("无法打开 Excel 工作簿：%w", err)
	}
	defer z.Close()
	return read(z.File)
}

func read(files []*zip.File) (Workbook, error) {
	parts := make(map[string]*zip.File, len(files))
	for _, f := range files {
		parts[f.Name] = f
	}
	var bytesRead uint64
	decode := func(name string, output any) error {
		part := parts[name]
		if part == nil {
			return fmt.Errorf("工作簿缺少 %s", name)
		}
		bytesRead += part.UncompressedSize64
		if part.UncompressedSize64 > maxPart || bytesRead > 64<<20 {
			return fmt.Errorf("工作簿超过读取上限")
		}
		file, err := part.Open()
		if err != nil {
			return err
		}
		defer file.Close()
		// Read through EOF so archive/zip checks the declared part size and CRC.
		data, err := io.ReadAll(io.LimitReader(file, maxPart+1))
		if err != nil {
			return err
		}
		if len(data) > maxPart {
			return fmt.Errorf("工作簿部件超过 32 MB")
		}
		return xml.Unmarshal(data, output)
	}

	var root relationships
	if err := decode("_rels/.rels", &root); err != nil {
		return Workbook{}, err
	}
	bookPath := ""
	for _, relation := range root.Entries {
		if relation.Mode != "External" && strings.HasSuffix(relation.Kind, "/officeDocument") {
			bookPath = partTarget("", relation.Target)
			break
		}
	}
	var book struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			ID   string `xml:"id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := decode(bookPath, &book); err != nil {
		return Workbook{}, err
	}
	if len(book.Sheets) == 0 || len(book.Sheets) > 500 {
		return Workbook{}, fmt.Errorf("工作表数量超出读取上限")
	}
	var links relationships
	if err := decode(path.Join(path.Dir(bookPath), "_rels", path.Base(bookPath)+".rels"), &links); err != nil {
		return Workbook{}, err
	}
	sheetPaths := map[string]string{}
	var shared []richText
	for _, link := range links.Entries {
		if link.Mode == "External" {
			continue
		}
		target := partTarget(bookPath, link.Target)
		switch {
		case strings.HasSuffix(link.Kind, "/worksheet"):
			sheetPaths[link.ID] = target
		case strings.HasSuffix(link.Kind, "/sharedStrings"):
			result := struct {
				Items []richText `xml:"si"`
			}{}
			if err := decode(target, &result); err != nil {
				return Workbook{}, err
			}
			shared = result.Items
		}
	}
	bookResult := Workbook{}
	cells := 0
	for _, meta := range book.Sheets {
		part := sheetPaths[meta.ID]
		if part == "" {
			continue
		}
		type cell struct {
			Ref    string   `xml:"r,attr"`
			Kind   string   `xml:"t,attr"`
			Value  string   `xml:"v"`
			Inline richText `xml:"is"`
		}
		var data struct {
			Rows []struct {
				Cells []cell `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if err := decode(part, &data); err != nil {
			return Workbook{}, err
		}
		sheet := Sheet{Name: meta.Name}
		for _, row := range data.Rows {
			if len(row.Cells) == 0 {
				continue
			}
			values := make([]string, 0, len(row.Cells))
			for _, c := range row.Cells {
				index := len(values)
				if c.Ref != "" {
					var err error
					index, err = columnIndex(c.Ref)
					if err != nil {
						return Workbook{}, err
					}
				}
				needed := index + 1 - len(values)
				if index >= maxColumns || needed <= 0 || cells+needed > maxCells {
					return Workbook{}, fmt.Errorf("工作表 %q 的单元格重复或超出读取上限", meta.Name)
				}
				cells += needed
				values = append(values, make([]string, needed)...)
				value := c.Value
				switch c.Kind {
				case "s":
					n, err := strconv.Atoi(c.Value)
					if err != nil || n < 0 || n >= len(shared) {
						return Workbook{}, fmt.Errorf("工作表 %q 的共享文本索引无效", meta.Name)
					}
					value = shared[n].String()
				case "inlineStr":
					value = c.Inline.String()
				case "b":
					value = map[string]string{"0": "FALSE", "1": "TRUE"}[c.Value]
				}
				values[index] = value
			}
			sheet.Rows = append(sheet.Rows, values)
		}
		bookResult.Sheets = append(bookResult.Sheets, sheet)
	}
	if len(bookResult.Sheets) == 0 {
		return Workbook{}, errors.New("工作簿没有可读取的工作表")
	}
	return bookResult, nil
}
