package tui

import (
	"fmt"
	"math"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardTimeseriesRendererEdgeCases(t *testing.T) {
	mappedSettings := catalog.DashboardVizSettings{
		DataMapping: &catalog.DashboardDataMapping{DisplayedFields: []string{"service"}},
		ChartSettings: &catalog.DashboardChartCfg{
			FieldMapping: &catalog.DashboardChartFieldMapping{
				LeftAxisValues:  []string{"requests"},
				RightAxisValues: []string{"errors"},
			},
			HiddenLegendFields: []string{"errors"},
		},
	}
	mapped := extractTimeseries([]map[string]any{{
		"service":  "checkout",
		"requests": []any{"2", "4", nil},
		"errors":   []any{"0", "1", "2"},
		"unused":   []any{"100", "200"},
	}}, mappedSettings)
	if len(mapped) != 1 || mapped[0].name != "checkout · requests" ||
		len(mapped[0].values) != 3 || mapped[0].values[0] != 2 ||
		mapped[0].values[1] != 4 || !math.IsNaN(mapped[0].values[2]) {
		t.Fatalf("mapped timeseries = %#v, want only the selected visible series with nulls preserved", mapped)
	}

	constant := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "lineChart"}},
		records: []map[string]any{{
			"metric": []any{"5", "5"},
		}},
	}
	constantLines := renderTimeseriesTile(constant, 80, 8, true)
	if len(constantLines) < 2 || !strings.Contains(ansi.Strip(constantLines[0]), "6") ||
		!strings.Contains(ansi.Strip(constantLines[len(constantLines)-1]), "avg 5") {
		t.Errorf("constant series did not get a non-zero axis range and correct statistics:\n%s",
			ansi.Strip(strings.Join(constantLines, "\n")))
	}

	negativeArea := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "areaChart"}},
		records: []map[string]any{{
			"metric": []any{"-2", "-1"},
		}},
	}
	negativeAreaText := ansi.Strip(strings.Join(renderTimeseriesTile(negativeArea, 80, 8, true), "\n"))
	if !strings.Contains(negativeAreaText, "1") || !strings.Contains(negativeAreaText, "0") {
		t.Errorf("negative-only area chart must retain a zero-based visible axis:\n%s", negativeAreaText)
	}

	allNull := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "lineChart"}},
		records: []map[string]any{{
			"metric": []any{math.NaN(), math.Inf(1)},
		}},
	}
	if got := ansi.Strip(strings.Join(renderTimeseriesTile(allNull, 80, 8, true), "\n")); !strings.Contains(got, "all points null") {
		t.Errorf("all-nonfinite series should report an empty plot, got:\n%s", got)
	}

	bandFallback := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "bandChart"}},
		records: []map[string]any{{
			"average": []any{"1", "2", "3"},
		}},
	}
	bandFallbackText := ansi.Strip(strings.Join(renderTimeseriesTile(bandFallback, 80, 8, true), "\n"))
	if !strings.Contains(bandFallbackText, "average") || !strings.Contains(bandFallbackText, "last") ||
		strings.Contains(bandFallbackText, "no timeseries values") {
		t.Errorf("band chart without bounds should fall back to a line chart:\n%s", bandFallbackText)
	}

	fields := []string{"metric0", "metric1", "metric2", "metric3", "metric4", "metric5", "metric6", "metric7", "metric8"}
	record := make(map[string]any, len(fields))
	for index, field := range fields {
		record[field] = []any{float64(index + 1), float64(index + 2)}
	}
	manySeries := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "lineChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					FieldMapping: &catalog.DashboardChartFieldMapping{LeftAxisValues: fields},
				},
			},
		}},
		records: []map[string]any{record},
	}
	gridText := ansi.Strip(strings.Join(renderTimeseriesTile(manySeries, 80, 20, false), "\n"))
	if !strings.Contains(gridText, "+1 series") || strings.Contains(gridText, "metric8  last") ||
		!strings.Contains(gridText, "metric7  last") {
		t.Errorf("grid timeseries should plot eight series and report the remainder:\n%s", gridText)
	}
	zoomText := ansi.Strip(strings.Join(renderTimeseriesTile(manySeries, 100, 20, true), "\n"))
	if !strings.Contains(zoomText, "+1 series") || strings.Contains(zoomText, "metric8  last") {
		t.Errorf("zoomed timeseries should cap plotted series at eight:\n%s", zoomText)
	}

	first, last, ok := dashboardSeriesFirstLast([]float64{2, 6, math.Inf(1), math.NaN()})
	if !ok || first != 2 || last != 6 {
		t.Errorf("series endpoints with invalid trailing values = (%v, %v, %v), want (2, 6, true)", first, last, ok)
	}
}

