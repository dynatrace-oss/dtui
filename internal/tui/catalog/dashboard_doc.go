package catalog

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// DashboardWildcardToken is the sentinel Dynatrace persists in a variable's
// defaultValue to mean "all options selected" without colliding with a literal
// "*" option value.
const DashboardWildcardToken = "3420b2ac-f1cf-4b24-b62d-61ba1ba8ed05*"

// DashboardGridCols is the width of a Dynatrace dashboard layout grid.
const DashboardGridCols = 24

const DashboardDocSupportedVersion = 22
const DashboardDocMinimumSupportedVersion = 19

// DashboardDoc is the parsed JSON body of a Dynatrace dashboard document
// (document API, type=="dashboard").
type DashboardDoc struct {
	Version     int                        `json:"version"`
	Variables   []DashboardVariable        `json:"variables"`
	Tiles       map[string]DashboardTile   `json:"tiles"`
	Layouts     map[string]DashboardLayout `json:"layouts"`
	Settings    DashboardSettings          `json:"settings"`
	BaseQueries []DashboardBaseQuery       `json:"baseQueries,omitempty"`
	Content     DashboardDocContent        `json:"content,omitempty"`
}

func (d *DashboardDoc) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw == nil {
		return fmt.Errorf("dashboard document must be a JSON object")
	}
	*d = DashboardDoc{}

	if value, ok := raw["version"]; ok {
		var version float64
		if err := json.Unmarshal(value, &version); err == nil && !math.IsNaN(version) && !math.IsInf(version, 0) {
			rounded := math.Round(version)
			maxInt := int(^uint(0) >> 1)
			minInt := -maxInt - 1
			if rounded >= float64(minInt) && rounded < float64(maxInt) {
				d.Version = int(rounded)
			}
		}
	}
	if value, ok := raw["variables"]; ok {
		if !dashboardJSONNull(value) && !dashboardJSONShape(value, '[') {
			return fmt.Errorf("variables must be a JSON array")
		}
		if !dashboardJSONNull(value) {
			var entries []json.RawMessage
			if err := json.Unmarshal(value, &entries); err != nil {
				return err
			}
			d.Variables = make([]DashboardVariable, 0, len(entries))
			for index, entry := range entries {
				if !dashboardJSONShape(entry, '{') {
					return dashboardWantError(fmt.Sprintf("variables[%d]", index), "object", entry)
				}
				var variable DashboardVariable
				if err := json.Unmarshal(entry, &variable); err != nil {
					return fmt.Errorf("variables[%d]: %w", index, err)
				}
				d.Variables = append(d.Variables, variable)
			}
		}
	}
	if value, ok := raw["tiles"]; ok {
		if !dashboardJSONNull(value) && !dashboardJSONShape(value, '{') {
			return fmt.Errorf("tiles must be a JSON object")
		}
		if !dashboardJSONNull(value) {
			var entries map[string]json.RawMessage
			if err := json.Unmarshal(value, &entries); err != nil {
				return err
			}
			d.Tiles = make(map[string]DashboardTile, len(entries))
			for id, entry := range entries {
				if !dashboardJSONShape(entry, '{') {
					continue
				}
				var tile DashboardTile
				if err := json.Unmarshal(entry, &tile); err != nil {
					return err
				}
				d.Tiles[id] = tile
			}
		}
	}
	if value, ok := raw["layouts"]; ok {
		if !dashboardJSONNull(value) && !dashboardJSONShape(value, '{') {
			return fmt.Errorf("layouts must be a JSON object")
		}
		if !dashboardJSONNull(value) {
			var entries map[string]json.RawMessage
			if err := json.Unmarshal(value, &entries); err != nil {
				return err
			}
			d.Layouts = make(map[string]DashboardLayout, len(entries))
			for id, entry := range entries {
				if !dashboardJSONShape(entry, '{') {
					continue
				}
				var layout DashboardLayout
				if err := json.Unmarshal(entry, &layout); err != nil {
					return err
				}
				d.Layouts[id] = layout
			}
		}
	}
	if value, ok := raw["settings"]; ok {
		settings, err := decodeDashboardSettings(value)
		if err != nil {
			return err
		}
		d.Settings = settings
	}
	if value, ok := raw["baseQueries"]; ok {
		baseQueries, err := decodeDashboardBaseQueries(value, "baseQueries")
		if err != nil {
			return err
		}
		d.BaseQueries = baseQueries
	}
	if value, ok := raw["content"]; ok {
		content, err := decodeDashboardDocContent(value)
		if err != nil {
			return err
		}
		d.Content = content
	}
	return nil
}

