package tui

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardLineMultiFixturesHaveRealisticTimeframes(t *testing.T) {
	pinSnapshotClock(t)
	doc := dashboardGalleryDoc(t)
	for _, tc := range []struct {
		slug       string
		showLegend bool
	}{
		{slug: "line-multi"},
		{slug: "line-multi-legend", showLegend: true},
	} {
		t.Run(tc.slug, func(t *testing.T) {
			var entry catalog.DashboardTileEntry
			found := false
			for _, candidate := range doc.OrderedTiles() {
				if dashboardQuerySlug(doc.QueryForTile(candidate.Tile)) == tc.slug {
					entry, found = candidate, true
					break
				}
			}
			if !found {
				t.Fatalf("gallery tile %q is missing", tc.slug)
			}
			records, err := dashboardGalleryRun(doc.QueryForTile(entry.Tile))
			if err != nil || len(records) == 0 {
				t.Fatalf("gallery records = %v, %v", records, err)
			}
			if _, ok := records[0]["timeframe"].(map[string]any); !ok {
				t.Fatalf("line fixture has no timeframe: %#v", records[0])
			}
			if interval, ok := records[0]["interval"].(string); !ok || interval == "" {
				t.Fatalf("line fixture interval = %#v, want a duration string", records[0]["interval"])
			}
			if got := len(dashFloatSeries(records[0]["requests"])); got < 24 {
				t.Fatalf("line fixture has %d points, want at least 24", got)
			}
			show := entry.Tile.VisualizationSettings.Legend != nil &&
				entry.Tile.VisualizationSettings.Legend.ShowLegend != nil &&
				*entry.Tile.VisualizationSettings.Legend.ShowLegend
			if show != tc.showLegend {
				t.Fatalf("line fixture showLegend = %t, want %t", show, tc.showLegend)
			}
			state := &tileRenderState{entry: entry, records: records, hasLoaded: true}
			text := ansi.Strip(strings.Join(renderTimeseriesTile(state, 100, 16, false), "\n"))
			for _, want := range []string{"Dec 13 23:00", "Dec 14 01:00"} {
				if !strings.Contains(text, want) {
					t.Errorf("line fixture is missing time-axis label %q:\n%s", want, text)
				}
			}
		})
	}
}

func TestDashboardGalleryTimeseriesFixturesMatchTimeframe(t *testing.T) {
	doc := dashboardGalleryDoc(t)
	for _, slug := range []string{
		"line-multi", "line-multi-legend", "area-series", "bar-series", "heatmap-timeseries", "band-series",
	} {
		t.Run(slug, func(t *testing.T) {
			var entry catalog.DashboardTileEntry
			found := false
			for _, candidate := range doc.OrderedTiles() {
				if dashboardQuerySlug(doc.QueryForTile(candidate.Tile)) == slug {
					entry, found = candidate, true
					break
				}
			}
			if !found {
				t.Fatalf("gallery tile %q is missing", slug)
			}
			records, err := dashboardGalleryRun(doc.QueryForTile(entry.Tile))
			if err != nil || len(records) == 0 {
				t.Fatalf("gallery records = %v, %v", records, err)
			}
			for recordIndex, record := range records {
				timeframe, ok := record["timeframe"].(map[string]any)
				if !ok {
					t.Fatalf("record %d has no timeframe: %#v", recordIndex, record)
				}
				start, err := time.Parse(time.RFC3339Nano, catalog.Str(timeframe, "start"))
				if err != nil {
					t.Fatalf("record %d start timeframe: %v", recordIndex, err)
				}
				end, err := time.Parse(time.RFC3339Nano, catalog.Str(timeframe, "end"))
				if err != nil {
					t.Fatalf("record %d end timeframe: %v", recordIndex, err)
				}
				interval, err := strconv.ParseInt(catalog.Str(record, "interval"), 10, 64)
				if err != nil {
					t.Fatalf("record %d interval: %v", recordIndex, err)
				}
				sampleCount := -1
				for field, value := range record {
					samples, ok := value.([]any)
					if !ok {
						continue
					}
					if sampleCount >= 0 && sampleCount != len(samples) {
						t.Fatalf("record %d series %q has %d samples, want %d",
							recordIndex, field, len(samples), sampleCount)
					}
					sampleCount = len(samples)
				}
				if sampleCount < 0 {
					t.Fatalf("record %d has no sample arrays", recordIndex)
				}
				got, want := end.Sub(start), time.Duration(sampleCount)*time.Duration(interval)
				if got != want {
					t.Errorf("record %d timeframe is %s, sample count × interval is %s (%d × %s)",
						recordIndex, got, want, sampleCount, time.Duration(interval))
				}
			}
		})
	}
}