func TestDashboardAreaCanvasPreservesValueGeometry(t *testing.T) {
	graph := renderDashboardStackedAreaGraph(
		[]dashSeries{{name: "synthetic", values: []float64{1, 3}}},
		1,
		2,
	)
	if len(graph) != 2 {
		t.Fatalf("stacked area rows = %d, want 2: %q", len(graph), graph)
	}
	top := []rune(ansi.Strip(graph[0]))
	bottom := []rune(ansi.Strip(graph[1]))
	if len(top) != 1 || len(bottom) != 1 {
		t.Fatalf("stacked area cell width = (%d, %d), want one cell per row: %q", len(top), len(bottom), graph)
	}
	topBits := uint8(top[0] - 0x2800)
	bottomBits := uint8(bottom[0] - 0x2800)
	if topBits&brailleDotBit(0, 0) != 0 || topBits&brailleDotBit(1, 0) == 0 ||
		bottomBits&brailleDotBit(0, 3) == 0 || bottomBits&brailleDotBit(1, 3) == 0 {
		t.Errorf("area values 1 and 3 did not map to the expected lower and full-height pixels: %q", graph)
	}
}

func TestDashboardCategoricalRenderersPreserveGroupingAndShares(t *testing.T) {
	vertical := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "categoricalBarChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						CategoryAxis:      []string{"service"},
						ValueAxis:         []string{"requests", "errors"},
						Layout:            "vertical",
						GroupMode:         "grouped",
						CategoryAxisLabel: "service",
					},
				},
			},
		}},
		records: []map[string]any{
			{"service": "alpha", "requests": "10", "errors": "100"},
			{"service": "beta", "requests": "100", "errors": "10"},
		},
	}
	columns := renderCategoricalBarTile(vertical, 40, 10, true)
	if len(columns) < 10 || !strings.Contains(ansi.Strip(strings.Join(columns, "\n")), "requests") ||
		!strings.Contains(ansi.Strip(strings.Join(columns, "\n")), "errors") {
		t.Fatalf("grouped vertical chart omitted its series or plot rows:\n%s",
			ansi.Strip(strings.Join(columns, "\n")))
	}
	top, bottom := 0, 0
	for _, line := range columns {
		count := strings.Count(ansi.Strip(line), "█")
		if count > 0 {
			if top == 0 {
				top = count
			}
			bottom = count
		}
	}
	if top != 18 || bottom != 36 {
		t.Errorf("grouped column widths = top %d, bottom %d; want 18 and 36 cells:\n%s",
			top, bottom, ansi.Strip(strings.Join(columns, "\n")))
	}

	pie := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "pieChart"}},
		records: []map[string]any{
			{"service": "primary", "count": "997"},
			{"service": "small", "count": "3"},
		},
	}
	pieLines := renderPieTile(pie, 40, 8, true, false)
	pieBar := ansi.Strip(pieLines[0])
	if strings.Count(pieBar, "█") != 37 || strings.Count(pieBar, "▓") != 1 ||
		strings.Count(pieBar, "█")+strings.Count(pieBar, "▓")+strings.Count(pieBar, "▒")+strings.Count(pieBar, "░") != 38 {
		t.Errorf("pie shares should occupy the full bar while retaining a visible small slice: %q", pieBar)
	}
	pieText := ansi.Strip(strings.Join(pieLines, "\n"))
	if !strings.Contains(pieText, "99.7%") || !strings.Contains(pieText, "0.3%") {
		t.Errorf("pie legend lost precision for a small nonzero slice:\n%s", pieText)
	}

	numberGrouped := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CircleChartSettings: &catalog.DashboardCircleChartCfg{
						GroupingThresholdType:  "number-of-slices",
						GroupingThresholdValue: 2,
					},
				},
			},
		}},
		records: []map[string]any{
			{"service": "third", "count": "10"},
			{"service": "first", "count": "60"},
			{"service": "second", "count": "30"},
		},
	}
	groupedText := ansi.Strip(strings.Join(renderPieTile(numberGrouped, 60, 8, true, false), "\n"))
	if !strings.Contains(groupedText, "first") || !strings.Contains(groupedText, "second") ||
		!strings.Contains(groupedText, "Other") || strings.Contains(groupedText, "● third") {
		t.Errorf("number-of-slices grouping =\n%s", groupedText)
	}

	topList := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "topList"}},
		records: []map[string]any{
			{"service": "small", "count": "10"},
			{"service": "large", "count": "100"},
			{"service": "middle", "count": "50"},
		},
	}
	topListText := ansi.Strip(strings.Join(renderTopListTile(topList, 80, 8, true), "\n"))
	largeIndex, middleIndex, smallIndex := strings.Index(topListText, "large"), strings.Index(topListText, "middle"), strings.Index(topListText, "small")
	if largeIndex < 0 || middleIndex < 0 || smallIndex < 0 ||
		largeIndex >= middleIndex || middleIndex >= smallIndex {
		t.Errorf("top-list rows are not ranked by descending Grail values:\n%s", topListText)
	}
}

