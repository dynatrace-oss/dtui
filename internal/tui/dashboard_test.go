package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

const sampleDashboardJSON = `{
	"version": 21,
	"settings": {
		"defaultTimeframe": {
			"enabled": true,
			"value": { "from": "now()-7d", "to": "now()" }
		}
	},
	"variables": [
		{
			"key": "Service",
			"type": "query",
			"visible": true,
			"editable": true,
			"input": "smartscapeNodes SERVICE | fields name",
			"multiple": false
		},
		{
			"key": "Env",
			"type": "csv",
			"visible": true,
			"editable": true,
			"input": "prod, staging",
			"multiple": true,
			"defaultValue": ["3420b2ac-f1cf-4b24-b62d-61ba1ba8ed05*"]
		},
		{
			"key": "Limit",
			"type": "text",
			"visible": true,
			"editable": true,
			"defaultValue": "10"
		}
	],
	"tiles": {
		"1": { "type": "markdown", "content": "# Fleet Overview\n\nLive health summary." },
		"2": {
			"type": "data",
			"title": "Errors",
			"query": "fetch logs | filter service == $Service and in(env, array($Env)) | summarize errors = count()",
			"visualization": "singleValue",
			"visualizationSettings": {
				"singleValue": { "recordField": "errors", "label": "Error count" },
				"thresholds": [{
					"field": "errors",
					"rules": [{ "comparator": "≥", "value": 10, "color": { "Default": "#cd3741" } }]
				}]
			}
		},
		"3": {
			"type": "data",
			"title": "Latency",
			"query": "timeseries p90 = avg(dt.service.request.response_time) | filter service == $Service",
			"visualization": "lineChart",
			"visualizationSettings": {
				"unitsOverrides": [{ "identifier": "p90", "baseUnit": "nanosecond" }]
			}
		},
		"4": {
			"type": "data",
			"title": "By status",
			"query": "fetch spans | summarize c = count(), by:{status}",
			"visualization": "pieChart"
		},
		"5": {
			"type": "data",
			"title": "Top endpoints",
			"query": "fetch spans | limit $Limit:noquote",
			"visualization": "table",
			"visualizationSettings": {
				"table": {
					"columnOrder": ["[\"Endpoint\"]", "[\"Count\"]"],
					"columnTypeOverrides": [{ "fields": ["Endpoint"], "value": "markdown" }]
				}
			}
		},
		"6": { "type": "code", "title": "Custom JS", "input": "return 1;" },
		"7": { "type": "slo", "title": "Checkout SLO", "input": "slo-123" }
	},
	"layouts": {
		"1": { "x": 0, "y": 0, "w": 24, "h": 2 },
		"2": { "x": 0, "y": 2, "w": 12, "h": 4 },
		"3": { "x": 12, "y": 2, "w": 12, "h": 6 },
		"4": { "x": 0, "y": 8, "w": 12, "h": 6 },
		"5": { "x": 12, "y": 8, "w": 12, "h": 8 },
		"6": { "x": 0, "y": 16, "w": 12, "h": 3 },
		"7": { "x": 12, "y": 16, "w": 12, "h": 3 }
	}
}`

func driveCmd(v *dashboardView, cmd tea.Cmd) {
	driveCmdAtDepth(v, cmd, 0)
}

func driveCmdAtDepth(v *dashboardView, cmd tea.Cmd, depth int) {
	if depth >= 256 {
		panic("dashboard command chain exceeded its test bound")
	}
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			driveCmdAtDepth(v, sub, depth+1)
		}
		return
	}
	next := v.Update(msg)
	if next != nil {
		driveCmdAtDepth(v, next, depth+1)
	}
}

