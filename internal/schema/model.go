// Package schema owns the editable physical data model.
package schema

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

const Version = 1
const CardWidth = 254
const VisibleColumns = 7

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Column struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Code              string            `json:"code"`
	Type              string            `json:"type"`
	Comment           string            `json:"comment"`
	Default           string            `json:"default"`
	DefaultOnNull     bool              `json:"defaultOnNull,omitempty"`
	Required          bool              `json:"required"`
	Identity          bool              `json:"identity"`
	IdentityClause    string            `json:"identityClause,omitempty"`
	InheritedFrom     string            `json:"inheritedFrom,omitempty"`
	DomainID          string            `json:"domainID,omitempty"`
	DomainValuesFixed bool              `json:"domainValuesFixed,omitempty"`
	SequenceID        string            `json:"sequenceID,omitempty"`
	Statistics        *ColumnStatistics `json:"statistics,omitempty"`
}

type ColumnStatistics struct {
	Rows     int64   `json:"rows"`
	Nulls    int64   `json:"nulls"`
	Distinct int64   `json:"distinct"`
	AvgBytes float64 `json:"avgBytes"`
}

type IndexTerm struct {
	ColumnID   string `json:"columnID"`
	Descending bool   `json:"descending"`
}

type Index struct {
	ID              string      `json:"id"`
	Code            string      `json:"code"`
	Unique          bool        `json:"unique"`
	Terms           []IndexTerm `json:"terms"`
	KeyID           string      `json:"keyID,omitempty"`
	PhysicalOptions string      `json:"physicalOptions,omitempty"`
	SQLModifier     string      `json:"sqlModifier,omitempty"`
}

type Key struct {
	ID        string   `json:"id"`
	Code      string   `json:"code"`
	ColumnIDs []string `json:"columnIDs"`
}

type Table struct {
	InheritanceSymbol    *InheritanceSymbol `json:"inheritanceSymbol,omitempty"`
	BarkerSymbol         *BarkerSymbol      `json:"barkerSymbol,omitempty"`
	RowPartition         *RowPartition      `json:"rowPartition,omitempty"`
	Replica              *TableReplica      `json:"replica,omitempty"`
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	Code                 string             `json:"code"`
	Owner                string             `json:"owner"`
	Comment              string             `json:"comment"`
	Columns              []Column           `json:"columns"`
	PrimaryKey           []string           `json:"primaryKey"`
	PrimaryKeyName       string             `json:"primaryKeyName"`
	PrimaryKeyClustering string             `json:"primaryKeyClustering,omitempty"`
	Indexes              []Index            `json:"indexes"`
	Keys                 []Key              `json:"keys,omitempty"`
	PackageID            string             `json:"packageID,omitempty"`
	PhysicalOptions      string             `json:"physicalOptions,omitempty"`
	SQLModifier          string             `json:"sqlModifier,omitempty"`
	Position             Point              `json:"position"`
}

type Pair struct {
	Child  string `json:"child"`
	Parent string `json:"parent"`
}

type Reference struct {
	ID                  string  `json:"id"`
	Code                string  `json:"code"`
	Class               string  `json:"class,omitempty"`
	Notation            string  `json:"notation,omitempty"`
	DiagramPath         []Point `json:"diagramPath,omitempty"`
	Child               string  `json:"child"`
	Parent              string  `json:"parent"`
	Pairs               []Pair  `json:"pairs"`
	OnDelete            string  `json:"onDelete"`
	OnUpdate            string  `json:"onUpdate"`
	Cardinality         string  `json:"cardinality"`
	PackageID           string  `json:"packageID,omitempty"`
	AlternativeGroup    string  `json:"alternativeGroup,omitempty"`
	AlternativeRequired bool    `json:"alternativeRequired,omitempty"`
}

// AlternativeReferences groups foreign keys on the same table by their logical relationship.
func AlternativeReferences(references []Reference) [][]Reference {
	var groups [][]Reference
	indices := map[string]int{}
	for _, ref := range references {
		if ref.AlternativeGroup == "" {
			continue
		}
		key := ref.Child + "\x00" + ref.AlternativeGroup
		index, exists := indices[key]
		if !exists {
			index = len(groups)
			indices[key] = index
			groups = append(groups, nil)
		}
		groups[index] = append(groups[index], ref)
	}
	return groups
}

type Source struct {
	DBMSFile  string            `json:"dbmsFile,omitempty"`
	DBMSID    string            `json:"dbmsID,omitempty"`
	DBMSCode  string            `json:"dbmsCode,omitempty"`
	ObjectIDs map[string]string `json:"objectIDs,omitempty"`
	Format    string            `json:"format"`
	Version   string            `json:"version"`
	Target    string            `json:"target"`
	Warnings  []string          `json:"warnings"`
}

