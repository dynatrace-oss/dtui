package catalog

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"reflect"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseDashboardDocAndLayoutRows(t *testing.T) {
	raw := []byte(`{
		"version": 22,
		"settings": {
			"defaultTimeframe": {
				"enabled": true,
				"value": { "from": "now()-7d", "to": "now()" }
			}
		},
		"variables": [
			{ "key": "Env", "type": "csv", "input": "synthetic, staging", "multiple": true, "defaultValue": ["3420b2ac-f1cf-4b24-b62d-61ba1ba8ed05*"] },
			{ "key": "Threshold", "type": "text", "defaultValue": "50" }
		],
		"tiles": {
			"10": { "type": "data", "title": "Bottom", "query": "fetch logs", "visualization": "table" },
			"1":  { "type": "markdown", "content": "# Header" },
			"2":  { "type": "data", "title": "Left", "query": "fetch logs", "visualization": "singleValue" },
			"3":  { "type": "data", "title": "Right", "query": "fetch logs", "visualization": "lineChart" }
		},
		"layouts": {
			"1":  { "x": 0,  "y": 0, "w": 24, "h": 2 },
			"2":  { "x": 0,  "y": 2, "w": 12, "h": 6 },
			"3":  { "x": 12, "y": 2, "w": 12, "h": 6 },
			"10": { "x": 0,  "y": 8, "w": 24, "h": 8 }
		}
	}`)

	doc, err := ParseDashboardDoc(raw)
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if doc.Version != 22 {
		t.Errorf("version = %d, want 22", doc.Version)
	}
	if !doc.Variables[0].DefaultValue.IsWildcard() {
		t.Errorf("Env defaultValue should be wildcard: %v", doc.Variables[0].DefaultValue)
	}
	if !slices.Equal([]string(doc.Variables[1].DefaultValue), []string{"50"}) {
		t.Errorf("Threshold defaultValue = %v, want [50]", doc.Variables[1].DefaultValue)
	}

	rows := doc.LayoutRows()
	if len(rows) != 3 {
		t.Fatalf("LayoutRows = %d rows, want 3", len(rows))
	}
	if len(rows[0]) != 1 || rows[0][0].ID != "1" {
		t.Errorf("row 0 = %+v, want [1]", rows[0])
	}
	if len(rows[1]) != 2 || rows[1][0].ID != "2" || rows[1][1].ID != "3" {
		t.Errorf("row 1 = %+v, want [2, 3]", rows[1])
	}
	if len(rows[2]) != 1 || rows[2][0].ID != "10" {
		t.Errorf("row 2 = %+v, want [10]", rows[2])
	}
}

func TestParseDashboardDocIgnoresWebOnlyTableSettings(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {
			"1": {
				"type": "data",
				"visualization": "table",
				"visualizationSettings": {
					"table": {
						"lineWrapIds": [["message"], ["error"]],
						"columnWidths": {"[\"name\"]": 216.578125, "[\"count\"]": 302},
						"hiddenColumns": [["message"]],
						"sortBy": {"field": "name", "direction": "desc"},
						"columnOrder": ["[\"name\"]", "[\"count\"]"]
					}
				}
			}
		}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}

	table := doc.Tiles["1"].VisualizationSettings.Table
	if table == nil {
		t.Fatal("table settings are nil")
	}
	if !slices.Equal(table.HiddenColumns[0], []string{"message"}) {
		t.Errorf("hidden columns = %v, want [[message]]", table.HiddenColumns)
	}
	if table.SortBy.Field != "name" || table.SortBy.Direction != "desc" {
		t.Errorf("sortBy = %+v, want name/desc", table.SortBy)
	}
	if !slices.Equal(table.ColumnOrder, []string{`["name"]`, `["count"]`}) {
		t.Errorf("column order = %v", table.ColumnOrder)
	}
}