func TestDashboardGridRendererSamplingAndDegeneratePoints(t *testing.T) {
	pinSnapshotClock(t)
	keys := []string{"a", "b", "c", "d"}
	labels := []string{"00:00", "01:00", "02:00", "03:00"}
	sampledKeys, sampledLabels := dashboardSampleHeatmapColumns(keys, labels, 1)
	if len(sampledKeys) != 1 || sampledKeys[0] != "d" || sampledLabels[0] != "03:00" {
		t.Errorf("single-column heatmap sample = (%v, %v), want final column", sampledKeys, sampledLabels)
	}
	unchangedKeys, unchangedLabels := dashboardSampleHeatmapColumns(keys, labels, 0)
	if len(unchangedKeys) != len(keys) || len(unchangedLabels) != len(labels) ||
		unchangedKeys[0] != "a" || unchangedLabels[3] != "03:00" {
		t.Errorf("nonpositive heatmap sample target should preserve all columns: (%v, %v)", unchangedKeys, unchangedLabels)
	}
	labelRow := dashboardHeatmapLabelRow(
		[]string{"00:00", "01:00", "02:00", "03:00", "04:00", "05:00"},
		2,
	)
	if strings.Contains(labelRow, "…") || !strings.Contains(labelRow, "00:00") ||
		!strings.Contains(labelRow, "03:00") || ansi.StringWidth(labelRow) > 12 {
		t.Errorf("heatmap axis labels should sample complete time labels: %q", labelRow)
	}

	heatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "time", Y: "service", Value: "count"},
			},
		}},
		records: []map[string]any{{
			"time": "2026-12-14T00:00:00Z", "service": "checkout", "count": "1",
		}, {
			"time": "2026-12-14T01:00:00Z", "service": "checkout", "count": "8",
		}},
	}
	heatmapText := ansi.Strip(strings.Join(renderHeatmapTile(heatmap, 40, 6, true), "\n"))
	if !strings.Contains(heatmapText, "00:00") || !strings.Contains(heatmapText, "01:00") ||
		!strings.Contains(heatmapText, "checkout") {
		t.Errorf("mapped heatmap did not preserve both time columns and row labels:\n%s", heatmapText)
	}

	scatter := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "latency", Y: "requests"},
			},
		}},
		records: []map[string]any{
			{"latency": "5", "requests": "7"},
			{"latency": "5", "requests": "7"},
		},
	}
	scatterLines := renderScatterplotTile(scatter, 20, 5, true)
	scatterText := ansi.Strip(strings.Join(scatterLines, "\n"))
	if !strings.Contains(scatterText, "requests") ||
		!strings.Contains(scatterText, catalog.FormatDashboardAxisNumber(7.5, nil)) ||
		!strings.Contains(scatterText, "8") || !strings.Contains(scatterText, "7") ||
		!strings.Contains(scatterText, "latency 5 → 6") {
		t.Errorf("degenerate scatter axes were not expanded safely:\n%s", scatterText)
	}
	occupied := strings.Count(scatterText, "•")
	if occupied != 1 {
		t.Errorf("coincident scatter points occupy %d cells, want one: %q", occupied, scatterLines)
	}

	treemap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "treemap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{Nodes: "service"},
			},
		}},
		records: []map[string]any{
			{"service": "small", "count": "25"},
			{"service": "large", "count": "75"},
		},
	}
	treeLines := renderTreemapTile(treemap, 60, 8, true)
	if len(treeLines) != 2 || strings.Count(ansi.Strip(treeLines[0]), "█") != 46 ||
		strings.Count(ansi.Strip(treeLines[1]), "█") != 15 ||
		!strings.Contains(ansi.Strip(treeLines[0]), "75.0%") ||
		!strings.Contains(ansi.Strip(treeLines[1]), "25.0%") {
		t.Errorf("treemap should sort nodes and scale bars against the largest value: %q", treeLines)
	}
}

