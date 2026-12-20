package tui

import (
	"math"
	"math/bits"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/output"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func TestDashboardColoredSparklineBoundaryLevels(t *testing.T) {
	values := stabilizeDashboardSparkline(resampleSeries([]float64{0, 1}, 8))
	got := ansi.Strip(output.RenderColoredSparkline(values, len(values)))
	if want := "▁▂▃▄▅▆▇█"; got != want {
		t.Fatalf("colored sparkline = %q, want %q", got, want)
	}
}

func TestDashboardSparklineWithNullGapRenders(t *testing.T) {
	st := dashboardGalleryTileState(t, "single-sparkline")
	st.records[0]["value"] = []any{"1", "8", nil, nil, nil, "8", "9"}
	lines := renderSingleValueTile(st, 40, 8)
	if len(lines) < 3 {
		t.Fatalf("single-value tile returned too few lines: %q", ansi.Strip(strings.Join(lines, "\n")))
	}
	sparkline := []rune(strings.TrimSpace(ansi.Strip(lines[2])))
	if len(sparkline) != 36 {
		t.Fatalf("single-value tile did not render a full sparkline: %q", ansi.Strip(strings.Join(lines, "\n")))
	}
	if gap := string(sparkline[6:30]); strings.Contains(gap, "▁") {
		t.Fatalf("null gap rendered as a minimum value between the two 8s: %q", string(sparkline))
	}
}

func TestResampleSeriesUsesStableInterpolation(t *testing.T) {
	values := []float64{1e6, 2e6, 3e6, 2e6, 4e6}
	const target = 90
	got := resampleSeries(values, target)
	step := float64(len(values)-1) / float64(target-1)
	for i := range target {
		position := math.Min(float64(i)*step, float64(len(values)-1))
		lower := int(math.Floor(position))
		upper := min(int(math.Ceil(position)), len(values)-1)
		if lower == upper {
			continue
		}
		fraction := position - float64(lower)
		want := math.FMA(fraction, values[upper]-values[lower], values[lower])
		if got[i] != want {
			t.Errorf("resampled value %d = %.17g, want fused interpolation %.17g", i, got[i], want)
		}
	}
}

