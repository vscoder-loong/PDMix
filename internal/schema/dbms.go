package schema

type DBMS struct {
	Name     string              `json:"name"`
	Code     string              `json:"code"`
	Family   string              `json:"family"`
	File     string              `json:"file"`
	ObjectID string              `json:"objectID"`
	Dialect  string              `json:"dialect"`
	Items    map[string]DBMSItem `json:"items"`
}

type DBMSItem struct {
	ID      string `json:"id"`
	Value   string `json:"value"`
	Comment string `json:"comment,omitempty"`
}

func (m Model) DBMSValue(path string) string {
	if m.DBMS == nil {
		return ""
	}
	return m.DBMS.Items[path].Value
}