func TestDashboardGridPageNavigationChoosesNearestColumn(t *testing.T) {
	view := &dashboardView{
		height: 10,
		focus:  1,
		rowIndices: [][]int{
			{0, 1},
			{2, 3},
			{4},
		},
		tiles: []*tileRenderState{
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 0}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 12}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 0}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 18}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 12}}},
		},
	}
	view.moveGridPage(1)
	if view.focus != 3 {
		t.Fatalf("page down focus = %d, want nearest column tile 3", view.focus)
	}
	view.moveGridPage(-1)
	if view.focus != 1 {
		t.Fatalf("page up focus = %d, want nearest column tile 1", view.focus)
	}
	view.moveGridPage(1)
	view.moveGridPage(1)
	if view.focus != 4 {
		t.Fatalf("page down at final row focus = %d, want tile 4", view.focus)
	}
	view.moveGridPage(1)
	if view.focus != 4 {
		t.Fatalf("page down beyond final row changed focus to %d", view.focus)
	}

	view.focus = -1
	view.moveGridPage(1)
	if view.focus != -1 {
		t.Fatalf("paging with invalid focus changed it to %d", view.focus)
	}
	view.focus = 0
	view.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if view.focus != 0 {
		t.Fatalf("moving up from the first tile changed focus to %d", view.focus)
	}
	view.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if view.focus != 1 {
		t.Fatalf("moving down from the first tile selected %d, want tile 1", view.focus)
	}
	view.focus = len(view.tiles) - 1
	view.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if view.focus != len(view.tiles)-1 {
		t.Fatalf("moving down from the final tile changed focus to %d", view.focus)
	}
}

