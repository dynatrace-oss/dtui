package tui

import (
	"math"
	"math/bits"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardTimeseriesSelectionAndRenderingEdges(t *testing.T) {
	record := map[string]any{
		"service": "checkout",
		"cpu":     []any{"1", nil, "3"},
		"memory":  []any{"4", "5", "6"},
		"low":     []any{"0", "1", "2"},
		"high":    []any{"2", "3", "4"},
		"timeframe": map[string]any{
			"start": "2026-12-14T00:00:00Z",
			"end":   "2026-12-14T01:00:00Z",
		},
	}
	settings := catalog.DashboardVizSettings{
		ChartSettings: &catalog.DashboardChartCfg{
			FieldMapping: &catalog.DashboardChartFieldMapping{
				LeftAxisValues: []string{"cpu", "memory"},
				Lower:          "low",
				Upper:          "high",
			},
		},
	}
	series := extractTimeseries([]map[string]any{record}, settings)
	if len(series) != 4 {
		t.Fatalf("mapped series count = %d, want 4: %+v", len(series), series)
	}
	if series[0].name != "checkout · cpu" || series[1].name != "checkout · memory" ||
		series[2].name != "checkout · low" || series[3].name != "checkout · high" {
		t.Errorf("mapped series names = %q, %q, %q, %q",
			series[0].name, series[1].name, series[2].name, series[3].name)
	}
	if len(series[0].values) != 3 || series[0].values[0] != 1 ||
		!math.IsNaN(series[0].values[1]) || series[0].values[2] != 3 {
		t.Errorf("mapped series values did not preserve the null bucket: %v", series[0].values)
	}

	settings.ChartSettings.HiddenLegendFields = []string{"cpu", "checkout · high"}
	visible := extractTimeseries([]map[string]any{record}, settings)
	if len(visible) != 2 || visible[0].name != "checkout · memory" ||
		visible[1].name != "checkout · low" {
		t.Errorf("hidden legend fields left unexpected series: %+v", visible)
	}

	unmatched := catalog.DashboardVizSettings{
		ChartSettings: &catalog.DashboardChartCfg{
			FieldMapping: &catalog.DashboardChartFieldMapping{LeftAxisValues: []string{"missing"}},
		},
	}
	fallback := extractTimeseries([]map[string]any{record}, unmatched)
	if len(fallback) != 4 {
		t.Errorf("unmatched field mapping should retain numeric arrays, got %+v", fallback)
	}

	state := &tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "lineChart"}},
		records: []map[string]any{record},
	}
	compact := ansi.Strip(strings.Join(renderTimeseriesTile(state, 80, 20, false), "\n"))
	if strings.Contains(compact, "more series") ||
		!strings.Contains(compact, "checkout · cpu") ||
		!strings.Contains(compact, "checkout · high") {
		t.Errorf("grid line chart did not render all four mapped series:\n%s", compact)
	}
	zoomed := ansi.Strip(strings.Join(renderTimeseriesTile(state, 80, 20, true), "\n"))
	if strings.Contains(zoomed, "+1 more series") || !strings.Contains(zoomed, "checkout · high") {
		t.Errorf("zoom line chart did not expose all mapped series:\n%s", zoomed)
	}
	hideLegend := false
	state.entry.Tile.VisualizationSettings.Legend = &catalog.DashboardLegend{ShowLegend: &hideLegend}
	withoutLegend := ansi.Strip(strings.Join(renderTimeseriesTile(state, 80, 12, true), "\n"))
	if strings.Contains(withoutLegend, " last ") || strings.Contains(withoutLegend, "checkout · cpu") {
		t.Errorf("disabled legend is still rendered:\n%s", withoutLegend)
	}

	dots := func(lines []string) int {
		count := 0
		for _, glyph := range ansi.Strip(strings.Join(lines, "\n")) {
			if glyph >= 0x2800 && glyph <= 0x28ff {
				count += bits.OnesCount8(uint8(glyph - 0x2800))
			}
		}
		return count
	}
	single := []dashSeries{{name: "constant", values: []float64{1}}}
	line := renderDashboardSeriesGraph(single, 3, 2, 0, 2, false)
	filled := renderDashboardSeriesGraph(single, 3, 2, 0, 2, true)
	if dots(filled) <= dots(line) || len(filled) != 2 {
		t.Errorf("filled graph did not cover the area below a constant series: line=%q filled=%q",
			line, filled)
	}
}