func TestDashboardTimeSeriesAndBandRegressions(t *testing.T) {
	pinSnapshotClock(t)
	for _, viz := range []string{
		"lineChart", "areaChart", "barChart", "bandChart", "categoricalBarChart",
		"singleValue", "pieChart", "donutChart", "meterBar", "gauge", "topList",
		"honeycomb", "histogram", "heatmap", "scatterplot", "treemap", "choropleth",
		"dotMap", "bubbleMap", "connectionMap", "raw", "recordList", "recordView", "table",
	} {
		if badge := tileVizBadge(catalog.DashboardTile{Type: "data", Visualization: viz}); strings.Contains(badge, "unsupported") {
			t.Errorf("supported visualization %q has unsupported badge %q", viz, badge)
		}
	}
	start, end := dashboardTimeframeAxisLabels("2026-12-13T23:00:00Z", "2026-12-14T00:10:00Z")
	if !strings.Contains(start, " ") || !strings.Contains(end, " ") || start == end {
		t.Errorf("cross-midnight labels = %q → %q, want matching date-bearing endpoints", start, end)
	}
	sameDayStart, sameDayEnd := dashboardTimeframeAxisLabels("2026-12-14T12:00:00Z", "2026-12-14T12:30:00Z")
	if strings.Contains(sameDayStart, " ") || strings.Contains(sameDayEnd, " ") {
		t.Errorf("same-day labels should omit the date: %q → %q", sameDayStart, sameDayEnd)
	}

	area := dashboardGalleryTileState(t, "area-series")
	areaText := ansi.Strip(strings.Join(renderTimeseriesTile(area, 156, 12, true), "\n"))
	timeframe := area.records[0]["timeframe"].(map[string]any)
	areaStart, areaEnd := dashboardTimeframeAxisLabels(timeframe["start"].(string), timeframe["end"].(string))
	_, intervalEnd := dashboardTimeframeAxisLabels("2026-12-13T23:00:00Z", "2026-12-13T23:05:00Z")
	if !strings.Contains(areaText, areaStart) || !strings.Contains(areaText, areaEnd) ||
		strings.Contains(areaText, intervalEnd) {
		t.Errorf("timeseries endpoints should use timeframe start/end, not start plus interval:\n%s", areaText)
	}
	areaSeries := extractTimeseries(area.records, area.entry.Tile.VisualizationSettings)
	graph := renderDashboardStackedAreaGraph(areaSeries, 40, 6)
	if len(graph) != 6 {
		t.Fatalf("area graph has %d rows, want 6", len(graph))
	}
	areaStyled := strings.Join(graph, "\n")
	visibleSeriesStyles := 0
	for i := range areaSeries {
		styledMarker := theme.SeriesAt(i).Render("x")
		if marker := strings.Index(styledMarker, "x"); marker > 0 &&
			strings.Contains(areaStyled, styledMarker[:marker]) {
			visibleSeriesStyles++
		}
	}
	if visibleSeriesStyles > 0 && visibleSeriesStyles < 2 {
		t.Errorf("area chart does not visibly retain distinct series colors: %q", areaStyled)
	}
	lastColumnFilled := false
	for _, row := range graph {
		runes := []rune(ansi.Strip(row))
		if len(runes) == 40 && runes[len(runes)-1] != '⠀' && runes[len(runes)-1] != ' ' &&
			runes[len(runes)-1] != 0x2800 {
			lastColumnFilled = true
		}
		if ansi.StringWidth(row) != 40 {
			t.Errorf("area graph row width = %d, want 40", ansi.StringWidth(row))
		}
	}
	if !lastColumnFilled {
		t.Error("area series did not reach the final plot column")
	}

	bars := dashboardGalleryTileState(t, "bar-series")
	barLines := renderTimeseriesBarTile(bars, 156, 12, true)
	if len(barLines) < 12 {
		t.Fatalf("timeseries bar output has %d lines, want plot rows", len(barLines))
	}
	barText := ansi.Strip(strings.Join(barLines, "\n"))
	if !strings.Contains(barText, start) || !strings.Contains(barText, end) {
		t.Errorf("bar-chart endpoints should use timeframe start/end:\n%s", barText)
	}
	topBars := strings.Count(ansi.Strip(barLines[0]), "█")
	bottomBars := strings.Count(ansi.Strip(barLines[10]), "█")
	if topBars >= bottomBars || bottomBars != 48 {
		t.Errorf("bar heights are not scaled from zero or buckets were dropped: top=%d bottom=%d", topBars, bottomBars)
	}
	if strings.Contains(ansi.Strip(strings.Join(barLines, "\n")), "…") {
		t.Error("timeseries bar output should resample to width rather than append an ellipsis")
	}
	narrowBars := renderTimeseriesBarTile(bars, 80, 12, true)
	if len(narrowBars) < 12 || strings.Count(ansi.Strip(narrowBars[10]), "█") != 35 {
		t.Errorf("narrow timeseries bar chart did not resample to its available width: %q", narrowBars)
	}
	for _, line := range narrowBars {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("narrow timeseries bar line exceeds width: %q", line)
		}
	}

	band := dashboardGalleryTileState(t, "band-series")
	bandText := ansi.Strip(strings.Join(renderBandChartTile(band, 100, 14, true), "\n"))
	for _, want := range []string{"lo", "hi", "avg", "▒", "█"} {
		if !strings.Contains(bandText, want) {
			t.Errorf("band chart missing %q:\n%s", want, bandText)
		}
	}
	if got := tileVizBadge(band.entry.Tile); got != "band" {
		t.Errorf("band chart badge = %q, want band", got)
	}
	if got := tileVizBadge(dashboardGalleryTileState(t, "honeycomb").entry.Tile); got != "honeycomb" {
		t.Errorf("honeycomb badge = %q", got)
	}
	mappedBand := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "bandChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					FieldMapping: &catalog.DashboardChartFieldMapping{
						Lower: "bottom", Upper: "top", LeftAxisValues: []string{"mean"},
					},
				},
			},
		}},
		records: []map[string]any{{
			"bottom": []any{"1", "2", "3", "4"},
			"mean":   []any{"4", "5", "6", "7"},
			"top":    []any{"8", "9", "10", "11"},
		}},
	}
	mappedBandText := ansi.Strip(strings.Join(renderBandChartTile(mappedBand, 80, 12, true), "\n"))
	if !strings.Contains(mappedBandText, "bottom") || !strings.Contains(mappedBandText, "top") ||
		!strings.Contains(mappedBandText, "mean") {
		t.Errorf("band chart did not honor configured field mapping: %s", mappedBandText)
	}
	geometryBand := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "bandChart"}},
		records: []map[string]any{{
			"lo":  []any{"2", "3", "4", "3"},
			"avg": []any{"4", "5", "6", "5"},
			"hi":  []any{"6", "7", "8", "7"},
		}},
	}
	geometryLines := renderBandChartTile(geometryBand, 80, 10, true)
	geometryRows := strings.Split(ansi.Strip(strings.Join(geometryLines, "\n")), "\n")
	topBandRow, bottomBandRow, averageRow := -1, -1, -1
	plotColumn := 10
	chartRows := len(geometryRows) - 1
	for row, line := range geometryRows[:chartRows] {
		cells := []rune(line)
		if len(cells) <= plotColumn {
			continue
		}
		if cells[plotColumn] == '▒' || cells[plotColumn] == '█' {
			if topBandRow < 0 {
				topBandRow = row
			}
			bottomBandRow = row
		}
		if cells[plotColumn] == '█' {
			averageRow = row
		}
	}
	if topBandRow < 0 || averageRow < topBandRow || averageRow > bottomBandRow {
		t.Errorf("average glyph row %d falls outside band rows %d–%d:\n%s",
			averageRow, topBandRow, bottomBandRow, strings.Join(geometryRows, "\n"))
	}
	if !strings.Contains(geometryRows[0], "8") || !strings.Contains(geometryRows[chartRows-1], "2") {
		t.Errorf("band chart is missing line-chart-style y-axis labels:\n%s", strings.Join(geometryRows, "\n"))
	}
}