func TestDashboardViewLoadsVariablesAndRendersAllTileTypes(t *testing.T) {
	var seenQueries []string
	ds := &dataSource{
		sources: map[string]Source{
			"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
				return []map[string]any{{
					"id":      id,
					"name":    "Fleet Overview",
					"content": sampleDashboardJSON,
				}}, nil
			},
		},
		runFn: func(dql string) ([]map[string]any, error) {
			seenQueries = append(seenQueries, dql)
			switch {
			case strings.Contains(dql, "smartscapeNodes SERVICE"):
				return []map[string]any{{"name": "checkout"}, {"name": "payments"}}, nil
			case strings.Contains(dql, "summarize errors = count()"):
				return []map[string]any{{"errors": 42.0}}, nil
			case strings.Contains(dql, "timeseries p90"):
				return []map[string]any{{
					"p90":       []any{1e6, 2.5e6, 1.8e6, 3.2e6},
					"timeframe": map[string]any{"start": "2026-05-01T10:00:00Z", "end": "2026-05-01T12:00:00Z"},
				}}, nil
			case strings.Contains(dql, "by:{status}"):
				return []map[string]any{
					{"status": "200", "c": 80.0},
					{"status": "500", "c": 20.0},
				}, nil
			case strings.Contains(dql, "fetch spans | limit"):
				return []map[string]any{
					{"Endpoint": "[/api/pay](https://example.com)", "Count": 12.0},
				}, nil
			default:
				return nil, nil
			}
		},
	}

	v := newDashboardView(ds, "dash-1", "Fleet Overview", nil, catalog.DefaultTimeframe)
	v.Update(bodySizeMsg{width: 140, height: 76})
	driveCmd(v, v.Init())

	if v.Busy() {
		t.Fatal("expected dashboardView to finish loading")
	}
	if v.tf.Label != "7d" {
		t.Errorf("expected dashboard defaultTimeframe 7d, got %q", v.tf.Label)
	}
	// Verify variable substitution happened on tile queries.
	var foundSubst bool
	for _, q := range seenQueries {
		if strings.Contains(q, `service == "checkout"`) && strings.Contains(q, `array("prod", "staging")`) {
			foundSubst = true
		}
	}
	if !foundSubst {
		t.Errorf("expected substituted variables in tile queries, got: %v", seenQueries)
	}

	// Render full dashboard grid at wide size and narrow size.
	wide := ansi.Strip(v.View(140, 80))
	for _, want := range []string{
		"Fleet Overview",
		"$Service=checkout",
		"$Env=All (2)",
		"Errors",
		"42",
		"Latency",
		"By status",
		"80%",
		"Top endpoints",
		"/api/pay",
		"code tile",
		"slo-123",
	} {
		if !strings.Contains(wide, want) {
			t.Errorf("wide View missing %q:\n%s", want, wide)
		}
	}

	// Narrow terminal must not panic.
	_ = v.View(50, 18)

	// Navigate to tile 1 ("Errors"), verify DQL() and zoom/unzoom.
	v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if got := v.DQL(); !strings.Contains(got, `service == "checkout"`) {
		t.Errorf("focused tile DQL = %q", got)
	}
	v.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !v.zoomed {
		t.Fatal("expected enter to zoom focused tile")
	}
	zoomOut := ansi.Strip(v.View(100, 30))
	if !strings.Contains(zoomOut, "Errors") || !strings.Contains(zoomOut, "42") {
		t.Errorf("zoomed View missing tile content:\n%s", zoomOut)
	}
	cmd := v.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil || v.zoomed {
		t.Fatal("expected esc in zoom mode to unzoom and claimKey")
	}
}

func TestDashboardViewVariablePickerRequeriesTiles(t *testing.T) {
	var lastTileDQL string
	ds := &dataSource{
		sources: map[string]Source{
			"dashboard-doc": func(_ context.Context, _ catalog.Scope, _ string) ([]map[string]any, error) {
				return []map[string]any{{"id": "d1", "name": "D1", "content": sampleDashboardJSON}}, nil
			},
		},
		runFn: func(dql string) ([]map[string]any, error) {
			if strings.Contains(dql, "smartscapeNodes SERVICE") {
				return []map[string]any{{"name": "checkout"}, {"name": "payments"}}, nil
			}
			if strings.Contains(dql, "summarize errors") {
				lastTileDQL = dql
			}
			return []map[string]any{{"errors": 1.0}}, nil
		},
	}
	v := newDashboardView(ds, "d1", "D1", nil, catalog.DefaultTimeframe)
	v.Update(bodySizeMsg{width: 120, height: 36})
	driveCmd(v, v.Init())

	// Open variable picker ('v'), select first var ($Service), pick 2nd option ("payments").
	v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'v'}})
	if !v.InputActive() {
		t.Fatal("expected InputActive while variable picker is open")
	}
	v.Update(tea.KeyMsg{Type: tea.KeyEnter})
	v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	cmd := v.Update(tea.KeyMsg{Type: tea.KeyEnter})
	driveCmd(v, cmd)

	if !strings.Contains(lastTileDQL, `service == "payments"`) {
		t.Errorf("expected re-query with payments, got %q", lastTileDQL)
	}
}

func TestDashboardViewErrorStates(t *testing.T) {
	ds := &dataSource{
		sources: map[string]Source{
			"dashboard-doc": func(_ context.Context, _ catalog.Scope, _ string) ([]map[string]any, error) {
				return nil, errors.New("403 forbidden")
			},
		},
	}
	v := newDashboardView(ds, "d-err", "Broken", nil, catalog.DefaultTimeframe)
	driveCmd(v, v.Init())
	out := ansi.Strip(v.View(80, 24))
	if !strings.Contains(out, "403 forbidden") {
		t.Errorf("expected error in View, got:\n%s", out)
	}
}

func TestDashboardsTableEnterOpensDashboardView(t *testing.T) {
	spec := catalog.Lookup("dashboards")
	if spec == nil {
		t.Fatal("dashboards spec missing")
	}
	ds := &dataSource{sources: map[string]Source{
		"dashboards": func(_ context.Context, _ catalog.Scope, _ string) ([]map[string]any, error) {
			return nil, nil
		},
	}}
	tv := newTableView(ds, spec, catalog.Scope{Timeframe: catalog.DefaultTimeframe})
	tv.Update(dataMsg{owner: tv, seq: tv.seq, records: []map[string]any{
		{"id": "dash-99", "name": "My Board", "type": "dashboard"},
	}})

	cmd := tv.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter on dashboards row returned nil cmd")
	}
	msg, ok := cmd().(dashboardMsg)
	if !ok || msg.id != "dash-99" || msg.name != "My Board" {
		t.Fatalf("expected dashboardMsg{dash-99, My Board}, got %#v", cmd())
	}

	// 'd' must still open the raw metadata inspector.
	dcmd := tv.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'d'}})
	if dcmd == nil {
		t.Fatal("'d' on dashboards row returned nil cmd")
	}
	if _, ok := dcmd().(inspectMsg); !ok {
		t.Fatalf("expected inspectMsg on 'd', got %T", dcmd())
	}
}