type DashboardDocContent struct {
	BaseQueries []DashboardBaseQuery `json:"baseQueries,omitempty"`
}

// DashboardSettings carries optional dashboard-level settings.
type DashboardSettings struct {
	DefaultTimeframe *DashboardDefaultTimeframe `json:"defaultTimeframe,omitempty"`
	DefaultSegments  DashboardSegmentsConfig    `json:"defaultSegments,omitempty"`
}

func (s *DashboardSettings) UnmarshalJSON(data []byte) error {
	settings, err := decodeDashboardSettings(data)
	*s = settings
	return err
}

// DashboardTile is one tile on a dashboard ("data", "markdown", "code", "slo").
type DashboardTile struct {
	Type                  string                   `json:"type"`
	DecodeErr             string                   `json:"-"`
	SettingDrops          []string                 `json:"-"`
	Title                 string                   `json:"title"`
	Description           string                   `json:"description,omitempty"`
	Content               string                   `json:"content,omitempty"`       // markdown tile
	Query                 string                   `json:"query,omitempty"`         // data tile
	Input                 string                   `json:"input,omitempty"`         // code / slo tile
	Visualization         string                   `json:"visualization,omitempty"` // data / code tile
	VisualizationSettings DashboardVizSettings     `json:"visualizationSettings,omitempty"`
	QuerySettings         DashboardQuerySettings   `json:"querySettings,omitempty"`
	Timeframe             *DashboardTileTimeframe  `json:"timeframe,omitempty"`
	Segments              DashboardTileSegments    `json:"segments,omitempty"`
	SingleValue           *DashboardSingleValueCfg `json:"singleValue,omitempty"`
	BaseQueryKey          string                   `json:"baseQueryKey,omitempty"`
}

func (t *DashboardTile) UnmarshalJSON(data []byte) error {
	*t = DashboardTile{}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil || values == nil {
		return err
	}
	for _, field := range []struct {
		name string
		dst  *string
	}{
		{name: "type", dst: &t.Type},
		{name: "query", dst: &t.Query},
		{name: "input", dst: &t.Input},
		{name: "baseQueryKey", dst: &t.BaseQueryKey},
	} {
		if raw, ok := values[field.name]; ok {
			if err := decodeDashboardString(raw, field.name, field.dst); err != nil {
				t.setDecodeErr(err)
			}
		}
	}
	if raw, ok := values["querySettings"]; ok {
		if err := decodeDashboardQuerySettings(raw, &t.QuerySettings); err != nil {
			t.setDecodeErr(err)
		}
	}
	if raw, ok := values["timeframe"]; ok {
		var timeframe DashboardTileTimeframe
		if err := decodeDashboardTileTimeframe(raw, "timeframe", &timeframe); err != nil {
			t.setDecodeErr(err)
		} else {
			t.Timeframe = &timeframe
		}
	}
	if raw, ok := values["segments"]; ok {
		var segments DashboardTileSegments
		if err := decodeDashboardTileSegments(raw, "segments", &segments); err != nil {
			t.setDecodeErr(err)
		} else {
			t.Segments = segments
		}
	}
	for _, field := range []struct {
		name string
		dst  reflect.Value
	}{
		{name: "title", dst: reflect.ValueOf(&t.Title).Elem()},
		{name: "description", dst: reflect.ValueOf(&t.Description).Elem()},
		{name: "content", dst: reflect.ValueOf(&t.Content).Elem()},
		{name: "visualization", dst: reflect.ValueOf(&t.Visualization).Elem()},
		{name: "visualizationSettings", dst: reflect.ValueOf(&t.VisualizationSettings).Elem()},
		{name: "singleValue", dst: reflect.ValueOf(&t.SingleValue).Elem()},
	} {
		if raw, ok := values[field.name]; ok {
			decodeLenientInto(raw, field.dst, field.name, &t.SettingDrops)
		}
	}
	return nil
}

func (t *DashboardTile) setDecodeErr(err error) {
	if t.DecodeErr == "" && err != nil {
		t.DecodeErr = err.Error()
	}
}

// DashboardSegmentsConfig carries the optional dashboard-level segment set.
type DashboardSegmentsConfig struct {
	Enabled bool
	Value   []DashboardSegmentRef
}

func (s *DashboardSegmentsConfig) UnmarshalJSON(data []byte) error {
	*s = DashboardSegmentsConfig{}
	return decodeDashboardSegmentsConfig(data, "defaultSegments", s)
}

// DashboardTileSegments carries a tile-level segment selection.
type DashboardTileSegments struct {
	Enabled bool
	Value   []DashboardSegmentRef
}

