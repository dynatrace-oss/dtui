package catalog

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
	"time"
)

func TestDashboardValueUnmarshalAcceptsPersistedScalarShapes(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want []string
	}{
		{name: "null", raw: `null`},
		{name: "empty array", raw: `[]`},
		{name: "string", raw: `"staging"`, want: []string{"staging"}},
		{name: "number", raw: `42`, want: []string{"42"}},
		{name: "boolean", raw: `true`, want: []string{"true"}},
		{name: "mixed array", raw: `["a",null,7,false,"b"]`, want: []string{"a", "7", "false", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var value DashboardValue
			if err := json.Unmarshal([]byte(tt.raw), &value); err != nil {
				t.Fatalf("unmarshal %s: %v", tt.raw, err)
			}
			if !slices.Equal([]string(value), tt.want) {
				t.Errorf("DashboardValue = %v, want %v", value, tt.want)
			}
		})
	}
	var invalid DashboardValue
	if err := json.Unmarshal([]byte(`["unterminated`), &invalid); err == nil {
		t.Fatal("malformed JSON array should return an error")
	}
}

func TestDashboardOrderingAndLayoutRowBoundaries(t *testing.T) {
	doc := &DashboardDoc{
		Tiles: map[string]DashboardTile{
			"2":  {Title: "two"},
			"10": {Title: "ten"},
			"4":  {Title: "overflow"},
			"6":  {Title: "zero width"},
			"5":  {Title: "missing layout"},
		},
		Layouts: map[string]DashboardLayout{
			"2":  {X: 0, Y: 0, W: 8, H: 1},
			"10": {X: 8, Y: 0, W: 16, H: 1},
			"4":  {X: 20, Y: 0, W: 8, H: 1},
			"6":  {X: 0, Y: 1, W: 0, H: 1},
		},
	}
	ordered := doc.OrderedTiles()
	if len(ordered) != 5 || ordered[0].ID != "2" || ordered[1].ID != "10" {
		t.Fatalf("numeric-aware ordered tiles = %+v", ordered)
	}
	if ordered[3].ID != "6" || ordered[3].Layout.W != DashboardGridCols {
		t.Errorf("zero-width layout was not normalized: %+v", ordered[3])
	}
	if ordered[4].ID != "5" || ordered[4].Layout.W != DashboardGridCols || ordered[4].Layout.Y == 0 {
		t.Errorf("missing layout fallback = %+v", ordered[4])
	}
	rows := doc.LayoutRows()
	if len(rows) != 4 ||
		len(rows[0]) != 2 || rows[0][0].ID != "2" || rows[0][1].ID != "10" ||
		len(rows[1]) != 1 || rows[1][0].ID != "4" ||
		len(rows[2]) != 1 || rows[2][0].ID != "6" ||
		len(rows[3]) != 1 || rows[3][0].ID != "5" {
		t.Errorf("layout rows did not split at bounds or Y changes: %+v", rows)
	}
	if got := (&DashboardDoc{}).LayoutRows(); got != nil {
		t.Errorf("empty layout rows = %v, want nil", got)
	}
}

func TestDashboardSegmentPrecedenceAndQueryContinuationBoundaries(t *testing.T) {
	global := []DashboardSegmentRef{{ID: "global"}}
	settings := DashboardSettings{DefaultSegments: DashboardSegmentsConfig{
		Enabled: true,
		Value:   []DashboardSegmentRef{{ID: "dashboard"}},
	}}
	got := DashboardSegmentsForTile(DashboardTile{}, settings, global)
	if len(got) != 2 || got[0].ID != "global" || got[1].ID != "dashboard" {
		t.Errorf("global and default segments = %+v", got)
	}
	tile := DashboardTile{Segments: DashboardTileSegments{Enabled: true}}
	got = DashboardSegmentsForTile(tile, settings, global)
	if len(got) != 1 || got[0].ID != "global" {
		t.Errorf("enabled empty tile segment override = %+v", got)
	}
	tile.Segments.Value = []DashboardSegmentRef{{ID: "tile"}}
	got = DashboardSegmentsForTile(tile, settings, global)
	if len(got) != 2 || got[1].ID != "tile" {
		t.Errorf("tile segment override = %+v", got)
	}

	doc := &DashboardDoc{
		BaseQueries: []DashboardBaseQuery{{Key: "root", Query: "fetch spans"}},
	}
	if got := doc.QueryForTile(DashboardTile{Query: "| summarize count()", BaseQueryKey: "root"}); got != "fetch spans\n| summarize count()" {
		t.Errorf("base-query continuation = %q", got)
	}
	if got := doc.QueryForTile(DashboardTile{Query: "fetch logs", BaseQueryKey: "root"}); got != "fetch logs" {
		t.Errorf("standalone query was composed with base query: %q", got)
	}
	if got := doc.QueryForTile(DashboardTile{Query: "| summarize count()", BaseQueryKey: "missing"}); got != "| summarize count()" {
		t.Errorf("missing base query should preserve continuation: %q", got)
	}
}

