package tui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/exec"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func openDashboardJSONForDecodeTest(
	t *testing.T,
	raw string,
	runFn func(string) ([]map[string]any, error),
) *dashboardView {
	t.Helper()
	ds := &dataSource{
		sources: map[string]Source{
			"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
				return []map[string]any{{"id": id, "name": "Synthetic dashboard", "content": raw}}, nil
			},
		},
		runFn: runFn,
	}
	v := newDashboardView(ds, "dashboard-synthetic-decode", "Synthetic dashboard", nil, catalog.DefaultTimeframe)
	v.Update(bodySizeMsg{width: 160, height: 50})
	driveCmd(v, v.Init())
	if v.doc == nil {
		t.Fatalf("dashboard document did not load: %v", v.docErr)
	}
	return v
}

func dashboardStateForDecodeTest(t *testing.T, v *dashboardView, id string) *tileRenderState {
	t.Helper()
	for _, st := range v.tiles {
		if st.entry.ID == id {
			return st
		}
	}
	t.Fatalf("tile %s not found", id)
	return nil
}

func TestDashboardInvalidTileTimeframeBlocksQuery(t *testing.T) {
	var calls int
	raw := `{
		"tiles": {"1": {
			"type": "data",
			"query": "fetch logs | fields timestamp",
			"timeframe": {
				"tileTimeframeEnabled": true,
				"tileTimeframe": {"from": "now()-2d", "to": false}
			}
		}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		calls++
		return nil, nil
	})
	st := dashboardStateForDecodeTest(t, v, "1")
	if calls != 0 {
		t.Fatalf("runFn calls = %d, want 0", calls)
	}
	if st.err == nil || st.err.Error() != "timeframe.tileTimeframe.to: want string, got boolean" {
		t.Errorf("tile error = %v, want a timeframe.to decode error", st.err)
	}
	if !st.hasLoaded || st.loading || st.queued || v.Busy() {
		t.Errorf("invalid tile is not settled: state=%+v busy=%v", st, v.Busy())
	}
	if got := ansi.Strip(v.View(120, 36)); !strings.Contains(got, "timeframe") {
		t.Errorf("tile error is not rendered:\n%s", got)
	}
}

func TestDashboardInvalidQueryScanLimitBlocksQuery(t *testing.T) {
	var calls int
	raw := `{
		"tiles": {"1": {
			"type": "data",
			"query": "fetch logs | fields timestamp",
			"querySettings": {"defaultScanLimitGbytes": "unlimited"}
		}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		calls++
		return nil, nil
	})
	st := dashboardStateForDecodeTest(t, v, "1")
	if calls != 0 {
		t.Fatalf("runFn calls = %d, want 0", calls)
	}
	if st.err == nil || st.err.Error() != "querySettings.defaultScanLimitGbytes: want number, got string" {
		t.Errorf("tile error = %v, want a path-qualified scan-limit decode error", st.err)
	}
	if !st.hasLoaded || v.Busy() {
		t.Errorf("invalid tile should be settled: state=%+v busy=%v", st, v.Busy())
	}
}

func TestDashboardValidQuerySettingsAreUsedInDispatch(t *testing.T) {
	raw := `{
		"tiles":{"1":{
			"type":"data",
			"query":"fetch logs | fields timestamp",
			"querySettings":{"maxResultRecords":25,"defaultScanLimitGbytes":2.5},
			"timeframe":{"tileTimeframeEnabled":true,"tileTimeframe":{"from":"now()-3d","to":"now()"}},
			"segments":{"tileSegmentsEnabled":true,"tileSegments":[
				{"id":"segment-synthetic","variables":[{"name":"environment","values":["staging"]}]}
			]}
		}}
	}`
	var query string
	var options exec.DQLExecuteOptions
	var calls int
	ds := &dataSource{
		sources: map[string]Source{
			"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
				return []map[string]any{{"id": id, "name": "Synthetic dashboard", "content": raw}}, nil
			},
		},
		runOptionsFn: func(_ context.Context, dql string, opts exec.DQLExecuteOptions) ([]map[string]any, error) {
			calls++
			query = dql
			options = opts
			return nil, nil
		},
	}
	v := newDashboardView(ds, "dashboard-synthetic-options", "Synthetic dashboard", nil, catalog.DefaultTimeframe)
	v.Update(bodySizeMsg{width: 160, height: 50})
	driveCmd(v, v.Init())

	if calls != 1 {
		t.Fatalf("query calls = %d, want 1", calls)
	}
	st := dashboardStateForDecodeTest(t, v, "1")
	if query != st.dql || query != "fetch logs | fields timestamp" {
		t.Errorf("dispatched DQL = %q, want %q", query, st.dql)
	}
	if options.MaxResultRecords != 25 || options.DefaultScanLimitGbytes != 2.5 {
		t.Errorf("execution limits = %+v, want max records 25 and scan limit 2.5", options)
	}
	if options.DefaultTimeframeStart != st.timeframeStart || options.DefaultTimeframeEnd != st.timeframeEnd {
		t.Errorf("execution timeframe = %q..%q, want %q..%q",
			options.DefaultTimeframeStart, options.DefaultTimeframeEnd, st.timeframeStart, st.timeframeEnd)
	}
	if len(options.Segments) != 1 || options.Segments[0].ID != "segment-synthetic" ||
		len(options.Segments[0].Variables) != 1 ||
		options.Segments[0].Variables[0].Name != "environment" ||
		!slices.Equal(options.Segments[0].Variables[0].Values, []string{"staging"}) {
		t.Errorf("execution segments = %+v, want the decoded tile segment", options.Segments)
	}
}

