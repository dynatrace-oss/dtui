package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

var dashboardGallerySlugs = []string{
	"markdown-rich",
	"single-plain",
	"single-sparkline",
	"single-trend",
	"single-threshold",
	"meter-custom",
	"meter-field",
	"gauge",
	"line-multi",
	"area-series",
	"bar-series",
	"band-series",
	"bars-horizontal-grouped",
	"bars-horizontal-stacked",
	"bars-vertical-grouped",
	"bars-vertical-stacked",
	"pie-relative",
	"pie-absolute",
	"donut",
	"top-list",
	"honeycomb",
	"histogram",
	"heatmap-records",
	"heatmap-timeseries",
	"scatterplot",
	"treemap",
	"map-choropleth",
	"map-dot",
	"map-bubble",
	"map-connection",
	"table-rich",
	"raw",
	"record-list",
	"record-view",
	"code-tile",
	"davis-tile",
	"davis-copilot",
	"prompt-tile",
	"slo-tile",
	"explore-generated-query",
	"base-query-continuation",
	"timeframe-override",
	"segments-override",
	"error",
	"empty",
	"loading",
	"unknown-viz",
	"variable-modifiers",
	"line-multi-legend",
}

func dashboardGalleryDoc(t *testing.T) *catalog.DashboardDoc {
	t.Helper()
	raw, err := os.ReadFile("testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := catalog.ParseDashboardDoc(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func dashboardGalleryRun(dql string) ([]map[string]any, error) {
	if strings.Contains(dql, "synthetic.dashboard_options") {
		return []map[string]any{{"service": "checkout"}, {"service": "payments"}}, nil
	}
	slug := dashboardQuerySlug(dql)
	switch slug {
	case "single-plain":
		return []map[string]any{{"value": 42.5}}, nil
	case "single-sparkline":
		return []map[string]any{{"value": []any{"5", "8", nil, "7", "12"}}}, nil
	case "single-trend":
		return []map[string]any{{"cpu": []any{0.42, 0.56, nil, 0.81, 0.73}}}, nil
	case "single-threshold":
		return []map[string]any{{"errors": "104"}}, nil
	case "meter-custom":
		return []map[string]any{{"value": "64"}}, nil
	case "meter-field":
		return []map[string]any{{"value": "18", "floor": "5", "ceiling": "25"}}, nil
	case "gauge":
		return []map[string]any{{"value": "72"}}, nil
	case "line-multi", "line-multi-legend":
		checkoutRequests := syntheticLongRange(2, 16, 24)
		checkoutErrors := syntheticLongRange(1, 8, 24)
		paymentsRequests := syntheticLongRange(1, 12, 24)
		paymentsErrors := syntheticLongRange(0, 5, 24)
		checkoutRequests[7], checkoutErrors[11], paymentsRequests[17] = nil, nil, nil
		timeframe := map[string]any{"start": "2026-12-13T23:00:00Z", "end": "2026-12-14T01:00:00Z"}
		return []map[string]any{
			{
				"service": "checkout", "requests": checkoutRequests, "errors": checkoutErrors,
				"timeframe": timeframe, "interval": "300000000000",
			},
			{
				"service": "payments", "requests": paymentsRequests, "errors": paymentsErrors,
				"timeframe": timeframe, "interval": "300000000000",
			},
		}, nil
	case "area-series":
		requests := syntheticLongRange(16, 48, 24)
		errors := syntheticLongRange(3, 18, 24)
		duration := syntheticLongRange(5, 30, 24)
		requests[7], errors[11], duration[17] = nil, nil, nil
		return []map[string]any{{
			"requests": requests, "errors": errors, "duration": duration,
			"timeframe": map[string]any{"start": "2026-12-13T23:00:00Z", "end": "2026-12-14T01:00:00Z"},
			"interval":  "300000000000",
		}}, nil
	case "bar-series":
		return []map[string]any{{
			"requests":  syntheticLongRange(629, 720, 48),
			"timeframe": map[string]any{"start": "2026-12-13T23:00:00Z", "end": "2026-12-14T00:10:00Z"},
			"interval":  "87500000000",
		}}, nil
	case "heatmap-timeseries":
		errors := syntheticLongRange(1, 4, 24)
		warnings := syntheticLongRange(3, 18, 24)
		errors[8], warnings[16] = nil, nil
		return []map[string]any{{
			"ERROR": errors, "WARN": warnings,
			"timeframe": map[string]any{"start": "2026-12-13T23:00:00Z", "end": "2026-12-14T01:00:00Z"},
			"interval":  "300000000000",
		}}, nil
	case "band-series":
		return []map[string]any{{
			"lo":        []any{"1000000", "2000000", "3000000", "2000000", "4000000"},
			"avg":       []any{"2000000", "3000000", "5000000", "4000000", "6000000"},
			"hi":        []any{"3000000", "5000000", "7000000", "6000000", "8000000"},
			"timeframe": map[string]any{"start": "2026-12-13T23:00:00Z", "end": "2026-12-14T00:10:00Z"},
			"interval":  "840000000000",
		}}, nil
	case "bars-horizontal-grouped", "bars-horizontal-stacked", "bars-vertical-grouped", "bars-vertical-stacked":
		return []map[string]any{
			{"service": "checkout", "environment": "synthetic", "errors": "12", "requests": "90"},
			{"service": "payments", "environment": "staging", "errors": "5", "requests": "60"},
		}, nil
	case "pie-relative":
		return []map[string]any{
			{"service": "checkout", "requests": "997"},
			{"service": "payments", "requests": "3"},
		}, nil
	case "pie-absolute", "donut", "top-list":
		return []map[string]any{
			{"service": "checkout", "requests": "60"},
			{"service": "payments", "requests": "30"},
			{"service": "catalog", "requests": "10"},
		}, nil
	case "honeycomb":
		return []map[string]any{
			{"service": "checkout", "environment": "synthetic", "requests": "10"},
			{"service": "payments", "environment": "staging", "requests": "20"},
			{"service": "catalog", "environment": "synthetic", "requests": "30"},
			{"service": "search", "environment": "staging", "requests": "40"},
			{"service": "gateway", "environment": "synthetic", "requests": "50"},
			{"service": "worker", "environment": "staging", "requests": "60"},
		}, nil
	case "histogram":
		records := make([]map[string]any, 14)
		for i := range records {
			start, end := fmt.Sprint(i*1_000_000), fmt.Sprint((i+1)*1_000_000)
			records[i] = map[string]any{
				"range": map[string]any{"start": start, "end": end},
				"count": fmt.Sprint((i*7)%19 + 1),
			}
		}
		return records, nil
	case "heatmap-records":
		return []map[string]any{
			{"hour": "2026-12-13T23:00:00Z", "loglevel": "ERROR", "c": "1"},
			{"hour": "2026-12-14T00:00:00Z", "loglevel": "ERROR", "c": "2"},
			{"hour": "2026-12-13T23:00:00Z", "loglevel": "WARN", "c": "8"},
			{"hour": "2026-12-14T00:00:00Z", "loglevel": "WARN", "c": "12"},
		}, nil
	case "scatterplot":
		return []map[string]any{
			{"c": "0", "avg_ms": 0.02},
			{"c": "5027", "avg_ms": 0.35},
			{"c": "13820", "avg_ms": 0.91},
			{"c": "25909", "avg_ms": 2.05},
		}, nil
	case "treemap":
		return []map[string]any{
			{"service": "checkout", "requests": "60"},
			{"service": "payments", "requests": "30"},
			{"service": "catalog", "requests": "10"},
		}, nil
	case "map-choropleth":
		return []map[string]any{{"country": "SYN", "users": "50"}}, nil
	case "map-dot":
		return []map[string]any{{"city": "Northport", "latitude": 10.0, "longitude": 20.0}}, nil
	case "map-bubble":
		return []map[string]any{{"city": "Southport", "latitude": 30.0, "longitude": 40.0, "users": "75"}}, nil
	case "map-connection":
		return []map[string]any{{
			"route": "SYN → LAB", "latitudes": []any{52.52, 32.08},
			"longitudes": []any{13.40, 34.78}, "flights": "12",
		}}, nil
	case "table-rich":
		return []map[string]any{
			{"loglevel": "ERROR", "timestamp": "2026-12-14T00:00:00Z", "content": "SYNTHETIC sample row with enough text to fill the remaining table width.", "duration": "2306000", "count": "42"},
			{"loglevel": "WARN", "timestamp": "2026-12-13T23:00:00Z", "content": "Another synthetic row with a deliberately longer text column for zoom.", "duration": "5000000", "count": "20"},
		}, nil
	case "raw":
		return []map[string]any{{"service": "checkout", "nested": map[string]any{"count": "2"}}}, nil
	case "record-list":
		return []map[string]any{{"name": "first", "duration": "2306000", "count": "1"}, {"name": "second", "duration": "5000000", "count": "2"}}, nil
	case "record-view":
		return []map[string]any{{"name": "detail", "duration": "2306000", "count": "3", "enabled": true}}, nil
	case "base-query-continuation":
		return []map[string]any{{"requests": "123"}}, nil
	case "timeframe-override":
		return []map[string]any{{"value": "2"}}, nil
	case "segments-override":
		return []map[string]any{{"value": "1"}}, nil
	case "error":
		return nil, errors.New("synthetic query error")
	case "empty":
		return nil, nil
	case "loading":
		return []map[string]any{{"value": "1"}}, nil
	case "unknown-viz":
		return []map[string]any{{"field": "fallback"}}, nil
	case "variable-modifiers":
		return []map[string]any{{"count": "5"}}, nil
	default:
		return []map[string]any{{"service": "checkout", "requests": "5", "errors": "1"}}, nil
	}
}

func syntheticLongRange(start, end int64, count int) []any {
	values := make([]any, count)
	for i := range values {
		value := start
		if count > 1 {
			value += (end - start) * int64(i) / int64(count-1)
		}
		values[i] = fmt.Sprint(value)
	}
	return values
}

func dashboardQuerySlug(dql string) string {
	const marker = `tile == "`
	i := strings.Index(dql, marker)
	if i < 0 {
		return ""
	}
	value := dql[i+len(marker):]
	if end := strings.IndexByte(value, '"'); end >= 0 {
		return value[:end]
	}
	return ""
}

func dashboardGalleryView(t *testing.T) *dashboardView {
	t.Helper()
	raw, err := os.ReadFile("testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	ds := &dataSource{
		sources: map[string]Source{
			"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
				return []map[string]any{{"id": id, "name": "Synthetic gallery", "content": string(raw)}}, nil
			},
		},
		runFn: dashboardGalleryRun,
	}
	v := newDashboardView(ds, "dashboard-synthetic-001", "Synthetic gallery", nil, catalog.DefaultTimeframe)
	v.Update(bodySizeMsg{width: 160, height: 46})
	driveCmd(v, v.Init())
	for i := range v.tiles {
		v.focus = i
		v.zoomed = true
		driveCmd(v, v.scheduleVisibleTiles(nil))
		driveCmd(v, v.Update(spinnerTickMsg{}))
		v.zoomed = false
	}
	v.focus = 0
	v.scrollY = 0
	if v.Busy() {
		t.Fatal("gallery dashboard still has pending tiles")
	}
	return v
}

