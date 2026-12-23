package sqlmodel

import (
	"encoding/csv"
	"fmt"
	"io"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const maxTestRows = 10000

type DataOptions struct {
	TableID    string           `json:"tableID"`
	Rows       int              `json:"rows"`
	TableRows  map[string]int   `json:"tableRows,omitempty"`
	Profiles   string           `json:"profiles,omitempty"`
	Growth     float64          `json:"growth,omitempty"`
	Years      int              `json:"years,omitempty"`
	AvgLengths map[string]int64 `json:"averageLengths,omitempty"`
}

type DataPreview struct {
	Script string `json:"script"`
	CSV    string `json:"csv,omitempty"`
	Rows   int    `json:"rows"`
}

func dataTables(m schema.Model, id string) ([]schema.Table, error) {
	if m.Graph != nil || len(m.Tables) == 0 {
		return nil, fmt.Errorf("请选择包含表的物理模型")
	}
	if id == "" {
		return m.Tables, nil
	}
	if table := m.Table(id); table != nil {
		return []schema.Table{*table}, nil
	}
	return nil, fmt.Errorf("所选表不存在")
}

type testProfile struct {
	values []string
}

func readTestProfiles(table schema.Table, value string) (map[string]testProfile, error) {
	profiles := make(map[string]testProfile)
	reader := csv.NewReader(strings.NewReader(value))
	reader.FieldsPerRecord = 2
	for {
		row, err := reader.Read()
		if err == io.EOF {
			return profiles, nil
		}
		if err != nil {
			return nil, fmt.Errorf("测试配置应为两列 CSV（字段标识,值）：%w", err)
		}
		field := strings.TrimSpace(row[0])
		index := slices.IndexFunc(table.Columns, func(c schema.Column) bool { return c.Code == field })
		if index < 0 {
			return nil, fmt.Errorf("找不到测试配置中的字段 %q", field)
		}
		id := table.Columns[index].ID
		profile := profiles[id]
		profile.values = append(profile.values, row[1])
		profiles[id] = profile
	}
}

type testCell struct {
	value string
	sql   string
}

var typeWidth = regexp.MustCompile(`\(\s*(\d+)(?:\s*,\s*(\d+))?\s*\)`)
var decimalValue = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)

func dataTypeWidth(raw string) (string, int, int) {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(raw)), "(")
	parts := typeWidth.FindStringSubmatch(raw)
	if len(parts) == 0 {
		return strings.TrimSpace(base), 0, 0
	}
	width, _ := strconv.Atoi(parts[1])
	scale, _ := strconv.Atoi(parts[2])
	return strings.TrimSpace(base), width, scale
}