func TestDashboardGridRendererFallbackAndBoundaryValues(t *testing.T) {
	pinSnapshotClock(t)
	heatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "hour", Y: "service", Value: "count"},
			},
		}},
		records: []map[string]any{
			{"hour": "2026-12-14T00:00:00Z", "service": "checkout", "count": "10"},
			{"hour": "2026-12-14T00:00:00Z", "service": "worker", "count": "1"},
			{"hour": "2026-12-14T01:00:00Z", "service": "checkout", "count": "0"},
		},
	}
	heatmapLines := renderHeatmapTile(heatmap, 80, 8, true)
	heatmapText := ansi.Strip(strings.Join(heatmapLines, "\n"))
	for _, want := range []string{"00:00", "checkout", "worker"} {
		if !strings.Contains(heatmapText, want) {
			t.Errorf("record heatmap is missing %q:\n%s", want, heatmapText)
		}
	}
	if strings.Contains(heatmapText, "2026") || !strings.Contains(heatmapText, "█") {
		t.Errorf("record heatmap did not shorten timestamps or shade the maximum:\n%s", heatmapText)
	}

	timeSeriesHeatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "heatmap"}},
		records: []map[string]any{
			{"alpha": []any{"1", nil, "3"}, "beta": []any{"2", "4"}},
		},
	}
	seriesLines := renderTimeseriesHeatmap(timeSeriesHeatmap, 20, 3, true)
	if len(seriesLines) != 2 || !strings.Contains(ansi.Strip(seriesLines[0]), "alpha") ||
		!strings.Contains(ansi.Strip(seriesLines[1]), "beta") {
		t.Errorf("timeseries heatmap did not keep its field rows: %q", seriesLines)
	}
	for _, row := range seriesLines {
		if ansi.StringWidth(row) > 20 {
			t.Errorf("timeseries heatmap row exceeds width: %q", row)
		}
	}

	scatter := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				Axes: &catalog.DashboardAxes{
					XAxis: &catalog.DashboardAxis{
						Label: "elapsed",
						Min:   &catalog.DashboardBound{Mode: "custom", Value: "0"},
						Max:   &catalog.DashboardBound{Mode: "custom", Value: "10"},
					},
					YAxis: &catalog.DashboardAxis{
						Label: "rate",
						Min:   &catalog.DashboardBound{Mode: "custom", Value: "0"},
						Max:   &catalog.DashboardBound{Mode: "custom", Value: "10"},
					},
				},
			},
		}},
		records: []map[string]any{
			{"x": "0", "y": "0"},
			{"x": "10", "y": "10"},
		},
	}
	scatterLines := renderScatterplotTile(scatter, 20, 6, true)
	scatterText := ansi.Strip(strings.Join(scatterLines, "\n"))
	if !strings.Contains(scatterText, "elapsed 0 → 10") ||
		!strings.Contains(scatterText, "rate") ||
		!strings.Contains(scatterText, "10") ||
		!strings.Contains(scatterText, "3.33") ||
		!strings.Contains(scatterText, "0") {
		t.Errorf("scatterplot ignored inferred fields or custom axes:\n%s", scatterText)
	}
	dotCount := strings.Count(scatterText, "•")
	if dotCount != 2 {
		t.Errorf("scatterplot has %d points, want both endpoints: %s", dotCount, scatterText)
	}

	noPoints := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "x", Y: "y"},
			},
		}},
		records: []map[string]any{{"x": "n/a", "y": "unknown"}},
	}
	if got := ansi.Strip(strings.Join(renderScatterplotTile(noPoints, 40, 8, true), "\n")); !strings.Contains(got, "no numeric points") {
		t.Errorf("scatterplot with invalid coordinates = %q", got)
	}
	if got := ansi.Strip(strings.Join(renderHistogramTile(&tileRenderState{}, 40, 8, true), "\n")); !strings.Contains(got, "no buckets") {
		t.Errorf("empty histogram = %q", got)
	}
	if got := ansi.Strip(strings.Join(renderTreemapTile(&tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "treemap"}},
		records: []map[string]any{{"name": "negative", "value": "-1"}},
	}, 40, 8, true), "\n")); !strings.Contains(got, "no treemap nodes") {
		t.Errorf("negative-only treemap = %q", got)
	}

	exactDay := dashboardHeatmapLabels([]string{
		"2026-12-14T12:00:00Z", "2026-12-15T12:00:00Z",
	})
	longerThanDay := dashboardHeatmapLabels([]string{
		"2026-12-14T12:00:00Z", "2026-12-15T12:00:01Z",
	})
	if strings.Contains(exactDay[0], " ") || !strings.Contains(longerThanDay[0], " ") {
		t.Errorf("heatmap date labels should include dates only beyond 24 hours: %v / %v",
			exactDay, longerThanDay)
	}
	keys, labels := dashboardSampleHeatmapColumns([]string{"a", "b", "c", "d"},
		[]string{"A", "B", "C", "D"}, 2)
	if strings.Join(keys, "") != "ad" || strings.Join(labels, "") != "AD" {
		t.Errorf("two-column heatmap sample = %v / %v, want endpoints", keys, labels)
	}
}