func TestDashboardTimeAxisLabelsFallBackWithoutClipping(t *testing.T) {
	for _, tc := range []struct {
		name       string
		start, end string
		width      int
		want       string
	}{
		{
			name:  "within one day uses time only",
			start: "Dec 13 23:00", end: "Dec 14 00:10", width: 11,
			want: "23:00 00:10",
		},
		{
			name:  "longer range uses date only",
			start: "Dec 13 23:00", end: "Dec 15 00:10", width: 14,
			want: "Dec 13  Dec 15",
		},
		{
			name:  "drop end after time-only labels still do not fit",
			start: "Jan 02 00:00", end: "Jan 02 00:01", width: 8,
			want: "00:00",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := strings.TrimSpace(dashboardTimeAxisLabels(tc.start, tc.end, tc.width))
			if got != tc.want {
				t.Fatalf("dashboardTimeAxisLabels = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDashboardTimeseriesAxisUsesLocalTimezone(t *testing.T) {
	local, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	previousLocal := time.Local
	time.Local = local
	t.Cleanup(func() { time.Local = previousLocal })

	state := dashboardGalleryTileState(t, "line-multi")
	text := ansi.Strip(strings.Join(renderTimeseriesTile(state, 100, 16, false), "\n"))
	for _, want := range []string{"18:00", "20:00"} {
		if !strings.Contains(text, want) {
			t.Errorf("New York timeseries rendering is missing local endpoint %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "23:00") || strings.Contains(text, "01:00") {
		t.Errorf("New York timeseries rendering contains UTC endpoint labels:\n%s", text)
	}
}

func TestDashboardGridTimeseriesPlotsEightSeriesWithHiddenLegend(t *testing.T) {
	const width, maxLines = 40, 9
	state := dashboardTimeseriesAuditState(9, false)
	series := extractTimeseries(state.records, state.entry.Tile.VisualizationSettings)
	gotLines := renderTimeseriesTile(state, width, maxLines, false)
	if !strings.Contains(ansi.Strip(strings.Join(gotLines, "\n")), "+1 series") {
		t.Fatalf("omitted-series hint missing:\n%s", strings.Join(gotLines, "\n"))
	}
	if strings.Contains(ansi.Strip(strings.Join(gotLines, "\n")), "series-0") {
		t.Fatalf("hidden legend names were rendered:\n%s", strings.Join(gotLines, "\n"))
	}

	const yAxisWidth = 9
	chartWidth := width - yAxisWidth - 1
	chartHeight := maxLines - 2 // time axis and omitted-series hint
	minValue, maxValue := math.Inf(1), math.Inf(-1)
	for _, item := range series[:8] {
		for _, value := range item.values {
			minValue = math.Min(minValue, value)
			maxValue = math.Max(maxValue, value)
		}
	}
	wantGraph := renderDashboardSeriesGraph(series[:8], chartWidth, chartHeight, minValue, maxValue, false)
	if len(gotLines) < chartHeight {
		t.Fatalf("rendered only %d graph lines, want %d:\n%s", len(gotLines), chartHeight, strings.Join(gotLines, "\n"))
	}
	for i, want := range wantGraph {
		got := ansi.Strip(gotLines[i])
		if !strings.Contains(got, ansi.Strip(want)) {
			t.Fatalf("graph row %d does not include all first eight series: got %q, want %q", i, got, ansi.Strip(want))
		}
	}
}

func TestDashboardTimeseriesLegendCompactsOrDropsWithinBudget(t *testing.T) {
	state := dashboardTimeseriesAuditState(4, true)
	compact := renderTimeseriesTile(state, 80, 7, false)
	compactText := ansi.Strip(strings.Join(compact, "\n"))
	if len(compact) > 7 || strings.Contains(compactText, "last ") || strings.Contains(compactText, "avg ") {
		t.Fatalf("compact legend did not fit its line budget:\n%s", compactText)
	}
	if !strings.Contains(compactText, "series-0") || !strings.Contains(compactText, "series-3") {
		t.Fatalf("compact legend omitted a series name:\n%s", compactText)
	}
	if strings.Count(compactText, "┤") < 3 {
		t.Fatalf("compact legend left fewer than three chart rows:\n%s", compactText)
	}

	dropped := renderTimeseriesTile(state, 16, 6, false)
	droppedText := ansi.Strip(strings.Join(dropped, "\n"))
	if len(dropped) > 6 || !strings.Contains(droppedText, "+4 series") {
		t.Fatalf("dropped legend should leave a single series-count hint within the budget:\n%s", droppedText)
	}
	if strings.Contains(droppedText, "last ") || strings.Contains(droppedText, "avg ") {
		t.Fatalf("dropped legend retained statistics:\n%s", droppedText)
	}

	narrow := renderTimeseriesTile(state, 22, 9, false)
	narrowText := ansi.Strip(strings.Join(narrow, "\n"))
	if len(narrow) > 9 || strings.Contains(narrowText, "last ") ||
		!strings.Contains(narrowText, "● series-0") || !strings.Contains(narrowText, "● series-3") {
		t.Fatalf("narrow legend should prioritize series names over stats:\n%s", narrowText)
	}
}

func TestDashboardTimeseriesLegendThresholdBoundaries(t *testing.T) {
	state := dashboardTimeseriesAuditState(4, true)

	atWidthLimit := ansi.Strip(strings.Join(renderTimeseriesTile(state, 24, 10, false), "\n"))
	if !strings.Contains(atWidthLimit, "last ") || !strings.Contains(atWidthLimit, "avg ") {
		t.Fatalf("24-column chart should retain the regular stats legend:\n%s", atWidthLimit)
	}

	belowWidthLimit := ansi.Strip(strings.Join(renderTimeseriesTile(state, 23, 10, false), "\n"))
	if strings.Contains(belowWidthLimit, "last ") || strings.Contains(belowWidthLimit, "avg ") ||
		!strings.Contains(belowWidthLimit, "series-0") || !strings.Contains(belowWidthLimit, "series-3") {
		t.Fatalf("23-column chart should compact its legend without dropping series names:\n%s", belowWidthLimit)
	}

	atMinimumChartHeight := renderTimeseriesTile(state, 80, 5, false)
	minimumText := ansi.Strip(strings.Join(atMinimumChartHeight, "\n"))
	if len(atMinimumChartHeight) != 5 || !strings.Contains(minimumText, "series-0") ||
		!strings.Contains(minimumText, "series-3") || strings.Contains(minimumText, "+4 series") {
		t.Fatalf("a three-row graph should retain its compact legend:\n%s", minimumText)
	}
}

func TestDashboardTimeseriesChartsUseFullWidthAndMiddleAxisLabels(t *testing.T) {
	const width = 80
	area := dashboardGalleryTileState(t, "area-series")
	areaLines := renderTimeseriesTile(area, width, 12, false)
	if got := ansi.StringWidth(areaLines[0]); got != width {
		t.Errorf("line/area chart row width = %d, want %d", got, width)
	}
	areaSeries := extractTimeseries(area.records, area.entry.Tile.VisualizationSettings)
	areaChartH := 12 - 1 - len(areaSeries)
	areaMax := dashboardStackedAreaMax(areaSeries)
	if areaMax <= 0 {
		areaMax = 1
	}
	areaMiddleRow := areaChartH / 2
	areaMiddleValue := math.FMA(
		-float64(areaMiddleRow)/float64(max(1, areaChartH-1)), areaMax, areaMax,
	)
	areaMiddle := ansi.Strip(areaLines[areaMiddleRow])
	if !strings.Contains(areaMiddle, catalog.FormatDashboardAxisNumber(areaMiddleValue, areaSeries[0].unit)) ||
		!strings.Contains(areaMiddle, "┤") {
		t.Errorf("area chart omitted its middle y-axis label:\n%s", strings.Join(areaLines, "\n"))
	}

	sixRowAreaLines := renderTimeseriesTile(area, width, 10, false)
	sixRowAreaHeight := 10 - 1 - len(areaSeries)
	if sixRowAreaHeight != 6 {
		t.Fatalf("area fixture chart height = %d, want six rows", sixRowAreaHeight)
	}
	sixRowMiddle := ansi.Strip(sixRowAreaLines[sixRowAreaHeight/2])
	sixRowMiddleValue := math.FMA(
		-float64(sixRowAreaHeight/2)/float64(sixRowAreaHeight-1), areaMax, areaMax,
	)
	if !strings.Contains(sixRowMiddle, catalog.FormatDashboardAxisNumber(sixRowMiddleValue, areaSeries[0].unit)) ||
		!strings.Contains(sixRowMiddle, "┤") {
		t.Errorf("six-row area raster label does not match its row value:\n%s",
			strings.Join(sixRowAreaLines, "\n"))
	}

	line := dashboardGalleryTileState(t, "line-multi")
	lineSeries := extractTimeseries(line.records, line.entry.Tile.VisualizationSettings)
	showLineLegend := false
	line.entry.Tile.VisualizationSettings.Legend = &catalog.DashboardLegend{
		ShowLegend: &showLineLegend,
	}
	lineLines := renderTimeseriesTile(line, width, 12, false)
	lineChartH := len(lineLines) - 1
	lineMin, lineMax := math.Inf(1), math.Inf(-1)
	for _, item := range lineSeries {
		for _, value := range item.values {
			if !math.IsNaN(value) && !math.IsInf(value, 0) {
				lineMin = math.Min(lineMin, value)
				lineMax = math.Max(lineMax, value)
			}
		}
	}
	lineMiddleRow := lineChartH / 2
	lineMiddleValue := math.FMA(
		-float64(lineMiddleRow)/float64(max(1, lineChartH-1)),
		lineMax-lineMin, lineMax,
	)
	lineMiddle := ansi.Strip(lineLines[lineMiddleRow])
	if !strings.Contains(lineMiddle, catalog.FormatDashboardAxisNumber(lineMiddleValue, lineSeries[0].unit)) ||
		!strings.Contains(lineMiddle, "┤") {
		t.Errorf("line chart raster label for row %d does not match %v:\n%s",
			lineMiddleRow, lineMiddleValue, strings.Join(lineLines, "\n"))
	}

	band := dashboardGalleryTileState(t, "band-series")
	bandLines := renderBandChartTile(band, width, 12, true)
	for _, tc := range []struct {
		row   int
		label string
	}{{row: 0, label: "8M"}, {row: 5, label: "4.1M"}, {row: 9, label: "1M"}} {
		line := ansi.Strip(bandLines[tc.row])
		if !strings.Contains(line, tc.label) || !strings.Contains(line, "┤") {
			t.Errorf("band chart row %d is missing compact y-axis label %q:\n%s",
				tc.row, tc.label, strings.Join(bandLines, "\n"))
		}
	}
	if got := ansi.StringWidth(bandLines[0]); got != width {
		t.Errorf("band chart row width = %d, want %d", got, width)
	}

	bars := dashboardGalleryTileState(t, "bar-series")
	barLines := renderTimeseriesBarTile(bars, width, 10, false)
	barSeries := extractTimeseries(bars.records, bars.entry.Tile.VisualizationSettings)
	barChartH := 10 - 1
	if len(barSeries) > 1 {
		barChartH--
	}
	barMax := 0.0
	for _, item := range barSeries {
		for _, value := range item.values {
			if !math.IsNaN(value) {
				barMax = math.Max(barMax, value)
			}
		}
	}
	barMiddleRow := barChartH / 2
	barMiddleValue := barMax * float64(barChartH-barMiddleRow) / float64(barChartH)
	for _, tc := range []struct {
		row   int
		label string
	}{{row: 0, label: "720"}, {row: barMiddleRow, label: catalog.FormatDashboardAxisNumber(barMiddleValue, barSeries[0].unit)}, {row: barChartH - 1, label: "0"}} {
		line := ansi.Strip(barLines[tc.row])
		if !strings.Contains(line, tc.label) || !strings.Contains(line, "┤") {
			t.Errorf("time-series bar chart row %d is missing y-axis label %q:\n%s",
				tc.row, tc.label, strings.Join(barLines, "\n"))
		}
	}
	if strings.Count(ansi.Strip(strings.Join(barLines, "\n")), "┤") < 3 {
		t.Errorf("time-series bar chart is missing its middle y-axis tick:\n%s", strings.Join(barLines, "\n"))
	}
	if got := ansi.StringWidth(barLines[0]); got != width {
		t.Errorf("time-series bar row width = %d, want %d", got, width)
	}
}

func TestDashboardAxisNumbersCompactOnlyUnitlessValues(t *testing.T) {
	for _, tc := range []struct {
		value float64
		unit  *catalog.DashboardUnitOverride
		want  string
	}{
		{value: 9999, want: "9999"},
		{value: 10000, want: "10k"},
		{value: 25909, want: "25.9k"},
		{value: 8_000_000, want: "8M"},
		{value: 1_000_000, want: "1M"},
		{value: -25909, want: "-25.9k"},
		{
			value: 25000,
			unit:  &catalog.DashboardUnitOverride{Suffix: "req/s"},
			want:  "25000 req/s",
		},
	} {
		if got := catalog.FormatDashboardAxisNumber(tc.value, tc.unit); got != tc.want {
			t.Errorf("FormatDashboardAxisNumber(%v) = %q, want %q", tc.value, got, tc.want)
		}
	}
}

func TestDashboardChartRenderersHonorOneLineBudgets(t *testing.T) {
	hideLegend := false
	line := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "lineChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &hideLegend},
			},
		}},
		records: []map[string]any{{"value": []any{"1", "3"}}},
	}
	bar := &tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "barChart"}},
		records: []map[string]any{{"value": []any{"1", "3"}}},
	}
	heatmap := &tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "lineChart"}},
		records: []map[string]any{{"value": []any{"1", "3"}}},
	}
	scatter := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "x", Y: "y"},
			},
		}},
		records: []map[string]any{{"x": "1", "y": "2"}},
	}
	columns := renderCategoricalColumns(
		[]dashboardCategory{{label: "api", values: []float64{1}}},
		[]string{"count"},
		catalog.DashboardCategoricalChartCfg{},
		catalog.DashboardVizSettings{},
		8,
		1,
		false,
	)
	band := dashboardGalleryTileState(t, "band-series")

	for _, tc := range []struct {
		name  string
		lines []string
	}{
		{name: "line", lines: renderTimeseriesTile(line, 24, 1, false)},
		{name: "bar", lines: renderTimeseriesBarTile(bar, 24, 1, false)},
		{name: "band", lines: renderBandChartTile(band, 24, 1, false)},
		{name: "heatmap", lines: renderTimeseriesHeatmap(heatmap, 24, 1, false)},
		{name: "scatter", lines: renderScatterplotTile(scatter, 24, 1, false)},
		{name: "categorical columns", lines: columns},
	} {
		if len(tc.lines) != 1 {
			t.Errorf("%s renderer returned %d lines for a one-line budget: %q",
				tc.name, len(tc.lines), tc.lines)
		}
	}
}