func TestDashboardThresholdColorDecodeVariants(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {"1": {"visualizationSettings": {"thresholds": [{
			"field": "count",
			"rules": [
				{"comparator": ">", "value": 1, "color": "#C4233B"},
				{"comparator": ">", "value": 2, "color": {"Default": "#E8C069", "Alternate": "#2F6863", "ignored": 5}}
			]
		}]}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	rules := doc.Tiles["1"].VisualizationSettings.Thresholds[0].Rules
	if len(rules) != 2 {
		t.Fatalf("threshold rules = %d, want 2", len(rules))
	}
	if got := rules[0].Color["Default"]; got != "#C4233B" {
		t.Errorf("string color Default = %q, want #C4233B", got)
	}
	if len(rules[1].Color) != 2 || rules[1].Color["Default"] != "#E8C069" || rules[1].Color["Alternate"] != "#2F6863" {
		t.Errorf("object color = %v, want only its string-valued entries", rules[1].Color)
	}
}

func TestDashboardColorRuleColorSpecVariants(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"version": 21,
		"tiles": {"1": {"visualizationSettings": {"coloring": {"colorRules": [
			{"colorMode":"custom-color","field":"status","comparator":"=","value":null,"customColor":"#2F6863"},
			{"colorMode":"custom-color","field":"status","comparator":"=","value":"ready","customColor":{"Default":"var(--dt-color-red-default, #00ff00)"},"colorPalette":"palette","metadata":{"ignored":true},"type":"threshold"},
			{"colorMode":"color","field":"status","comparator":"=","value":"ready","color":{"Default":"var(--dt-color-blue-default, #ff0000)"}},
			{"colorMode":"color","field":"status","comparator":"=","value":"ready","color":"#00ff00"}
		]}}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	tile := doc.Tiles["1"]
	if len(tile.SettingDrops) != 0 {
		t.Fatalf("valid color-rule variants recorded setting drops: %v", tile.SettingDrops)
	}
	rules := tile.VisualizationSettings.Coloring.ColorRules
	if len(rules) != 4 || rules[0].Value != nil {
		t.Fatalf("decoded color rules = %+v", rules)
	}

	assertColor := func(index int, want map[string]string) {
		t.Helper()
		raw, err := json.Marshal(rules[index].Color)
		if err != nil {
			t.Fatalf("marshal color rule %d: %v", index, err)
		}
		var got map[string]string
		if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("color rule %d color = %s (%v), want %v", index, raw, err, want)
		}
	}
	assertCustomColor := func(index int, want map[string]string) {
		t.Helper()
		raw, err := json.Marshal(rules[index].CustomColor)
		if err != nil {
			t.Fatalf("marshal custom color rule %d: %v", index, err)
		}
		var got map[string]string
		if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("color rule %d custom color = %s (%v), want %v", index, raw, err, want)
		}
	}
	assertCustomColor(0, map[string]string{"Default": "#2F6863"})
	assertCustomColor(1, map[string]string{"Default": "var(--dt-color-red-default, #00ff00)"})
	assertColor(2, map[string]string{"Default": "var(--dt-color-blue-default, #ff0000)"})
	assertColor(3, map[string]string{"Default": "#00ff00"})
}

func TestDashboardColorRuleInvalidColorSpecsRecordDrops(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"version": 21,
		"tiles": {"1": {"visualizationSettings": {"coloring": {"colorRules": [
			{"field":"status","comparator":"=","value":"ready","customColor":5},
			{"field":"status","comparator":"=","value":"ready","color":{"Default":"green","Invalid":5}}
		]}}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	drops := doc.Tiles["1"].SettingDrops
	if len(drops) != 2 ||
		!slices.Contains(drops, "visualizationSettings.coloring.colorRules[0].customColor") ||
		!slices.Contains(drops, "visualizationSettings.coloring.colorRules[1].color.Invalid") {
		t.Fatalf("setting drops = %v, want each unreadable color-rule path once", drops)
	}
}

func TestDashboardColumnPathsDecodeMixedValues(t *testing.T) {
	var table DashboardTableCfg
	if err := json.Unmarshal([]byte(`{"hiddenColumns":["Status",["Service","name"],7,["ignored",5],["also-ignored",null]]}`), &table); err == nil {
		t.Fatal("unmarshal table settings succeeded, want drop error")
	}
	if len(table.HiddenColumns) != 4 ||
		!slices.Equal(table.HiddenColumns[0], []string{"Status"}) ||
		!slices.Equal(table.HiddenColumns[1], []string{"Service", "name"}) ||
		!slices.Equal(table.HiddenColumns[2], []string{"ignored"}) ||
		!slices.Equal(table.HiddenColumns[3], []string{"also-ignored"}) {
		t.Errorf("hidden columns = %v, want valid portions of mixed paths", table.HiddenColumns)
	}
}

func TestDashboardPresentationDecodersKeepPartialValuesAndReportDrops(t *testing.T) {
	t.Run("hidden columns", func(t *testing.T) {
		var table DashboardTableCfg
		err := json.Unmarshal([]byte(`{"hiddenColumns":[["a"],5]}`), &table)
		if err == nil {
			t.Fatal("table decode succeeded, want drop error")
		}
		if len(table.HiddenColumns) != 1 || !slices.Equal(table.HiddenColumns[0], []string{"a"}) {
			t.Fatalf("hidden columns = %v, want [[a]]", table.HiddenColumns)
		}
	})

	t.Run("data mapping", func(t *testing.T) {
		var mapping DashboardDataMapping
		err := json.Unmarshal([]byte(`{"x":5,"displayedFields":["route"],"value":"count"}`), &mapping)
		if err == nil {
			t.Fatal("data mapping decode succeeded, want drop error")
		}
		if mapping.Value != "count" || !slices.Equal(mapping.DisplayedFields, []string{"route"}) {
			t.Fatalf("data mapping = %+v, want retained fields", mapping)
		}
	})

	t.Run("color spec", func(t *testing.T) {
		var color DashboardColorSpec
		err := json.Unmarshal([]byte(`{"Default":"red","Alternate":5}`), &color)
		if err == nil || color["Default"] != "red" {
			t.Fatalf("color = %v, error = %v; want partial map and drop error", color, err)
		}
	})

	t.Run("color rule", func(t *testing.T) {
		var rule DashboardColorRule
		err := json.Unmarshal([]byte(`{"field":5,"comparator":">","color":"red","value":10}`), &rule)
		rawColor, marshalErr := json.Marshal(rule.Color)
		var color map[string]string
		decodeErr := json.Unmarshal(rawColor, &color)
		if err == nil || marshalErr != nil || decodeErr != nil ||
			rule.Comparator != ">" || color["Default"] != "red" || rule.Value != float64(10) {
			t.Fatalf("rule = %+v, error = %v; want retained valid fields and drop error", rule, err)
		}
	})

	t.Run("sort spec", func(t *testing.T) {
		var sort DashboardSortSpec
		err := json.Unmarshal([]byte(`{"column":"name","order":5}`), &sort)
		if err == nil || sort.Field != "name" {
			t.Fatalf("sort = %+v, error = %v; want partial spec and drop error", sort, err)
		}
	})

	t.Run("string list", func(t *testing.T) {
		var fields DashboardStringList
		err := json.Unmarshal([]byte(`["a",5,"b"]`), &fields)
		if err == nil || !slices.Equal(fields, []string{"a", "b"}) {
			t.Fatalf("fields = %v, error = %v; want retained strings and drop error", fields, err)
		}
	})

	t.Run("value boundaries", func(t *testing.T) {
		var bounds DashboardValueBoundaries
		err := json.Unmarshal([]byte(`{"min":5,"max":{"mode":"fixed","value":10}}`), &bounds)
		if err == nil || bounds.Min != nil || bounds.Max == nil || bounds.Max.Value != float64(10) {
			t.Fatalf("boundaries = %+v, error = %v; want retained maximum and drop error", bounds, err)
		}
	})
}

func TestDashboardPresentationAlternateShapesDoNotRecordDrops(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"version":21,
		"tiles":{"1":{"type":"data","query":"fetch logs","visualizationSettings":{
			"table":{
				"hiddenColumns":["Status",["Service","name"]],
				"columnOrder":"timestamp",
				"sortBy":[{"column":"time","order":"desc"}]
			},
			"dataMapping":{"xAxis":"time","displayedFields":["field"]},
			"coloring":{"colorRules":[{"colorMode":"threshold","comparator":">","field":"count","color":"#C4233B","value":5}]},
			"thresholds":[{"field":"count","rules":[
				{"color":"#E8C069","comparator":">","value":5},
				{"color":{"Default":"#2F6863","Alternate":"#48936F"},"comparator":"<","value":1}
			]}],
			"valueBoundaries":{"min":"auto","max":{"mode":"fixed","value":10}},
			"chartSettings":{"categoricalBarChartSettings":{"categoryAxis":"status","valueAxis":["count"]}}
		}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if got := doc.Tiles["1"].SettingDrops; len(got) != 0 {
		t.Fatalf("supported alternate shapes recorded drops: %v", got)
	}
}

func TestDashboardValueBoundariesAutoKeepsFixedMaximum(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {"1": {"visualizationSettings": {
			"valueBoundaries": {"min": "auto", "max": {"mode": "fixed", "value": 10}}
		}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	bounds := doc.Tiles["1"].VisualizationSettings.ValueBoundaries
	if bounds == nil {
		t.Fatal("value boundaries are nil")
	}
	if bounds.Min != nil {
		t.Errorf("minimum = %+v, want nil for auto", bounds.Min)
	}
	if bounds.Max == nil || bounds.Max.Mode != "fixed" || bounds.Max.Value != float64(10) {
		t.Errorf("maximum = %+v, want fixed 10", bounds.Max)
	}
}

func TestDashboardVariableDefaultValueKeepsSupportedShapes(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"variables": [
			{"key":"Single","type":"text","defaultValue":"one"},
			{"key":"Multiple","type":"text","defaultValue":["one","two"]},
			{"key":"Number","type":"text","defaultValue":12.5},
			{"key":"Boolean","type":"text","defaultValue":false},
			{"key":"Scalars","type":"text","defaultValue":["one",2.5,true,null]}
		]
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if got, want := doc.Variables[0].DefaultValue, (DashboardValue{"one"}); !slices.Equal(got, want) {
		t.Errorf("string defaultValue = %v, want %v", got, want)
	}
	if got, want := doc.Variables[1].DefaultValue, (DashboardValue{"one", "two"}); !slices.Equal(got, want) {
		t.Errorf("string-array defaultValue = %v, want %v", got, want)
	}
	if got, want := doc.Variables[2].DefaultValue, (DashboardValue{"12.5"}); !slices.Equal(got, want) {
		t.Errorf("numeric defaultValue = %v, want %v", got, want)
	}
	if got, want := doc.Variables[3].DefaultValue, (DashboardValue{"false"}); !slices.Equal(got, want) {
		t.Errorf("boolean defaultValue = %v, want %v", got, want)
	}
	if got, want := doc.Variables[4].DefaultValue, (DashboardValue{"one", "2.5", "true"}); !slices.Equal(got, want) {
		t.Errorf("scalar-array defaultValue = %v, want %v", got, want)
	}
	for _, variable := range doc.Variables {
		if variable.DecodeErr != "" {
			t.Errorf("%s defaultValue decode error = %q", variable.Key, variable.DecodeErr)
		}
	}
}

func TestDashboardVariableDefaultValueRejectsComplexShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{name: "object", raw: `{"nested":1}`, want: "defaultValue: want string or array of strings, got object"},
		{name: "nested array", raw: `[["nested"]]`, want: "defaultValue[0]: want string or scalar, got array"},
		{name: "array with object", raw: `["valid",{"nested":1}]`, want: "defaultValue[1]: want string or scalar, got object"},
		{name: "array with array", raw: `["valid",["nested"]]`, want: "defaultValue[1]: want string or scalar, got array"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := ParseDashboardDoc([]byte(`{"variables":[{"key":"Value","type":"text","defaultValue":` + tc.raw + `}]}`))
			if err != nil {
				t.Fatalf("ParseDashboardDoc: %v", err)
			}
			if got := doc.Variables[0].DecodeErr; got != tc.want {
				t.Errorf("DecodeErr = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardSegmentVariableKeepsSupportedValueShapes(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles":{"1":{"segments":{"tileSegmentsEnabled":true,"tileSegments":[
			{"id":"segment","variables":[
				{"name":"single","values":"one"},
				{"name":"multiple","values":["one","two"]}
			]}
		]}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	tile := doc.Tiles["1"]
	if tile.DecodeErr != "" {
		t.Fatalf("tile decode error = %q", tile.DecodeErr)
	}
	variables := tile.Segments.Value[0].Variables
	if len(variables) != 2 ||
		!slices.Equal(variables[0].Values, []string{"one"}) ||
		!slices.Equal(variables[1].Values, []string{"one", "two"}) {
		t.Errorf("segment variables = %+v, want string and string-array values", variables)
	}
}

func TestDashboardSegmentVariableInvalidQueryFieldsBlockTile(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "name",
			raw:  `{"id":"segment","variables":[{"name":5,"values":"one"}]}`,
			want: "segments.tileSegments[0].variables[0].name: want string, got number",
		},
		{
			name: "values",
			raw:  `{"id":"segment","variables":[{"name":"field","values":5}]}`,
			want: "segments.tileSegments[0].variables[0].values: want string or array, got number",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"tiles":{"1":{"segments":{"tileSegmentsEnabled":true,"tileSegments":[` + tc.raw + `]}}}}`
			doc, err := ParseDashboardDoc([]byte(raw))
			if err != nil {
				t.Fatalf("ParseDashboardDoc: %v", err)
			}
			if got := doc.Tiles["1"].DecodeErr; got != tc.want {
				t.Errorf("tile decode error = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardLayoutRoundsFractionalCoordinatesAndIgnoresNonNumbers(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {"1": {"type": "markdown"}},
		"layouts": {"1": {"x": 1.5, "y": -1.5, "w": 2.49, "h": "unknown"}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if got, want := doc.Layouts["1"], (DashboardLayout{X: 2, Y: -2, W: 2, H: 0}); got != want {
		t.Errorf("layout = %+v, want %+v", got, want)
	}
}

func TestDashboardLayoutRejectsExtremeFloatsBeforeNormalization(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles":{"1":{"type":"markdown"}},
		"layouts":{"1":{"x":1e300,"y":-1e300,"w":1e300,"h":1e300}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if got, want := doc.Layouts["1"], (DashboardLayout{}); got != want {
		t.Errorf("decoded layout = %+v, want missing coordinates %+v", got, want)
	}
	if got, want := doc.OrderedTiles()[0].Layout, (DashboardLayout{W: DashboardGridCols, H: 6}); got != want {
		t.Errorf("normalized layout = %+v, want %+v", got, want)
	}
}

func TestParseDashboardDocTreatsNullTopLevelCollectionsAsAbsent(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{"tiles": null, "layouts": null, "variables": null}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if doc.Tiles == nil || len(doc.Tiles) != 0 {
		t.Errorf("tiles = %v, want an empty map", doc.Tiles)
	}
	if doc.Layouts == nil || len(doc.Layouts) != 0 {
		t.Errorf("layouts = %v, want an empty map", doc.Layouts)
	}
	if len(doc.Variables) != 0 {
		t.Errorf("variables = %v, want an empty slice", doc.Variables)
	}
}

func TestDashboardDocVersionDecodesNumbersFailSoftly(t *testing.T) {
	for _, tc := range []struct {
		name    string
		version string
		want    int
	}{
		{name: "integral float", version: "21.0", want: 21},
		{name: "fractional", version: "21.5", want: 22},
		{name: "string", version: `"21"`, want: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := ParseDashboardDoc([]byte(`{"version":` + tc.version + `}`))
			if err != nil {
				t.Fatalf("ParseDashboardDoc: %v", err)
			}
			if doc.Version != tc.want {
				t.Errorf("version = %d, want %d", doc.Version, tc.want)
			}
		})
	}
}

func TestParseDashboardDocSkipsNonObjectTiles(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {
			"1": {"type": "markdown", "title": "synthetic"},
			"2": 5,
			"3": null,
			"4": []
		}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if len(doc.Tiles) != 1 {
		t.Fatalf("tile count = %d, want 1", len(doc.Tiles))
	}
	if got := doc.Tiles["1"].Title; got != "synthetic" {
		t.Errorf("surviving tile title = %q", got)
	}
}

func TestParseDashboardDocRejectsUnidentifiableVariables(t *testing.T) {
	for _, raw := range []string{
		`{"variables":[5]}`,
		`{"variables":[{}]}`,
		`{"variables":[{"key":5}]}`,
		`{"variables":[{"key":""}]}`,
	} {
		_, err := ParseDashboardDoc([]byte(raw))
		if err == nil || !strings.HasPrefix(err.Error(), "parse dashboard JSON:") ||
			!strings.Contains(err.Error(), "variables[0]") {
			t.Errorf("ParseDashboardDoc(%s) error = %v, want path-qualified variables[0] error", raw, err)
		}
	}

	doc, err := ParseDashboardDoc([]byte(`{"variables":[{"key":"kept","type":"text"}]}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if len(doc.Variables) != 1 || doc.Variables[0].Key != "kept" {
		t.Errorf("variables = %+v, want the identifiable entry", doc.Variables)
	}
}

func TestParseDashboardDocSkipsNonObjectLayouts(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {"1": {"type": "markdown"}},
		"layouts": {"1": 5}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	if _, ok := doc.Layouts["1"]; ok {
		t.Fatalf("non-object layout was retained: %+v", doc.Layouts["1"])
	}
	entries := doc.OrderedTiles()
	if len(entries) != 1 {
		t.Fatalf("tile entries = %d, want 1", len(entries))
	}
	if got, want := entries[0].Layout, (DashboardLayout{Y: math.MaxInt32, W: DashboardGridCols, H: 6}); got != want {
		t.Errorf("tile layout = %+v, want default %+v", got, want)
	}
}

func TestDashboardThresholdListKeepsSiblingEntriesOnBadElement(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {
			"1": {
				"type": "data",
				"visualizationSettings": {
					"thresholds": [
						{"field": "first"},
						"invalid-shape",
						{"field": "last"}
					]
				}
			}
		}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	thresholds := doc.Tiles["1"].VisualizationSettings.Thresholds
	if len(thresholds) != 2 {
		t.Fatalf("threshold count = %d, want 2: %+v", len(thresholds), thresholds)
	}
	if thresholds[0].Field != "first" || thresholds[1].Field != "last" {
		t.Errorf("thresholds = %+v", thresholds)
	}
}

func TestParseDashboardDocKeepsTopLevelShapesStrict(t *testing.T) {
	for _, raw := range []string{
		`{`,
		`[]`,
		`{"tiles": [], "layouts": {}, "variables": []}`,
		`{"tiles": {}, "layouts": [], "variables": []}`,
		`{"tiles": {}, "layouts": {}, "variables": {}}`,
	} {
		if _, err := ParseDashboardDoc([]byte(raw)); err == nil || !strings.HasPrefix(err.Error(), "parse dashboard JSON:") {
			t.Errorf("ParseDashboardDoc(%q) error = %v, want parse dashboard JSON error", raw, err)
		}
	}
}

func TestDashboardGalleryQueryDriftIsStrictOrDecoded(t *testing.T) {
	raw, err := os.ReadFile("../testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	tiles, ok := root["tiles"].(map[string]any)
	if !ok {
		t.Fatal("gallery tiles are not an object")
	}
	paths := dashboardDriftPaths(root)
	replacements := []struct {
		json  string
		value any
	}{
		{json: "1", value: float64(1)},
		{json: "216.578125", value: 216.578125},
		{json: `"x"`, value: "x"},
		{json: "true", value: true},
		{json: "null", value: nil},
		{json: "[]", value: []any{}},
		{json: `[["a"]]`, value: []any{[]any{"a"}}},
		{json: "{}", value: map[string]any{}},
		{json: `{"k":[1]}`, value: map[string]any{"k": []any{float64(1)}}},
	}
	errors := make(chan error, len(paths)*len(replacements)*2)
	jobs := make(chan dashboardDriftPath, 2*runtime.GOMAXPROCS(0))
	workers := min(8, runtime.GOMAXPROCS(0))
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for testCase := range jobs {
				for _, replacement := range replacements {
					compact := compactDashboardFixture(root, testCase.tokens)
					compact = setDashboardPath(compact, root, testCase.tokens, replacement.value).(map[string]any)
					mutated, marshalErr := json.Marshal(compact)
					if marshalErr != nil {
						errors <- fmt.Errorf("%s=%s: marshal drifted document: %w", testCase.path, replacement.json, marshalErr)
						continue
					}
					doc, parseErr := ParseDashboardDoc(mutated)
					if parseErr != nil {
						if !allowedDashboardDriftError(testCase, parseErr) {
							errors <- fmt.Errorf("%s=%s: unexpected ParseDashboardDoc error: %w", testCase.path, replacement.json, parseErr)
						}
						continue
					}
					if len(doc.Tiles) != len(tiles) {
						errors <- fmt.Errorf("%s=%s: tile count = %d, want %d", testCase.path, replacement.json, len(doc.Tiles), len(tiles))
					}
					if err := assertDashboardQueryDriftUsed(doc, compact, testCase); err != nil {
						errors <- fmt.Errorf("%s=%s: %w", testCase.path, replacement.json, err)
					}
				}
			}
		}()
	}
	for _, testCase := range paths {
		jobs <- testCase
	}
	close(jobs)
	wait.Wait()
	close(errors)
	for testErr := range errors {
		t.Fatal(testErr)
	}
	t.Logf("validated %d dashboard JSON paths with %d type substitutions each", len(paths), len(replacements))
}

func allowedDashboardDriftError(path dashboardDriftPath, err error) bool {
	message := err.Error()
	if !strings.HasPrefix(message, "parse dashboard JSON:") {
		return false
	}
	switch path.tokens[0] {
	case "settings":
		if len(path.tokens) < 2 {
			return false
		}
		field, _ := path.tokens[1].(string)
		return (field == "defaultTimeframe" || field == "defaultSegments") &&
			strings.Contains(message, "settings."+field)
	case "baseQueries":
		return strings.Contains(message, "baseQueries")
	case "content":
		return len(path.tokens) > 1 && path.tokens[1] == "baseQueries" &&
			strings.Contains(message, "content.baseQueries")
	case "variables":
		if len(path.tokens) < 3 || path.tokens[2] != "key" {
			return false
		}
		index, ok := path.tokens[1].(int)
		return ok && (strings.Contains(message, fmt.Sprintf("variables[%d]: key", index)) ||
			strings.Contains(message, fmt.Sprintf("variables[%d].key", index)))
	}
	return false
}

func assertDashboardQueryDriftUsed(doc *DashboardDoc, mutated map[string]any, testCase dashboardDriftPath) error {
	tokens := testCase.tokens
	if len(tokens) >= 3 && tokens[0] == "tiles" {
		tileID, ok := tokens[1].(string)
		if !ok {
			return nil
		}
		field, ok := tokens[2].(string)
		if !ok {
			return nil
		}
		queryField := field == "type" || field == "query" || field == "input" ||
			field == "baseQueryKey" || field == "timeframe" || field == "segments" ||
			field == "querySettings" && len(tokens) == 3 ||
			field == "querySettings" && len(tokens) > 3 && (tokens[3] == "maxResultRecords" || tokens[3] == "defaultScanLimitGbytes")
		if !queryField {
			return nil
		}
		tile, ok := doc.Tiles[tileID]
		if !ok {
			return fmt.Errorf("query-affecting tile disappeared")
		}
		if tile.DecodeErr != "" {
			return nil
		}
		rawValue, err := json.Marshal(dashboardValueAt(mutated, tokens[:3]))
		if err != nil {
			return err
		}
		switch field {
		case "type", "query", "input", "baseQueryKey":
			var expected string
			if err := json.Unmarshal(rawValue, &expected); err != nil {
				return fmt.Errorf("%s decoded without a tile error", field)
			}
			var got string
			switch field {
			case "type":
				got = tile.Type
			case "query":
				got = tile.Query
			case "input":
				got = tile.Input
			case "baseQueryKey":
				got = tile.BaseQueryKey
			}
			if got != expected {
				return fmt.Errorf("%s = %q, want decoded value %q", field, got, expected)
			}
			if field == "query" && !strings.Contains(doc.QueryForTile(tile), expected) {
				return fmt.Errorf("tile DQL does not use decoded query %q", expected)
			}
		case "querySettings":
			var expected DashboardQuerySettings
			if err := json.Unmarshal(rawValue, &expected); err != nil {
				return fmt.Errorf("querySettings decoded without a tile error")
			}
			if tile.QuerySettings != expected {
				return fmt.Errorf("querySettings = %+v, want decoded value %+v", tile.QuerySettings, expected)
			}
		case "timeframe":
			var expected DashboardTileTimeframe
			if err := json.Unmarshal(rawValue, &expected); err != nil {
				return fmt.Errorf("timeframe decoded without a tile error")
			}
			if tile.Timeframe == nil || *tile.Timeframe != expected {
				return fmt.Errorf("timeframe = %+v, want decoded value %+v", tile.Timeframe, expected)
			}
		case "segments":
			var expected DashboardTileSegments
			if err := json.Unmarshal(rawValue, &expected); err != nil {
				return fmt.Errorf("segments decoded without a tile error")
			}
			if !reflect.DeepEqual(tile.Segments, expected) {
				return fmt.Errorf("segments = %+v, want decoded value %+v", tile.Segments, expected)
			}
		}
		return nil
	}
	if len(tokens) >= 2 && tokens[0] == "variables" {
		if len(tokens) < 3 {
			return nil
		}
		index, ok := tokens[1].(int)
		if !ok || index < 0 {
			return nil
		}
		field, ok := tokens[2].(string)
		if !ok {
			return nil
		}
		switch field {
		case "key", "type", "input", "multiple", "defaultValue":
		default:
			return nil
		}
		rawValue, err := json.Marshal(dashboardValueAt(mutated, tokens[:2]))
		if err != nil {
			return err
		}
		var expected DashboardVariable
		if err := json.Unmarshal(rawValue, &expected); err != nil {
			return fmt.Errorf("variable field decoded without a variable error")
		}
		if index >= len(doc.Variables) {
			return fmt.Errorf("query-affecting variable disappeared")
		}
		got := doc.Variables[index]
		if got.DecodeErr != expected.DecodeErr {
			return fmt.Errorf("variable decode error = %q, want %q", got.DecodeErr, expected.DecodeErr)
		}
		if got.DecodeErr != "" {
			return nil
		}
		if got.Key != expected.Key || got.Type != expected.Type || got.Input != expected.Input ||
			!reflect.DeepEqual(got.Multiple, expected.Multiple) || !reflect.DeepEqual(got.DefaultValue, expected.DefaultValue) {
			return fmt.Errorf("variable query fields differ from decoded values")
		}
		return nil
	}
	if len(tokens) >= 1 && tokens[0] == "baseQueries" || len(tokens) >= 2 && tokens[0] == "content" && tokens[1] == "baseQueries" {
		return assertDashboardBaseQueriesMatch(doc, mutated, tokens)
	}
	if len(tokens) >= 2 && tokens[0] == "settings" &&
		(tokens[1] == "defaultTimeframe" || tokens[1] == "defaultSegments") {
		var expected DashboardSettings
		rawSettings, err := json.Marshal(dashboardValueAt(mutated, []any{"settings"}))
		if err != nil {
			return err
		}
		if err := json.Unmarshal(rawSettings, &expected); err != nil {
			return fmt.Errorf("settings decoded without a document error")
		}
		if !reflect.DeepEqual(doc.Settings, expected) {
			return fmt.Errorf("document settings differ from decoded values")
		}
	}
	return nil
}

func assertDashboardBaseQueriesMatch(doc *DashboardDoc, mutated map[string]any, tokens []any) error {
	basePath := []any{"baseQueries"}
	if tokens[0] == "content" {
		basePath = []any{"content", "baseQueries"}
	}
	rawQueries, err := json.Marshal(dashboardValueAt(mutated, basePath))
	if err != nil {
		return err
	}
	var expected []DashboardBaseQuery
	if err := json.Unmarshal(rawQueries, &expected); err != nil {
		return fmt.Errorf("base queries decoded without a document error")
	}
	actual := doc.BaseQueries
	if tokens[0] == "content" {
		actual = doc.Content.BaseQueries
	}
	if !reflect.DeepEqual(actual, expected) {
		return fmt.Errorf("base queries differ from decoded values")
	}
	return nil
}

func dashboardValueAt(root any, tokens []any) any {
	value := root
	for _, token := range tokens {
		switch typed := value.(type) {
		case map[string]any:
			key, ok := token.(string)
			if !ok {
				return nil
			}
			value = typed[key]
		case []any:
			index, ok := token.(int)
			if !ok || index < 0 || index >= len(typed) {
				return nil
			}
			value = typed[index]
		default:
			return nil
		}
	}
	return value
}

type dashboardDriftPath struct {
	path   string
	tokens []any
}

func dashboardDriftPaths(root map[string]any) []dashboardDriftPath {
	var paths []dashboardDriftPath
	var collect func(string, []any, any)
	collect = func(path string, tokens []any, value any) {
		paths = append(paths, dashboardDriftPath{path: path, tokens: tokens})
		switch typed := value.(type) {
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				collect(path+"."+key, append(append([]any(nil), tokens...), key), typed[key])
			}
		case []any:
			for index, child := range typed {
				collect(fmt.Sprintf("%s[%d]", path, index), append(append([]any(nil), tokens...), index), child)
			}
		}
	}
	collectQueries := func(path string, tokens []any, queries any) {
		paths = append(paths, dashboardDriftPath{path: path, tokens: tokens})
		entries, ok := queries.([]any)
		if !ok {
			return
		}
		for index, value := range entries {
			entry, ok := value.(map[string]any)
			if !ok {
				continue
			}
			entryTokens := append(append([]any(nil), tokens...), index)
			entryPath := fmt.Sprintf("%s[%d]", path, index)
			paths = append(paths, dashboardDriftPath{path: entryPath, tokens: entryTokens})
			for _, field := range []string{"key", "query"} {
				if _, ok := entry[field]; ok {
					paths = append(paths, dashboardDriftPath{
						path: entryPath + "." + field, tokens: append(append([]any(nil), entryTokens...), field),
					})
				}
			}
		}
	}

	if tiles, ok := root["tiles"].(map[string]any); ok {
		ids := make([]string, 0, len(tiles))
		for id := range tiles {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			tile, ok := tiles[id].(map[string]any)
			if !ok {
				continue
			}
			for _, field := range []string{"type", "query", "input", "baseQueryKey"} {
				if _, ok := tile[field]; ok {
					paths = append(paths, dashboardDriftPath{
						path: "tiles." + id + "." + field, tokens: []any{"tiles", id, field},
					})
				}
			}
			for _, field := range []string{"querySettings", "timeframe", "segments"} {
				if value, ok := tile[field]; ok {
					collect("tiles."+id+"."+field, []any{"tiles", id, field}, value)
				}
			}
		}
	}
	if variables, ok := root["variables"].([]any); ok {
		for index, value := range variables {
			variable, ok := value.(map[string]any)
			if !ok {
				continue
			}
			for _, field := range []string{"key", "type", "input", "multiple", "defaultValue"} {
				if _, ok := variable[field]; ok {
					paths = append(paths, dashboardDriftPath{
						path:   fmt.Sprintf("variables[%d].%s", index, field),
						tokens: []any{"variables", index, field},
					})
				}
			}
		}
	}
	if settings, ok := root["settings"].(map[string]any); ok {
		for _, field := range []string{"defaultTimeframe", "defaultSegments"} {
			if value, ok := settings[field]; ok {
				collect("settings."+field, []any{"settings", field}, value)
			}
		}
	}
	if queries, ok := root["baseQueries"]; ok {
		collectQueries("baseQueries", []any{"baseQueries"}, queries)
	}
	if content, ok := root["content"].(map[string]any); ok {
		if queries, ok := content["baseQueries"]; ok {
			collectQueries("content.baseQueries", []any{"content", "baseQueries"}, queries)
		}
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i].path < paths[j].path })
	return paths
}

func compactDashboardFixture(root map[string]any, tokens []any) map[string]any {
	tiles := root["tiles"].(map[string]any)
	compactTiles := make(map[string]any, len(tiles))
	targetTileID := ""
	if len(tokens) >= 2 && tokens[0] == "tiles" {
		targetTileID, _ = tokens[1].(string)
	}
	for id, tile := range tiles {
		if id == targetTileID {
			compactTiles[id] = cloneDashboardValue(tile)
		} else {
			compactTiles[id] = map[string]any{}
		}
	}
	layouts, _ := root["layouts"].(map[string]any)
	compactLayouts := make(map[string]any, len(layouts))
	targetLayoutID := ""
	if len(tokens) >= 2 && tokens[0] == "layouts" {
		targetLayoutID, _ = tokens[1].(string)
	}
	for id, layout := range layouts {
		if id == targetLayoutID {
			compactLayouts[id] = cloneDashboardValue(layout)
		} else {
			compactLayouts[id] = map[string]any{}
		}
	}
	variables, _ := root["variables"].([]any)
	compactVariables := cloneDashboardValue(variables)
	compact := map[string]any{
		"version":   root["version"],
		"tiles":     compactTiles,
		"layouts":   compactLayouts,
		"variables": compactVariables,
		"settings":  cloneDashboardValue(root["settings"]),
	}
	if value, ok := root["baseQueries"]; ok {
		compact["baseQueries"] = cloneDashboardValue(value)
	}
	if value, ok := root["content"]; ok {
		compact["content"] = cloneDashboardValue(value)
	}
	return compact
}

func cloneDashboardValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, child := range typed {
			cloned[key] = cloneDashboardValue(child)
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, child := range typed {
			cloned[index] = cloneDashboardValue(child)
		}
		return cloned
	default:
		return typed
	}
}

func BenchmarkParseDashboardGallery(b *testing.B) {
	raw, err := os.ReadFile("../testdata/dashboard-gallery.json")
	if err != nil {
		b.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		b.Fatal(err)
	}
	driftedRoot := cloneDashboardValue(root).(map[string]any)
	for _, tileValue := range driftedRoot["tiles"].(map[string]any) {
		tile := tileValue.(map[string]any)
		tile["visualizationSettings"] = []any{[]any{"a"}}
	}
	for id := range driftedRoot["layouts"].(map[string]any) {
		driftedRoot["layouts"].(map[string]any)[id] = map[string]any{
			"x": 216.578125, "y": "x", "w": true, "h": 1e300,
		}
	}
	drifted, err := json.Marshal(driftedRoot)
	if err != nil {
		b.Fatal(err)
	}

	for _, fixture := range []struct {
		name string
		raw  []byte
	}{
		{name: "valid", raw: raw},
		{name: "drifted", raw: drifted},
	} {
		b.Run(fixture.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(fixture.raw)))
			for range b.N {
				if _, err := ParseDashboardDoc(fixture.raw); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
func setDashboardPath(destination, source any, tokens []any, replacement any) any {
	if len(tokens) == 0 {
		return replacement
	}
	switch original := source.(type) {
	case map[string]any:
		key := tokens[0].(string)
		target, ok := destination.(map[string]any)
		if !ok {
			target = map[string]any{}
		}
		child, ok := target[key]
		if !ok {
			child = emptyDashboardValue(original[key])
		}
		target[key] = setDashboardPath(child, original[key], tokens[1:], replacement)
		return target
	case []any:
		index := tokens[0].(int)
		target, ok := destination.([]any)
		if !ok || len(target) != len(original) {
			target = make([]any, len(original))
		}
		child := target[index]
		if child == nil {
			child = emptyDashboardValue(original[index])
		}
		target[index] = setDashboardPath(child, original[index], tokens[1:], replacement)
		return target
	default:
		return replacement
	}
}

func emptyDashboardValue(original any) any {
	switch typed := original.(type) {
	case map[string]any:
		return map[string]any{}
	case []any:
		return make([]any, len(typed))
	default:
		return nil
	}
}

func TestDashboardDocumentVersionSupportIsExplicitAndBestEffort(t *testing.T) {
	for _, tc := range []struct {
		version   int
		supported bool
	}{
		{version: 17, supported: false},
		{version: 18, supported: false},
		{version: 19, supported: true},
		{version: 20, supported: true},
		{version: 21, supported: true},
		{version: 22, supported: true},
		{version: 23, supported: false},
	} {
		if got := DashboardDocVersionSupported(tc.version); got != tc.supported {
			t.Errorf("DashboardDocVersionSupported(%d) = %v, want %v", tc.version, got, tc.supported)
		}
	}
	doc, err := ParseDashboardDoc([]byte(`{"version":23,"tiles":{},"layouts":{}}`))
	if err != nil || doc.Version != 23 {
		t.Fatalf("unsupported version should still parse best-effort: doc=%+v err=%v", doc, err)
	}
}

func TestDashboardTableSortVariantsAndLayoutBoundaries(t *testing.T) {
	var table DashboardTableCfg
	if err := json.Unmarshal([]byte(`{"sortBy":[
		{"field":"service","direction":"desc"},
		{"field":"time","direction":"asc"}
	]}`), &table); err != nil {
		t.Fatalf("unmarshal legacy sort array: %v", err)
	}
	if table.SortBy.Field != "service" || table.SortBy.Direction != "desc" {
		t.Fatalf("legacy sort array selected %+v, want its first entry", table.SortBy)
	}
	if err := json.Unmarshal([]byte(`{"sortBy":{"column":"time","order":"asc"}}`), &table); err != nil {
		t.Fatalf("unmarshal sort aliases: %v", err)
	}
	if table.SortBy.Field != "time" || table.SortBy.Direction != "asc" {
		t.Fatalf("sort aliases parsed as %+v, want time/asc", table.SortBy)
	}
	var emptySort DashboardTableCfg
	if err := json.Unmarshal([]byte(`{"sortBy":[]}`), &emptySort); err != nil {
		t.Fatalf("unmarshal empty sort array: %v", err)
	}
	if emptySort.SortBy.Field != "" || emptySort.SortBy.Direction != "" {
		t.Fatalf("empty sort array produced %+v, want an unset sort", emptySort.SortBy)
	}

	doc := DashboardDoc{
		Tiles: map[string]DashboardTile{
			"1": {}, "2": {}, "3": {}, "4": {}, "5": {}, "6": {}, "10": {}, "11": {}, "12": {},
		},
		Layouts: map[string]DashboardLayout{
			"1":  {X: 0, Y: 0, W: 12, H: 1},
			"2":  {X: 6, Y: 0, W: 12, H: 1},
			"3":  {X: 18, Y: 0, W: 6, H: 1},
			"4":  {X: 24, Y: 0, W: 1, H: 1},
			"5":  {X: 0, Y: 1, W: 0, H: 1},
			"6":  {X: 0, Y: 2, W: 12, H: 1},
			"10": {X: 0, Y: 2, W: 12, H: 1},
			"11": {X: 12, Y: 2, W: 12, H: 1},
		},
	}
	ordered := doc.OrderedTiles()
	if got := []string{ordered[5].ID, ordered[6].ID}; !slices.Equal(got, []string{"6", "10"}) {
		t.Fatalf("equal-position numeric tile IDs ordered as %v, want [6 10]", got)
	}
	if ordered[4].Layout.W != DashboardGridCols {
		t.Fatalf("nonpositive tile width = %d, want %d", ordered[4].Layout.W, DashboardGridCols)
	}
	rows := doc.LayoutRows()
	wantRows := [][]string{
		{"1"},
		{"2", "3"},
		{"4"},
		{"5"},
		{"6"},
		{"10", "11"},
		{"12"},
	}
	if len(rows) != len(wantRows) {
		t.Fatalf("layout rows = %d, want %d: %+v", len(rows), len(wantRows), rows)
	}
	for i, row := range rows {
		got := make([]string, len(row))
		for j, entry := range row {
			got[j] = entry.ID
		}
		if !slices.Equal(got, wantRows[i]) {
			t.Errorf("layout row %d = %v, want %v", i, got, wantRows[i])
		}
	}
	if got := rows[len(rows)-1][0].Layout.Y; got != math.MaxInt32 {
		t.Errorf("missing layout Y = %d, want MaxInt32", got)
	}
}

func TestDashboardWildcardRequiresExactToken(t *testing.T) {
	if !(DashboardValue{DashboardWildcardToken}).IsWildcard() {
		t.Fatal("Dynatrace wildcard token should be recognized")
	}
	if (DashboardValue{"foo*"}).IsWildcard() {
		t.Fatal("ordinary values ending with * must not be treated as wildcard")
	}
}

func TestSortVariablesByDeps(t *testing.T) {
	vars := []DashboardVariable{
		{Key: "Page", Type: "query", Input: "fetch user.events | filter $Frontend == \"*\""},
		{Key: "Frontend", Type: "query", Input: "smartscapeNodes FRONTEND | fields name"},
		{Key: "Label", Type: "text", DefaultValue: DashboardValue{"ok"}},
	}
	sorted := SortVariablesByDeps(vars)
	keys := []string{sorted[0].Key, sorted[1].Key, sorted[2].Key}
	// Frontend must come before Page.
	if slices.Index(keys, "Frontend") > slices.Index(keys, "Page") {
		t.Errorf("expected Frontend before Page, got %v", keys)
	}
}

func TestSortVariablesByDepsKeepsReadyOrderUntilAllDependenciesResolve(t *testing.T) {
	vars := []DashboardVariable{
		{Key: "Child", Type: "query", Input: "fetch spans | filter name == $First and name == $Second"},
		{Key: "Unrelated", Type: "text"},
		{Key: "Second", Type: "query", Input: "fetch spans"},
		{Key: "First", Type: "query", Input: "fetch spans"},
	}
	sorted := SortVariablesByDeps(vars)
	got := make([]string, len(sorted))
	for i, variable := range sorted {
		got[i] = variable.Key
	}
	want := []string{"Unrelated", "Second", "First", "Child"}
	if !slices.Equal(got, want) {
		t.Fatalf("variable order = %v, want stable topological order %v", got, want)
	}
}

func TestBlockedDashboardVariablesPropagatesRootCauseAndTerminatesCycles(t *testing.T) {
	vars := []DashboardVariable{
		{Key: "A", Type: "query", Input: "fetch logs", DecodeErr: "input: want string, got number"},
		{Key: "B", Type: "query", Input: "fetch logs | filter value == $A"},
		{Key: "C", Type: "query", Input: "fetch logs | filter value == $B"},
		{Key: "Independent", Type: "query", Input: "fetch logs"},
	}
	blocked := BlockedDashboardVariables(vars)
	if got, want := blocked["A"], "input: want string, got number"; got != want {
		t.Errorf("A block reason = %q, want %q", got, want)
	}
	for _, key := range []string{"B", "C"} {
		if got, want := blocked[key], "depends on $A, which can't be read: input: want string, got number"; got != want {
			t.Errorf("%s block reason = %q, want %q", key, got, want)
		}
	}
	if _, ok := blocked["Independent"]; ok {
		t.Errorf("independent variable was blocked: %q", blocked["Independent"])
	}

	cycle := []DashboardVariable{
		{Key: "First", Type: "query", Input: "fetch logs | filter value == $Second"},
		{Key: "Second", Type: "query", Input: "fetch logs | filter value == $First"},
		{Key: "Downstream", Type: "query", Input: "fetch logs | filter value == $First"},
	}
	cyclicBlocks := BlockedDashboardVariables(cycle)
	if len(cyclicBlocks) != 0 {
		t.Errorf("unreadable-variable blocks = %#v, want pure cycles to use their existing default fallback", cyclicBlocks)
	}
	cycle[0].DecodeErr = "input: want string, got number"
	cyclicBlocks = BlockedDashboardVariables(cycle)
	for _, key := range []string{"First", "Second", "Downstream"} {
		want := "input: want string, got number"
		if key != "First" {
			want = "depends on $First, which can't be read: " + want
		}
		if cyclicBlocks[key] != want {
			t.Errorf("%s cycle block reason = %q, want terminating root cause", key, cyclicBlocks[key])
		}
	}
}

func TestDashboardVariableDependenciesAreQueryOnly(t *testing.T) {
	vars := []DashboardVariable{
		{Key: "B", Type: "csv", Input: "$A,other", DefaultValue: DashboardValue{"other"}},
		{Key: "C", Type: "text", Input: "$A", DefaultValue: DashboardValue{"literal"}},
		{Key: "A", Type: "query", Input: "fetch logs", DecodeErr: "input: want string, got number"},
		{Key: "D", Type: "query", Input: "fetch logs | filter value == $A"},
	}
	blocked := BlockedDashboardVariables(vars)
	for _, key := range []string{"B", "C"} {
		if _, ok := blocked[key]; ok {
			t.Errorf("non-query variable %s inherited a dependency block: %q", key, blocked[key])
		}
	}
	for _, key := range []string{"A", "D"} {
		if _, ok := blocked[key]; !ok {
			t.Errorf("query variable %s was not blocked: %#v", key, blocked)
		}
	}

	known := map[string]bool{"A": true, "B": true, "C": true}
	if got := DashboardVariableDeps(vars[0], known); len(got) != 0 {
		t.Errorf("CSV variable dependencies = %v, want none", got)
	}
	if got := DashboardVariableDeps(vars[1], known); len(got) != 0 {
		t.Errorf("text variable dependencies = %v, want none", got)
	}

	sorted := SortVariablesByDeps(vars)
	if got := sorted[0].Key; got != "B" {
		t.Errorf("CSV input was treated as a dependency edge; first sorted variable = %s", got)
	}
	cycles := CyclicVariables([]DashboardVariable{
		{Key: "B", Type: "csv", Input: "$C"},
		{Key: "C", Type: "text", Input: "$B"},
	})
	if cycles["B"] || cycles["C"] {
		t.Errorf("literal non-query inputs were treated as a cycle: %#v", cycles)
	}
}

func TestCyclicVariables(t *testing.T) {
	vars := []DashboardVariable{
		{Key: "First", Type: "query", Input: `fetch spans | filter name == $Second`},
		{Key: "Second", Type: "query", Input: `fetch spans | filter name == $First`},
		{Key: "Downstream", Type: "query", Input: `fetch spans | filter name == $First`},
		{Key: "Self", Type: "query", Input: `fetch spans | filter name == $Self`},
	}
	cyclic := CyclicVariables(vars)
	for _, key := range []string{"First", "Second", "Self"} {
		if !cyclic[key] {
			t.Errorf("variable %q not marked cyclic: %v", key, cyclic)
		}
	}
	if cyclic["Downstream"] {
		t.Errorf("downstream variable incorrectly marked cyclic: %v", cyclic)
	}
}

func TestSubstituteVariables(t *testing.T) {
	vars := map[string]DashboardVarValue{
		"Frontend": {Values: []string{"FRONTEND-1: Shop"}, Multiple: false},
		"Products": {Values: []string{"snyk", "trivy"}, Multiple: true},
		"Empty":    {Values: nil, Multiple: true},
		"Limit":    {Values: []string{"25"}, Multiple: false},
		"GroupBy":  {Values: []string{"host.name"}, Multiple: false},
		"Search":   {Values: []string{"error timeout"}, Multiple: false},
	}

	dql := `fetch logs | filter app == $Frontend and in(src, array($Products)) and in(x, $Empty) and matchesPhrase(content, $Search:triplequote) | summarize c=count(), by:{$GroupBy:backtick} | limit $Limit:noquote`
	got := SubstituteVariables(dql, vars)
	want := `fetch logs | filter app == "FRONTEND-1: Shop" and in(src, array("snyk", "trivy")) and in(x, null) and matchesPhrase(content, """error timeout""") | summarize c=count(), by:{` + "`host.name`" + `} | limit 25`
	if got != want {
		t.Errorf("SubstituteVariables:\n got: %s\nwant: %s", got, want)
	}
}

func TestExtractVariableOptions(t *testing.T) {
	// Single-column rows
	rows := []map[string]any{{"v": "*"}, {"v": "app-a"}, {"v": "app-a"}, {"v": ""}}
	if got := ExtractVariableOptions(rows); !slices.Equal(got, []string{"*", "app-a"}) {
		t.Errorf("single-col options = %v", got)
	}
	// Multi-column row with array "values" field (real security dashboard pattern)
	arrRows := []map[string]any{
		{"rawValues": []any{"a", "b"}, "values": []any{"a", "b"}},
	}
	if got := ExtractVariableOptions(arrRows); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("array-col options = %v", got)
	}
}

func TestParseDashboardTimeframeAndBounds(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tf, ok := ParseDashboardTimeframe("now()-7d", "now()", now)
	if !ok || tf.Label != "7d" {
		t.Fatalf("ParseDashboardTimeframe(now()-7d) = (%+v, %v)", tf, ok)
	}
	start, end := TimeframeBounds(tf, now)
	if start != "2026-04-24T12:00:00Z" || end != "2026-05-01T12:00:00Z" {
		t.Errorf("TimeframeBounds = (%s, %s)", start, end)
	}
	sub := SubstituteVariables(
		`fetch dt.system.events, from:toTimestamp($dt_timeframe_from)-1d, to:toTimestamp($dt_timeframe_to)`,
		WithTimeframeVars(nil, start, end),
	)
	want := `fetch dt.system.events, from:toTimestamp("2026-04-24T12:00:00Z")-1d, to:toTimestamp("2026-05-01T12:00:00Z")`
	if sub != want {
		t.Errorf("WithTimeframeVars sub = %q, want %q", sub, want)
	}
}

func TestParseTableColumnOrder(t *testing.T) {
	got := ParseTableColumnOrder([]string{`["Time"]`, `["Risk level"]`, "plain"})
	want := []string{"Time", "Risk level", "plain"}
	if !slices.Equal(got, want) {
		t.Errorf("ParseTableColumnOrder = %v, want %v", got, want)
	}
}

func TestEvalThreshold(t *testing.T) {
	rules := []DashboardThresholdRule{
		{Comparator: "=", Value: "CRITICAL", Color: DashboardColorSpec{"Default": "var(--dt-colors-charts-loglevel-emergency-default, #9033a3)"}},
		{Comparator: "≥", Value: 10, Color: DashboardColorSpec{"Default": "var(--dt-colors-charts-categorical-color-12-default, #cd3741)"}},
	}
	if cls, ok := EvalThreshold("CRITICAL", rules); !ok || cls != "crit" {
		t.Errorf("EvalThreshold(CRITICAL) = (%q, %v), want (crit, true)", cls, ok)
	}
	if cls, ok := EvalThreshold(12.0, rules); !ok || cls != "err" {
		t.Errorf("EvalThreshold(12) = (%q, %v), want (err, true)", cls, ok)
	}
	if _, ok := EvalThreshold(2.0, rules); ok {
		t.Errorf("EvalThreshold(2) should not match")
	}
}

func TestThresholdClassUsesHSLForUnmappedHexColors(t *testing.T) {
	for _, tc := range []struct {
		color string
		want  string
	}{
		{color: "#C4233B", want: "err"},
		{color: "#8A0012", want: "err"},
		{color: "#CD3741", want: "err"},
		{color: "#E8C069", want: "warn"},
		{color: "#ECA440", want: "warn"},
		{color: "#F5B356", want: "warn"},
		{color: "#CA8A2F", want: "warn"},
		{color: "#2F6863", want: "ok"},
		{color: "#48936F", want: "ok"},
		{color: "#3E8E6A", want: "ok"},
		{color: "#E2E3EC", want: "accent"},
		{color: "#F4E8DE", want: "accent"},
		{color: "#9033a3", want: "crit"},
		{color: "#1F77B4", want: "accent"},
		{color: "#abc", want: "accent"},
		{color: "#zzz", want: "accent"},
		{color: "var(--dt-colors-charts-status-emergency-default, #2a7453)", want: "ok"},
		{color: "var(--dt-colors-status-ok-default, #ae132d)", want: "err"},
	} {
		t.Run(tc.color, func(t *testing.T) {
			if got := thresholdClass(tc.color); got != tc.want {
				t.Errorf("thresholdClass(%q) = %q, want %q", tc.color, got, tc.want)
			}
		})
	}
}

func TestResolveDashboardColorBounded(t *testing.T) {
	pathological := strings.Repeat("var(--a,", 10000) + "#ff0000" + strings.Repeat(")", 10000)
	depthNine := strings.Repeat("var(--a, ", 9) + "#ff0000" + strings.Repeat(")", 9)
	longMalformed := strings.Repeat("var(--a, ", 20) + "#ff0000"
	for _, tc := range []struct {
		name  string
		color string
		want  string
	}{
		{name: "nested fallback", color: "var(--a, var(--b, #ff0000))", want: "#ff0000"},
		{name: "missing fallback", color: "var(--missing)", want: ""},
		{name: "back-to-back variables", color: "var(--a, #111111) var(--b, #ff0000)", want: ""},
		{name: "trailing text", color: "var(--a, #ff0000) trailing", want: ""},
		{name: "trailing whitespace", color: "var(--a, #ff0000)  \t", want: "#ff0000"},
		{name: "depth nine", color: depthNine, want: ""},
		{name: "length over limit", color: strings.Repeat("x", 257), want: ""},
		{name: "unbalanced long input", color: longMalformed, want: ""},
		{name: "pathological nesting", color: pathological, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResolveDashboardColor(tc.color); got != tc.want {
				t.Errorf("ResolveDashboardColor() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardTimeframeExpressions(t *testing.T) {
	now := time.Date(2026, time.May, 6, 15, 42, 17, 0, time.FixedZone("offset", 2*60*60))
	tests := []struct {
		name      string
		from, to  string
		wantLabel string
		wantFrom  time.Time
		wantTo    time.Time
	}{
		{name: "relative seconds", from: "now()-30s", to: "now()", wantLabel: "30s", wantFrom: now.UTC().Add(-30 * time.Second), wantTo: now.UTC()},
		{name: "relative minutes", from: "now()-5m", to: "now()", wantLabel: "5m", wantFrom: now.UTC().Add(-5 * time.Minute), wantTo: now.UTC()},
		{name: "relative hours", from: "now()-2h", to: "now()", wantLabel: "2h", wantFrom: now.UTC().Add(-2 * time.Hour), wantTo: now.UTC()},
		{name: "relative days", from: "now()-7d", to: "now()", wantLabel: "7d", wantFrom: now.UTC().AddDate(0, 0, -7), wantTo: now.UTC()},
		{name: "relative month length", from: "now()-30d", to: "now()", wantLabel: "30d", wantFrom: now.UTC().AddDate(0, 0, -30), wantTo: now.UTC()},
		{name: "relative weeks", from: "now()-1w", to: "now()", wantLabel: "1w", wantFrom: now.UTC().AddDate(0, 0, -7), wantTo: now.UTC()},
		{name: "relative calendar months", from: "now()-1M", to: "now()", wantFrom: now.UTC().AddDate(0, -1, 0), wantTo: now.UTC()},
		{name: "relative years", from: "now()-1y", to: "now()", wantFrom: now.UTC().AddDate(-1, 0, 0), wantTo: now.UTC()},
		{name: "now", from: "now()", to: "now()", wantFrom: now.UTC(), wantTo: now.UTC()},
		{name: "now prefix without parentheses", from: "now-1d", to: "now", wantLabel: "1d", wantFrom: now.UTC().AddDate(0, 0, -1), wantTo: now.UTC()},
		{name: "positive offset", from: "now()+1d", to: "now()", wantFrom: now.UTC().AddDate(0, 0, 1), wantTo: now.UTC()},
		{name: "snap previous day", from: "-1d@d", to: "now()", wantFrom: time.Date(2026, time.May, 5, 0, 0, 0, 0, time.UTC), wantTo: now.UTC()},
		{name: "snap current day", from: "@d", to: "now()", wantFrom: time.Date(2026, time.May, 6, 0, 0, 0, 0, time.UTC), wantTo: now.UTC()},
		{name: "hour snap", from: "now()-2h@h", to: "now()", wantFrom: time.Date(2026, time.May, 6, 11, 0, 0, 0, time.UTC), wantTo: now.UTC()},
		{name: "week snap Monday", from: "@w", to: "now()", wantFrom: time.Date(2026, time.May, 4, 0, 0, 0, 0, time.UTC), wantTo: now.UTC()},
		{name: "month snap", from: "@M", to: "now()", wantFrom: time.Date(2026, time.May, 1, 0, 0, 0, 0, time.UTC), wantTo: now.UTC()},
		{name: "year snap", from: "@y", to: "now()", wantFrom: time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), wantTo: now.UTC()},
		{name: "RFC3339", from: "2026-03-10T04:05:06-05:00", to: "2026-03-11T10:00:00Z",
			wantFrom: time.Date(2026, time.March, 10, 9, 5, 6, 0, time.UTC), wantTo: time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := ParseDashboardTimeframe(tt.from, tt.to, now)
			if !ok {
				t.Fatal("ParseDashboardTimeframe rejected expression")
			}
			gotStart, gotEnd := TimeframeBounds(got, now)
			if gotStart != tt.wantFrom.Format(time.RFC3339) || gotEnd != tt.wantTo.Format(time.RFC3339) {
				t.Errorf("bounds = (%s, %s), want (%s, %s)", gotStart, gotEnd,
					tt.wantFrom.Format(time.RFC3339), tt.wantTo.Format(time.RFC3339))
			}
			if tt.wantLabel != "" && got.Label != tt.wantLabel {
				t.Errorf("label = %q, want %q", got.Label, tt.wantLabel)
			}
		})
	}
	if _, ok := ParseDashboardTimeframe("not-a-time", "now()", now); ok {
		t.Fatal("accepted invalid timeframe")
	}
}

func TestDashboardTileTimeframeShapes(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles": {
			"wrapped-on": {"type":"data","timeframe":{"tileTimeframe":{"from":"now()-2h","to":"now()"},"tileTimeframeEnabled":true}},
			"wrapped-off": {"type":"data","timeframe":{"tileTimeframe":{"from":"now()-7d","to":"now()"},"tileTimeframeEnabled":false}},
			"legacy": {"type":"data","timeframe":{"from":"now()-30d","to":"now()"}}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Tiles["wrapped-on"].Timeframe; got == nil || !got.Enabled || got.From != "now()-2h" {
		t.Errorf("wrapped enabled timeframe = %+v", got)
	}
	if got := doc.Tiles["wrapped-off"].Timeframe; got == nil || got.Enabled {
		t.Errorf("wrapped disabled timeframe = %+v", got)
	}
	if got := doc.Tiles["legacy"].Timeframe; got == nil || !got.Enabled || got.To != "now()" {
		t.Errorf("legacy timeframe = %+v", got)
	}
}

func TestDashboardBaseQueryAndSegmentResolution(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"settings": {"defaultSegments":{"enabled":true,"value":[{"id":"segment-dashboard","variables":[{"name":"env","values":["prod"]}]}]}},
		"content":{"baseQueries":[{"key":"base-a","name":"base","query":"fetch logs | filter active == true"}]},
		"tiles": {
			"continued":{"type":"data","query":"| summarize count()","baseQueryKey":"base-a"},
			"standalone":{"type":"data","query":"fetch logs | summarize count()","baseQueryKey":"base-a"},
			"tile-segments":{"type":"data","query":"fetch logs","segments":{"tileSegments":[{"id":"segment-tile","variables":[{"name":"env","values":"stage"}]}],"tileSegmentsEnabled":true}},
			"tile-segments-disabled":{"type":"data","query":"fetch logs","segments":{"tileSegments":[{"id":"segment-ignored","variables":"unknown-shape"}],"tileSegmentsEnabled":false}}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	got := doc.QueryForTile(doc.Tiles["continued"])
	if got != "fetch logs | filter active == true\n| summarize count()" {
		t.Errorf("composed base query = %q", got)
	}
	if got := doc.QueryForTile(doc.Tiles["standalone"]); got != "fetch logs | summarize count()" {
		t.Errorf("base query was prepended to standalone query: %q", got)
	}
	global := []DashboardSegmentRef{{ID: "segment-global"}}
	for _, tt := range []struct {
		name string
		tile DashboardTile
		want []string
	}{
		{name: "dashboard default", tile: DashboardTile{}, want: []string{"segment-global", "segment-dashboard"}},
		{name: "tile override", tile: doc.Tiles["tile-segments"], want: []string{"segment-global", "segment-tile"}},
		{name: "disabled tile segments", tile: doc.Tiles["tile-segments-disabled"], want: []string{"segment-global", "segment-dashboard"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			refs := DashboardSegmentsForTile(tt.tile, doc.Settings, global)
			ids := make([]string, len(refs))
			for i, ref := range refs {
				ids[i] = ref.ID
			}
			if !slices.Equal(ids, tt.want) {
				t.Fatalf("segment ids = %v, want %v", ids, tt.want)
			}
			if tt.name == "tile override" {
				if len(refs[1].Variables) != 1 || refs[1].Variables[0].Name != "env" ||
					!slices.Equal(refs[1].Variables[0].Values, []string{"stage"}) {
					t.Errorf("tile segment variables = %+v", refs[1].Variables)
				}
			}
		})
	}
}

func TestDashboardBaseQueryContinuationWithLeadingComments(t *testing.T) {
	const baseQuery = "fetch spans | fieldsAdd base_marker = 1"
	for _, tc := range []struct {
		name         string
		query        string
		baseQueryKey string
		compose      bool
	}{
		{name: "line comment", query: "// note\n| fieldsAdd x", baseQueryKey: "base", compose: true},
		{name: "multiple line comments", query: "// a\n// b\n\n  | filter y", baseQueryKey: "base", compose: true},
		{name: "block comment", query: "/* c */\n| filter y", baseQueryKey: "base", compose: true},
		{name: "multiline block comment", query: "/* multi\nline */ | filter y", baseQueryKey: "base", compose: true},
		{name: "terminator reuses opener", query: "/*/\n| filter y", baseQueryKey: "base"},
		{name: "empty block comment", query: "/**/\n| filter y", baseQueryKey: "base", compose: true},
		{name: "line comment before source", query: "// note\nfetch logs", baseQueryKey: "base"},
		{name: "unterminated block comment", query: "/* unterminated\n| filter y", baseQueryKey: "base"},
		{name: "plain continuation", query: "| filter y", baseQueryKey: "base", compose: true},
		{name: "without base query key", query: "// note\n| filter y"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := DashboardDoc{
				Content: DashboardDocContent{
					BaseQueries: []DashboardBaseQuery{{Key: "base", Query: baseQuery}},
				},
			}
			got := doc.QueryForTile(DashboardTile{Query: tc.query, BaseQueryKey: tc.baseQueryKey})
			want := tc.query
			if tc.compose {
				want = strings.TrimSpace(baseQuery) + "\n" + strings.TrimSpace(tc.query)
			}
			if got != want {
				t.Errorf("QueryForTile() = %q, want %q", got, want)
			}
		})
	}
}

func TestDashboardVisualizationSettingsTolerateVariants(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles":{"1":{"type":"data","visualization":"categoricalBarChart","visualizationSettings":{
			"chartSettings":{"categoricalBarChartSettings":{"categoryAxis":"service.name","valueAxis":["errors","requests"],"layout":"vertical","groupMode":"stacked"}},
			"table":{"columnOrder":["[\"time\"]"],"hiddenColumns":[["secret"]],"enableSparklines":true,"sortBy":{"field":"errors","direction":"desc"}},
			"singleValue":{"recordField":"errors","trend":{"isVisible":true},"sparklineSettings":{"isVisible":true}},
			"valueBoundaries":{"min":{"mode":"custom","value":0},"max":{"mode":"data-field"}},
			"dataMapping":{"maxDataField":"ceiling","value":"errors"},
			"mapView":{"dataMapping":{"countryCode":"country"}},
			"coloring":{"colorRules":[{"colorMode":"custom-color","comparator":"≥","field":"errors","value":10,"customColor":{"Default":"var(--dt-color, #c4233b)"}}]},
			"unknownFutureSetting":{"value":true}
		}}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	vs := doc.Tiles["1"].VisualizationSettings
	cfg := vs.ChartSettings.CategoricalBarChartSettings
	if len(cfg.CategoryAxis) != 1 || cfg.CategoryAxis[0] != "service.name" ||
		len(cfg.ValueAxis) != 2 || cfg.ValueAxis[1] != "requests" || cfg.Layout != "vertical" || cfg.GroupMode != "stacked" {
		t.Errorf("categorical chart settings = %+v", cfg)
	}
	if !vs.Table.EnableSparklines || vs.Table.SortBy.Field != "errors" || vs.Table.SortBy.Direction != "desc" {
		t.Errorf("table settings = %+v", vs.Table)
	}
	if vs.SingleValue == nil || vs.SingleValue.Trend == nil || !vs.SingleValue.Trend.IsVisible {
		t.Errorf("singleValue settings = %+v", vs.SingleValue)
	}
	if vs.ValueBoundaries == nil || vs.DataMapping.MaxDataField != "ceiling" || len(vs.Coloring.ColorRules) != 1 {
		t.Errorf("extended visualization settings = %+v", vs)
	}
}

func TestDashboardDataMappingAcceptsAxisAliasesAndConnectionFields(t *testing.T) {
	doc, err := ParseDashboardDoc([]byte(`{
		"tiles":{
			"axes":{"type":"data","visualizationSettings":{
				"dataMapping":{
					"xAxis":"count","yAxis":"avg_ms","value":"count",
					"displayedFields":["route"],"latitudes":"latitudes","longitudes":"longitudes",
					"fromLatitude":"from_lat","fromLongitude":"from_lon",
					"toLatitude":"to_lat","toLongitude":"to_lon"
				},
				"chartSettings":{
					"fieldMapping":{"lower":"bottom","upper":"top"},
					"bandChartSettings":{"lower":"lo","upper":"hi"}
				}
			}},
			"legacy":{"type":"data","visualizationSettings":{
				"dataMapping":{"x":"old_x","y":"old_y"}
			}}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	mapping := doc.Tiles["axes"].VisualizationSettings.DataMapping
	if mapping == nil || mapping.X != "count" || mapping.Y != "avg_ms" ||
		mapping.Value != "count" || mapping.Latitudes != "latitudes" ||
		mapping.Longitudes != "longitudes" || len(mapping.DisplayedFields) != 1 ||
		mapping.DisplayedFields[0] != "route" {
		t.Fatalf("axis and connection mapping = %+v", mapping)
	}
	if mapping.FromLatitude != "from_lat" || mapping.FromLongitude != "from_lon" ||
		mapping.ToLatitude != "to_lat" || mapping.ToLongitude != "to_lon" {
		t.Errorf("connection endpoint mapping = %+v", mapping)
	}
	band := doc.Tiles["axes"].VisualizationSettings.ChartSettings.BandChartSettings
	if band == nil || band.Lower != "lo" || band.Upper != "hi" {
		t.Errorf("band chart settings = %+v", band)
	}
	fieldMapping := doc.Tiles["axes"].VisualizationSettings.ChartSettings.FieldMapping
	if fieldMapping == nil || fieldMapping.Lower != "bottom" || fieldMapping.Upper != "top" {
		t.Errorf("band field mapping = %+v", fieldMapping)
	}
	legacy := doc.Tiles["legacy"].VisualizationSettings.DataMapping
	if legacy == nil || legacy.X != "old_x" || legacy.Y != "old_y" {
		t.Errorf("legacy mapping aliases = %+v", legacy)
	}
}