func TestDashboardCategoricalModesAndPieGrouping(t *testing.T) {
	items := []dashboardCategory{
		{label: "checkout", values: []float64{5, 3}},
		{label: "worker", values: []float64{2, 0}},
	}
	fields := []string{"reads", "writes"}
	settings := catalog.DashboardVizSettings{}
	stackedCfg := catalog.DashboardCategoricalChartCfg{
		GroupMode: "stacked", CategoryAxisLabel: "service", ValueAxisLabel: "requests",
	}
	stacked := ansi.Strip(strings.Join(renderCategoricalBars(items, fields, stackedCfg,
		settings, 80, 8, true), "\n"))
	for _, want := range []string{"service", "checkout", "worker", "requests", "8"} {
		if !strings.Contains(stacked, want) {
			t.Errorf("stacked categories missing %q:\n%s", want, stacked)
		}
	}
	grouped := ansi.Strip(strings.Join(renderCategoricalBars(items, fields,
		catalog.DashboardCategoricalChartCfg{GroupMode: "grouped"}, settings, 80, 8, true), "\n"))
	if !strings.Contains(grouped, "checkout · reads") ||
		!strings.Contains(grouped, "checkout · writes") {
		t.Errorf("grouped categories omitted series labels:\n%s", grouped)
	}
	columns := ansi.Strip(strings.Join(renderCategoricalColumns(items, fields,
		stackedCfg, settings, 48, 12, true), "\n"))
	if !strings.Contains(columns, "█") || !strings.Contains(columns, "reads") ||
		!strings.Contains(columns, "writes") {
		t.Errorf("stacked categorical columns lost bars or legend fields:\n%s", columns)
	}

	pie := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CircleChartSettings: &catalog.DashboardCircleChartCfg{
						GroupingThresholdType: "percentage", GroupingThresholdValue: 5,
					},
				},
			},
		}},
		records: []map[string]any{
			{"route": "large", "count": "90"},
			{"route": "medium", "count": "9"},
			{"route": "tiny", "count": "1"},
			{"route": "invalid", "count": "-2"},
		},
	}
	pieText := ansi.Strip(strings.Join(renderPieTile(pie, 80, 10, true, false), "\n"))
	if !strings.Contains(pieText, "large") || !strings.Contains(pieText, "Other") ||
		strings.Contains(pieText, "tiny") || strings.Contains(pieText, "invalid") {
		t.Errorf("pie grouping or invalid-value filtering failed:\n%s", pieText)
	}
	pie.entry.Tile.VisualizationSettings.ChartSettings.CircleChartSettings.ValueType = "absolute"
	absoluteText := ansi.Strip(strings.Join(renderPieTile(pie, 80, 10, true, false), "\n"))
	if strings.Contains(absoluteText, "%") {
		t.Errorf("absolute pie values include percentages:\n%s", absoluteText)
	}

	honeycomb := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "honeycomb"}},
		records: []map[string]any{
			{"service": "checkout", "count": "10"},
			{"service": "worker", "count": "2"},
		},
	}
	honeycombText := ansi.Strip(strings.Join(renderHoneycombTile(honeycomb, 60, 4, true), "\n"))
	for _, want := range []string{"⬢1", "⬢2", "10", "2 → 10"} {
		if !strings.Contains(honeycombText, want) {
			t.Errorf("unconfigured honeycomb missing %q:\n%s", want, honeycombText)
		}
	}
}

