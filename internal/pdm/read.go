// Package pdm reads the XML interchange format used by PowerDesigner physical models.
package pdm

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const maxFileSize = 64 << 20

type element struct {
	tag      xml.Name
	attrs    []xml.Attr
	children []*element
	text     string
}

func (e *element) attr(name string) string {
	for _, a := range e.attrs {
		if a.Name.Local == name && a.Name.Space == "" {
			return a.Value
		}
	}
	return ""
}

func (e *element) childrenIn(space, name string) []*element {
	if e == nil {
		return nil
	}
	var result []*element
	for _, child := range e.children {
		if child.tag.Space == space && child.tag.Local == name {
			result = append(result, child)
		}
	}
	return result
}

func (e *element) first(space, name string) *element {
	for _, child := range e.childrenIn(space, name) {
		return child
	}
	return nil
}

func (e *element) value(name string) string {
	if a := e.first("attribute", name); a != nil {
		return strings.TrimSpace(a.text)
	}
	return ""
}

func (e *element) collection(name string) []*element {
	if c := e.first("collection", name); c != nil {
		return c.children
	}
	return nil
}

func (e *element) link(name string) string {
	for _, child := range e.collection(name) {
		if id := child.attr("Ref"); id != "" {
			return id
		}
		if id := child.attr("Id"); id != "" {
			return id
		}
	}
	return ""
}

func FromFile(path string) (schema.Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.Model{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxFileSize+1))
	if err != nil {
		return schema.Model{}, err
	}
	return Read(data, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

var processingAttribute = regexp.MustCompile(`([A-Za-z_]+)="([^"]*)"`)
var number = regexp.MustCompile(`-?\d+`)

func powerXMLBytes(data []byte) ([]byte, error) {
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("PowerDesigner 文件大小超过 64 MB")
	}
	if len(data) >= 2 && (bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff})) {
		var order binary.ByteOrder = binary.LittleEndian
		if data[0] == 0xfe {
			order = binary.BigEndian
		}
		if len(data)%2 != 0 {
			return nil, fmt.Errorf("UTF-16 PDM 文件不完整")
		}
		words := make([]uint16, (len(data)-2)/2)
		for i := range words {
			words[i] = order.Uint16(data[2+2*i:])
		}
		data = []byte(string(utf16.Decode(words)))
	}
	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		return nil, fmt.Errorf("请选择 XML 格式的 PowerDesigner 模型。二进制模型可在 PowerDesigner 里另存为 XML")
	}
	return data, nil
}

func Read(data []byte, name string) (schema.Model, error) {
	data, err := powerXMLBytes(data)
	if err != nil {
		return schema.Model{}, err
	}

	root, objects, header, err := parseXML(data)
	if err != nil {
		return schema.Model{}, fmt.Errorf("无法读取 PDM XML：%w", err)
	}
	if root == nil || root.tag.Local != "Model" ||
		(header["signature"] != "" && header["signature"] != "PDM_DATA_MODEL_XML") {
		return schema.Model{}, fmt.Errorf("此文件不是 PowerDesigner 物理数据模型")
	}
	main := root.first("object", "RootObject").firstCollectionObject("Children", "Model")
	if main == nil {
		return schema.Model{}, fmt.Errorf("PDM 文件缺少模型对象")
	}
	if label := main.value("Name"); label != "" {
		name = label
	}
	target := header["Target"]
	if target == "" {
		if dbms := objects[main.link("DBMS")]; dbms != nil {
			target = dbms.value("Name")
		}
	}
	m := schema.New(name, dialect(target))
	if header["SchemaStudio.Dialect"] == "dameng" {
		m.Dialect = "dameng"
	}
	m.Source.Format, m.Source.Version, m.Source.Target = "PowerDesigner XML", header["version"], target

	m.Source.ObjectIDs = map[string]string{}
	reader := modelReader{model: &m, objects: objects}
	reader.remember("model", main)
	if id := main.value("ObjectID"); id != "" {
		m.DocumentID = id
	}
	if dbms := objects[main.link("DBMS")]; dbms != nil {
		m.Source.DBMSCode, m.Source.DBMSID = dbms.value("Code"), dbms.value("TargetID")
		for _, target := range main.collection("TargetModels") {
			if target.value("TargetModelID") == m.Source.DBMSID {
				name := filepath.Base(strings.ReplaceAll(target.value("TargetModelURL"), "\\", "/"))
				if strings.EqualFold(filepath.Ext(name), ".xdb") {
					m.Source.DBMSFile = name
				}
			}
		}
	}
	reader.readContainer(main, "")
	for _, target := range main.collection("TargetModels") {
		if target.value("TargetModelID") != m.Source.DBMSID {
			reader.readObject(target, "", "TargetModels")
		}
	}
	reader.resolveLinks()
	reader.readReferenceAlternatives(header["SchemaStudio.ReferenceAlternatives"])
	reader.readDiagrams(main)
	reader.readGeneration(header)
	m.Normalize()
	return m, m.CheckShape()
}