type Model struct {
	Glossary         *Glossary         `json:"glossary,omitempty"`
	Timeline         *Timeline         `json:"timeline,omitempty"`
	Traces           []TraceLink       `json:"traces,omitempty"`
	Generation       []GeneratedObject `json:"generation,omitempty"`
	Graph            *Graph            `json:"graph,omitempty"`
	DocumentID       string            `json:"documentID,omitempty"`
	Version          int               `json:"version"`
	Name             string            `json:"name"`
	Dialect          string            `json:"dialect"`
	Diagram          string            `json:"diagram"`
	Tables           []Table           `json:"tables"`
	References       []Reference       `json:"references"`
	Domains          []Domain          `json:"domains,omitempty"`
	Views            []View            `json:"views,omitempty"`
	Packages         []Package         `json:"packages,omitempty"`
	Diagrams         []Diagram         `json:"diagrams,omitempty"`
	PhysicalObjects  []Object          `json:"physicalObjects,omitempty"`
	DBMS             *DBMS             `json:"dbms,omitempty"`
	DefaultDiagramID string            `json:"defaultDiagramID,omitempty"`
	Source           Source            `json:"source"`
}

// Timeline contains the dated EAM objects needed to render a timeline diagram.
// It is produced by Graph.Canvas and is not persisted as document state.
type Timeline struct {
	StartDate string         `json:"startDate,omitempty"`
	EndDate   string         `json:"endDate,omitempty"`
	Items     []TimelineItem `json:"items"`
}

type TimelineItem struct {
	ID        string `json:"id"`
	ParentID  string `json:"parentID,omitempty"`
	Class     string `json:"class"`
	Name      string `json:"name"`
	StartDate string `json:"startDate,omitempty"`
	EndDate   string `json:"endDate,omitempty"`
	Status    string `json:"status,omitempty"`
	Progress  string `json:"progress,omitempty"`
	Owner     string `json:"owner,omitempty"`
	Depth     int    `json:"depth"`
}

func New(name, dialect string) Model {
	return Model{
		Version: Version, DocumentID: NewID(), Name: name, Dialect: dialect, Diagram: "物理数据模型",
		Tables: []Table{}, References: []Reference{}, Source: Source{Warnings: []string{}},
	}
}

func NewID() string {
	var data [16]byte
	_, _ = rand.Read(data[:])
	data[6] = (data[6] & 0x0f) | 0x40
	data[8] = (data[8] & 0x3f) | 0x80
	hexID := hex.EncodeToString(data[:])
	return hexID[:8] + "-" + hexID[8:12] + "-" + hexID[12:16] + "-" + hexID[16:20] + "-" + hexID[20:]
}

func (t Table) Label() string {
	if t.Owner != "" {
		return t.Owner + "." + t.Code
	}
	return t.Code
}

func (t Table) Column(id string) *Column {
	for i := range t.Columns {
		if t.Columns[i].ID == id {
			return &t.Columns[i]
		}
	}
	return nil
}

func (m Model) Table(id string) *Table {
	for i := range m.Tables {
		if m.Tables[i].ID == id {
			return &m.Tables[i]
		}
	}
	return nil
}

func (m *Model) Normalize() {
	if m.Dialect == "" {
		m.Dialect = "postgres"
	}
	if m.Diagram == "" {
		m.Diagram = "物理数据模型"
	}
	if m.Tables == nil {
		m.Tables = []Table{}
	}
	if m.References == nil {
		m.References = []Reference{}
	}
	if m.Source.Warnings == nil {
		m.Source.Warnings = []string{}
	}
	for i := range m.Tables {
		t := &m.Tables[i]
		if t.Name == "" {
			t.Name = t.Code
		}
		if t.Columns == nil {
			t.Columns = []Column{}
		}
		if t.PrimaryKey == nil {
			t.PrimaryKey = []string{}
		}
		if t.Indexes == nil {
			t.Indexes = []Index{}
		}
		for j := range t.Columns {
			if t.Columns[j].Name == "" {
				t.Columns[j].Name = t.Columns[j].Code
			}
		}
		for j := range t.Indexes {
			if t.Indexes[j].Terms == nil {
				t.Indexes[j].Terms = []IndexTerm{}
			}
		}
	}
	for i := range m.References {
		if m.References[i].Pairs == nil {
			m.References[i].Pairs = []Pair{}
		}
	}
	for i := range m.Views {
		if m.Views[i].Name == "" {
			m.Views[i].Name = m.Views[i].Code
		}
	}
	for i := range m.Domains {
		if m.Domains[i].Name == "" {
			m.Domains[i].Name = m.Domains[i].Code
		}
	}
}

func Decode(data []byte) (Model, error) {
	var m Model
	if err := json.Unmarshal(data, &m); err != nil {
		return m, fmt.Errorf("无法读取 PDMix 文档：%w", err)
	}
	if m.DocumentID == "" {
		sum := sha256.Sum256(data)
		m.DocumentID = hex.EncodeToString(sum[:16])
	}
	m.Normalize()
	return m, m.CheckShape()
}

