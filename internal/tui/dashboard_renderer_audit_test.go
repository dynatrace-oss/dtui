package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/exec"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardCardBodyMaxLinesUsesLayoutHeight(t *testing.T) {
	entry := catalog.DashboardTileEntry{
		Tile:   catalog.DashboardTile{Type: "data", Visualization: "lineChart"},
		Layout: catalog.DashboardLayout{H: 3},
	}
	for _, tc := range []struct {
		height int
		want   int
	}{
		{height: 3, want: 9},
		{height: 6, want: 10},
		{height: 12, want: 16},
		{height: 0, want: 9},
	} {
		entry.Layout.H = tc.height
		if got := cardBodyMaxLines(entry, false); got != tc.want {
			t.Errorf("cardBodyMaxLines(H=%d) = %d, want %d", tc.height, got, tc.want)
		}
	}
	if got := cardBodyMaxLines(entry, true); got != 200 {
		t.Errorf("zoomed cardBodyMaxLines() = %d, want 200", got)
	}
	entry.Tile.Type = "code"
	entry.Tile.Visualization = ""
	entry.Layout.H = 5
	if got := cardBodyMaxLines(entry, false); got != 8 {
		t.Errorf("code cardBodyMaxLines(H=5) = %d, want 8", got)
	}
}

func TestDashboardZoomHeightClassification(t *testing.T) {
	seriesRecords := []map[string]any{{"values": []any{1, 2, 3}}}
	categoryRecords := []map[string]any{{"service": "checkout", "count": 2}}
	for _, tc := range []struct {
		viz      string
		records  []map[string]any
		settings catalog.DashboardVizSettings
	}{
		{viz: "lineChart", records: seriesRecords},
		{viz: "areaChart", records: seriesRecords},
		{viz: "barChart", records: seriesRecords},
		{viz: "bandChart", records: seriesRecords},
		{viz: "heatmap", records: seriesRecords},
		{viz: "scatterplot", records: []map[string]any{{"x": 1, "y": 2}},
			settings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "x", Y: "y"},
			}},
		{viz: "histogram", records: []map[string]any{{
			"range": map[string]any{"start": "0", "end": "1"}, "count": 2,
		}}},
		{viz: "singleValue"},
		{viz: "meterBar"},
		{viz: "gauge"},
		{viz: "pieChart", records: categoryRecords},
		{viz: "donutChart", records: categoryRecords},
	} {
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
				Type: "data", Visualization: tc.viz, VisualizationSettings: tc.settings,
			}},
			records: tc.records,
		}
		if !dashboardZoomUsesFixedHeight(state) {
			t.Errorf("%s should use a fixed zoom height", tc.viz)
		}
	}
	for _, layout := range []string{"vertical", "VERTICAL"} {
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
				Type:          "data",
				Visualization: "categoricalBarChart",
				VisualizationSettings: catalog.DashboardVizSettings{ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						CategoryAxis: []string{"service"}, ValueAxis: []string{"count"}, Layout: layout,
					},
				}},
			}},
			records: categoryRecords,
		}
		if !dashboardZoomUsesFixedHeight(state) {
			t.Errorf("categorical layout %q should use a fixed zoom height", layout)
		}
	}

	for _, viz := range []string{
		"table", "raw", "recordList", "recordView", "topList", "treemap", "honeycomb", "unknown",
	} {
		state := &tileRenderState{entry: catalog.DashboardTileEntry{
			Tile: catalog.DashboardTile{Type: "data", Visualization: viz},
		}}
		if dashboardZoomUsesFixedHeight(state) {
			t.Errorf("%s should retain the large scrollable zoom limit", viz)
		}
	}
	horizontalBars := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Type: "data", Visualization: "barChart"}},
		records: []map[string]any{{
			"service": "checkout",
			"value":   3,
		}},
	}
	if dashboardZoomUsesFixedHeight(horizontalBars) {
		t.Error("categorical horizontal bars should retain the large scrollable zoom limit")
	}
	for _, layout := range []string{"", "horizontal"} {
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
				Type:          "data",
				Visualization: "categoricalBarChart",
				VisualizationSettings: catalog.DashboardVizSettings{ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{Layout: layout},
				}},
			}},
		}
		if dashboardZoomUsesFixedHeight(state) {
			t.Errorf("categorical layout %q should retain the large scrollable zoom limit", layout)
		}
	}
	for _, tc := range []struct {
		viz     string
		records []map[string]any
	}{
		{viz: "lineChart", records: []map[string]any{{"service": "checkout", "value": 3}}},
		{viz: "scatterplot", records: []map[string]any{{"service": "checkout", "value": 3}}},
		{viz: "histogram", records: []map[string]any{{"service": "checkout"}}},
	} {
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
				Type: "data", Visualization: tc.viz,
			}},
			records: tc.records,
		}
		if dashboardZoomUsesFixedHeight(state) {
			t.Errorf("%s table fallback should retain the large scrollable zoom limit", tc.viz)
		}
		if got, want := strings.Join(renderDataTile(state, 64, 20, true), "\n"),
			strings.Join(renderTableTile(state, 64, 20, true), "\n"); got != want {
			t.Errorf("%s did not select its table fallback:\ngot: %q\nwant: %q", tc.viz, got, want)
		}
	}
	if dashboardZoomUsesFixedHeight(&tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Type: "markdown", Visualization: "lineChart"}},
	}) {
		t.Error("markdown should retain the large scrollable zoom limit")
	}
}