func (r *modelReader) readReferenceAlternatives(encoded string) {
	if encoded == "" {
		return
	}
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	var alternatives map[string]referenceAlternative
	if err != nil || json.Unmarshal(data, &alternatives) != nil {
		r.warn("PDM 的子类型外键组记录无法读取")
		return
	}
	for i := range r.model.References {
		ref := &r.model.References[i]
		alternative := alternatives[r.model.PowerDesignerID(refID(ref.ID))]
		ref.AlternativeGroup = alternative.Group
		ref.AlternativeRequired = alternative.Required
	}
}

func (r *modelReader) readGeneration(header map[string]string) {
	raw, err := base64.RawURLEncoding.DecodeString(header["SchemaStudio.Generation"])
	var records []schema.GeneratedObject
	if err != nil || len(raw) == 0 || json.Unmarshal(raw, &records) != nil {
		return
	}
	targets := map[string]string{}
	raw, err = base64.RawURLEncoding.DecodeString(header["SchemaStudio.GenerationTargets"])
	if err != nil || len(raw) == 0 || json.Unmarshal(raw, &targets) != nil || len(targets) == 0 {
		// Earlier exports stored only the original in-memory IDs.
		r.model.Generation = records
		return
	}
	xmlIDs := make(map[string]string, len(r.objects))
	for id, object := range r.objects {
		if objectID := object.value("ObjectID"); objectID != "" {
			if _, exists := xmlIDs[objectID]; exists {
				xmlIDs[objectID] = ""
			} else {
				xmlIDs[objectID] = id
			}
		}
	}
	for _, record := range records {
		if objectID := targets[record.TargetObject]; objectID != "" {
			record.TargetObject = xmlIDs[objectID]
			if record.TargetObject == "" {
				continue
			}
		}
		r.model.Generation = append(r.model.Generation, record)
	}
}

func (e *element) firstCollectionObject(collection, name string) *element {
	for _, n := range e.collection(collection) {
		if n.tag.Space == "object" && n.tag.Local == name && n.attr("Id") != "" {
			return n
		}
	}
	return nil
}

func unescapeAttribute(s string) string { return html.UnescapeString(s) }

func parseXML(data []byte) (*element, map[string]*element, map[string]string, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(charset string, input io.Reader) (io.Reader, error) {
		switch strings.ToLower(charset) {
		case "utf-16", "utf-16le", "utf-16be", "utf-8", "us-ascii":
			return input, nil
		default:
			return nil, fmt.Errorf("暂不支持 XML 编码 %s", charset)
		}
	}
	stack := []*element{}
	objects := map[string]*element{}
	header := map[string]string{}
	var root *element
	nodes := 0
	for {
		token, err := d.Token()
		if err == io.EOF {
			return root, objects, header, nil
		}
		if err != nil {
			return nil, nil, nil, err
		}
		switch t := token.(type) {
		case xml.Directive:
			return nil, nil, nil, fmt.Errorf("PDM XML 不应包含 DTD")
		case xml.ProcInst:
			if t.Target == "PowerDesigner" {
				for _, match := range processingAttribute.FindAllSubmatch(t.Inst, -1) {
					header[string(match[1])] = unescapeAttribute(string(match[2]))
				}
			} else if t.Target == "SchemaStudio" {
				for _, match := range processingAttribute.FindAllSubmatch(t.Inst, -1) {
					header["SchemaStudio."+string(match[1])] = unescapeAttribute(string(match[2]))
				}
			}
		case xml.StartElement:
			nodes++
			if len(stack) >= 80 || nodes > 1000000 {
				return nil, nil, nil, fmt.Errorf("XML 对象过多或层级过深")
			}
			e := &element{tag: t.Name, attrs: t.Attr}
			if t.Name.Space == "object" {
				if id := e.attr("Id"); id != "" {
					if objects[id] != nil {
						return nil, nil, nil, fmt.Errorf("对象 %q 的标识重复", id)
					}
					objects[id] = e
				}
			}
			if len(stack) == 0 {
				if root != nil {
					return nil, nil, nil, fmt.Errorf("XML 包含多个根节点")
				}
				root = e
			} else {
				parent := stack[len(stack)-1]
				parent.children = append(parent.children, e)
			}
			stack = append(stack, e)
		case xml.CharData:
			if len(stack) > 0 && stack[len(stack)-1].tag.Space == "attribute" {
				stack[len(stack)-1].text += string(t)
			}
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		}
	}
}