func (m Model) CheckShape() error {
	if m.Version != Version {
		return fmt.Errorf("不支持的模型文件版本 %d", m.Version)
	}
	if m.Glossary != nil && len(m.Glossary.Terms) > 10000 {
		return fmt.Errorf("术语表超出 10000 条词条上限")
	}
	if m.Graph != nil {
		return m.Graph.checkShape()
	}
	if len(m.Tables) > 10000 || len(m.References) > 50000 {
		return fmt.Errorf("模型超出可打开的大小")
	}
	ids := map[string]bool{}
	for _, t := range m.Tables {
		if t.ID == "" || ids[t.ID] || !usablePoint(t.Position) || len(t.Columns) > 10000 {
			return fmt.Errorf("表 %q 的模型标识、位置或字段数无效", t.Code)
		}
		if r := t.Replica; r != nil && (r.SourceModelID == "" || r.SourceTableID == "" || r.Namespace == "" ||
			r.Baseline.Replica != nil || len(r.Baseline.Columns) > 10000) {
			return fmt.Errorf("表 %q 的副本来源无效", t.Code)
		}
		ids[t.ID] = true
		for _, c := range t.Columns {
			if c.ID == "" || ids[c.ID] {
				return fmt.Errorf("表 %q 含有重复或缺失的字段标识", t.Code)
			}
			ids[c.ID] = true
		}
		for _, index := range t.Indexes {
			if index.ID == "" || ids[index.ID] {
				return fmt.Errorf("表 %q 含有重复或缺失的索引标识", t.Code)
			}
			ids[index.ID] = true
		}
		for _, key := range t.Keys {
			if key.ID == "" || ids[key.ID] {
				return fmt.Errorf("表 %q 含有重复或缺失的候选键标识", t.Code)
			}
			ids[key.ID] = true
		}
	}
	for _, r := range m.References {
		if r.ID == "" || ids[r.ID] {
			return fmt.Errorf("外键 %q 的模型标识无效", r.Code)
		}
		ids[r.ID] = true
	}
	return m.checkPhysicalShape(ids)
}

func usablePoint(p Point) bool {
	return math.Abs(p.X) <= 1e7 && math.Abs(p.Y) <= 1e7
}

type Issue struct {
	Severity string `json:"severity"`
	Message  string `json:"message"`
	ObjectID string `json:"objectID"`
}

