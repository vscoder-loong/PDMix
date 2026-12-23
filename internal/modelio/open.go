package modelio

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/bpel"
	"github.com/vscoder-loong/PDMix/internal/bpmn"
	"github.com/vscoder-loong/PDMix/internal/erwin"
	"github.com/vscoder-loong/PDMix/internal/pdm"
	"github.com/vscoder-loong/PDMix/internal/schema"
	"github.com/vscoder-loong/PDMix/internal/simul8"
	"github.com/vscoder-loong/PDMix/internal/sqlmodel"
	"github.com/vscoder-loong/PDMix/internal/uml"
	"github.com/vscoder-loong/PDMix/internal/visio"
	"github.com/vscoder-loong/PDMix/internal/wordrqm"
	"github.com/vscoder-loong/PDMix/internal/xmlmodel"
)

func Open(path string) (schema.Model, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".erx":
		models, err := erwin.Open(path, erwin.Options{})
		if err != nil {
			return schema.Model{}, err
		}
		return models[0], nil
	case ".bpmn", ".bpmn2":
		return bpmn.Open(path)
	case ".bpel", ".wsbpel":
		return bpel.Open(path)
	case ".docx":
		return wordrqm.Open(path, "both")
	case ".xsd", ".dtd", ".xdr":
		return xmlmodel.Open(path)
	case ".vsdx", ".vdx":
		return visio.Open(path, "")
	case ".xmi", ".uml":
		return uml.Open(path)
	case ".mdl":
		return uml.OpenRose(path)
	case ".xs8":
		return simul8.Open(path)
	case ".cdm", ".ldm", ".bpm", ".eam", ".oom", ".xsm", ".dmm", ".rqm", ".fem", ".prj":
		return pdm.OpenGraph(path)
	case ".pdm":
		return pdm.FromFile(path)
	case ".sql", ".txt":
		return sqlmodel.FromSQL(path)
	case ".sqlite", ".sqlite3", ".db":
		return sqlmodel.FromSQLite(path)
	default:
		file, err := os.Open(path)
		if err != nil {
			return schema.Model{}, err
		}
		defer file.Close()
		const limit = 64 << 20
		data, err := io.ReadAll(io.LimitReader(file, limit+1))
		if err != nil {
			return schema.Model{}, err
		}
		if len(data) > limit {
			return schema.Model{}, fmt.Errorf("模型文件超过 64 MB")
		}
		return schema.Decode(data)
	}
}