func dialect(target string) string {
	lower := strings.ToLower(target)
	switch {
	case strings.Contains(lower, "dameng"), strings.Contains(lower, "达梦"), lower == "dm8":
		return "dameng"
	case strings.Contains(lower, "postgre"):
		return "postgres"
	case strings.Contains(lower, "mysql"), strings.Contains(lower, "mariadb"):
		return "mysql"
	case strings.Contains(lower, "oracle"):
		return "oracle"
	case strings.Contains(lower, "sql server"), strings.Contains(lower, "mssql"):
		return "sqlserver"
	case strings.Contains(lower, "sqlite"):
		return "sqlite"
	case strings.Contains(lower, "hana"):
		return "hana"
	default:
		return "ansi"
	}
}

type modelReader struct {
	model      *schema.Model
	objects    map[string]*element
	references []contained
	diagrams   []contained
}

func (r *modelReader) remember(key string, ob *element) {
	if id := ob.value("ObjectID"); id != "" {
		r.model.Source.ObjectIDs[key] = id
	}
}

func (r *modelReader) warn(s string) {
	if len(r.model.Source.Warnings) < 100 {
		r.model.Source.Warnings = append(r.model.Source.Warnings, s)
	}
}

type contained struct {
	object    *element
	packageID string
}

func objectCode(ob *element) string {
	if code := ob.value("Code"); code != "" {
		return code
	}
	return ob.value("Name")
}

func dataType(ob *element) string {
	typ, size := ob.value("DataType"), ob.value("Length")
	if strings.Contains(typ, "(") || size == "" || size == "0" || !needsSize(typ) {
		return typ
	}
	if precision := ob.value("Precision"); precision != "" && precision != "0" {
		size += "," + precision
	}
	return typ + "(" + size + ")"
}

func (r *modelReader) owner(ob *element) string {
	if owner := r.objects[ob.link("Owner")]; owner != nil {
		code := objectCode(owner)
		r.remember("owner:"+code, owner)
		return code
	}
	return ""
}