func TestDashboardGridAlignsCardBottomsWithinRows(t *testing.T) {
	single := &tileRenderState{
		entry: catalog.DashboardTileEntry{
			Tile:   catalog.DashboardTile{Type: "data", Title: "Single", Visualization: "singleValue"},
			Layout: catalog.DashboardLayout{W: 12, H: 3},
		},
		records:   []map[string]any{{"value": "42"}},
		hasLoaded: true,
	}
	chart := &tileRenderState{
		entry: catalog.DashboardTileEntry{
			Tile:   catalog.DashboardTile{Type: "data", Title: "Series", Visualization: "lineChart"},
			Layout: catalog.DashboardLayout{W: 12, H: 6},
		},
		records: []map[string]any{{
			"requests": []any{"1", "4", "2", "7", "5", "9"},
			"timeframe": map[string]any{
				"start": "2026-12-13T23:00:00Z",
				"end":   "2026-12-14T00:10:00Z",
			},
		}},
		hasLoaded: true,
	}
	hiddenLegend := false
	chart.entry.Tile.VisualizationSettings.Legend = &catalog.DashboardLegend{ShowLegend: &hiddenLegend}
	view := &dashboardView{
		tiles:      []*tileRenderState{single, chart},
		rowIndices: [][]int{{0, 1}},
		focus:      0,
	}

	rendered := ansi.Strip(view.renderGrid(80, 30))
	lines := strings.Split(rendered, "\n")
	if len(lines) < 3 {
		t.Fatalf("renderGrid() returned too few lines: %q", rendered)
	}
	if got := strings.Count(lines[len(lines)-1], "╯"); got != 2 {
		t.Fatalf("row bottom borders are not aligned on one line: %q", lines[len(lines)-1])
	}
}

func TestDashboardGridTitleTakesPriorityOverUnsupportedBadge(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type:          "data",
			Title:         "Synthetic health overview",
			Visualization: "futureVisualization",
		}},
		records:   []map[string]any{{"value": "1"}},
		hasLoaded: true,
	}
	view := &dashboardView{tiles: []*tileRenderState{state}}
	card := ansi.Strip(view.renderTileCard(0, 50, false))
	header := strings.Split(card, "\n")[1]
	if !strings.Contains(header, "Synthetic health overview") {
		t.Fatalf("title was crowded out by the visualization badge: %q", header)
	}
	if strings.Contains(header, "unsupported viz") || strings.Contains(header, "futureVisualization") {
		t.Fatalf("unsupported badge should be dropped after degrading it: %q", header)
	}
}

func TestDashboardGridBadgeDropsCountBeforeWarning(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type:          "data",
			Title:         "Synthetic service",
			Visualization: "singleValue",
		}},
		records: []map[string]any{{"value": "1"}},
		queryNotices: []exec.QueryNotification{{
			Severity:         "WARNING",
			NotificationType: "SCAN_LIMIT_GBYTES",
		}},
		hasLoaded:        true,
		showSegmentBadge: true,
	}
	view := &dashboardView{tiles: []*tileRenderState{state}}
	card := ansi.Strip(view.renderTileCard(0, 34, false))
	header := strings.Split(card, "\n")[1]
	if !strings.Contains(header, "[value S ⚠]") {
		t.Fatalf("badge should drop its count before its warning: %q", header)
	}
	if strings.Contains(header, "[value S 1 ⚠]") {
		t.Fatalf("record count should be omitted before the warning: %q", header)
	}
}

func TestDashboardGridBadgeRetainsWarningWhenItMustDegrade(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type: "data", Title: "Synthetic service", Visualization: "singleValue",
		}},
		queryNotices: []exec.QueryNotification{{
			Severity:         "WARNING",
			NotificationType: "SCAN_LIMIT_GBYTES",
		}},
		showSegmentBadge: true,
	}
	badge, titleWidth := dashboardGridHeaderBadge(state, 10, "Synthetic service")
	if !strings.Contains(badge, "⚠") {
		t.Fatalf("degraded badge dropped its warning marker: %q (title width %d)", badge, titleWidth)
	}
}

func TestDashboardPlaceholderNoticesWrapWithoutTruncation(t *testing.T) {
	tests := []struct {
		name     string
		tile     catalog.DashboardTile
		contains string
	}{
		{
			name:     "code",
			tile:     catalog.DashboardTile{Type: "code"},
			contains: "read-only TUI",
		},
		{
			name:     "davis",
			tile:     catalog.DashboardTile{Type: "davis"},
			contains: "dashboard in the browser",
		},
		{
			name:     "Davis Copilot",
			tile:     catalog.DashboardTile{Type: "davisCopilot"},
			contains: "dashboard in the browser",
		},
		{
			name:     "prompt",
			tile:     catalog.DashboardTile{Type: "prompt"},
			contains: "dashboard in the browser",
		},
		{
			name:     "SLO",
			tile:     catalog.DashboardTile{Type: "slo", Input: "SLO-SYNTHETIC-01"},
			contains: "':slos' for live SLO status",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			state := &tileRenderState{entry: catalog.DashboardTileEntry{Tile: tc.tile}}
			lines := renderTileBody(state, 28, 8, false)
			text := ansi.Strip(strings.Join(lines, "\n"))
			if !strings.Contains(strings.ReplaceAll(text, "\n", " "), tc.contains) {
				t.Fatalf("wrapped placeholder is missing %q:\n%s", tc.contains, text)
			}
			if strings.Contains(text, "…") {
				t.Fatalf("placeholder was truncated instead of wrapped:\n%s", text)
			}
			if len(lines) > 8 {
				t.Fatalf("placeholder has %d lines, maxLines is 8", len(lines))
			}
			for _, line := range lines {
				if got := ansi.StringWidth(line); got > 28 {
					t.Errorf("placeholder line has width %d, max is 28: %q", got, line)
				}
			}
		})
	}
}