func dashboardGalleryTileState(t *testing.T, slug string) *tileRenderState {
	t.Helper()
	doc := dashboardGalleryDoc(t)
	for _, entry := range doc.OrderedTiles() {
		if dashboardQuerySlug(doc.QueryForTile(entry.Tile)) != slug {
			continue
		}
		records, err := dashboardGalleryRun(doc.QueryForTile(entry.Tile))
		return &tileRenderState{entry: entry, records: records, hasLoaded: true, err: err}
	}
	t.Fatalf("gallery tile %q not found", slug)
	return nil
}

func TestDashboardGalleryUsesSyntheticIdentifiersAndComposesQueries(t *testing.T) {
	doc := dashboardGalleryDoc(t)
	if len(doc.Tiles) != len(dashboardGallerySlugs) {
		t.Fatalf("gallery has %d tiles, want %d", len(doc.Tiles), len(dashboardGallerySlugs))
	}
	if query := doc.QueryForTile(doc.Tiles["40"]); !strings.Contains(query, `"explore-generated-query"`) ||
		strings.Contains(query, "must-not-run") {
		t.Errorf("explore tile should execute its generated query: %q", query)
	}
	if query := doc.QueryForTile(doc.Tiles["41"]); !strings.Contains(query, "tile == \"base-query-continuation\"\n| summarize") {
		t.Errorf("base query continuation = %q", query)
	}
	if doc.Tiles["42"].Timeframe == nil || !doc.Tiles["42"].Timeframe.Enabled {
		t.Errorf("wrapped tile timeframe not enabled: %+v", doc.Tiles["42"].Timeframe)
	}
	for _, entry := range doc.OrderedTiles() {
		if strings.Contains(entry.ID, "dynatrace") || strings.Contains(entry.Tile.Title, "customer") {
			t.Fatalf("gallery contains non-synthetic identifier/name: %+v", entry)
		}
	}
}