func (r *modelReader) readContainer(container *element, packageID string) {
	r.readAdvanced(container, packageID, "Sequences", "Synonyms", "Procedures", "Functions", "Users", "Roles", "Groups",
		"DefaultGroups", "Tablespaces", "Storages", "DatabasePackages", "Facts", "Dimensions", "Cubes", "MultidimensionalDiagrams",
		"BusinessRules", "DataSources", "Mappings", "Denormalizations", "Transformations", "CubeDimensionAssociations",
		"GenerationOrigins", "GeneratedModels", "SourceModels")
	for _, obj := range container.collection("PhysicalDiagrams") {
		r.diagrams = append(r.diagrams, contained{obj, packageID})
	}
	for _, obj := range container.collection("References") {
		r.references = append(r.references, contained{obj, packageID})
	}
	for _, ob := range container.collection("Domains") {
		if ob.tag.Local == "Shortcut" {
			r.readObject(ob, packageID, "Domains")
			continue
		}
		if ob.attr("Id") == "" {
			r.warn("存在外部域快捷方式")
			continue
		}
		d := schema.Domain{ID: ob.attr("Id"), Name: ob.value("Name"), Code: objectCode(ob),
			Comment: ob.value("Comment"), Type: dataType(ob), Default: ob.value("DefaultValue"),
			Required: ob.value("Mandatory") == "1" || ob.value("Domain.Mandatory") == "1",
			Check:    ob.value("CheckConstraint"), PackageID: packageID}
		r.model.Domains = append(r.model.Domains, d)
		r.remember(domainID(d.ID), ob)
	}
	for _, ob := range container.collection("Tables") {
		if ob.tag.Local == "Shortcut" {
			r.readObject(ob, packageID, "Tables")
			continue
		}
		if ob.tag.Local != "Table" || ob.attr("Id") == "" {
			r.warn("存在外部表快捷方式，未载入外部模型")
			continue
		}
		t := schema.Table{ID: ob.attr("Id"), Name: ob.value("Name"), Code: objectCode(ob),
			Comment: ob.value("Comment"), Owner: r.owner(ob), PackageID: packageID, PhysicalOptions: ob.value("PhysicalOptions")}
		r.remember(tableID(t.ID), ob)
		r.readAdvanced(ob, t.ID, "Triggers", "Procedures", "Partitions", "Permissions", "Mappings", "BusinessRules")
		for _, a := range ob.collection("Columns") {
			if a.tag.Local != "Column" || a.attr("Id") == "" {
				continue
			}
			r.remember(columnID(a.attr("Id")), a)
			t.Columns = append(t.Columns, schema.Column{
				ID: a.attr("Id"), Name: a.value("Name"), Code: objectCode(a), Type: dataType(a),
				Comment: a.value("Comment"), Default: a.value("DefaultValue"), DomainID: a.link("Domain"),
				Required: a.value("Column.Mandatory") == "1" || a.value("Mandatory") == "1",
				Identity: a.value("Identity") == "1", SequenceID: a.link("Sequence"),
			})
		}
		if key := r.objects[ob.link("PrimaryKey")]; key != nil {
			t.PrimaryKey = keyColumns(key)
			r.remember("pk:"+t.ID, key)
			t.PrimaryKeyName = key.value("Code")
		}
		keys := map[string]bool{}
		for _, key := range ob.collection("Keys") {
			id := key.attr("Id")
			if id == "" || id == ob.link("PrimaryKey") {
				continue
			}
			t.Keys = append(t.Keys, schema.Key{ID: id, Code: objectCode(key), ColumnIDs: keyColumns(key)})
			keys[id] = true
			r.remember("key:"+id, key)
		}
		for _, ix := range ob.collection("Indexes") {
			index := schema.Index{ID: ix.attr("Id"), Code: objectCode(ix), Unique: ix.value("Unique") == "1", PhysicalOptions: ix.value("PhysicalOptions")}
			linked := ix.link("LinkedObject")
			if linked != "" && linked == ob.link("PrimaryKey") {
				index.KeyID = "primary"
			} else if keys[linked] {
				index.KeyID = linked
			}
			for _, col := range ix.collection("IndexColumns") {
				if id := col.link("Column"); id != "" {
					index.Terms = append(index.Terms, schema.IndexTerm{
						ColumnID: id, Descending: col.value("SortOrder") == "2",
					})
				}
			}
			if len(index.Terms) > 0 && index.ID != "" {
				t.Indexes = append(t.Indexes, index)
				r.remember(indexID(index.ID), ix)
			} else {
				r.warn(fmt.Sprintf("表 %s 的索引 %s 缺少可导入的字段定义", t.Code, index.Code))
			}
		}
		r.model.Tables = append(r.model.Tables, t)
	}
	for _, collection := range []string{"Views", "MaterializedViews"} {
		for _, ob := range container.collection(collection) {
			if ob.tag.Local == "Shortcut" {
				r.readObject(ob, packageID, collection)
				continue
			}
			if ob.attr("Id") == "" {
				r.warn("存在外部视图快捷方式")
				continue
			}
			r.readView(ob, packageID, collection == "MaterializedViews")
		}
	}
	for _, sub := range container.collection("Packages") {
		if id := sub.attr("Id"); id != "" && sub.tag.Local == "Package" {
			r.model.Packages = append(r.model.Packages, schema.Package{ID: id, Name: sub.value("Name"),
				Code: objectCode(sub), ParentID: packageID, Comment: sub.value("Comment")})
			r.remember(packageKey(id), sub)
			r.readContainer(sub, id)
		}
	}
}