func (s *DashboardTileSegments) UnmarshalJSON(data []byte) error {
	*s = DashboardTileSegments{}
	return decodeDashboardTileSegments(data, "segments", s)
}

// DashboardSegmentRef is a tolerant representation of a query filter segment.
type DashboardSegmentRef struct {
	ID        string
	Variables []DashboardSegmentVariable
}

func (s *DashboardSegmentRef) UnmarshalJSON(data []byte) error {
	*s = DashboardSegmentRef{}
	return decodeDashboardSegmentRef(data, "segment", s)
}

// DashboardSegmentVariable represents one binding in a dashboard segment.
type DashboardSegmentVariable struct {
	Name   string
	Values []string
}

func (v *DashboardSegmentVariable) UnmarshalJSON(data []byte) error {
	*v = DashboardSegmentVariable{}
	decoded, err := decodeDashboardSegmentVariable(data, "segment.variables")
	if err != nil {
		return err
	}
	*v = decoded
	return nil
}

// DashboardSegmentsForTile resolves the tile selection override. The global
// session selection is always retained; an enabled tile selection takes
// precedence over dashboard defaults, including when the tile set is empty.
func DashboardSegmentsForTile(tile DashboardTile, settings DashboardSettings, global []DashboardSegmentRef) []DashboardSegmentRef {
	out := append([]DashboardSegmentRef(nil), global...)
	selected := settings.DefaultSegments
	if tile.Segments.Enabled {
		selected = DashboardSegmentsConfig{Enabled: true, Value: tile.Segments.Value}
	}
	if selected.Enabled {
		out = append(out, selected.Value...)
	}
	return out
}

// DashboardBaseQuery is a reusable query referenced by data tiles.
type DashboardBaseQuery struct {
	Key   string `json:"key"`
	Query string `json:"query"`
}

// DashboardQuerySettings holds per-tile DQL execution limits.
type DashboardQuerySettings struct {
	MaxResultRecords       int64   `json:"maxResultRecords,omitempty"`
	DefaultScanLimitGbytes float64 `json:"defaultScanLimitGbytes,omitempty"`
}

// DashboardVizSettings captures the subset of visualizationSettings used by
// terminal renderers.
type DashboardVizSettings struct {
	SingleValue     *DashboardSingleValueCfg  `json:"singleValue,omitempty"`
	ChartSettings   *DashboardChartCfg        `json:"chartSettings,omitempty"`
	Table           *DashboardTableCfg        `json:"table,omitempty"`
	Thresholds      []DashboardThreshold      `json:"thresholds,omitempty"`
	UnitsOverrides  []DashboardUnitOverride   `json:"unitsOverrides,omitempty"`
	DataMapping     *DashboardDataMapping     `json:"dataMapping,omitempty"`
	Coloring        *DashboardColoring        `json:"coloring,omitempty"`
	ValueBoundaries *DashboardValueBoundaries `json:"valueBoundaries,omitempty"`
	Label           *DashboardLabel           `json:"label,omitempty"`
	Legend          *DashboardLegend          `json:"legend,omitempty"`
	Honeycomb       *DashboardHoneycomb       `json:"honeycomb,omitempty"`
	Histogram       *DashboardHistogram       `json:"histogram,omitempty"`
	Axes            *DashboardAxes            `json:"axes,omitempty"`
	MapView         map[string]any            `json:"mapView,omitempty"`
}

// DashboardSingleValueCfg configures a singleValue tile.
type DashboardSingleValueCfg struct {
	ShowLabel            *bool                       `json:"showLabel,omitempty"`
	Label                string                      `json:"label,omitempty"`
	RecordField          string                      `json:"recordField,omitempty"`
	Autoscale            bool                        `json:"autoscale,omitempty"`
	ColorThresholdTarget string                      `json:"colorThresholdTarget,omitempty"`
	PrefixIcon           string                      `json:"prefixIcon,omitempty"`
	Trend                *DashboardTrend             `json:"trend,omitempty"`
	SparklineSettings    *DashboardSparklineSettings `json:"sparklineSettings,omitempty"`
}

// DashboardChartCfg configures lineChart/areaChart/barChart/categoricalBarChart.
type DashboardChartCfg struct {
	FieldMapping                *DashboardChartFieldMapping   `json:"fieldMapping,omitempty"`
	BandChartSettings           *DashboardBandChartSettings   `json:"bandChartSettings,omitempty"`
	CircleChartSettings         *DashboardCircleChartCfg      `json:"circleChartSettings,omitempty"`
	CategoricalBarChartSettings *DashboardCategoricalChartCfg `json:"categoricalBarChartSettings,omitempty"`
	HiddenLegendFields          []string                      `json:"hiddenLegendFields,omitempty"`
}

