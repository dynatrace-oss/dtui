package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardMapPieGaugeTableAndDurationRegressions(t *testing.T) {
	dot := dashboardGalleryTileState(t, "map-dot")
	dotText := ansi.Strip(strings.Join(renderMapTableTile(dot, 100, 10, true), "\n"))
	if !strings.Contains(dotText, "Northport") || strings.Contains(dotText, "10.00") || strings.Contains(dotText, "20.00") {
		t.Errorf("dot map without a value should show displayed fields only:\n%s", dotText)
	}
	bubble := dashboardGalleryTileState(t, "map-bubble")
	bubble.records = []map[string]any{
		{"city": "Southport", "latitude": 30.0, "longitude": 40.0, "users": "75"},
		{"city": "Northport", "latitude": 10.0, "longitude": 20.0, "users": "12"},
	}
	bubbleText := ansi.Strip(strings.Join(renderMapTableTile(bubble, 100, 10, true), "\n"))
	if !strings.Contains(bubbleText, "Southport") || !strings.Contains(bubbleText, "Northport") ||
		!strings.Contains(bubbleText, "75") ||
		strings.Count(bubbleText, "30.00") != 1 {
		t.Errorf("bubble map should show its radius value, not repeat latitude:\n%s", bubbleText)
	}
	connection := dashboardGalleryTileState(t, "map-connection")
	connectionText := ansi.Strip(strings.Join(renderMapTableTile(connection, 120, 10, true), "\n"))
	for _, want := range []string{"SYN → LAB", "52.52,13.40 → 32.08,34.78", "12"} {
		if !strings.Contains(connectionText, want) {
			t.Errorf("connection map missing %q:\n%s", want, connectionText)
		}
	}

	pie := dashboardGalleryTileState(t, "pie-relative")
	pieLines := renderTileBody(pie, 100, 12, true)
	pieText := ansi.Strip(strings.Join(pieLines, "\n"))
	for _, want := range []string{"99.7%", "0.3%", "▓"} {
		if !strings.Contains(pieText, want) {
			t.Errorf("pie split missing %q:\n%s", want, pieText)
		}
	}
	tinyPie := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "pieChart"}},
		records: []map[string]any{
			{"service": "main", "requests": "9999"},
			{"service": "tiny", "requests": "1"},
		},
	}
	tinyPieText := ansi.Strip(strings.Join(renderPieTile(tinyPie, 100, 12, true, false), "\n"))
	if !strings.Contains(tinyPieText, "<0.1%") {
		t.Errorf("tiny pie slice percentage = %s", tinyPieText)
	}
	for _, viz := range []string{"pieChart", "donutChart"} {
		t.Run(viz+"-all-zero", func(t *testing.T) {
			zero := &tileRenderState{
				entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: viz}},
				records: []map[string]any{
					{"service": "first", "requests": "0"},
					{"service": "second", "requests": "0"},
				},
			}
			text := ansi.Strip(strings.Join(renderPieTile(zero, 100, 12, true, viz == "donutChart"), "\n"))
			if !strings.Contains(text, "total 0") || !strings.Contains(text, "all values are 0") {
				t.Errorf("%s all-zero output missing total/notice:\n%s", viz, text)
			}
			for _, glyph := range []string{"█", "▓", "▒", "░"} {
				if strings.Contains(text, glyph) {
					t.Errorf("%s all-zero output has a filled slice %q:\n%s", viz, glyph, text)
				}
			}
		})
	}

	for _, test := range []struct {
		slug string
		want string
	}{
		{"meter-custom", "ERROR+WARN of all"},
		{"meter-field", "races finished"},
		{"gauge", "of 100 %"},
	} {
		t.Run(test.slug, func(t *testing.T) {
			text := ansi.Strip(strings.Join(renderTileBody(dashboardGalleryTileState(t, test.slug), 80, 8, true), "\n"))
			if !strings.Contains(text, test.want) {
				t.Errorf("meter label %q missing:\n%s", test.want, text)
			}
		})
	}
	gauge := dashboardGalleryTileState(t, "gauge")
	gauge.records = []map[string]any{{"value": "6.4"}}
	gaugeLines := renderMeterTile(gauge, 12, 4, true)
	if len(gaugeLines) < 3 || !strings.Contains(ansi.Strip(gaugeLines[1]), "█") {
		t.Errorf("positive 6.4%% gauge value has no filled cell: %q", gaugeLines)
	}

	content := strings.Repeat("synthetic-content-", 5)
	tableState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "table",
			VisualizationSettings: catalog.DashboardVizSettings{
				Table: &catalog.DashboardTableCfg{ColumnOrder: []string{`["loglevel"]`, `["count"]`, `["duration"]`, `["content"]`}},
			},
		}},
		records: []map[string]any{{"loglevel": "ERROR", "count": "5027", "duration": "2306000", "content": content}},
	}
	tableText := ansi.Strip(strings.Join(renderTableTile(tableState, 100, 8, true), "\n"))
	if !strings.Contains(tableText, strings.Repeat("synthetic-content-", 3)) {
		t.Errorf("zoom table did not give the last text column remaining width:\n%s", tableText)
	}
	if !strings.Contains(tableText, "2.3ms") || strings.Contains(tableText, "2306000") {
		t.Errorf("table duration was not formatted:\n%s", tableText)
	}
	columns := tableColumnsForTile([]map[string]any{{"count": "5027", "loglevel": "ERROR"}}, catalog.DashboardVizSettings{})
	if len(columns) != 2 || columns[0] != "loglevel" || columns[1] != "count" {
		t.Errorf("default table columns = %v, want dimensions before numeric columns", columns)
	}
	duration := formatTableCell("2306000", "response.duration", catalog.DashboardVizSettings{}, false)
	if duration == "2306000" || !strings.Contains(duration, "ms") {
		t.Errorf("table duration = %q, want formatted nanoseconds", duration)
	}
	if got := dashboardRecordValue("duration", "2306000"); got == "2306000" || !strings.Contains(got, "ms") {
		t.Errorf("record duration = %q, want formatted nanoseconds", got)
	}
	for _, slug := range []string{"record-list", "record-view"} {
		recordText := ansi.Strip(strings.Join(renderRecordCardsTile(dashboardGalleryTileState(t, slug), 100, 16, true), "\n"))
		if !strings.Contains(recordText, "2.3ms") || strings.Contains(recordText, "2306000") {
			t.Errorf("%s duration was not formatted:\n%s", slug, recordText)
		}
	}
}