func sampleCell(column schema.Column, row int, profile testProfile, dialect string) (testCell, error) {
	base, width, scale := dataTypeWidth(column.Type)
	value, configured := "", len(profile.values) > 0
	if configured {
		value = profile.values[(row-1)%len(profile.values)]
	}
	var sql string
	switch base {
	case "int", "integer", "tinyint", "smallint", "bigint", "serial", "bigserial",
		"smallserial", "int2", "int4", "int8", "mediumint", "int unsigned", "bigint unsigned":
		if !configured {
			value = strconv.Itoa(row)
		}
		if _, err := strconv.ParseInt(value, 10, 64); err != nil {
			return testCell{}, fmt.Errorf("请输入有效的整数")
		}
		sql = value
	case "decimal", "numeric", "number", "float", "double", "double precision", "real", "money", "smallmoney":
		if !configured {
			value = strconv.Itoa(row)
			if width > 0 && scale >= width {
				value = "0." + strings.Repeat("0", min(scale, 100)-1) + strconv.Itoa((row-1)%9+1)
			}
		}
		if !decimalValue.MatchString(value) {
			return testCell{}, fmt.Errorf("请输入有效的数字")
		}
		sql = value
	case "bool", "boolean", "bit":
		if !configured {
			value = strconv.Itoa(row % 2)
		}
		switch strings.ToLower(value) {
		case "1", "true":
			sql = "1"
			if dialect == "postgres" || dialect == "hana" {
				sql = "TRUE"
			}
		case "0", "false":
			sql = "0"
			if dialect == "postgres" || dialect == "hana" {
				sql = "FALSE"
			}
		default:
			return testCell{}, fmt.Errorf("布尔值应为 true、false、0 或 1")
		}
	case "date", "time", "timestamp", "timestamp without time zone", "datetime", "smalldatetime", "datetime2":
		layout := "2006-01-02 15:04:05"
		if base == "date" {
			layout = "2006-01-02"
		} else if base == "time" {
			layout = "15:04:05"
		}
		if !configured {
			date := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(row) * time.Minute)
			if base == "date" {
				date = date.AddDate(0, 0, row-1)
			}
			value = date.Format(layout)
		}
		if _, err := time.Parse(layout, value); err != nil {
			return testCell{}, fmt.Errorf("日期或时间值应匹配 %s", layout)
		}
		sql = literal(value, dialect)
		if dialect == "dameng" && base == "time" {
			sql = "TIME " + sql
		} else if dialect == "oracle" || dialect == "dameng" {
			if base == "date" {
				sql = "DATE " + sql
			} else if base != "time" {
				sql = "TIMESTAMP " + sql
			}
		}
	case "uuid", "uniqueidentifier":
		if !configured {
			value = fmt.Sprintf("00000000-0000-4000-8000-%012x", row)
		}
		sql = literal(value, dialect)
	case "blob", "bytea", "binary", "varbinary", "image", "long raw":
		if !configured {
			value = fmt.Sprintf("%08x", row)
		}
		var err error
		sql, err = hexLiteral(value, dialect)
		if err != nil {
			return testCell{}, err
		}
	default:
		if !configured {
			value = "TEST_" + strconv.Itoa(row)
			if width > 0 && len(value) > width {
				value = strconv.FormatInt(int64(row-1), 36)
			}
		}
		if width > 0 && utf8.RuneCountInString(value) > width {
			return testCell{}, fmt.Errorf("值的长度超过字段上限 %d", width)
		}
		if strings.ContainsRune(value, 0) {
			return testCell{}, fmt.Errorf("测试文本值含有空字符")
		}
		sql = literal(value, dialect)
		if dialect == "sqlserver" {
			sql = "N" + sql
		}
	}
	return testCell{value: value, sql: sql}, nil
}

var hexValue = regexp.MustCompile(`^(?:[0-9A-Fa-f]{2})*$`)

func hexLiteral(value, dialect string) (string, error) {
	if !hexValue.MatchString(value) {
		return "", fmt.Errorf("二进制测试值应为偶数位十六进制数字")
	}
	switch dialect {
	case "postgres":
		return "decode('" + value + "','hex')", nil
	case "sqlserver", "dameng":
		return "0x" + value, nil
	case "oracle":
		return "HEXTORAW('" + value + "')", nil
	default:
		return "X'" + value + "'", nil
	}
}

