package simul8

import (
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const fileLimit = 32 << 20

type exchange struct {
	XMLName     xml.Name     `xml:"SIMUL8XML"`
	Solution    *solution    `xml:"SolutionXML,omitempty"`
	Parameters  parameters   `xml:"SimulationParameters"`
	Environment *environment `xml:"Environment,omitempty"`
	Objects     []simObject  `xml:"SimulationObjects>SimulationObject"`
	Graphics    *graphics    `xml:"GraphicsObjects,omitempty"`
	Currency    string       `xml:"FileParameters>Currency,omitempty"`
}

type environment struct {
	Arrows string `xml:"AlwaysShowArrows"`
	Speed  string `xml:"Clock>Speed"`
	Style  string `xml:"Clock>Style"`
}

type graphics struct {
	Window window `xml:"WindowObjects>SIMUL8Window"`
}

type window struct {
	ID   string `xml:"ID,attr"`
	Name string `xml:"Name,attr"`
}

type parameters struct {
	Time   string   `xml:"Units>Time"`
	Period string   `xml:"ResultsCollectionPeriod,omitempty"`
	Money  *finance `xml:"Finance,omitempty"`
}

type solution struct {
	ID         string `xml:"ObjectID,omitempty"`
	Type       string `xml:"BPMtype,omitempty"`
	Name       string `xml:"BPMName,omitempty"`
	Alias      string `xml:"S8Name,omitempty"`
	FolderPath string `xml:"FolderPath,omitempty"`
}

type simObject struct {
	ID        string        `xml:"ID,attr"`
	Name      string        `xml:"Name,attr"`
	Type      string        `xml:"Type,attr"`
	Solution  *solution     `xml:"SolutionXML,omitempty"`
	Notes     string        `xml:"Notes,omitempty"`
	WindowID  string        `xml:"Window,omitempty"`
	Display   *display      `xml:"DisplayData,omitempty"`
	Operation *distribution `xml:"OperationTimeSampleData,omitempty"`
	Arrival   *distribution `xml:"InterArrivalTimeSampleData,omitempty"`
	Capacity  string        `xml:"MaxConts,omitempty"`
	Initial   string        `xml:"InitialConts,omitempty"`
	MinWait   string        `xml:"Min_wait_timeCalc,omitempty"`
	UseLimit  string        `xml:"Uselimit,omitempty"`
	Priority  string        `xml:"Priority,omitempty"`
	Release   string        `xml:"Relresources,omitempty"`
	Money     *finance      `xml:"Finance,omitempty"`
	Input     []route       `xml:"InputList>Link"`
	Output    []route       `xml:"OutputList>Link"`
	InMode    string        `xml:"InRoutemode,omitempty"`
	OutMode   string        `xml:"Routemode,omitempty"`
	Assemble  string        `xml:"Collect_assemble,omitempty"`
	Resources []resource    `xml:"ResourceList>ResourceItem"`
}

type display struct {
	Type string `xml:"Displaytype,omitempty"`
	X1   string `xml:"X1"`
	Y1   string `xml:"Y1"`
	X2   string `xml:"X2"`
	Y2   string `xml:"Y2"`
}

type distribution struct {
	Rates      string `xml:"Userates,omitempty"`
	A          string `xml:"DistParam1"`
	B          string `xml:"DistParam2"`
	C          string `xml:"DistParam3,omitempty"`
	D          string `xml:"DistParam4,omitempty"`
	Code       string `xml:"DistribType"`
	Referenced string `xml:"ReferencedDistribution,omitempty"`
}

type finance struct {
	Capital string `xml:"CapitalCost,omitempty"`
	Unit    string `xml:"UnitCost,omitempty"`
	Time    string `xml:"TimeCost,omitempty"`
	Cost    string `xml:"OverheadCost,omitempty"`
	Revenue string `xml:"OverheadRevenue,omitempty"`
}

type route struct {
	Target   string `xml:"ObjectID"`
	Percent  string `xml:"Percent,omitempty"`
	Required string `xml:"Requnits,omitempty"`
	Transit  string `xml:"Transitlink,omitempty"`
}

type resource struct {
	ID       string `xml:"Resource"`
	Position int    `xml:"Position,attr"`
	Minimum  string `xml:"MinNumber,omitempty"`
	Maximum  string `xml:"MaxNumber,omitempty"`
	Mode     string `xml:"HoldOrReleaseCode,omitempty"`
	Purpose  string `xml:"PurposeCode,omitempty"`
}

func Open(path string) (schema.Model, error) {
	file, err := os.Open(path)
	if err != nil {
		return schema.Model{}, err
	}
	defer file.Close()
	return Read(file, strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
}

func Read(reader io.Reader, name string) (schema.Model, error) {
	input := &io.LimitedReader{R: reader, N: fileLimit + 1}
	dec := xml.NewDecoder(input)
	var doc exchange
	if err := dec.Decode(&doc); err != nil {
		return schema.Model{}, fmt.Errorf("无法读取 SIMUL8 XS8 XML：%w", err)
	}
	for {
		token, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return schema.Model{}, fmt.Errorf("XS8 XML 结尾无效：%w", err)
		}
		switch token := token.(type) {
		case xml.CharData:
			if strings.TrimSpace(string(token)) == "" {
				continue
			}
		case xml.Comment, xml.ProcInst:
			continue
		}
		return schema.Model{}, fmt.Errorf("XS8 在模型外包含其他内容")
	}
	if input.N <= 0 || len(doc.Objects) > 20000 {
		return schema.Model{}, fmt.Errorf("XS8 文件超过 32 MB 或 20000 个仿真对象")
	}
	return toModel(doc, name)
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func number(value string) (float64, bool) {
	x, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return x, err == nil && !math.IsInf(x, 0) && !math.IsNaN(x)
}

func decimal(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