func TestDashboardGalleryUsesGrailSerializationAndMixedLayouts(t *testing.T) {
	doc := dashboardGalleryDoc(t)
	widths := map[int]bool{}
	heights := map[int]bool{}
	for _, entry := range doc.OrderedTiles() {
		widths[entry.Layout.W] = true
		heights[entry.Layout.H] = true
	}
	for _, width := range []int{24, 16, 12, 8, 6} {
		if !widths[width] {
			t.Errorf("gallery layout is missing width %d", width)
		}
	}
	for _, height := range []int{3, 4, 5, 6, 8} {
		if !heights[height] {
			t.Errorf("gallery layout is missing height %d", height)
		}
	}
	view := dashboardGalleryView(t)
	card := strings.Split(ansi.Strip(view.renderTileCard(mustTileIndex(t, view.doc, "2"), 19, false)), "\n")
	if len(card) < 3 || !strings.Contains(card[1], "Single value") {
		t.Errorf("narrow grid card should preserve its title: %q", card)
	}

	checkString := func(slug, field string) {
		t.Helper()
		rows, err := dashboardGalleryRun(`fetch synthetic.dashboard | filter tile == "` + slug + `"`)
		if err != nil || len(rows) == 0 {
			t.Fatalf("%s result = %v, %v", slug, rows, err)
		}
		if _, ok := rows[0][field].(string); !ok {
			t.Errorf("%s.%s has type %T, want Grail long string", slug, field, rows[0][field])
		}
	}
	checkString("single-threshold", "errors")
	checkString("record-list", "duration")
	checkString("table-rich", "count")

	histogram, err := dashboardGalleryRun(`fetch synthetic.dashboard | filter tile == "histogram"`)
	if err != nil || len(histogram) != 14 {
		t.Fatalf("histogram buckets = %d, %v", len(histogram), err)
	}
	rangeBounds, ok := histogram[0]["range"].(map[string]any)
	if !ok {
		t.Fatalf("histogram range has type %T", histogram[0]["range"])
	}
	if _, ok := rangeBounds["start"].(string); !ok {
		t.Errorf("histogram start has type %T, want duration nanosecond string", rangeBounds["start"])
	}

	bars, err := dashboardGalleryRun(`fetch synthetic.dashboard | filter tile == "bar-series"`)
	if err != nil || len(bars) == 0 {
		t.Fatalf("bar series = %v, %v", bars, err)
	}
	buckets, ok := bars[0]["requests"].([]any)
	if !ok || len(buckets) != 48 {
		t.Fatalf("bar buckets = %T (%d), want 48 values", bars[0]["requests"], len(buckets))
	}
	if _, ok := buckets[0].(string); !ok {
		t.Errorf("bar bucket has type %T, want Grail long string", buckets[0])
	}
	if _, ok := bars[0]["interval"].(string); !ok {
		t.Errorf("timeseries interval has type %T, want nanosecond string", bars[0]["interval"])
	}

	area, err := dashboardGalleryRun(`fetch synthetic.dashboard | filter tile == "area-series"`)
	if err != nil || len(area) == 0 {
		t.Fatalf("area series = %v, %v", area, err)
	}
	areaValues := area[0]["requests"].([]any)
	hasGap := false
	for _, value := range areaValues {
		hasGap = hasGap || value == nil
	}
	if !hasGap {
		t.Error("area series should contain a Grail null gap")
	}
}

func mustTileIndex(t *testing.T, doc *catalog.DashboardDoc, id string) int {
	t.Helper()
	for i, entry := range doc.OrderedTiles() {
		if entry.ID == id {
			return i
		}
	}
	t.Fatalf("tile %s missing", id)
	return 0
}

func driveGalleryAppCmd(a *app, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	msg := cmd()
	if msg == nil {
		return
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, sub := range batch {
			driveGalleryAppCmd(a, sub)
		}
		return
	}
	switch msg.(type) {
	case spinnerTickMsg, refreshTickMsg:
		return
	}
	_, next := a.Update(msg)
	driveGalleryAppCmd(a, next)
}

func openGalleryInApp(t *testing.T, a *app) *dashboardView {
	t.Helper()
	_, cmd := a.Update(key("enter"))
	driveGalleryAppCmd(a, cmd)
	v, ok := a.top().(*dashboardView)
	if !ok {
		t.Fatalf("top view = %T, want dashboardView", a.top())
	}
	if v.Busy() {
		t.Fatal("dashboard app flow has pending tile work")
	}
	return v
}