func (m Model) Validate() []Issue {
	issues := m.validateGlossary()
	for _, warning := range m.Source.Warnings {
		issues = append(issues, Issue{"warning", warning, ""})
	}
	if m.Graph != nil {
		return append(issues, m.Graph.validate()...)
	}
	add := func(severity, id, message string) {
		issues = append(issues, Issue{severity, message, id})
	}
	tables := make(map[string]Table, len(m.Tables))
	tableCodes := map[string]bool{}
	for _, t := range m.Tables {
		tables[t.ID] = t
		code := m.identifierKey(t.Owner + "\x00" + t.Code)
		if !identifier(t.Code) || (t.Owner != "" && !identifier(t.Owner)) || tableCodes[code] {
			add("error", t.ID, fmt.Sprintf("表标识 %q 为空、重复或包含控制字符", t.Label()))
		}
		tableCodes[code] = true
		if len(t.Columns) == 0 {
			add("error", t.ID, fmt.Sprintf("表 %q 需要至少一个字段", t.Label()))
		}
		codes := map[string]bool{}
		columns := map[string]bool{}
		for _, c := range t.Columns {
			key := m.identifierKey(c.Code)
			if !identifier(c.Code) || codes[key] {
				add("error", t.ID, fmt.Sprintf("%s 的字段标识 %q 为空、重复或包含控制字符", t.Label(), c.Code))
			}
			codes[key], columns[c.ID] = true, true
		}
		if !validColumns(t.PrimaryKey, columns) {
			add("error", t.ID, fmt.Sprintf("%s 的主键含有重复或不存在的字段", t.Label()))
		}
		indexCodes := map[string]bool{}
		keyCodes := map[string]bool{m.identifierKey(t.PrimaryKeyName): t.PrimaryKeyName != ""}
		for _, candidate := range t.Keys {
			code := m.identifierKey(candidate.Code)
			if !identifier(candidate.Code) || keyCodes[code] || len(candidate.ColumnIDs) == 0 || !validColumns(candidate.ColumnIDs, columns) {
				add("error", t.ID, fmt.Sprintf("%s 的候选键 %q 标识或字段无效", t.Label(), candidate.Code))
			}
			keyCodes[code] = true
		}
		for _, ix := range t.Indexes {
			ids := IndexColumns(ix)
			key := m.identifierKey(ix.Code)
			if !identifier(ix.Code) || indexCodes[key] || len(ids) == 0 || !validColumns(ids, columns) {
				add("error", t.ID, fmt.Sprintf("%s 的索引 %q 标识或字段无效", t.Label(), ix.Code))
			}
			indexCodes[key] = true
		}
	}
	constraintCodes := map[string]bool{}
	for _, r := range m.References {
		child, childOK := tables[r.Child]
		parent, parentOK := tables[r.Parent]
		if !childOK || !parentOK {
			add("error", r.ID, fmt.Sprintf("外键 %q 的源表或目标表不存在", r.Code))
			continue
		}
		code := child.ID + "\x00" + m.identifierKey(r.Code)
		if !identifier(r.Code) {
			add("error", r.ID, fmt.Sprintf("外键标识 %q 为空或包含控制字符", r.Code))
		} else if constraintCodes[code] {
			add("warning", r.ID, fmt.Sprintf("表 %s 的外键标识 %q 重复，生成 SQL 时需要唯一的约束名", child.Label(), r.Code))
		}
		constraintCodes[code] = true
		parentIDs, childIDs := map[string]bool{}, map[string]bool{}
		parentOrder := []string{}
		if len(r.Pairs) == 0 {
			add("error", r.ID, fmt.Sprintf("外键 %q 需要至少一对字段映射", r.Code))
		}
		for _, p := range r.Pairs {
			from, to := child.Column(p.Child), parent.Column(p.Parent)
			if from == nil || to == nil || childIDs[p.Child] || parentIDs[p.Parent] {
				add("error", r.ID, fmt.Sprintf("外键 %q 含有重复或不存在的字段映射", r.Code))
				break
			}
			childIDs[p.Child], parentIDs[p.Parent] = true, true
			parentOrder = append(parentOrder, p.Parent)
			if (r.OnDelete == "SET NULL" || r.OnUpdate == "SET NULL") &&
				(m.EffectiveColumn(*from).Required || slices.Contains(child.PrimaryKey, from.ID)) {
				add("error", r.ID, fmt.Sprintf("外键 %q 的 SET NULL 需要可空字段 %s", r.Code, from.Code))
			}
		}
		if len(parentOrder) > 0 && !hasUniqueKey(parent, parentOrder) {
			add("error", r.ID, fmt.Sprintf("外键 %q 的目标字段必须按顺序引用主键或唯一索引", r.Code))
		}
		if !validAction(r.OnDelete) || !validAction(r.OnUpdate) {
			add("error", r.ID, fmt.Sprintf("外键 %q 的引用操作无效", r.Code))
		}
	}
	for _, group := range AlternativeReferences(m.References) {
		child, ok := tables[group[0].Child]
		if !ok {
			continue
		}
		columns := map[string]bool{}
		for _, ref := range group {
			if ref.AlternativeRequired != group[0].AlternativeRequired {
				add("error", ref.ID, "可选目标外键组的必填设置必须一致")
			}
			for _, pair := range ref.Pairs {
				if column := child.Column(pair.Child); column != nil &&
					(m.EffectiveColumn(*column).Required || slices.Contains(child.PrimaryKey, column.ID) || columns[column.ID]) {
					add("error", ref.ID, "可选目标外键组的各目标需要独立的可空字段")
				}
				columns[pair.Child] = true
			}
		}
	}
	issues = append(issues, m.validatePhysical(tableCodes)...)
	issues = append(issues, m.validateDimensionHierarchies()...)
	issues = append(issues, m.validateWarehouseMeasures()...)
	return append(issues, m.validateCubeAssociations()...)
}

func IndexColumns(index Index) []string {
	result := make([]string, len(index.Terms))
	for i, term := range index.Terms {
		result[i] = term.ColumnID
	}
	return result
}

func hasUniqueKey(t Table, ids []string) bool {
	if slices.Equal(t.PrimaryKey, ids) {
		return true
	}
	for _, key := range t.Keys {
		if slices.Equal(key.ColumnIDs, ids) {
			return true
		}
	}
	for _, index := range t.Indexes {
		if index.Unique && slices.Equal(IndexColumns(index), ids) {
			return true
		}
	}
	return false
}

func validColumns(ids []string, columns map[string]bool) bool {
	used := map[string]bool{}
	for _, id := range ids {
		if !columns[id] || used[id] {
			return false
		}
		used[id] = true
	}
	return true
}

func (m Model) identifierKey(s string) string {
	if m.Dialect == "dameng" {
		return s
	}
	return strings.ToLower(s)
}

func identifier(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.ContainsAny(s, "\x00\r\n")
}

func validAction(s string) bool {
	switch s {
	case "", "NO ACTION", "RESTRICT", "CASCADE", "SET NULL", "SET DEFAULT":
		return true
	}
	return false
}