func TestDashboardSingleValueAutoselectsLastNonNullNumericArray(t *testing.T) {
	st := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Title:         "CPU sparkline",
			Visualization: "singleValue",
		}},
		records: []map[string]any{{
			"service": "synthetic",
			"cpu":     []any{"5.8", nil, "6.4"},
		}},
	}
	lines := renderSingleValueTile(st, 60, 8)
	if len(lines) == 0 {
		t.Fatal("single-value renderer returned no lines")
	}
	valueLine := ansi.Strip(lines[0])
	if !strings.Contains(valueLine, "6.4") || strings.Contains(valueLine, "—") {
		t.Errorf("unconfigured single-value tile did not select the last non-null array value:\n%s",
			ansi.Strip(strings.Join(lines, "\n")))
	}
}

func TestDashboardTimeseriesNullsBreakLines(t *testing.T) {
	graph := renderDashboardSeriesGraph(
		[]dashSeries{{name: "synthetic-series", values: []float64{1, math.NaN(), 1}}},
		3, 1, 0, 1, false,
	)
	dots := 0
	for _, r := range strings.Join(graph, "") {
		if r >= 0x2800 && r <= 0x28ff {
			dots += bits.OnesCount8(uint8(r - 0x2800))
		}
	}
	if dots != 2 {
		t.Fatalf("null-separated endpoints contain %d braille dots, want 2: %q", dots, graph)
	}
	if got := resampleSeries([]float64{1, 2, 3}, 1); len(got) != 1 || got[0] != 3 {
		t.Errorf("single point resample = %v, want [3]", got)
	}
	values := make([]float64, 48)
	for i := range values {
		values[i] = float64(i)
	}
	resampled := resampleSeries(values, 47)
	if len(resampled) != 47 || resampled[len(resampled)-1] != values[len(values)-1] {
		t.Errorf("resampling to a nearby bucket count lost the final value: %v", resampled)
	}
}