func TestDashboardFilledSeriesAndBandInclusiveBounds(t *testing.T) {
	filled := renderDashboardSeriesGraph(
		[]dashSeries{{name: "synthetic", values: []float64{0, 1}}},
		2,
		2,
		0,
		1,
		true,
	)
	if len(filled) != 2 {
		t.Fatalf("filled graph rows = %d, want 2: %q", len(filled), filled)
	}
	bottom := []rune(ansi.Strip(filled[1]))
	if len(bottom) != 2 {
		t.Fatalf("filled graph row width = %d, want 2: %q", len(bottom), filled[1])
	}
	for x := range 4 {
		cell := uint8(bottom[x/2] - 0x2800)
		if cell&brailleDotBit(x%2, 3) == 0 {
			t.Errorf("filled graph omitted bottom pixel x=%d: %q", x, filled[1])
		}
	}
	top := []rune(ansi.Strip(filled[0]))
	if uint8(top[1]-0x2800)&brailleDotBit(1, 0) == 0 {
		t.Errorf("filled graph omitted its maximum-value endpoint: %q", filled[0])
	}

	band := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "bandChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					FieldMapping: &catalog.DashboardChartFieldMapping{
						LeftAxisValues: []string{"avg"},
						Lower:          "lo",
						Upper:          "hi",
					},
				},
			},
		}},
		records: []map[string]any{{
			"lo":  []any{"0", "1", "2"},
			"avg": []any{"0", "2", "4"},
			"hi":  []any{"2", "3", "4"},
		}},
	}
	lines := renderBandChartTile(band, 40, 10, true)
	if len(lines) != 10 {
		t.Fatalf("band chart rows = %d, want 9 plot rows and legend: %q", len(lines), lines)
	}
	topRow, bottomRow := []rune(ansi.Strip(lines[0])), []rune(ansi.Strip(lines[8]))
	const plotStart = 10
	if len(topRow) < plotStart+30 || len(bottomRow) < plotStart+30 ||
		topRow[plotStart+29] != '█' || bottomRow[plotStart] != '█' {
		t.Errorf("average marks at lower/upper band boundaries were lost:\n%s",
			ansi.Strip(strings.Join(lines, "\n")))
	}
	if !strings.Contains(ansi.Strip(lines[0]), "4") || !strings.Contains(ansi.Strip(lines[8]), "0") {
		t.Errorf("band chart omitted its y-axis range labels:\n%s", ansi.Strip(strings.Join(lines, "\n")))
	}
}

func TestDashboardTimeseriesBarScalingAndLegendLimits(t *testing.T) {
	pinSnapshotClock(t)
	bar := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "barChart"}},
		records: []map[string]any{{
			"requests": []any{"100", "50", "0"},
		}},
	}
	lines := renderTimeseriesBarTile(bar, 14, 6, false)
	if len(lines) != 6 {
		t.Fatalf("timeseries bar rows = %d, want six plot rows within maxLines: %q", len(lines), lines)
	}
	for row, want := range []int{1, 1, 1, 1, 1, 1} {
		if got := strings.Count(ansi.Strip(lines[row]), "█"); got != want {
			t.Errorf("timeseries bar row %d has %d filled cells, want %d:\n%s",
				row, got, want, ansi.Strip(strings.Join(lines, "\n")))
		}
	}
	for row, label := range map[int]string{0: "100", 3: "50", 5: "0"} {
		if !strings.Contains(ansi.Strip(lines[row]), label) ||
			!strings.Contains(ansi.Strip(lines[row]), "┤") {
			t.Errorf("timeseries bar row %d is missing y-axis label %q: %q", row, label, lines[row])
		}
	}
	for _, line := range lines {
		if ansi.StringWidth(line) > 14 {
			t.Errorf("resampled timeseries bar exceeds its viewport: %q", line)
		}
	}

	zeroBar := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "barChart"}},
		records: []map[string]any{{
			"requests": []any{"-4", "0", "-1"},
		}},
	}
	for _, line := range renderTimeseriesBarTile(zeroBar, 24, 6, true) {
		if strings.Contains(ansi.Strip(line), "█") {
			t.Errorf("nonpositive timeseries values rendered bars: %q", line)
		}
	}

	timeframed := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "barChart"}},
		records: []map[string]any{{
			"requests": []any{"1", "2"},
			"timeframe": map[string]any{
				"start": "2026-12-14T10:00:00Z",
				"end":   "2026-12-14T11:00:00Z",
			},
		}},
	}
	timeLines := renderTimeseriesBarTile(timeframed, 40, 8, true)
	timeAxis := ansi.Strip(timeLines[len(timeLines)-1])
	if !strings.Contains(timeAxis, "10:00") || !strings.Contains(timeAxis, "11:00") {
		t.Errorf("timeseries bar omitted its effective timeframe labels: %q", timeLines)
	}

	showLegend := false
	hiddenLegend := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "lineChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records: []map[string]any{{"requests": []any{"1", "2"}}},
	}
	legendLines := renderTimeseriesTile(hiddenLegend, 80, 8, true)
	if len(legendLines) != 8 || strings.Contains(ansi.Strip(strings.Join(legendLines, "\n")), "avg") {
		t.Errorf("disabled line-chart legend still reserves or renders a legend: %q", legendLines)
	}
}