func TestDashboardDisabledBrokenTileOverridesUseDashboardScope(t *testing.T) {
	var calls int
	raw := `{
		"settings": {
			"defaultTimeframe": {"enabled": true, "value": {"from": "now()-2d", "to": "now()"}}
		},
		"tiles": {"1": {
			"type": "data",
			"query": "fetch logs | fields timestamp",
			"timeframe": {
				"tileTimeframeEnabled": false,
				"tileTimeframe": {"from": "now()-7d", "to": false}
			},
			"segments": {
				"tileSegmentsEnabled": false,
				"tileSegments": [{"id": 5}]
			}
		}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		calls++
		return []map[string]any{{"timestamp": "synthetic"}}, nil
	})
	if calls != 1 {
		t.Fatalf("runFn calls = %d, want 1", calls)
	}
	if v.tf.Label != "2d" {
		t.Errorf("dashboard timeframe = %q, want 2d", v.tf.Label)
	}
	st := dashboardStateForDecodeTest(t, v, "1")
	if st.err != nil {
		t.Errorf("disabled malformed overrides should be ignored, got %v", st.err)
	}
	if st.showSegmentBadge {
		t.Error("disabled tile segments should not be applied")
	}
	wantStart, wantEnd := catalog.TimeframeBounds(v.tf, v.generationNow)
	if st.timeframeStart != wantStart || st.timeframeEnd != wantEnd {
		t.Errorf("disabled malformed timeframe bounds = (%q, %q), want dashboard bounds (%q, %q)",
			st.timeframeStart, st.timeframeEnd, wantStart, wantEnd)
	}
}

func TestDashboardInvalidTileSegmentBlocksQuery(t *testing.T) {
	var calls int
	raw := `{
		"tiles": {"1": {
			"type": "data",
			"query": "fetch logs | fields timestamp",
			"segments": {"tileSegmentsEnabled": true, "tileSegments": [{"id": 5}]}
		}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		calls++
		return nil, nil
	})
	st := dashboardStateForDecodeTest(t, v, "1")
	if calls != 0 {
		t.Fatalf("runFn calls = %d, want 0", calls)
	}
	if st.err == nil || !strings.Contains(st.err.Error(), "segments") || !strings.Contains(st.err.Error(), "id") {
		t.Errorf("tile error = %v, want a segment id decode error", st.err)
	}
}