func (r *modelReader) readView(ob *element, packageID string, materialized bool) {
	v := schema.View{ID: ob.attr("Id"), Name: ob.value("Name"), Code: objectCode(ob),
		Comment: ob.value("Comment"), Owner: r.owner(ob), PackageID: packageID}
	for _, tag := range []string{"View.SQLQuery", "MaterializedView.SQLQuery", "SQLQuery", "Query"} {
		if v.Query = ob.value(tag); v.Query != "" {
			break
		}
	}
	kind := strings.ToLower(ob.value("ViewType") + " " + ob.value("Stereotype"))
	v.Materialized = materialized || ob.tag.Local == "MaterializedView" ||
		ob.value("Materialized") == "1" || strings.Contains(kind, "material") || strings.Contains(kind, "summary")
	for _, c := range ob.collection("Columns") {
		if id := c.attr("Id"); id != "" {
			v.Columns = append(v.Columns, schema.Column{ID: id, Name: c.value("Name"), Code: objectCode(c),
				Type: dataType(c), Comment: c.value("Comment")})
			r.remember(columnID(id), c)
		}
	}
	for _, name := range []string{"View.Tables", "View.Views", "Tables", "Views"} {
		for _, ref := range ob.collection(name) {
			id := ref.attr("Ref")
			if id != "" && !slices.Contains(v.Dependencies, id) {
				v.Dependencies = append(v.Dependencies, id)
			}
		}
	}
	r.remember(viewID(v.ID), ob)
	r.readAdvanced(ob, v.ID, "Triggers", "Permissions", "Mappings", "BusinessRules")
	r.model.Views = append(r.model.Views, v)
}

func (r *modelReader) readAdvanced(container *element, parentID string, collections ...string) {
	graph := schema.Graph{Objects: r.model.PhysicalObjects}
	for _, name := range collections {
		for _, node := range container.collection(name) {
			graphReadObject(&graph, node, parentID, name)
		}
	}
	r.model.PhysicalObjects = graph.Objects
}

func (r *modelReader) readObject(node *element, parentID, collection string) {
	graph := schema.Graph{Objects: r.model.PhysicalObjects}
	graphReadObject(&graph, node, parentID, collection)
	r.model.PhysicalObjects = graph.Objects
}

func (r *modelReader) resolveLinks() {
	for i := range r.model.Tables {
		t := &r.model.Tables[i]
		for j := range t.Columns {
			c := &t.Columns[j]
			if c.DomainID == "" || r.model.Domain(c.DomainID) != nil {
				continue
			}
			if d := r.objects[c.DomainID]; d != nil && c.Type == "" {
				c.Type = dataType(d)
			}
			r.warn(fmt.Sprintf("字段 %s.%s 的域来自外部模型", t.Label(), c.Code))
			c.DomainID = ""
		}
	}
	for i := range r.model.Views {
		v := &r.model.Views[i]
		v.Dependencies = slices.DeleteFunc(v.Dependencies, func(id string) bool {
			if r.model.Table(id) != nil || r.model.View(id) != nil {
				return false
			}
			r.warn(fmt.Sprintf("视图 %s 存在外部依赖对象 %s", v.Label(), id))
			return true
		})
	}
	r.readReferences()
}

func needsSize(typ string) bool {
	switch strings.ToLower(typ) {
	case "char", "character", "varchar", "nchar", "nvarchar", "varchar2", "nvarchar2", "numeric", "decimal", "binary", "varbinary":
		return true
	}
	return false
}

func keyColumns(key *element) []string {
	var columns []string
	for _, col := range key.collection("Key.Columns") {
		if id := col.attr("Ref"); id != "" {
			columns = append(columns, id)
		}
	}
	return columns
}

func (r *modelReader) readReferences() {
	for _, entry := range r.references {
		ob := entry.object
		if ob.attr("Id") == "" {
			continue
		}
		ref := schema.Reference{
			ID: ob.attr("Id"), Code: ob.value("Code"), Cardinality: ob.value("Cardinality"),
			Child: ob.link("ChildTable"), Parent: ob.link("ParentTable"), PackageID: entry.packageID,
		}
		if ref.Code == "" {
			ref.Code = ob.value("Name")
		}
		if r.model.Table(ref.Child) == nil || r.model.Table(ref.Parent) == nil {
			r.warn(fmt.Sprintf("外键 %s 的一端来自外部模型或非表对象", ref.Code))
			continue
		}
		r.remember(refID(ref.ID), ob)
		ref.OnDelete = r.action(ob.value("DeleteConstraint"), ref.Code)
		ref.OnUpdate = r.action(ob.value("UpdateConstraint"), ref.Code)
		for _, join := range ob.collection("Joins") {
			parent, child := join.link("Object1"), join.link("Object2")
			ref.Pairs = append(ref.Pairs, schema.Pair{Child: child, Parent: parent})
		}
		r.model.References = append(r.model.References, ref)
	}
}

