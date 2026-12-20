package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardHoneycombHistogramHeatmapAndScatterRegressions(t *testing.T) {
	pinSnapshotClock(t)
	honeycomb := dashboardGalleryTileState(t, "honeycomb")
	honeycombLines := renderTileBody(honeycomb, 100, 16, true)
	honeycombText := ansi.Strip(strings.Join(honeycombLines, "\n"))
	for _, want := range []string{"checkout", "10", "worker", "60"} {
		if !strings.Contains(honeycombText, want) {
			t.Errorf("honeycomb missing %q:\n%s", want, honeycombText)
		}
	}
	if !strings.Contains(strings.Join(honeycombLines, "\n"), dashboardClass("crit", "⬢checkout · synthetic 10")) ||
		!strings.Contains(strings.Join(honeycombLines, "\n"), dashboardClass("ok", "⬢worker · staging 60")) {
		t.Errorf("honeycomb values did not receive palette-scaled theme colors: %q", honeycombLines)
	}
	for _, line := range honeycombLines {
		if ansi.StringWidth(line) > 100 {
			t.Errorf("honeycomb line exceeds width: %q", line)
		}
	}
	honeycombGrid := renderHoneycombTile(honeycomb, 72, 4, false)
	if len(honeycombGrid) > 4 || !strings.Contains(ansi.Strip(strings.Join(honeycombGrid, "\n")), "10") {
		t.Errorf("grid honeycomb is not compact or omits values: %q", honeycombGrid)
	}
	for _, line := range honeycombGrid {
		if ansi.StringWidth(line) > 72 {
			t.Errorf("grid honeycomb line exceeds width: %q", line)
		}
	}

	histogram := dashboardGalleryTileState(t, "histogram")
	histogramLines := renderHistogramTile(histogram, 156, 12, true)
	histogramText := ansi.Strip(strings.Join(histogramLines, "\n"))
	if !strings.Contains(histogramText, "0–1.0ms") && !strings.Contains(histogramText, "0–1ms") {
		t.Errorf("histogram ranges are not duration-formatted: %s", histogramText)
	}
	if !strings.Contains(histogramText, "2–3ms") {
		t.Errorf("histogram duration ranges do not share their unit compactly: %s", histogramText)
	}
	if strings.Contains(histogramText, "range range") || strings.Contains(histogramText, "range ·") {
		t.Errorf("histogram shows a meaningless range legend: %s", histogramText)
	}
	for _, line := range histogramLines {
		if ansi.StringWidth(line) > 156 {
			t.Errorf("histogram line exceeds width: %q", line)
		}
	}
	positiveBuckets := 0
	for _, record := range histogram.records {
		if value, ok := catalog.FloatValue(record["count"]); ok && value > 0 {
			positiveBuckets++
		}
	}
	barCellW := max(1, min(3, (156-len(histogram.records))/len(histogram.records)))
	if got, want := strings.Count(ansi.Strip(histogramLines[len(histogramLines)-3]), "█"), positiveBuckets*barCellW; got != want {
		t.Errorf("histogram hides positive buckets: visible bar cells = %d, want %d", got, want)
	}
	narrowHistogram := renderHistogramTile(histogram, 80, 12, true)
	narrowHistogramText := ansi.Strip(strings.Join(narrowHistogram, "\n"))
	if !strings.Contains(narrowHistogramText, "count · ms bins") || strings.Contains(narrowHistogramText, "…") {
		t.Errorf("narrow histogram ranges were not compacted to fit: %s", narrowHistogramText)
	}
	for _, line := range narrowHistogram {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("narrow histogram line exceeds width: %q", line)
		}
	}
	narrowBarCellW := max(1, min(3, (80-len(histogram.records))/len(histogram.records)))
	if got, want := strings.Count(ansi.Strip(narrowHistogram[len(narrowHistogram)-3]), "█"), positiveBuckets*narrowBarCellW; got != want {
		t.Errorf("narrow histogram hides positive buckets: visible bar cells = %d, want %d", got, want)
	}
	numericHistogram := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "histogram",
			VisualizationSettings: catalog.DashboardVizSettings{
				Histogram: &catalog.DashboardHistogram{DataMappings: []catalog.DashboardHistogramMapping{
					{RangeAxis: "range", ValueAxis: "count"},
				}},
			},
		}},
		records: []map[string]any{{
			"range": map[string]any{"start": "0", "end": "10"},
			"count": "4",
		}},
	}
	numericHistogramText := ansi.Strip(strings.Join(renderHistogramTile(numericHistogram, 80, 8, true), "\n"))
	if !strings.Contains(numericHistogramText, "0–10") {
		t.Errorf("numeric histogram range was not preserved: %s", numericHistogramText)
	}

	heatmap := dashboardGalleryTileState(t, "heatmap-timeseries")
	heatmapLines := renderTimeseriesHeatmap(heatmap, 80, 8, true)
	errorRow := ""
	for _, line := range heatmapLines {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "ERROR") {
			errorRow = plain
			break
		}
	}
	if errorRow == "" || !strings.Contains(errorRow, "░") {
		t.Errorf("positive low-valued heatmap cells should have a visible shade: %q", heatmapLines)
	}
	records := dashboardGalleryTileState(t, "heatmap-records")
	recordHeatmap := renderHeatmapTile(records, 80, 8, true)
	recordHeatmapText := ansi.Strip(strings.Join(recordHeatmap, "\n"))
	for _, want := range []string{"23:00", "00:00"} {
		if !strings.Contains(recordHeatmapText, want) {
			t.Errorf("heatmap timestamp labels missing %q:\n%s", want, recordHeatmapText)
		}
	}
	if strings.Contains(recordHeatmapText, "2026") {
		t.Errorf("heatmap timestamps were not shortened:\n%s", recordHeatmapText)
	}
	for _, line := range recordHeatmap {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("heatmap line exceeds width: %q", line)
		}
	}
	wideHeatmapRecords := make([]map[string]any, 80)
	for i := range wideHeatmapRecords {
		wideHeatmapRecords[i] = map[string]any{
			"hour":     fmt.Sprintf("2026-12-%02dT%02d:00:00Z", 13+i/24, i%24),
			"loglevel": "ERROR",
			"c":        fmt.Sprint(i + 1),
		}
	}
	wideHeatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "hour", Y: "loglevel", Value: "c"},
			},
		}},
		records: wideHeatmapRecords,
	}
	wideHeatmapLines := renderHeatmapTile(wideHeatmap, 80, 8, true)
	for _, line := range wideHeatmapLines {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("wide heatmap line exceeds width: %q", line)
		}
	}
	if strings.Contains(ansi.Strip(wideHeatmapLines[0]), "2026") {
		t.Errorf("wide heatmap timestamp labels were not shortened: %q", wideHeatmapLines[0])
	}
	unsortedHeatmapRecords := make([]map[string]any, 24)
	for i := range unsortedHeatmapRecords {
		hour := (23 - i + 24) % 24
		unsortedHeatmapRecords[i] = map[string]any{
			"hour":     fmt.Sprintf("2026-12-14T%02d:00:00Z", hour),
			"loglevel": "ERROR",
			"c":        fmt.Sprint(i + 1),
		}
	}
	unsortedHeatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "hour", Y: "loglevel", Value: "c"},
			},
		}},
		records: unsortedHeatmapRecords,
	}
	unsortedHeatmapLines := renderHeatmapTile(unsortedHeatmap, 80, 8, true)
	unsortedHeader := ansi.Strip(unsortedHeatmapLines[0])
	if strings.Count(unsortedHeader, ":00") < 3 ||
		!strings.Contains(unsortedHeader, "23:00") ||
		!strings.Contains(unsortedHeader, "18:00") ||
		strings.Contains(unsortedHeader, "…") {
		t.Errorf("heatmap should sample complete HH:MM labels across unsorted columns:\n%s", unsortedHeader)
	}
	for _, line := range unsortedHeatmapLines {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("unsorted heatmap line exceeds width: %q", line)
		}
	}

	scatter := dashboardGalleryTileState(t, "scatterplot")
	scatterLines := renderScatterplotTile(scatter, 80, 14, true)
	scatterText := ansi.Strip(strings.Join(scatterLines, "\n"))
	for _, want := range []string{"avg ms", "spans"} {
		if !strings.Contains(scatterText, want) {
			t.Errorf("scatterplot axis label %q missing:\n%s", want, scatterText)
		}
	}
	scatterCanvasRows := len(scatterLines) - 2
	middleRow := scatterCanvasRows / 2
	middleValue := 2.05 - float64(middleRow)/float64(scatterCanvasRows-1)*2.05
	for _, label := range []string{
		"2.05",
		catalog.FormatDashboardAxisNumber(middleValue, nil),
		"0",
		"spans 0 → 25.9k",
	} {
		if !strings.Contains(scatterText, label) {
			t.Errorf("scatterplot omitted configured axis value %q:\n%s", label, scatterText)
		}
	}
	plotTop := []rune(ansi.Strip(scatterLines[1]))
	if len(plotTop) < 2 || plotTop[len(plotTop)-1] != '•' {
		t.Errorf("scatterplot did not use the full plot width: %q", scatterLines[1])
	}
	for _, line := range scatterLines {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("scatterplot line exceeds width: %q", line)
		}
	}
}