func TestDashboardVeryShortZoomShowsPlotInsteadOfSeriesSummary(t *testing.T) {
	lines := renderTimeseriesTile(dashboardTimeseriesAuditState(10, false), 80, 1, true)
	if len(lines) != 1 {
		t.Fatalf("one-row zoom chart returned %d lines: %q", len(lines), lines)
	}
	text := ansi.Strip(lines[0])
	if strings.Contains(text, "series") {
		t.Fatalf("one-row zoom chart returned only a series summary: %q", text)
	}
	for _, marker := range text {
		if marker >= 0x2800 && marker <= 0x28ff {
			return
		}
	}
	t.Fatalf("one-row zoom chart contains no plotted braille data: %q", text)
}

func dashboardTimeseriesAuditState(seriesCount int, showLegend bool) *tileRenderState {
	records := make([]map[string]any, seriesCount)
	for i := range records {
		records[i] = map[string]any{
			"service": fmt.Sprintf("series-%d", i),
			"value":   []any{fmt.Sprint(i), fmt.Sprint(i + 2), fmt.Sprint(i + 4), fmt.Sprint(i + 6)},
			"timeframe": map[string]any{
				"start": "2026-12-13T23:00:00Z",
				"end":   "2026-12-14T00:10:00Z",
			},
			"interval": "300000000000",
		}
	}
	return &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type:          "data",
			Visualization: "lineChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records:   records,
		hasLoaded: true,
	}
}