// GenerateTestData produces repeatable values, with an optional list of
// values per column. Inserts for referenced tables precede their dependents.
func GenerateTestData(m schema.Model, dialect string, opts DataOptions) (DataPreview, error) {
	var output DataPreview
	tables, err := dataTables(m, opts.TableID)
	if err != nil {
		return output, err
	}
	if dialect == "" {
		dialect = m.Dialect
	}
	if !supportedDialect(dialect) {
		return output, fmt.Errorf("未知的 SQL 方言 %q", dialect)
	}
	if opts.Rows < 1 || opts.Rows > maxTestRows || len(opts.Profiles) > 1<<20 {
		return output, fmt.Errorf("每表行数需为 1 至 10000，测试配置最大 1 MB")
	}
	for _, issue := range m.Validate() {
		if issue.Severity == "error" {
			return output, fmt.Errorf("%s", issue.Message)
		}
	}
	profiles := map[string]testProfile{}
	if strings.TrimSpace(opts.Profiles) != "" {
		if len(tables) != 1 {
			return output, fmt.Errorf("配置字段值时请选择一张表")
		}
		profiles, err = readTestProfiles(tables[0], opts.Profiles)
		if err != nil {
			return output, err
		}
	}
	selected := make(map[string]bool, len(tables))
	for _, t := range tables {
		selected[t.ID] = true
	}
	for id := range opts.TableRows {
		if !selected[id] {
			return output, fmt.Errorf("行数设置引用了未选中的表")
		}
	}
	incoming := map[string][]schema.Reference{}
	for _, r := range m.References {
		if selected[r.Child] {
			if !selected[r.Parent] {
				return output, fmt.Errorf("外键 %s 需要同时生成父表，请选择所有表", r.Code)
			}
			incoming[r.Child] = append(incoming[r.Child], r)
		}
	}
	alternatives := make(map[string][][]schema.Reference)
	for _, group := range schema.AlternativeReferences(m.References) {
		alternatives[group[0].Child] = append(alternatives[group[0].Child], group)
	}
	var order []schema.Table
	visited := make(map[string]bool)
	for len(order) < len(tables) {
		before := len(order)
		for _, t := range tables {
			if visited[t.ID] || slices.ContainsFunc(incoming[t.ID], func(r schema.Reference) bool { return !visited[r.Parent] }) {
				continue
			}
			visited[t.ID] = true
			order = append(order, t)
		}
		if len(order) == before {
			return output, fmt.Errorf("测试数据生成需要可按顺序插入的外键关系")
		}
	}
	var script, contents strings.Builder
	csvWriter := csv.NewWriter(&contents)
	data := make(map[string][]map[string]testCell)
	for _, table := range order {
		rows := opts.Rows
		if n, ok := opts.TableRows[table.ID]; ok {
			rows = n
		}
		if rows <= 0 || rows > maxTestRows-output.Rows {
			return DataPreview{}, fmt.Errorf("测试数据总量应为 1 至 10000 行")
		}
		columns, headers := make([]string, 0, len(table.Columns)), make([]string, 0, len(table.Columns))
		var identity bool
		for _, c := range table.Columns {
			headers = append(headers, c.Code)
			columns = append(columns, quoteIdentifier(c.Code, dialect))
			identity = identity || c.Identity && (dialect != "dameng" || !strings.EqualFold(c.IdentityClause, "AUTO_INCREMENT"))
		}
		if len(columns) == 0 || len(columns)*rows > 400000 {
			return DataPreview{}, fmt.Errorf("表 %s 的测试数据需要 1 至 400000 个单元格", table.Label())
		}
		if len(order) == 1 {
			_ = csvWriter.Write(headers)
		}
		tableName := qualifiedName(table.Owner, table.Code, dialect)
		insert := "INSERT INTO " + tableName + " (" + strings.Join(columns, ", ") + ") VALUES ("
		if identity && (dialect == "sqlserver" || dialect == "dameng") {
			fmt.Fprintf(&script, "SET IDENTITY_INSERT %s ON;\n", tableName)
		}
		keys := testUniqueKeys(table)
		seenKeys := make([]map[string]bool, len(keys))
		for i := range seenKeys {
			seenKeys[i] = map[string]bool{}
		}
		for row := 0; row < rows; row++ {
			record := make(map[string]testCell, len(columns))
			for _, r := range incoming[table.ID] {
				if r.AlternativeGroup == "" && !applyTestReference(record, data[r.Parent], r, row) {
					return DataPreview{}, fmt.Errorf("表 %s 的字段受到冲突的外键约束", table.Label())
				}
			}
			for _, group := range alternatives[table.ID] {
				selected := row % len(group)
				for i, ref := range group {
					var parent []map[string]testCell
					if i == selected {
						parent = data[ref.Parent]
					}
					if !applyTestReference(record, parent, ref, row/len(group)) {
						return DataPreview{}, fmt.Errorf("表 %s 的字段受到冲突的外键约束", table.Label())
					}
				}
			}
			sqlRow, csvRow := make([]string, 0, len(columns)), make([]string, 0, len(columns))
			for _, col := range table.Columns {
				cell, linked := record[col.ID]
				if linked && len(profiles[col.ID].values) > 0 {
					return DataPreview{}, fmt.Errorf("外键字段 %s 的值来自父表", col.Code)
				}
				if !linked {
					cell, err = sampleCell(m.EffectiveColumn(col), row+1, profiles[col.ID], dialect)
					if err != nil {
						return DataPreview{}, fmt.Errorf("%s.%s：%w", table.Label(), col.Code, err)
					}
					record[col.ID] = cell
				}
				sqlRow = append(sqlRow, cell.sql)
				csvRow = append(csvRow, cell.value)
			}
			for i, key := range keys {
				var tuple strings.Builder
				nullable := false
				for _, id := range key {
					if record[id].sql == "NULL" && dialect != "sqlserver" {
						nullable = true
						break
					}
					tuple.WriteString(strconv.Quote(record[id].sql))
				}
				if nullable {
					continue
				}
				if value := tuple.String(); seenKeys[i][value] {
					return DataPreview{}, fmt.Errorf("表 %s 的测试值会产生重复键，请缩小行数或扩大取值范围", table.Label())
				} else {
					seenKeys[i][value] = true
				}
			}
			data[table.ID] = append(data[table.ID], record)
			fmt.Fprintf(&script, "%s%s);\n", insert, strings.Join(sqlRow, ", "))
			if len(order) == 1 {
				_ = csvWriter.Write(csvRow)
			}
			if script.Len() > maxSQLSize {
				return DataPreview{}, fmt.Errorf("测试数据生成的 SQL 超过 16 MB")
			}
		}
		if identity && (dialect == "sqlserver" || dialect == "dameng") {
			fmt.Fprintf(&script, "SET IDENTITY_INSERT %s OFF;\n", tableName)
		}
		output.Rows += rows
	}
	csvWriter.Flush()
	output.Script, output.CSV = script.String(), contents.String()
	return output, csvWriter.Error()
}