func TestDashboardVariableHelperBoundaries(t *testing.T) {
	if got := VariableDeps("", map[string]bool{"Base": true}); len(got) != 0 {
		t.Errorf("empty variable dependencies = %v", got)
	}
	if got := VariableDeps(`$Base + $Base:noquote + $Unknown + $Child:backtick`,
		map[string]bool{"Base": true, "Child": true}); !slices.Equal(got, []string{"Base", "Child"}) {
		t.Errorf("distinct variable dependencies = %v", got)
	}
	vars := []DashboardVariable{
		{Key: "CycleA", Type: "query", Input: `fetch spans | filter x == $CycleB`},
		{Key: "CycleB", Type: "query", Input: `fetch spans | filter x == $CycleA`},
	}
	sorted := SortVariablesByDeps(vars)
	if len(sorted) != len(vars) || sorted[0].Key != "CycleA" || sorted[1].Key != "CycleB" {
		t.Errorf("cyclic variables should preserve document order: %+v", sorted)
	}
	if got := SortVariablesByDeps(nil); got != nil {
		t.Errorf("empty sorted variables = %v, want nil", got)
	}
	single := []DashboardVariable{{Key: "Only"}}
	if got := SortVariablesByDeps(single); len(got) != 1 || got[0].Key != "Only" || &got[0] == &single[0] {
		t.Errorf("single-variable sort should preserve values in a copied slice: %+v", got)
	}
	if got := ParseCSVOptions(" alpha, ,beta,alpha "); !slices.Equal(got, []string{"alpha", "beta"}) {
		t.Errorf("CSV options = %v", got)
	}
	if got := ExtractVariableOptions(nil); got != nil {
		t.Errorf("empty variable records = %v, want nil", got)
	}
	if got := ExtractVariableOptions([]map[string]any{{}}); got != nil {
		t.Errorf("empty variable record = %v, want nil", got)
	}
	if got := ExtractVariableOptions([]map[string]any{
		{"other": "first", "name": "preferred"},
		{"other": "second", "name": "preferred"},
	}); !slices.Equal(got, []string{"preferred"}) {
		t.Errorf("preferred variable column values = %v", got)
	}

	input := map[string]DashboardVarValue{
		"Base":              {Values: []string{"service-a"}},
		"dt_timeframe_from": {Values: []string{"old"}},
	}
	withBounds := WithTimeframeVars(input, "start", "")
	if withBounds["dt_timeframe_from"].Values[0] != "start" || withBounds["dt_timeframe_to"].Values != nil {
		t.Errorf("partial timeframe variables = %+v", withBounds)
	}
	if input["dt_timeframe_from"].Values[0] != "old" || len(input) != 2 {
		t.Errorf("WithTimeframeVars mutated its input: %+v", input)
	}
	if got := SubstituteVariables("fetch spans", nil); got != "fetch spans" {
		t.Errorf("query without substitutions changed to %q", got)
	}
	if got := SubstituteVariables("fetch spans | filter x == $Unknown", map[string]DashboardVarValue{}); got != "fetch spans | filter x == $Unknown" {
		t.Errorf("unknown variable was changed to %q", got)
	}
}

func TestDashboardVariableGraphAndArrayOptions(t *testing.T) {
	vars := []DashboardVariable{
		{Key: "Child", Type: "query", Input: "fetch spans | filter service == $Base"},
		{Key: "Independent", Type: "text"},
		{Key: "Base", Type: "query", Input: "fetch spans"},
	}
	sorted := SortVariablesByDeps(vars)
	if len(sorted) != 3 || sorted[0].Key != "Independent" ||
		sorted[1].Key != "Base" || sorted[2].Key != "Child" {
		t.Errorf("dependency sort = %+v", sorted)
	}
	cycles := CyclicVariables([]DashboardVariable{
		{Key: "A", Type: "query", Input: "$B"},
		{Key: "B", Type: "query", Input: "$A"},
		{Key: "Dependent", Type: "query", Input: "$A"},
		{Key: "Self", Type: "query", Input: "$Self"},
		{Key: "Plain", Type: "text", Input: "$A"},
	})
	if !cycles["A"] || !cycles["B"] || !cycles["Self"] ||
		cycles["Dependent"] || cycles["Plain"] {
		t.Errorf("cyclic variables = %v", cycles)
	}

	options := ExtractVariableOptions([]map[string]any{
		{"values": []any{"alpha", nil, 7, "alpha"}, "other": "ignored"},
		{"values": []string{"beta", "gamma", "beta"}},
		{"values": nil},
	})
	if !slices.Equal(options, []string{"alpha", "7", "beta", "gamma"}) {
		t.Errorf("array variable options = %v", options)
	}
}