func TestDashboardUndecodableTileEnableFlagBlocksQuery(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
	}{
		{
			name: "timeframe",
			raw:  `"timeframe":{"tileTimeframeEnabled":"false","tileTimeframe":{"to":false}}`,
		},
		{
			name: "segments",
			raw:  `"segments":{"tileSegmentsEnabled":"false","tileSegments":[{"id":5}]}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			raw := `{"tiles":{"1":{"type":"data","query":"fetch logs | fields timestamp",` + tc.raw + `}}}`
			v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
				calls++
				return nil, nil
			})
			st := dashboardStateForDecodeTest(t, v, "1")
			if calls != 0 || st.err == nil {
				t.Errorf("runFn calls=%d tile error=%v; want blocked tile and an error", calls, st.err)
			}
		})
	}
}

func TestDashboardBrokenDefaultSegmentsAreStrictWhenEnabled(t *testing.T) {
	for _, tc := range []struct {
		name    string
		segment string
		wantErr bool
	}{
		{name: "enabled", segment: `{"enabled":true,"value":[{"id":5}]}`, wantErr: true},
		{name: "disabled", segment: `{"enabled":false,"value":[{"id":5}]}`},
		{name: "invalid enable flag", segment: `{"enabled":"false","value":[]}`, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"settings":{"defaultSegments":` + tc.segment + `}}`
			_, err := catalog.ParseDashboardDoc([]byte(raw))
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseDashboardDoc error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr && !strings.Contains(err.Error(), "settings.defaultSegments") {
				t.Errorf("error = %v, want the settings.defaultSegments path", err)
			}
		})
	}
}

func TestDashboardDefaultTimeframeStrictnessAndDisabledPayload(t *testing.T) {
	for _, tc := range []struct {
		name    string
		value   string
		wantErr bool
	}{
		{
			name:    "enabled malformed",
			value:   `{"enabled":true,"value":{"from":"now()-2d","to":false}}`,
			wantErr: true,
		},
		{
			name:  "disabled malformed payload",
			value: `{"enabled":false,"value":{"from":false}}`,
		},
		{
			name:    "undecodable enable flag",
			value:   `{"enabled":"false","value":{"from":false}}`,
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := catalog.ParseDashboardDoc([]byte(`{"settings":{"defaultTimeframe":` + tc.value + `}}`))
			if (err != nil) != tc.wantErr {
				t.Fatalf("ParseDashboardDoc error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr && !strings.Contains(err.Error(), "settings.defaultTimeframe") {
				t.Errorf("error = %v, want the settings.defaultTimeframe path", err)
			}
		})
	}
}

func TestDashboardBrokenBaseQueryIsStrict(t *testing.T) {
	_, err := catalog.ParseDashboardDoc([]byte(`{
		"content": {"baseQueries": [{"key": "base", "query": 5}]}
	}`))
	if err == nil || !strings.Contains(err.Error(), "content.baseQueries[0].query") {
		t.Fatalf("ParseDashboardDoc error = %v, want content.baseQueries[0].query error", err)
	}
}