func (r *modelReader) action(value, ref string) string {
	switch value {
	case "", "0", "NO ACTION":
		return "NO ACTION"
	case "1", "RESTRICT":
		return "RESTRICT"
	case "2", "CASCADE":
		return "CASCADE"
	case "3", "SET NULL":
		return "SET NULL"
	case "4", "SET DEFAULT":
		return "SET DEFAULT"
	default:
		r.warn(fmt.Sprintf("外键 %s 的 PowerDesigner 约束值 %q 需要在导出 SQL 前复核", ref, value))
		return "PDM:" + value
	}
}

func (r *modelReader) readDiagrams(container *element) {
	r.model.Layout()
	if len(r.diagrams) == 0 {
		return
	}
	tables := make(map[string]*schema.Table, len(r.model.Tables))
	views := make(map[string]bool, len(r.model.Views))
	for i := range r.model.Tables {
		t := &r.model.Tables[i]
		tables[t.ID] = t
	}
	for _, v := range r.model.Views {
		views[v.ID] = true
	}
	for _, obj := range r.model.PhysicalObjects {
		if obj.IsTableShortcut() {
			views[obj.ID] = true
		}
	}
	defaultID := container.link("DefaultDiagram")
	for _, entry := range r.diagrams {
		ob := entry.object
		id := ob.attr("Id")
		if id == "" {
			continue
		}
		d := schema.Diagram{ID: id, Name: ob.value("Name"), Code: objectCode(ob),
			PackageID: entry.packageID, Symbols: []schema.Symbol{}}
		r.remember(diagramKey(id), ob)
		visible, links := map[string]bool{}, map[string]bool{}
		var widths []float64
		minX, minY := math.Inf(1), math.Inf(1)
		for _, s := range ob.collection("Symbols") {
			objectID := s.link("Object")
			if s.tag.Local == "ReferenceSymbol" {
				links[objectID] = true
				continue
			}
			if visible[objectID] || (tables[objectID] == nil && !views[objectID]) {
				continue
			}
			values := number.FindAllString(s.value("Rect"), -1)
			if len(values) != 4 {
				continue
			}
			rect := [4]float64{}
			for i, value := range values {
				rect[i], _ = strconv.ParseFloat(value, 64)
			}
			width := math.Abs(rect[2] - rect[0])
			if width < 1 || width > 1e8 {
				continue
			}
			point := schema.Point{X: min(rect[0], rect[2]), Y: min(rect[1], rect[3])}
			d.Symbols = append(d.Symbols, schema.Symbol{ObjectID: objectID, Position: point})
			visible[objectID] = true
			widths = append(widths, width)
			minX, minY = min(minX, point.X), min(minY, point.Y)
		}
		if len(widths) > 0 {
			slices.Sort(widths)
			scale := float64(schema.CardWidth) / widths[len(widths)/2]
			for i := range d.Symbols {
				p := &d.Symbols[i].Position
				p.X, p.Y = (p.X-minX)*scale, (p.Y-minY)*scale
			}
		}
		for _, r := range r.model.References {
			if links[r.ID] && visible[r.Child] && visible[r.Parent] {
				d.ReferenceIDs = append(d.ReferenceIDs, r.ID)
			}
		}
		r.model.Diagrams = append(r.model.Diagrams, d)
		if id == defaultID {
			r.model.DefaultDiagramID = id
		}
	}
	if len(r.model.Diagrams) > 0 && r.model.DefaultDiagramID == "" {
		r.model.DefaultDiagramID = r.model.Diagrams[0].ID
	}
	if d := r.model.DiagramByID(""); d != nil {
		r.model.Diagram = d.Name
		for _, s := range d.Symbols {
			if t := tables[s.ObjectID]; t != nil {
				t.Position = s.Position
			}
		}
	}
}