type DashboardBandChartSettings struct {
	Lower string `json:"lower,omitempty"`
	Upper string `json:"upper,omitempty"`
}

type DashboardCircleChartCfg struct {
	GroupingThresholdType  string  `json:"groupingThresholdType,omitempty"`
	GroupingThresholdValue float64 `json:"groupingThresholdValue,omitempty"`
	ValueType              string  `json:"valueType,omitempty"`
}

type DashboardCategoricalChartCfg struct {
	CategoryAxis      DashboardStringList `json:"categoryAxis,omitempty"`
	ValueAxis         DashboardStringList `json:"valueAxis,omitempty"`
	Layout            string              `json:"layout,omitempty"`
	GroupMode         string              `json:"groupMode,omitempty"`
	CategoryAxisLabel string              `json:"categoryAxisLabel,omitempty"`
	ValueAxisLabel    string              `json:"valueAxisLabel,omitempty"`
}

// DashboardStringList accepts either a single field name or a list of names.
type DashboardStringList []string

func (s *DashboardStringList) UnmarshalJSON(data []byte) error {
	*s = nil
	switch dashboardJSONKind(data) {
	case "null":
		return nil
	case "string":
		var single string
		if err := json.Unmarshal(data, &single); err != nil {
			return err
		}
		if single != "" {
			*s = []string{single}
		}
		return nil
	case "array":
		var entries []json.RawMessage
		if err := json.Unmarshal(data, &entries); err != nil {
			return err
		}
		var drops []string
		for index, entry := range entries {
			var value string
			if err := json.Unmarshal(entry, &value); err != nil || dashboardJSONKind(entry) != "string" {
				drops = append(drops, fmt.Sprintf("[%d]", index))
				continue
			}
			*s = append(*s, value)
		}
		return dashboardDropErrorFor(drops)
	default:
		return fmt.Errorf("want string or array, got %s", dashboardJSONKind(data))
	}
}

type DashboardTrend struct {
	TrendType string `json:"trendType,omitempty"`
	IsVisible bool   `json:"isVisible,omitempty"`
}

type DashboardSparklineSettings struct {
	IsVisible *bool `json:"isVisible,omitempty"`
}

// DashboardChartFieldMapping names the value and timestamp fields for a chart.
type DashboardChartFieldMapping struct {
	LeftAxisValues  []string `json:"leftAxisValues,omitempty"`
	RightAxisValues []string `json:"rightAxisValues,omitempty"`
	Timestamp       string   `json:"timestamp,omitempty"`
	Lower           string   `json:"lower,omitempty"`
	Upper           string   `json:"upper,omitempty"`
	LowerField      string   `json:"lowerField,omitempty"`
	UpperField      string   `json:"upperField,omitempty"`
}

// DashboardDataMapping holds displayedFields for charts/tables.
type DashboardDataMapping struct {
	DisplayedFields []string `json:"displayedFields,omitempty"`
	Value           string   `json:"value,omitempty"`
	MinDataField    string   `json:"minDataField,omitempty"`
	MaxDataField    string   `json:"maxDataField,omitempty"`
	BucketValue     string   `json:"bucketValue,omitempty"`
	X               string   `json:"-"`
	Y               string   `json:"-"`
	CountryCode     string   `json:"countryCode,omitempty"`
	Dimension       string   `json:"dimension,omitempty"`
	Nodes           string   `json:"nodes,omitempty"`
	Latitude        string   `json:"latitude,omitempty"`
	Longitude       string   `json:"longitude,omitempty"`
	Radius          string   `json:"radius,omitempty"`
	Latitudes       string   `json:"latitudes,omitempty"`
	Longitudes      string   `json:"longitudes,omitempty"`
	FromLatitude    string   `json:"fromLatitude,omitempty"`
	FromLongitude   string   `json:"fromLongitude,omitempty"`
	ToLatitude      string   `json:"toLatitude,omitempty"`
	ToLongitude     string   `json:"toLongitude,omitempty"`
}

func (m *DashboardDataMapping) UnmarshalJSON(data []byte) error {
	*m = DashboardDataMapping{}
	type plain DashboardDataMapping
	var decoded plain
	var drops []string
	decodeLenientInto(data, reflect.ValueOf(&decoded).Elem(), "dataMapping", &drops)
	*m = DashboardDataMapping(decoded)
	var axes struct {
		X     string `json:"x"`
		Y     string `json:"y"`
		XAxis string `json:"xAxis"`
		YAxis string `json:"yAxis"`
	}
	decodeLenientInto(data, reflect.ValueOf(&axes).Elem(), "dataMapping", &drops)
	m.X = axes.XAxis
	if m.X == "" {
		m.X = axes.X
	}
	m.Y = axes.YAxis
	if m.Y == "" {
		m.Y = axes.Y
	}
	if len(drops) > 0 {
		return dashboardDropErrorFor(dashboardRelativeDropPaths(drops, "dataMapping"))
	}
	return nil
}