func TestDashboardOptionalSchemaShapesAndParseFailures(t *testing.T) {
	if _, err := ParseDashboardDoc(nil); err == nil {
		t.Fatal("empty dashboard document should fail")
	}
	if _, err := ParseDashboardDoc([]byte(`{"tiles":`)); err == nil {
		t.Fatal("malformed dashboard JSON should fail")
	}
	doc, err := ParseDashboardDoc([]byte(`{}`))
	if err != nil {
		t.Fatalf("empty object should parse: %v", err)
	}
	if doc.Tiles == nil || doc.Layouts == nil {
		t.Fatalf("missing tile/layout maps were not initialized: %+v", doc)
	}

	var scalarOrder DashboardStringList
	if err := json.Unmarshal([]byte(`"service"`), &scalarOrder); err != nil ||
		!slices.Equal([]string(scalarOrder), []string{"service"}) {
		t.Errorf("scalar DashboardStringList = %v, err=%v", scalarOrder, err)
	}
	var table DashboardTableCfg
	if err := json.Unmarshal([]byte(`{
		"columnOrder":"service",
		"sortBy":{"column":"count","order":"descending"}
	}`), &table); err != nil {
		t.Fatalf("legacy table settings: %v", err)
	}
	if !slices.Equal(table.ColumnOrder, []string{"service"}) ||
		table.SortBy.Field != "count" || table.SortBy.Direction != "descending" {
		t.Errorf("legacy table settings = %+v", table)
	}
	if err := json.Unmarshal([]byte(`{
		"columnOrder":["service","duration"],
		"sortBy":[{"field":"latency","direction":"asc"}]
	}`), &table); err != nil {
		t.Fatalf("list table settings: %v", err)
	}
	if !slices.Equal(table.ColumnOrder, []string{"service", "duration"}) ||
		table.SortBy.Field != "latency" || table.SortBy.Direction != "asc" {
		t.Errorf("list table settings = %+v", table)
	}

	var rule DashboardColorRule
	if err := json.Unmarshal([]byte(`{
		"field":"cpu","comparator":">=","value":"5",
		"customColor":{"Default":"#ff0000"}
	}`), &rule); err != nil {
		t.Fatalf("color rule settings: %v", err)
	}
	if rule.Field != "cpu" || rule.Comparator != ">=" || rule.Value != "5" ||
		rule.CustomColor["Default"] != "#ff0000" {
		t.Errorf("color rule = %+v", rule)
	}
}

func TestDashboardTimeframeFallbackAndInvalidBoundaries(t *testing.T) {
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.FixedZone("offset", 2*60*60))
	for _, tt := range []struct {
		from, to string
	}{
		{from: ""},
		{from: "now()-1q", to: "now()"},
		{from: "now()-1h", to: "not-a-time"},
	} {
		if _, ok := ParseDashboardTimeframe(tt.from, tt.to, now); ok {
			t.Errorf("accepted invalid timeframe (%q, %q)", tt.from, tt.to)
		}
	}
	if _, ok := ParseDashboardTimeframe("now()-1h", "", now); !ok {
		t.Fatal("empty timeframe end should mean now")
	}
	if _, ok := ParseDashboardTimeframe("now()-1h", "NOW", now); !ok {
		t.Fatal("case-insensitive now end should be accepted")
	}
	start, end := TimeframeBounds(Timeframe{}, now)
	if start != now.UTC().Add(-DefaultTimeframe.Dur).Format(time.RFC3339) ||
		end != now.UTC().Format(time.RFC3339) {
		t.Errorf("zero-duration timeframe fallback = %q → %q", start, end)
	}
	absoluteStart := now.UTC().Add(-time.Hour)
	start, end = TimeframeBounds(Timeframe{From: absoluteStart}, now)
	if start != absoluteStart.Format(time.RFC3339) || end != now.UTC().Format(time.RFC3339) {
		t.Errorf("open absolute timeframe = %q → %q", start, end)
	}
	if got := FormatDashboardNumber(math.NaN(), nil); got != "—" {
		t.Errorf("NaN dashboard number = %q", got)
	}
	if got := FormatDashboardNumber(math.Inf(1), nil); got != "—" {
		t.Errorf("infinite dashboard number = %q", got)
	}
	decimals := 0
	if got := FormatDashboardNumber(65.4, &DashboardUnitOverride{BaseUnit: "percent", Decimals: &decimals}); got != "65%" {
		t.Errorf("integer percent formatting = %q", got)
	}
	if got := FormatDashboardNumber(1.25, &DashboardUnitOverride{Decimals: &decimals, Suffix: "req/s"}); got != "1 req/s" {
		t.Errorf("decimal and suffix formatting = %q", got)
	}
	if got := FormatDashboardNumber(2, &DashboardUnitOverride{BaseUnit: "millisecond"}); got != "2.0ms" {
		t.Errorf("millisecond unit formatting = %q", got)
	}
}