func TestDashboardPieAndHoneycombThresholdBoundaries(t *testing.T) {
	thresholdPie := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CircleChartSettings: &catalog.DashboardCircleChartCfg{
						GroupingThresholdType:  "percentage",
						GroupingThresholdValue: 5,
					},
				},
			},
		}},
		records: []map[string]any{
			{"service": "dominant", "count": "95"},
			{"service": "boundary", "count": "5"},
		},
	}
	thresholdText := ansi.Strip(strings.Join(renderPieTile(thresholdPie, 80, 8, true, false), "\n"))
	if !strings.Contains(thresholdText, "boundary") || strings.Contains(thresholdText, "Other") {
		t.Errorf("slice exactly at the grouping threshold should remain visible:\n%s", thresholdText)
	}

	tinyPie := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "pieChart"}},
		records: []map[string]any{
			{"service": "dominant", "count": "9999"},
			{"service": "tiny", "count": "1"},
		},
	}
	tinyLines := renderPieTile(tinyPie, 60, 8, true, false)
	tinyText := ansi.Strip(strings.Join(tinyLines, "\n"))
	if !strings.Contains(tinyText, "tiny") || !strings.Contains(tinyText, "<0.1%") ||
		strings.Count(ansi.Strip(tinyLines[0]), "▓") != 1 {
		t.Errorf("tiny pie slice lost its label, precision, or uncolored bar glyph:\n%s", tinyText)
	}

	for _, tc := range []struct {
		palette string
		values  []int
		classes []string
	}{
		{
			palette: "red-green",
			values:  []int{0, 24, 25, 64, 65, 100},
			classes: []string{"crit", "crit", "warn", "warn", "ok", "ok"},
		},
		{
			values:  []int{0, 49, 50, 74, 75, 100},
			classes: []string{"ok", "ok", "warn", "warn", "crit", "crit"},
		},
	} {
		records := make([]map[string]any, len(tc.values))
		for index, value := range tc.values {
			records[index] = map[string]any{
				"service": fmt.Sprintf("cell%d", index),
				"count":   fmt.Sprint(value),
			}
		}
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
				Visualization: "honeycomb",
				VisualizationSettings: catalog.DashboardVizSettings{
					Honeycomb: &catalog.DashboardHoneycomb{
						DataMappings:    catalog.DashboardDataMapping{Value: "count"},
						DisplayedFields: []string{"service"},
						ColorPalette:    tc.palette,
					},
				},
			}},
			records: records,
		}
		lines := renderHoneycombTile(state, 210, 3, true)
		for index, class := range tc.classes {
			cell := fmt.Sprintf("⬢cell%d %d", index, tc.values[index])
			if !strings.Contains(lines[0], dashboardClass(class, cell)) {
				t.Errorf("palette %q value %d did not receive %s styling: %q",
					tc.palette, tc.values[index], class, lines[0])
			}
		}
	}
}