func applyTestReference(record map[string]testCell, parent []map[string]testCell, ref schema.Reference, row int) bool {
	for _, pair := range ref.Pairs {
		cell := testCell{sql: "NULL"}
		if len(parent) > 0 {
			cell = parent[row%len(parent)][pair.Parent]
		}
		if old, exists := record[pair.Child]; exists && old != cell {
			return false
		}
		record[pair.Child] = cell
	}
	return true
}

func testUniqueKeys(t schema.Table) [][]string {
	var keys [][]string
	if len(t.PrimaryKey) > 0 {
		keys = append(keys, t.PrimaryKey)
	}
	for _, key := range t.Keys {
		keys = append(keys, key.ColumnIDs)
	}
	for _, index := range t.Indexes {
		if index.Unique && !duplicateConstraintIndex(t, index) {
			keys = append(keys, schema.IndexColumns(index))
		}
	}
	return keys
}

type SizeEstimate struct {
	Table      string `json:"table"`
	Rows       int64  `json:"rows"`
	DataBytes  int64  `json:"dataBytes"`
	IndexBytes int64  `json:"indexBytes"`
}

// EstimateSize applies page and index overhead to model widths and projected rows.
func EstimateSize(m schema.Model, opts DataOptions) ([]SizeEstimate, error) {
	tables, err := dataTables(m, opts.TableID)
	if err != nil {
		return nil, err
	}
	if opts.Years < 0 || opts.Years > 50 || opts.Growth < -100 || opts.Growth > 1000 || opts.Rows < 0 {
		return nil, fmt.Errorf("年份、增长率或初始行数超出估算的取值范围")
	}
	pageSize := int64(8192)
	if m.Dialect == "sqlite" {
		pageSize = 4096
	}
	if m.Dialect == "mysql" {
		pageSize = 16384
	}
	pageBytes := func(rows float64, width int64) (int64, error) {
		size := math.Ceil(rows*float64(width)/(float64(pageSize)*0.9)) * float64(pageSize)
		if math.IsNaN(size) || size >= float64(math.MaxInt64) {
			return 0, fmt.Errorf("估算容量超出范围")
		}
		return int64(size), nil
	}
	var estimates []SizeEstimate
	for _, table := range tables {
		rows := opts.Rows
		if count, ok := opts.TableRows[table.ID]; ok {
			rows = count
		}
		if rows < 0 {
			return nil, fmt.Errorf("表 %s 的初始行数不能为负数", table.Label())
		}
		projected := math.Ceil(float64(rows) * math.Pow(1+opts.Growth/100, float64(opts.Years)))
		if projected >= float64(math.MaxInt64) || math.IsNaN(projected) {
			return nil, fmt.Errorf("表 %s 的预计行数超出范围", table.Label())
		}
		width := int64(24 + (len(table.Columns)+7)/8)
		widths := make(map[string]int64, len(table.Columns))
		for _, col := range table.Columns {
			n := estimatedWidth(m.EffectiveColumn(col).Type)
			if profile := col.Statistics; profile != nil && profile.Rows > profile.Nulls && profile.AvgBytes >= 0 && profile.AvgBytes <= 1<<30 {
				switch base, _, _ := dataTypeWidth(m.EffectiveColumn(col).Type); base {
				case "varchar", "nvarchar", "varchar2", "text", "clob", "blob", "bytea", "varbinary":
					n = int64(math.Ceil(profile.AvgBytes)) + 4
				}
			}
			if avg, ok := opts.AvgLengths[col.ID]; ok {
				if avg < 0 || avg > 1<<30 {
					return nil, fmt.Errorf("字段 %s 的平均长度超出范围", col.Code)
				}
				n = avg
			}
			width += n
			widths[col.ID] = n
		}
		estimate := SizeEstimate{Table: table.Label(), Rows: int64(projected)}
		estimate.DataBytes, err = pageBytes(projected, width)
		if err != nil {
			return nil, err
		}
		indexes := testUniqueKeys(table)
		for _, ix := range table.Indexes {
			if !ix.Unique {
				indexes = append(indexes, schema.IndexColumns(ix))
			}
		}
		for _, key := range indexes {
			entry := int64(16)
			for _, id := range key {
				entry += widths[id]
			}
			bytes, err := pageBytes(projected, entry)
			if err != nil || bytes > math.MaxInt64-estimate.IndexBytes {
				return nil, fmt.Errorf("索引估算容量超出范围")
			}
			estimate.IndexBytes += bytes
		}
		estimates = append(estimates, estimate)
	}
	return estimates, nil
}

func estimatedWidth(raw string) int64 {
	base, width, _ := dataTypeWidth(raw)
	switch base {
	case "bool", "boolean", "bit", "tinyint":
		return 1
	case "smallint", "int2", "smallserial":
		return 2
	case "int", "integer", "int4", "serial", "real", "date":
		return 4
	case "bigint", "int8", "bigserial", "float", "double", "double precision", "datetime", "timestamp", "time":
		return 8
	case "uuid", "uniqueidentifier":
		return 16
	case "decimal", "number", "numeric":
		if width > 0 {
			return 4 + int64(min(width, 1000)+1)/2
		}
		return 16
	default:
		if width > 0 {
			return int64(min(width, 1<<30)) + 4
		}
		return 256
	}
}