type DashboardBound struct {
	Mode  string `json:"mode,omitempty"`
	Value any    `json:"value,omitempty"`
}

type DashboardValueBoundaries struct {
	Min *DashboardBound `json:"min,omitempty"`
	Max *DashboardBound `json:"max,omitempty"`
}

func (b *DashboardValueBoundaries) UnmarshalJSON(data []byte) error {
	*b = DashboardValueBoundaries{}
	if dashboardJSONKind(data) != "object" {
		return fmt.Errorf("value boundaries: want object, got %s", dashboardJSONKind(data))
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	var drops []string
	for _, field := range []struct {
		name string
		dst  **DashboardBound
	}{
		{name: "min", dst: &b.Min},
		{name: "max", dst: &b.Max},
	} {
		value, ok := values[field.name]
		if !ok || dashboardJSONAuto(value) {
			continue
		}
		if dashboardJSONKind(value) != "object" {
			recordDashboardSettingDrop(&drops, "valueBoundaries."+field.name)
			continue
		}
		var bound DashboardBound
		decodeLenientInto(value, reflect.ValueOf(&bound).Elem(), "valueBoundaries."+field.name, &drops)
		*field.dst = &bound
	}
	if len(drops) > 0 {
		return dashboardDropErrorFor(dashboardRelativeDropPaths(drops, "valueBoundaries"))
	}
	return nil
}

type DashboardLabel struct {
	Label     string `json:"label,omitempty"`
	ShowLabel *bool  `json:"showLabel,omitempty"`
}

type DashboardLegend struct {
	ShowLegend *bool `json:"showLegend,omitempty"`
	Ratio      int   `json:"ratio,omitempty"`
}

type DashboardHoneycomb struct {
	DataMappings    DashboardDataMapping `json:"dataMappings,omitempty"`
	DisplayedFields []string             `json:"displayedFields,omitempty"`
	ColorPalette    string               `json:"colorPalette,omitempty"`
	Shape           string               `json:"shape,omitempty"`
}

type DashboardHistogramMapping struct {
	ValueAxis string `json:"valueAxis,omitempty"`
	RangeAxis string `json:"rangeAxis,omitempty"`
}

type DashboardHistogram struct {
	DataMappings    []DashboardHistogramMapping `json:"dataMappings,omitempty"`
	Variant         string                      `json:"variant,omitempty"`
	DisplayedFields []string                    `json:"displayedFields,omitempty"`
}

type DashboardAxis struct {
	Label string          `json:"label,omitempty"`
	Min   *DashboardBound `json:"min,omitempty"`
	Max   *DashboardBound `json:"max,omitempty"`
}

type DashboardAxes struct {
	XAxis *DashboardAxis `json:"xAxis,omitempty"`
	YAxis *DashboardAxis `json:"yAxis,omitempty"`
}

type DashboardColoring struct {
	ColorRules []DashboardColorRule `json:"colorRules,omitempty"`
}

type DashboardColorRule struct {
	ColorMode   string
	Comparator  string
	CustomColor DashboardColorSpec
	Color       DashboardColorSpec
	Field       string
	Value       any
}

func (r *DashboardColorRule) UnmarshalJSON(data []byte) error {
	*r = DashboardColorRule{}
	if dashboardJSONKind(data) != "object" {
		return fmt.Errorf("color rule: want object, got %s", dashboardJSONKind(data))
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var drops []string
	decodeString := func(key string, dst *string) {
		if value, ok := raw[key]; ok {
			if dashboardJSONKind(value) != "string" || json.Unmarshal(value, dst) != nil {
				drops = append(drops, key)
			}
		}
	}
	decodeString("colorMode", &r.ColorMode)
	decodeString("comparator", &r.Comparator)
	decodeString("field", &r.Field)
	decodeColor := func(key string, dst *DashboardColorSpec) {
		if value, ok := raw[key]; ok {
			if err := json.Unmarshal(value, dst); err != nil {
				drops = append(drops, dashboardDropPathsForError(err, key)...)
			}
		}
	}
	decodeColor("color", &r.Color)
	decodeColor("customColor", &r.CustomColor)
	if value, ok := raw["value"]; ok {
		if err := json.Unmarshal(value, &r.Value); err != nil {
			drops = append(drops, "value")
		}
	}
	return dashboardDropErrorFor(drops)
}

// DashboardTableCfg configures table tiles.
type DashboardTableCfg struct {
	EnableSparklines    bool                       `json:"enableSparklines,omitempty"`
	HiddenColumns       DashboardColumnPaths       `json:"hiddenColumns,omitempty"`
	ColumnTypeOverrides []DashboardColTypeOverride `json:"columnTypeOverrides,omitempty"`
	ColumnOrder         []string                   `json:"columnOrder,omitempty"`
	SortBy              DashboardSortSpec          `json:"sortBy,omitempty"`
}

func (t *DashboardTableCfg) UnmarshalJSON(data []byte) error {
	*t = DashboardTableCfg{}
	if dashboardJSONKind(data) != "object" {
		return fmt.Errorf("table: want object, got %s", dashboardJSONKind(data))
	}
	type plain DashboardTableCfg
	var decoded plain
	var drops []string
	decodeLenientInto(data, reflect.ValueOf(&decoded).Elem(), "table", &drops)
	*t = DashboardTableCfg(decoded)
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	filtered := drops[:0]
	for _, drop := range drops {
		if drop != "table.columnOrder" {
			filtered = append(filtered, drop)
		}
	}
	drops = filtered
	if value, ok := values["columnOrder"]; ok {
		var order DashboardStringList
		if err := json.Unmarshal(value, &order); err != nil {
			drops = append(drops, dashboardDropPathsForError(err, "table.columnOrder")...)
		}
		t.ColumnOrder = append([]string(nil), order...)
	}
	if len(drops) > 0 {
		return dashboardDropErrorFor(dashboardRelativeDropPaths(drops, "table"))
	}
	return nil
}

type DashboardColumnPaths [][]string

func (paths *DashboardColumnPaths) UnmarshalJSON(data []byte) error {
	*paths = nil
	if dashboardJSONKind(data) != "array" {
		return fmt.Errorf("hidden columns: want array, got %s", dashboardJSONKind(data))
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		return err
	}
	decoded := make(DashboardColumnPaths, 0, len(entries))
	var drops []string
	for index, entry := range entries {
		switch dashboardJSONKind(entry) {
		case "string":
			var column string
			if json.Unmarshal(entry, &column) == nil {
				decoded = append(decoded, []string{column})
			} else {
				drops = append(drops, fmt.Sprintf("[%d]", index))
			}
		case "array":
			var rawPath []json.RawMessage
			if err := json.Unmarshal(entry, &rawPath); err != nil {
				drops = append(drops, fmt.Sprintf("[%d]", index))
				continue
			}
			path := make([]string, 0, len(rawPath))
			for partIndex, part := range rawPath {
				var column string
				if dashboardJSONKind(part) != "string" || json.Unmarshal(part, &column) != nil {
					drops = append(drops, fmt.Sprintf("[%d][%d]", index, partIndex))
					continue
				}
				path = append(path, column)
			}
			if len(path) > 0 || len(rawPath) == 0 {
				decoded = append(decoded, path)
			}
		default:
			drops = append(drops, fmt.Sprintf("[%d]", index))
		}
	}
	*paths = decoded
	return dashboardDropErrorFor(drops)
}

type DashboardSortSpec struct {
	Field     string `json:"field,omitempty"`
	Direction string `json:"direction,omitempty"`
}

func (s *DashboardSortSpec) UnmarshalJSON(data []byte) error {
	*s = DashboardSortSpec{}
	switch dashboardJSONKind(data) {
	case "null":
		return nil
	case "object":
		var values map[string]json.RawMessage
		if err := json.Unmarshal(data, &values); err != nil {
			return err
		}
		var drops []string
		decode := func(key string, dst *string) {
			if value, ok := values[key]; ok {
				if dashboardJSONKind(value) != "string" || json.Unmarshal(value, dst) != nil {
					drops = append(drops, key)
				}
			}
		}
		decode("field", &s.Field)
		decode("column", func() *string {
			if s.Field == "" {
				return &s.Field
			}
			var ignored string
			return &ignored
		}())
		decode("direction", &s.Direction)
		decode("order", func() *string {
			if s.Direction == "" {
				return &s.Direction
			}
			var ignored string
			return &ignored
		}())
		return dashboardDropErrorFor(drops)
	case "array":
		var entries []json.RawMessage
		if err := json.Unmarshal(data, &entries); err != nil {
			return err
		}
		var drops []string
		set := false
		for index, entry := range entries {
			if dashboardJSONKind(entry) != "object" {
				drops = append(drops, fmt.Sprintf("[%d]", index))
				continue
			}
			var spec DashboardSortSpec
			if err := json.Unmarshal(entry, &spec); err != nil {
				drops = append(drops, dashboardDropPathsForError(err, fmt.Sprintf("[%d]", index))...)
			}
			if !set {
				*s = spec
				set = true
			}
		}
		return dashboardDropErrorFor(drops)
	default:
		return fmt.Errorf("sort specification: want object or array, got %s", dashboardJSONKind(data))
	}
}

// DashboardColTypeOverride overrides rendering of specific table columns.
type DashboardColTypeOverride struct {
	Fields []string `json:"fields,omitempty"`
	Value  string   `json:"value,omitempty"` // e.g. "markdown"
}

// DashboardThreshold groups color rules for one field.
type DashboardThreshold struct {
	Field     string                   `json:"field"`
	IsEnabled *bool                    `json:"isEnabled,omitempty"`
	Rules     []DashboardThresholdRule `json:"rules,omitempty"`
}

// Enabled reports whether the threshold is active (nil defaults to true).
func (t DashboardThreshold) Enabled() bool {
	return t.IsEnabled == nil || *t.IsEnabled
}

// DashboardThresholdRule is a single comparator rule in a threshold.
type DashboardThresholdRule struct {
	Color      DashboardColorSpec `json:"color,omitempty"`
	Comparator string             `json:"comparator"`
	Label      string             `json:"label,omitempty"`
	Value      any                `json:"value"`
}

type DashboardColorSpec map[string]string

// PreferredValue returns the default entry or the first entry by sorted key.
func (color DashboardColorSpec) PreferredValue() (string, bool) {
	if value, ok := color["Default"]; ok {
		return value, true
	}
	if len(color) == 0 {
		return "", false
	}
	keys := make([]string, 0, len(color))
	for key := range color {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return color[keys[0]], true
}

func (color *DashboardColorSpec) UnmarshalJSON(data []byte) error {
	*color = nil
	switch dashboardJSONKind(data) {
	case "string":
		var value string
		if err := json.Unmarshal(data, &value); err != nil {
			return err
		}
		if value != "" {
			*color = DashboardColorSpec{"Default": value}
		}
		return nil
	case "object":
		var values map[string]json.RawMessage
		if err := json.Unmarshal(data, &values); err != nil {
			return err
		}
		decoded := make(DashboardColorSpec)
		var drops []string
		for key, raw := range values {
			var text string
			if dashboardJSONKind(raw) != "string" || json.Unmarshal(raw, &text) != nil {
				drops = append(drops, key)
				continue
			}
			decoded[key] = text
		}
		if len(decoded) > 0 {
			*color = decoded
		}
		sort.Strings(drops)
		return dashboardDropErrorFor(drops)
	default:
		return fmt.Errorf("color specification: want string or object, got %s", dashboardJSONKind(data))
	}
}

// DashboardUnitOverride formats a field with an explicit unit and precision.
type DashboardUnitOverride struct {
	Identifier   string `json:"identifier"`
	UnitCategory string `json:"unitCategory,omitempty"`
	BaseUnit     string `json:"baseUnit,omitempty"`
	DisplayUnit  string `json:"displayUnit,omitempty"`
	Decimals     *int   `json:"decimals,omitempty"`
	Suffix       string `json:"suffix,omitempty"`
}

// DashboardLayout places a tile on the 24-column dashboard grid.
type DashboardLayout struct {
	X int `json:"x"`
	Y int `json:"y"`
	W int `json:"w"`
	H int `json:"h"`
}

func (l *DashboardLayout) UnmarshalJSON(data []byte) error {
	*l = DashboardLayout{}
	var values map[string]json.RawMessage
	if dashboardJSONKind(data) != "object" || json.Unmarshal(data, &values) != nil || values == nil {
		return nil
	}
	decode := func(key string) int {
		raw, ok := values[key]
		if !ok || dashboardJSONKind(raw) != "number" {
			return 0
		}
		var value float64
		if json.Unmarshal(raw, &value) != nil || math.IsNaN(value) || math.IsInf(value, 0) || math.Abs(value) > 10000 {
			return 0
		}
		return int(math.Round(value))
	}
	l.X = decode("x")
	l.Y = decode("y")
	l.W = decode("w")
	l.H = decode("h")
	return nil
}

// DashboardTileEntry pairs a tile with its ID and layout coordinates.
type DashboardTileEntry struct {
	ID     string
	Tile   DashboardTile
	Layout DashboardLayout
}

// ParseDashboardDoc decodes a raw dashboard document JSON payload.
func ParseDashboardDoc(raw []byte) (*DashboardDoc, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, fmt.Errorf("empty dashboard document")
	}
	var doc DashboardDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse dashboard JSON: %w", err)
	}
	if doc.Tiles == nil {
		doc.Tiles = map[string]DashboardTile{}
	}
	if doc.Layouts == nil {
		doc.Layouts = map[string]DashboardLayout{}
	}
	return &doc, nil
}

// DashboardDocVersionSupported reports whether a document version has been
// observed and supported by the viewer.
func DashboardDocVersionSupported(version int) bool {
	return version >= DashboardDocMinimumSupportedVersion && version <= DashboardDocSupportedVersion
}

// OrderedTiles returns all tiles sorted in natural reading order: top-to-bottom
// (y asc), left-to-right (x asc), then tile ID (numeric-aware).
func (d *DashboardDoc) OrderedTiles() []DashboardTileEntry {
	entries := make([]DashboardTileEntry, 0, len(d.Tiles))
	for id, tile := range d.Tiles {
		layout, ok := d.Layouts[id]
		if !ok {
			layout = DashboardLayout{X: 0, Y: math.MaxInt32, W: DashboardGridCols, H: 6}
		}
		layout = normalizeDashboardLayout(layout)
		entries = append(entries, DashboardTileEntry{ID: id, Tile: tile, Layout: layout})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Layout.Y != entries[j].Layout.Y {
			return entries[i].Layout.Y < entries[j].Layout.Y
		}
		if entries[i].Layout.X != entries[j].Layout.X {
			return entries[i].Layout.X < entries[j].Layout.X
		}
		return compareTileID(entries[i].ID, entries[j].ID)
	})
	return entries
}