func TestDashboardTimeframeOffsetsAndSnapping(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 34, 56, 0, time.UTC)
	to := now.Format(time.RFC3339)
	tests := []struct {
		from string
		want time.Time
	}{
		{from: "now-30s", want: now.Add(-30 * time.Second)},
		{from: "now()-15m", want: now.Add(-15 * time.Minute)},
		{from: "now-2h", want: now.Add(-2 * time.Hour)},
		{from: "now()-3d", want: now.AddDate(0, 0, -3)},
		{from: "now-2w", want: now.AddDate(0, 0, -14)},
		{from: "now()-1M", want: now.AddDate(0, -1, 0)},
		{from: "now-1y", want: now.AddDate(-1, 0, 0)},
		{from: "now+2h", want: now.Add(2 * time.Hour)},
		{from: "now@h", want: time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)},
		{from: "now-1d@d", want: time.Date(2026, time.December, 15, 0, 0, 0, 0, time.UTC)},
		{from: "now-1w@w", want: time.Date(2026, time.December, 7, 0, 0, 0, 0, time.UTC)},
		{from: "now-1M@M", want: time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)},
		{from: "now+1y@y", want: time.Date(2027, time.January, 1, 0, 0, 0, 0, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.from, func(t *testing.T) {
			got, ok := ParseDashboardTimeframe(tt.from, to, now)
			if !ok {
				t.Fatalf("rejected dashboard timeframe %q", tt.from)
			}
			if !got.From.Equal(tt.want) {
				t.Errorf("timeframe %q starts at %s, want %s", tt.from, got.From, tt.want)
			}
		})
	}
	relative, ok := ParseDashboardTimeframe("-1d", "", now)
	if !ok || relative.Label != "1d" || relative.Dur != 24*time.Hour || !relative.From.IsZero() {
		t.Errorf("relative timeframe = %+v, %v", relative, ok)
	}
}

func TestDashboardThresholdOperatorBoundaries(t *testing.T) {
	for _, tt := range []struct {
		operator string
		want     bool
	}{
		{operator: "=", want: true},
		{operator: "==", want: true},
		{operator: "!=", want: false},
		{operator: ">", want: false},
		{operator: ">=", want: true},
		{operator: "≥", want: true},
		{operator: "<", want: false},
		{operator: "<=", want: true},
		{operator: "≤", want: true},
		{operator: "unsupported", want: false},
	} {
		rules := []DashboardThresholdRule{{
			Comparator: tt.operator, Value: "5",
			Color: DashboardColorSpec{"Default": "warning"},
		}}
		got, ok := EvalThreshold(5, rules)
		if ok != tt.want || (ok && got != "warn") {
			t.Errorf("EvalThreshold(5 %q 5) = (%q, %v), want match=%v",
				tt.operator, got, ok, tt.want)
		}
	}
	if got, ok := EvalThreshold("ALERT", []DashboardThresholdRule{{
		Comparator: "==", Value: "alert",
		Color: DashboardColorSpec{"Default": "critical"},
	}}); !ok || got != "crit" {
		t.Errorf("case-insensitive text threshold = (%q, %v)", got, ok)
	}
	if _, ok := EvalThreshold(nil, []DashboardThresholdRule{{Comparator: "=", Value: 0}}); ok {
		t.Fatal("nil value should not match a threshold")
	}
	if _, ok := EvalThreshold(1, nil); ok {
		t.Fatal("empty threshold rules should not match")
	}
}