func TestDashboardGridValueEdgesAndTableZoomColumns(t *testing.T) {
	uniformHeatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "time", Y: "service", Value: "count"},
			},
		}},
		records: []map[string]any{
			{"time": "first", "service": "checkout", "count": "5"},
			{"time": "second", "service": "checkout", "count": "5"},
		},
	}
	heatmapLines := renderHeatmapTile(uniformHeatmap, 40, 4, true)
	heatmapRow := ansi.Strip(heatmapLines[1])
	if strings.Count(heatmapRow, "▒") != 2 || strings.Contains(heatmapRow, "…") {
		t.Errorf("uniform positive heatmap cells lost their visible middle shade: %q", heatmapRow)
	}

	timeseriesHeatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{DisplayedFields: []string{"a", "b"}},
			},
		}},
		records: []map[string]any{{
			"a": []any{"1", nil, "8"},
			"b": []any{"2", "4", "6"},
		}},
	}
	seriesHeatmap := renderHeatmapTile(timeseriesHeatmap, 20, 1, true)
	seriesHeatmapText := ansi.Strip(strings.Join(seriesHeatmap, "\n"))
	if len(seriesHeatmap) != 1 || !strings.Contains(seriesHeatmapText, "a") ||
		strings.Contains(seriesHeatmapText, "b") || !strings.Contains(seriesHeatmapText, "░") ||
		!strings.Contains(seriesHeatmapText, "█") {
		t.Errorf("timeseries heatmap did not respect the row budget and null cells: %q", seriesHeatmap)
	}

	scatter := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "x", Y: "y"},
				Axes: &catalog.DashboardAxes{
					XAxis: &catalog.DashboardAxis{
						Min: &catalog.DashboardBound{Mode: "custom", Value: "0"},
						Max: &catalog.DashboardBound{Mode: "custom", Value: "10"},
					},
					YAxis: &catalog.DashboardAxis{
						Min: &catalog.DashboardBound{Mode: "custom", Value: "0"},
						Max: &catalog.DashboardBound{Mode: "custom", Value: "10"},
					},
				},
			},
		}},
		records: []map[string]any{
			{"x": "-1", "y": "-1"},
			{"x": "0", "y": "0"},
			{"x": "10", "y": "10"},
			{"x": "11", "y": "11"},
		},
	}
	scatterLines := renderScatterplotTile(scatter, 20, 8, true)
	dots := strings.Count(ansi.Strip(strings.Join(scatterLines, "\n")), "•")
	if dots != 2 {
		t.Errorf("scatterplot retained %d dots within custom bounds, want the two endpoints: %q", dots, scatterLines)
	}

	table := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "table",
			VisualizationSettings: catalog.DashboardVizSettings{
				Table: &catalog.DashboardTableCfg{
					ColumnOrder: []string{`["service"]`, `["count"]`, `["content"]`},
				},
			},
		}},
		records: []map[string]any{{
			"service": "checkout",
			"count":   "2",
			"content": "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789",
		}},
	}
	tableLines := renderTableTile(table, 50, 5, true)
	if len(tableLines) != 2 || !strings.Contains(ansi.Strip(tableLines[1]), "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123…") {
		t.Errorf("zoomed text column did not receive the remaining table width: %q", tableLines)
	}
	for _, line := range tableLines {
		if ansi.StringWidth(line) > 50 {
			t.Errorf("zoomed table row exceeds viewport width: %q", line)
		}
	}
}