func TestDashboardInvalidVariableBlocksDependentTilesOnly(t *testing.T) {
	var calls []string
	raw := `{
		"variables": [{"key":"Broken","type":"query","input":5}],
		"tiles": {
			"1": {"type":"data","query":"fetch logs | filter service == $Broken"},
			"2": {"type":"data","query":"fetch logs | fields independent"}
		},
		"layouts": {"1":{"x":0,"y":0,"w":12,"h":1},"2":{"x":12,"y":0,"w":12,"h":1}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(dql string) ([]map[string]any, error) {
		calls = append(calls, dql)
		return []map[string]any{{"independent": "synthetic"}}, nil
	})
	if len(calls) != 1 || calls[0] != "fetch logs | fields independent" {
		t.Fatalf("queries = %q, want only independent tile query", calls)
	}
	if vs := v.varByKey["Broken"]; vs == nil || vs.err == nil {
		t.Fatalf("Broken variable state = %+v, want a visible error", vs)
	}
	if got := ansi.Strip(v.renderVarsBar(120)); !strings.Contains(got, "$Broken=err") {
		t.Errorf("variable error marker missing: %q", got)
	}
	dependent := dashboardStateForDecodeTest(t, v, "1")
	if dependent.err == nil || dependent.hasLoaded != true ||
		!strings.Contains(dependent.err.Error(), "variable $Broken can't be read:") {
		t.Errorf("dependent tile state = %+v, want settled variable error", dependent)
	}
	if independent := dashboardStateForDecodeTest(t, v, "2"); !independent.hasLoaded || independent.err != nil {
		t.Errorf("independent tile state = %+v, want successful load", independent)
	}
}

func TestDashboardVariableDecodeErrorsPropagateTransitively(t *testing.T) {
	var calls []string
	raw := `{
		"variables": [
			{"key":"A","type":"query","input":5},
			{"key":"B","type":"query","input":"fetch logs | filter service == $A | fields dependent_option"},
			{"key":"C","type":"query","input":"fetch logs | fields independent_option"}
		],
		"tiles": {
			"1": {"type":"data","query":"fetch logs | filter service == $B"},
			"2": {"type":"data","query":"fetch logs | filter service == $C"}
		},
		"layouts": {"1":{"x":0,"y":0,"w":12,"h":1},"2":{"x":12,"y":0,"w":12,"h":1}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(dql string) ([]map[string]any, error) {
		calls = append(calls, dql)
		if strings.Contains(dql, "independent_option") {
			return []map[string]any{{"independent_option": "synthetic"}}, nil
		}
		return []map[string]any{{"value": "1"}}, nil
	})

	for _, key := range []string{"A", "B"} {
		vs := v.varByKey[key]
		if vs == nil || vs.err == nil || !vs.resolved || vs.loading {
			t.Errorf("%s variable state = %+v, want settled error", key, vs)
		}
	}
	bar := ansi.Strip(v.renderVarsBar(120))
	for _, marker := range []string{"$A=err", "$B=err"} {
		if !strings.Contains(bar, marker) {
			t.Errorf("variable error marker %q missing from %q", marker, bar)
		}
	}

	root := v.varByKey["A"].err.Error()
	dependent := dashboardStateForDecodeTest(t, v, "1")
	if dependent.err == nil || !dependent.hasLoaded ||
		!strings.Contains(dependent.err.Error(), "variable $B can't be read: depends on $A, which can't be read: "+root) {
		t.Errorf("dependent tile state = %+v, want settled root-cause error", dependent)
	}
	independent := dashboardStateForDecodeTest(t, v, "2")
	if independent.err != nil || !independent.hasLoaded {
		t.Errorf("independent tile state = %+v, want successful load", independent)
	}

	sawIndependentVariable, sawIndependentTile := false, false
	for _, dql := range calls {
		if strings.Contains(dql, "fields dependent_option") || strings.Contains(dql, "filter service == $B") {
			t.Errorf("blocked query was dispatched: %q", dql)
		}
		if strings.Contains(dql, "independent_option") {
			sawIndependentVariable = true
		}
		if strings.Contains(dql, `filter service == "synthetic"`) {
			sawIndependentTile = true
		}
	}
	if !sawIndependentVariable || !sawIndependentTile {
		t.Errorf("calls = %q, want independent variable and tile queries", calls)
	}
}

func TestDashboardNonQueryVariableInputsDoNotInheritDecodeBlocks(t *testing.T) {
	var calls []string
	raw := `{
		"variables": [
			{"key":"A","type":"query","input":5},
			{"key":"B","type":"csv","input":"$A,other","defaultValue":"other"},
			{"key":"C","type":"text","input":"$A","defaultValue":"literal"},
			{"key":"D","type":"query","input":"fetch logs | fields value == $A"}
		],
		"tiles": {
			"1":{"type":"data","query":"fetch logs | filter value == $B"},
			"2":{"type":"data","query":"fetch logs | filter value == $C"},
			"3":{"type":"data","query":"fetch logs | filter value == $D"}
		},
		"layouts": {
			"1":{"x":0,"y":0,"w":8,"h":1},
			"2":{"x":8,"y":0,"w":8,"h":1},
			"3":{"x":16,"y":0,"w":8,"h":1}
		}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(dql string) ([]map[string]any, error) {
		calls = append(calls, dql)
		return nil, nil
	})

	for _, key := range []string{"B", "C"} {
		if _, blocked := v.blockedVars[key]; blocked {
			t.Errorf("%s variable is incorrectly blocked: %q", key, v.blockedVars[key])
		}
	}
	if got := v.varByKey["B"].options; !slices.Equal(got, []string{"$A", "other"}) {
		t.Errorf("CSV options = %v, want literal $A and other", got)
	}
	if got := v.varByKey["B"].selected; !slices.Equal(got, []string{"other"}) {
		t.Errorf("CSV selection = %v, want [other]", got)
	}
	if got := v.varByKey["C"].selected; !slices.Equal(got, []string{"literal"}) {
		t.Errorf("text value = %v, want [literal]", got)
	}
	if v.varByKey["D"].err == nil || !v.varByKey["D"].resolved {
		t.Errorf("dependent query variable D = %+v, want settled error", v.varByKey["D"])
	}
	if tile := dashboardStateForDecodeTest(t, v, "3"); tile.err == nil || !tile.hasLoaded {
		t.Errorf("tile depending on D = %+v, want settled block", tile)
	}
	for _, id := range []string{"1", "2"} {
		tile := dashboardStateForDecodeTest(t, v, id)
		if tile.err != nil || !tile.hasLoaded {
			t.Errorf("tile %s state = %+v, want dispatched successfully", id, tile)
		}
	}
	if len(calls) != 2 {
		t.Fatalf("executor calls = %q, want exactly the two independent tiles", calls)
	}
	for _, want := range []string{
		`fetch logs | filter value == "other"`,
		`fetch logs | filter value == "literal"`,
	} {
		if !slices.Contains(calls, want) {
			t.Errorf("executor calls %q do not contain %q", calls, want)
		}
	}
	if slices.Contains(calls, "fetch logs | fields value == $A") {
		t.Errorf("blocked dependent variable query was dispatched: %q", calls)
	}
}

func TestDashboardObjectDefaultValueBlocksBeforeExecutor(t *testing.T) {
	var calls []string
	raw := `{
		"variables": [{"key":"A","type":"query","input":"fetch logs | fields option","defaultValue":{"invalid":"object"}}],
		"tiles": {"1":{"type":"data","query":"fetch logs | filter service == $A"}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(dql string) ([]map[string]any, error) {
		calls = append(calls, dql)
		return []map[string]any{{"option": "synthetic"}}, nil
	})
	if len(calls) != 0 {
		t.Errorf("executor calls = %q, want none for an unreadable defaultValue", calls)
	}
	if vs := v.varByKey["A"]; vs == nil || vs.err == nil {
		t.Errorf("variable state = %+v, want visible decode error", vs)
	}
	if tile := dashboardStateForDecodeTest(t, v, "1"); tile.err == nil || !strings.Contains(tile.err.Error(), "defaultValue: want string or array of strings, got object") {
		t.Errorf("tile state = %+v, want defaultValue root cause", tile)
	}
}

func TestDashboardOversizedFloatLayoutsRenderWithoutPanic(t *testing.T) {
	raw := `{
		"tiles": {
			"1":{"type":"markdown","content":"one"},
			"2":{"type":"markdown","content":"two"},
			"3":{"type":"markdown","content":"three"},
			"4":{"type":"markdown","content":"four"},
			"5":{"type":"markdown","content":"huge"}
		},
		"layouts": {
			"1":{"x":4.611686018427388e18,"y":0,"w":4.611686018427388e18,"h":1},
			"2":{"x":4.611686018427388e18,"y":0,"w":4.611686018427388e18,"h":1},
			"3":{"x":4.611686018427388e18,"y":0,"w":4.611686018427388e18,"h":1},
			"4":{"x":4.611686018427388e18,"y":0,"w":4.611686018427388e18,"h":1},
			"5":{"x":1e300,"y":1e300,"w":1e300,"h":1e300}
		}
	}`
	for _, size := range []struct {
		name   string
		width  int
		height int
	}{
		{name: "normal", width: 160, height: 46},
		{name: "narrow", width: 52, height: 18},
	} {
		t.Run(size.name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Errorf("dashboard render panicked: %v", recovered)
				}
			}()
			v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
				return nil, nil
			})
			_ = v.View(size.width, size.height)
		})
	}
}

