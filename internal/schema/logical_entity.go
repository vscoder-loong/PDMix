package schema

func logicalEntityTable(entity Object, fields []Object, objects map[string]Object, options *GenerationOptions) Table {
	table := Table{ID: entity.ID, Name: entity.Name(), Code: entity.Code(), Comment: entity.Attributes["Comment"]}
	for _, field := range fields {
		if field.Class != "EntityAttribute" {
			continue
		}
		item := objects[field.Link("DataItem")]
		name, code := field.Name(), field.Code()
		if field.Attributes["Name"] == "" && item.ID != "" {
			name = item.Name()
		}
		if field.Attributes["Code"] == "" && item.ID != "" {
			code = item.Code()
		}
		attrs := field.Attributes
		if attrs["DataType"] == "" && item.Attributes["DataType"] != "" {
			attrs = item.Attributes
		}
		domain := field.Link("Domain")
		if domain == "" {
			domain = item.Link("Domain")
		}
		typ := attrs["DataType"]
		if options != nil && (typ != "" || domain == "") {
			typ = relType(typ, attrs, options.TypeMap)
		}
		table.Columns = append(table.Columns, Column{ID: field.ID, Name: name, Code: code, Type: typ,
			DomainID: domain, Required: field.Attributes["BaseAttribute.Mandatory"] == "1" ||
				field.Attributes["LogicalAttribute.Mandatory"] == "1",
			Default: attrs["DefaultValue"], Comment: attrs["Comment"]})
	}
	primary := entity.Link("PrimaryIdentifier")
	for _, identifier := range fields {
		if identifier.Class != "Identifier" {
			continue
		}
		var columns []string
		for _, ref := range identifier.References["Identifier.Attributes"] {
			if table.Column(ref.ID) != nil {
				columns = append(columns, ref.ID)
			}
		}
		if len(columns) == 0 {
			continue
		}
		if identifier.ID == primary || (primary == "" && len(table.PrimaryKey) == 0) {
			table.PrimaryKey, table.PrimaryKeyName = columns, identifier.Code()
		} else {
			table.Keys = append(table.Keys, Key{ID: identifier.ID, Code: identifier.Code(), ColumnIDs: columns})
		}
	}
	return table
}