func TestDashboardTableRenderHidesFlatHiddenColumns(t *testing.T) {
	doc, err := catalog.ParseDashboardDoc([]byte(`{
		"tiles": {"1": {
			"type": "data",
			"visualization": "table",
			"visualizationSettings": {"table": {"hiddenColumns": ["Status"]}}
		}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: doc.Tiles["1"]},
		records: []map[string]any{{
			"Status":  "hidden-value",
			"Service": "visible-value",
		}},
		hasLoaded: true,
	}
	rendered := ansi.Strip(strings.Join(renderTableTile(state, 60, 4, true), "\n"))
	if strings.Contains(rendered, "STATUS") || strings.Contains(rendered, "hidden-value") {
		t.Errorf("rendered table shows flat-hidden column: %q", rendered)
	}
	if !strings.Contains(rendered, "SERVICE") || !strings.Contains(rendered, "visible-value") {
		t.Errorf("rendered table omits visible column: %q", rendered)
	}
}

func TestDashboardVariablePickerKeyBoundaries(t *testing.T) {
	multiple := true
	env := &dashVarState{
		def: catalog.DashboardVariable{
			Key: "environment", Type: "csv", Multiple: &multiple,
		},
		options:  []string{"blue", "green"},
		selected: []string{"blue"},
	}
	text := &dashVarState{
		def:      catalog.DashboardVariable{Key: "search", Type: "text"},
		selected: []string{"initial"},
	}
	code := &dashVarState{def: catalog.DashboardVariable{Key: "query", Type: "code"}}
	view := &dashboardView{
		vars:    []*dashVarState{env, text, code},
		varMode: varPickerSelectVar,
	}
	key := func(value string) tea.KeyMsg {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(value)}
	}
	view.handleVarPickerKey(key("j"))
	view.handleVarPickerKey(key("j"))
	view.handleVarPickerKey(key("j"))
	if view.varCursor != 2 {
		t.Fatalf("variable cursor at end = %d, want 2", view.varCursor)
	}
	view.handleVarPickerKey(key("k"))
	view.handleVarPickerKey(key("k"))
	view.handleVarPickerKey(key("k"))
	if view.varCursor != 0 {
		t.Fatalf("variable cursor at beginning = %d, want 0", view.varCursor)
	}
	view.varCursor = 99
	view.handleVarPickerKey(key("?"))
	if view.varCursor != 2 {
		t.Fatalf("out-of-range variable cursor = %d, want last variable", view.varCursor)
	}
	if cmd := view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEnter}); cmd == nil ||
		view.varMode != varPickerSelectVar {
		t.Error("code variable should keep its default and return a notice")
	}

	view.varCursor = 0
	view.openVarEditor(env)
	if view.varMode != varPickerSelectOpt || !view.optChecked["blue"] || view.optChecked["green"] {
		t.Fatalf("multiple-choice editor did not preserve its initial selection: %+v", view)
	}
	view.optCursor = 1
	view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if !view.optChecked["green"] {
		t.Error("space did not toggle the focused option on")
	}
	view.handleVarPickerKey(key("a"))
	if len(view.optChecked) != 0 {
		t.Fatalf("select-all toggle did not clear the complete selection: %v", view.optChecked)
	}
	view.handleVarPickerKey(key("a"))
	if len(view.optChecked) != len(env.options) {
		t.Fatalf("select-all checked %d options, want %d", len(view.optChecked), len(env.options))
	}
	view.optCursor = -1
	view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if len(view.optChecked) != len(env.options) {
		t.Errorf("invalid option cursor toggled an option: %v", view.optChecked)
	}
	view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEsc})
	if view.varMode != varPickerSelectVar {
		t.Errorf("multi-variable editor escape returned to mode %d, want variable picker", view.varMode)
	}

	view.varCursor = 1
	view.openVarEditor(text)
	view.textBuf = "Aé"
	view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyBackspace})
	if view.textBuf != "A" {
		t.Errorf("backspace did not remove one Unicode rune: %q", view.textBuf)
	}
	view.handleVarPickerKey(key("B"))
	view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if view.textBuf != "AB " {
		t.Errorf("text editor input = %q, want %q", view.textBuf, "AB ")
	}
	view.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEsc})
	if view.varMode != varPickerSelectVar {
		t.Errorf("text editor escape returned to mode %d, want variable picker", view.varMode)
	}

	hidden := false
	view.vars = []*dashVarState{{
		def: catalog.DashboardVariable{Key: "hidden", Type: "text", Visible: &hidden},
	}}
	view.varMode = varPickerSelectVar
	view.handleVarPickerKey(key("j"))
	if view.varMode != varPickerOff {
		t.Errorf("picker with no editable visible variables remained in mode %d", view.varMode)
	}
}