func TestDashboardLargeLayoutYDoesNotCreateBlankRows(t *testing.T) {
	raw := `{
		"tiles":{"1":{"type":"markdown","content":"first"},"2":{"type":"markdown","content":"last"}},
		"layouts":{"1":{"x":0,"y":1,"w":24,"h":1},"2":{"x":0,"y":9999,"w":24,"h":1}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		return nil, nil
	})
	if len(v.rowIndices) != 2 {
		t.Fatalf("layout rows = %d, want 2", len(v.rowIndices))
	}
	rendered := ansi.Strip(v.View(100, 30))
	if lineCount := strings.Count(rendered, "\n"); lineCount >= 30 {
		t.Errorf("large Y generated blank rows: rendered %d lines", lineCount+1)
	}
}

func TestDashboardPresentationDropsAreShownOnceAndTruncated(t *testing.T) {
	raw := `{
		"version":21,
		"tiles":{"1":{"type":"data","query":"fetch logs","visualizationSettings":{
			"thresholds":[5,6,7,8,9]
		}}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		return nil, nil
	})
	st := dashboardStateForDecodeTest(t, v, "1")
	if got, want := len(st.entry.Tile.SettingDrops), 5; got != want {
		t.Fatalf("setting drops = %d, want %d: %v", got, want, st.entry.Tile.SettingDrops)
	}
	header := ansi.Strip(v.View(120, 40))
	if !strings.Contains(header, "5 tile settings unreadable; using defaults") {
		t.Errorf("header setting notice missing:\n%s", header)
	}
	v.zoomed = true
	v.focus = 0
	zoom := ansi.Strip(v.View(120, 14))
	if !strings.Contains(zoom, "visualizationSettings.thresholds[0]") ||
		!strings.Contains(zoom, "+2 more") {
		t.Errorf("zoom setting paths not capped with remainder: \n%s", zoom)
	}
	line := ansi.Strip(dashboardTileSettingDropLine(st, 48))
	if strings.Contains(line, "\n") || ansi.StringWidth(line) > 48 {
		t.Errorf("narrow setting path list is not one truncated line: %q", line)
	}
	before := len(st.entry.Tile.SettingDrops)
	_ = v.View(48, 14)
	if got := len(st.entry.Tile.SettingDrops); got != before {
		t.Errorf("setting drop count changed across render: before %d after %d", before, got)
	}
}