func normalizeDashboardLayout(layout DashboardLayout) DashboardLayout {
	layout.X = max(0, min(DashboardGridCols-1, layout.X))
	if layout.W <= 0 {
		layout.W = DashboardGridCols
	}
	layout.W = max(1, min(DashboardGridCols-layout.X, layout.W))
	if layout.Y < 0 {
		layout.Y = 0
	}
	if layout.H <= 0 {
		layout.H = 6
	}
	return layout
}

func dashboardQueryIsContinuation(query string) bool {
	for {
		query = strings.TrimSpace(query)
		if strings.HasPrefix(query, "//") {
			lineEnd := strings.IndexAny(query, "\r\n")
			if lineEnd < 0 {
				return false
			}
			query = query[lineEnd+1:]
			continue
		}
		if strings.HasPrefix(query, "/*") {
			commentEnd := strings.Index(query[2:], "*/")
			if commentEnd < 0 {
				return false
			}
			query = query[commentEnd+4:]
			continue
		}
		return strings.HasPrefix(query, "|")
	}
}

// QueryForTile returns a tile's executable DQL, composing a referenced base
// query only when the tile query is a continuation pipeline.
func (d *DashboardDoc) QueryForTile(tile DashboardTile) string {
	query := tile.Query
	if tile.BaseQueryKey == "" || !dashboardQueryIsContinuation(query) {
		return query
	}
	bases := append(append([]DashboardBaseQuery(nil), d.BaseQueries...), d.Content.BaseQueries...)
	for _, base := range bases {
		if base.Key == tile.BaseQueryKey && strings.TrimSpace(base.Query) != "" {
			return strings.TrimSpace(base.Query) + "\n" + strings.TrimSpace(query)
		}
	}
	return query
}

func compareTileID(a, b string) bool {
	na, erra := strconv.Atoi(a)
	nb, errb := strconv.Atoi(b)
	if erra == nil && errb == nil {
		return na < nb
	}
	return a < b
}

// LayoutRows groups OrderedTiles into horizontal rows of tiles that share the
// same Y coordinate and do not overlap horizontally within the 24-column grid.
func (d *DashboardDoc) LayoutRows() [][]DashboardTileEntry {
	ordered := d.OrderedTiles()
	if len(ordered) == 0 {
		return nil
	}
	var rows [][]DashboardTileEntry
	var cur []DashboardTileEntry
	curY := 0
	curRight := 0
	for _, e := range ordered {
		sameBand := len(cur) > 0 && e.Layout.Y == curY && e.Layout.X >= curRight && e.Layout.X+e.Layout.W <= DashboardGridCols
		if sameBand {
			cur = append(cur, e)
			curRight = e.Layout.X + e.Layout.W
		} else {
			if len(cur) > 0 {
				rows = append(rows, cur)
			}
			cur = []DashboardTileEntry{e}
			curY = e.Layout.Y
			curRight = e.Layout.X + e.Layout.W
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	return rows
}