func TestDashboardBandChartInferenceAndTileLimits(t *testing.T) {
	for _, name := range []string{"lo", "low", "lower", "min", "minimum", "latency_min"} {
		if !dashboardBandBoundName(name, true) || dashboardBandBoundName(name, false) {
			t.Errorf("lower bound name %q was classified incorrectly", name)
		}
	}
	for _, name := range []string{"hi", "high", "upper", "max", "maximum", "latency.max"} {
		if !dashboardBandBoundName(name, false) || dashboardBandBoundName(name, true) {
			t.Errorf("upper bound name %q was classified incorrectly", name)
		}
	}
	for _, name := range []string{"avg", "average", "mean", "value", "service.mean"} {
		if !dashboardAverageSeriesName(name) {
			t.Errorf("average series name %q was not recognized", name)
		}
	}
	for _, name := range []string{"lo", "high", "median_result"} {
		if dashboardAverageSeriesName(name) {
			t.Errorf("non-average series name %q was recognized as average", name)
		}
	}

	band := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "bandChart"}},
		records: []map[string]any{{
			"lower":  []any{"1", "1", "1"},
			"median": []any{"2", "2", "2"},
			"upper":  []any{"3", "3", "3"},
		}},
	}
	lines := renderBandChartTile(band, 40, 8, true)
	if !strings.Contains(ansi.Strip(lines[len(lines)-1]), "median") {
		t.Errorf("band chart did not use the remaining middle series as its average: %q", lines)
	}
	if limited := renderBandChartTile(band, 40, 2, true); len(limited) != 2 {
		t.Errorf("band chart exceeded its requested line limit: %q", limited)
	}

	noBounds := &tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "bandChart"}},
		records: []map[string]any{{"average": []any{"1", "2", "3"}}},
	}
	if got := renderBandChartTile(noBounds, 40, 8, true); len(got) != 0 {
		t.Errorf("band chart without bounds should fall back to the caller: %q", got)
	}
	equalBounds := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "bandChart"}},
		records: []map[string]any{{
			"lo":  []any{"2", "2"},
			"avg": []any{"2", "2"},
			"hi":  []any{"2", "2"},
		}},
	}
	if got := renderBandChartTile(equalBounds, 40, 8, true); len(got) < 3 {
		t.Errorf("equal band bounds did not render a bounded plot: %q", got)
	}

	emptyBar := renderTimeseriesBarTile(&tileRenderState{}, 20, 6, false)
	if len(emptyBar) != 1 || !strings.Contains(ansi.Strip(emptyBar[0]), "no timeseries values") {
		t.Errorf("empty timeseries bar = %q", emptyBar)
	}
	bar := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "barChart"}},
		records: []map[string]any{{
			"first":  []any{"0", "-2", "3"},
			"second": []any{"1", "0", "4"},
		}},
	}
	barLines := renderTimeseriesBarTile(bar, 20, 8, true)
	barText := ansi.Strip(strings.Join(barLines, "\n"))
	if !strings.Contains(barText, "first") || !strings.Contains(barText, "second") ||
		strings.Contains(barText, "→") {
		t.Errorf("timeseries bar legend or optional timeframe is wrong:\n%s", barText)
	}
	for _, line := range barLines {
		if ansi.StringWidth(line) > 20 {
			t.Errorf("timeseries bar exceeds width: %q", line)
		}
	}
}

func TestDashboardCategoryAndPlotFallbacks(t *testing.T) {
	categorical := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "barChart",
		}},
		records: []map[string]any{
			{"service": "checkout", "value": "3"},
			{"service": "worker", "value": "1"},
			{"service": "invalid", "value": math.NaN()},
			{"service": "infinite", "value": math.Inf(1)},
		},
	}
	categoricalText := ansi.Strip(strings.Join(renderCategoricalTile(categorical, 80, 8, true, true), "\n"))
	for _, want := range []string{"checkout", "75%", "worker", "25%"} {
		if !strings.Contains(categoricalText, want) {
			t.Errorf("categorical fallback missing %q:\n%s", want, categoricalText)
		}
	}
	if strings.Contains(categoricalText, "invalid") || strings.Contains(categoricalText, "infinite") {
		t.Errorf("categorical fallback retained non-finite values:\n%s", categoricalText)
	}

	noValues := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "categoricalBarChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{DisplayedFields: []string{"service"}},
			},
		}},
		records: []map[string]any{{"service": "checkout", "tags": []any{"api"}}},
	}
	noValueLines := renderCategoricalBarTile(noValues, 60, 8, true)
	if len(noValueLines) == 0 || !strings.Contains(ansi.Strip(strings.Join(noValueLines, "\n")), "checkout") {
		t.Errorf("categorical chart without numeric values did not fall back to a table: %q", noValueLines)
	}

	emptyHeatmap := renderHeatmapTile(&tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "heatmap"}},
	}, 40, 8, true)
	if len(emptyHeatmap) != 1 || !strings.Contains(ansi.Strip(emptyHeatmap[0]), "no heatmap cells") {
		t.Errorf("empty heatmap = %q", emptyHeatmap)
	}
	emptyScatter := renderScatterplotTile(&tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "scatterplot"}},
	}, 40, 8, true)
	if len(emptyScatter) != 1 || !strings.Contains(ansi.Strip(emptyScatter[0]), "no points") {
		t.Errorf("empty scatterplot = %q", emptyScatter)
	}
}