func TestDashboardCustomDecoderDropsShowExactPaths(t *testing.T) {
	raw := `{
		"version":21,
		"tiles":{"1":{"type":"data","query":"fetch logs","visualizationSettings":{
			"table":{"hiddenColumns":[["status"],5]},
			"dataMapping":{"x":5,"value":"count"}
		}}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		return nil, nil
	})
	st := dashboardStateForDecodeTest(t, v, "1")
	for _, path := range []string{
		"visualizationSettings.table.hiddenColumns[1]",
		"visualizationSettings.dataMapping.x",
	} {
		if !slices.Contains(st.entry.Tile.SettingDrops, path) {
			t.Errorf("setting drops = %v, want exact path %q", st.entry.Tile.SettingDrops, path)
		}
	}
	if len(st.entry.Tile.SettingDrops) != 2 {
		t.Fatalf("setting drops = %v, want exactly two paths", st.entry.Tile.SettingDrops)
	}

	v.zoomed = true
	v.focus = 0
	zoom := ansi.Strip(v.View(120, 14))
	for _, path := range []string{
		"visualizationSettings.table.hiddenColumns[1]",
		"visualizationSettings.dataMapping.x",
	} {
		if !strings.Contains(zoom, path) {
			t.Errorf("zoom output missing %q:\n%s", path, zoom)
		}
	}
}

func TestDashboardSupportedPresentationDriftDoesNotCountUnmodeledFields(t *testing.T) {
	raw := `{
		"version":21,
		"tiles":{"1":{"type":"data","query":"fetch logs","visualizationSettings":{
			"icon":"<img>",
			"colorModeType":{"palette":"synthetic"},
			"table":{"lineWrapIds":[["content"],["error.message"]],"columnWidths":{"[\"content\"]":216.578125}}
		}}}
	}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		return nil, nil
	})
	if got := len(v.tiles[0].entry.Tile.SettingDrops); got != 0 {
		t.Errorf("unmodeled presentation settings recorded %d drops", got)
	}
	if got := ansi.Strip(v.renderSchemaNotice(120)); got != "" {
		t.Errorf("supported document version produced schema notice %q", got)
	}
	if got := ansi.Strip(v.renderSettingDropNotice(120)); got != "" {
		t.Errorf("intentionally unmodeled fields produced a setting notice %q", got)
	}
}

func TestDashboardDecodeErrorsAreSettledAcrossRefresh(t *testing.T) {
	raw := `{"tiles":{"1":{"type":"data","query":"fetch logs","querySettings":{"defaultScanLimitGbytes":"bad"}}}}`
	v := openDashboardJSONForDecodeTest(t, raw, func(string) ([]map[string]any, error) {
		return nil, nil
	})
	st := dashboardStateForDecodeTest(t, v, "1")
	beforeCalls := v.inFlight
	driveCmd(v, v.Refresh())
	if st.err == nil || !st.hasLoaded || v.Busy() || v.inFlight != 0 || beforeCalls != 0 {
		t.Errorf("refresh disturbed settled decode error: state=%+v busy=%v inFlight=%d", st, v.Busy(), v.inFlight)
	}
}
