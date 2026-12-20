package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardVerticalBarsUseWideGroupsAndShowValues(t *testing.T) {
	grouped := dashboardGalleryTileState(t, "bars-vertical-grouped")
	groupedLines := renderCategoricalBarTile(grouped, 48, 12, false)
	groupedText := ansi.Strip(strings.Join(groupedLines, "\n"))
	for _, want := range []string{"checkout", "payments", "12", "5", "60"} {
		if !strings.Contains(groupedText, want) {
			t.Errorf("grouped vertical bars are missing %q:\n%s", want, groupedText)
		}
	}
	if strings.Contains(groupedText, "check…") || strings.Contains(groupedText, "payme…") {
		t.Fatalf("group labels were truncated despite available chart width:\n%s", groupedText)
	}
	for _, line := range groupedLines {
		if got := ansi.StringWidth(line); got > 48 {
			t.Errorf("grouped bar line width = %d, max is 48: %q", got, line)
		}
	}

	stacked := dashboardGalleryTileState(t, "bars-vertical-stacked")
	stackedText := ansi.Strip(strings.Join(renderCategoricalBarTile(stacked, 48, 12, false), "\n"))
	for _, want := range []string{"checkout", "payments", "65"} {
		if !strings.Contains(stackedText, want) {
			t.Errorf("stacked vertical bars are missing %q:\n%s", want, stackedText)
		}
	}
}

func TestDashboardVerticalZoomUsesAvailableWidthAndShowsMaxLabels(t *testing.T) {
	for _, tc := range []struct {
		slug     string
		maxLabel string
	}{
		{slug: "bars-vertical-grouped", maxLabel: "90"},
		{slug: "bars-vertical-stacked", maxLabel: "102"},
	} {
		t.Run(tc.slug, func(t *testing.T) {
			state := dashboardGalleryTileState(t, tc.slug)
			lines := renderCategoricalBarTile(state, 80, 12, true)
			text := ansi.Strip(strings.Join(lines, "\n"))
			if !strings.Contains(text, tc.maxLabel) {
				t.Fatalf("zoom is missing max-value annotation %q:\n%s", tc.maxLabel, text)
			}
			if got := ansi.StringWidth(ansi.Strip(lines[0])); got < 70 {
				t.Fatalf("zoom bars use only %d columns of 80, want proportional group widths:\n%s",
					got, text)
			}
		})
	}
}

func TestDashboardVerticalColumnsScaleAgainstHiddenCategories(t *testing.T) {
	lines := renderCategoricalColumns(
		[]dashboardCategory{
			{label: "first", values: []float64{3}},
			{label: "second", values: []float64{1}},
			{label: "hidden maximum", values: []float64{10}},
		},
		[]string{"count"},
		catalog.DashboardCategoricalChartCfg{},
		catalog.DashboardVizSettings{},
		6,
		8,
		false,
	)
	firstBarHeight := 0
	for _, line := range lines[:7] {
		cells := []rune(ansi.Strip(line))
		if len(cells) > 2 && cells[1] == '█' && cells[2] == '█' {
			firstBarHeight++
		}
	}
	if firstBarHeight != 2 {
		t.Fatalf("visible category scaled against only visible rows: first bar height = %d, want 2 of 7 rows:\n%s",
			firstBarHeight, ansi.Strip(strings.Join(lines, "\n")))
	}
}

func TestDashboardHoneycombLabelsUseAvailableCellWidth(t *testing.T) {
	state := dashboardGalleryTileState(t, "honeycomb")
	lines := renderHoneycombTile(state, 52, 8, false)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(text, "checkout · synthetic") || strings.Contains(text, "checkout · …") {
		t.Fatalf("honeycomb label did not use its cell width:\n%s", text)
	}
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > 52 {
			t.Errorf("honeycomb line width = %d, max is 52: %q", got, line)
		}
	}
}

func TestDashboardGaugeAndMetersScaleBarsWithoutDecorativeArc(t *testing.T) {
	gauge := dashboardGalleryTileState(t, "gauge")
	gaugeLines := renderMeterTile(gauge, 80, 8, true)
	gaugeText := ansi.Strip(strings.Join(gaugeLines, "\n"))
	if strings.Contains(gaugeText, "◜") {
		t.Fatalf("gauge contains the decorative arc:\n%s", gaugeText)
	}
	for _, want := range []string{"72.0%", "of 100 %", "0.0%", "100.0%"} {
		if !strings.Contains(gaugeText, want) {
			t.Errorf("gauge is missing %q:\n%s", want, gaugeText)
		}
	}
	if got := ansi.StringWidth(gaugeLines[1]); got < 75 || got > 80 {
		t.Errorf("gauge bar width = %d, want 75–80 columns: %q", got, gaugeLines[1])
	}

	for _, slug := range []string{"meter-custom", "meter-field"} {
		state := dashboardGalleryTileState(t, slug)
		lines := renderMeterTile(state, 80, 8, false)
		if got := ansi.StringWidth(lines[1]); got < 75 || got > 80 {
			t.Errorf("%s bar width = %d, want 75–80 columns: %q", slug, got, lines[1])
		}
	}
}

func TestDashboardPieProportionBarUsesEightyColumns(t *testing.T) {
	for _, tc := range []struct {
		slug  string
		donut bool
	}{
		{slug: "pie-absolute"},
		{slug: "donut", donut: true},
	} {
		t.Run(tc.slug, func(t *testing.T) {
			state := dashboardGalleryTileState(t, tc.slug)
			lines := renderPieTile(state, 120, 8, false, tc.donut)
			barIndex := 0
			if tc.donut {
				barIndex = 1
			}
			bar := ansi.Strip(lines[barIndex])
			barWidth := ansi.StringWidth(bar) - 1
			if barWidth != 80 {
				t.Fatalf("pie/donut bar width = %d, want 80: %q", barWidth, bar)
			}
		})
	}
}

func TestDashboardPieSliceWidthsHandleLimitsAndRemainders(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []dashboardPieSlice
		total float64
		width int
		want  []int
	}{
		{name: "empty", width: 8, want: []int{}},
		{name: "zero total", items: []dashboardPieSlice{{value: 1}, {value: 2}}, width: 8, want: []int{0, 0}},
		{name: "zero width", items: []dashboardPieSlice{{value: 1}, {value: 2}}, total: 3, want: []int{0, 0}},
		{
			name:  "positive slices fit exactly",
			items: []dashboardPieSlice{{value: 1}, {value: 1}, {value: 1}},
			total: 3,
			width: 3,
			want:  []int{1, 1, 1},
		},
		{
			name:  "not enough columns",
			items: []dashboardPieSlice{{value: 1}, {value: 1}, {value: 1}},
			total: 3,
			width: 2,
			want:  []int{1, 1, 0},
		},
		{
			name:  "minimum positive slices",
			items: []dashboardPieSlice{{value: 8}, {value: 1}, {value: 1}},
			total: 10,
			width: 3,
			want:  []int{1, 1, 1},
		},
		{
			name:  "largest remainders",
			items: []dashboardPieSlice{{value: 5}, {value: 3}, {value: 2}},
			total: 10,
			width: 8,
			want:  []int{4, 2, 2},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := dashboardPieSliceWidths(tc.items, tc.total, tc.width)
			if len(got) != len(tc.want) {
				t.Fatalf("slice widths = %v, want %v", got, tc.want)
			}
			for i, want := range tc.want {
				if got[i] != want {
					t.Errorf("slice %d width = %d, want %d (all widths %v)", i, got[i], want, got)
				}
			}
		})
	}
}

func TestDashboardTimeseriesHeatmapFillsWidthAndShowsTimeEndpoints(t *testing.T) {
	pinSnapshotClock(t)
	state := dashboardGalleryTileState(t, "heatmap-timeseries")
	lines := renderTimeseriesHeatmap(state, 80, 8, false)
	text := ansi.Strip(strings.Join(lines, "\n"))
	for _, want := range []string{"Dec 13 23:00", "Dec 14 01:00"} {
		if !strings.Contains(text, want) {
			t.Errorf("timeseries heatmap is missing endpoint %q:\n%s", want, text)
		}
	}
	for _, line := range lines {
		if got := ansi.StringWidth(line); got != 80 {
			t.Errorf("timeseries heatmap line width = %d, want 80: %q", got, line)
		}
	}
}

func TestDashboardScatterplotUsesVisibleMarkersAndCompactAxes(t *testing.T) {
	state := dashboardGalleryTileState(t, "scatterplot")
	lines := renderScatterplotTile(state, 80, 8, false)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(text, "•") {
		t.Fatalf("scatterplot has no visible character-grid markers:\n%s", text)
	}
	for _, want := range []string{"avg ms", "spans", "25.9k"} {
		if !strings.Contains(text, want) {
			t.Errorf("scatterplot is missing axis detail %q:\n%s", want, text)
		}
	}
	canvasRows := len(lines) - 2
	middleRow := canvasRows / 2
	middleValue := 2.05 - float64(middleRow)/float64(canvasRows-1)*2.05
	for _, tc := range []struct {
		line  int
		label string
	}{
		{line: 1, label: catalog.FormatDashboardAxisNumber(2.05, nil)},
		{line: 1 + middleRow, label: catalog.FormatDashboardAxisNumber(middleValue, nil)},
		{line: 6, label: catalog.FormatDashboardAxisNumber(0, nil)},
	} {
		if !strings.Contains(ansi.Strip(lines[tc.line]), tc.label) {
			t.Errorf("scatterplot y-axis row %d is missing %q:\n%s", tc.line, tc.label, text)
		}
	}
	if got := ansi.Strip(lines[len(lines)-1]); !strings.Contains(got, "spans 0 → 25.9k") {
		t.Errorf("scatterplot x-axis endpoints were not retained: %q", got)
	}
	for _, line := range lines {
		if got := ansi.StringWidth(line); got > 80 {
			t.Errorf("scatterplot line width = %d, max is 80: %q", got, line)
		}
	}
}

func TestDashboardBandMidpointLabelMatchesRasterRow(t *testing.T) {
	state := &tileRenderState{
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
			"lo":  []any{"0", "0"},
			"avg": []any{"5", "5"},
			"hi":  []any{"10", "10"},
		}},
	}
	lines := renderBandChartTile(state, 80, 7, true)
	const canvasRows = 6
	middleRow := canvasRows / 2
	middleValue := 10 - float64(middleRow)/float64(canvasRows-1)*10
	if got := ansi.Strip(lines[middleRow]); !strings.Contains(got, catalog.FormatDashboardAxisNumber(middleValue, nil)) {
		t.Fatalf("band midpoint row %d does not label its raster value %g: %q", middleRow, middleValue, got)
	}
}

func TestDashboardBandAndScatterAxisLabelsCompactLongUnits(t *testing.T) {
	unit := catalog.DashboardUnitOverride{Suffix: "operations per second"}
	band := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "bandChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				UnitsOverrides: []catalog.DashboardUnitOverride{{Identifier: "avg", Suffix: unit.Suffix}},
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
			"lo":  []any{"10000000", "10000000"},
			"avg": []any{"12345678", "12345678"},
			"hi":  []any{"20000000", "20000000"},
		}},
	}
	bandLines := renderBandChartTile(band, 80, 7, true)
	if got := ansi.Strip(bandLines[0]); !strings.Contains(got, "20Mops") || strings.Contains(got, "…") {
		t.Fatalf("band axis did not compact its long unit and number: %q", got)
	}

	scatter := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping:    &catalog.DashboardDataMapping{X: "x", Y: "y"},
				UnitsOverrides: []catalog.DashboardUnitOverride{{Identifier: "y", Suffix: unit.Suffix}},
			},
		}},
		records: []map[string]any{
			{"x": 0.0, "y": 10_000_000.0},
			{"x": 1.0, "y": 20_000_000.0},
		},
	}
	scatterLines := renderScatterplotTile(scatter, 80, 8, false)
	if got := ansi.Strip(scatterLines[1]); !strings.Contains(got, "20Mops") || strings.Contains(got, "…") {
		t.Fatalf("scatter axis did not compact its long unit and number: %q", got)
	}
}

func TestDashboardAxisTitleFromScatterSettingsIsRetained(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "requests", Y: "duration"},
				Axes: &catalog.DashboardAxes{
					XAxis: &catalog.DashboardAxis{Label: "request count"},
					YAxis: &catalog.DashboardAxis{Label: "latency ms"},
				},
			},
		}},
		records: []map[string]any{
			{"requests": "10", "duration": 1.0},
			{"requests": "20", "duration": 2.0},
		},
	}
	text := ansi.Strip(strings.Join(renderScatterplotTile(state, 60, 8, false), "\n"))
	if !strings.Contains(text, "request count") || !strings.Contains(text, "latency ms") {
		t.Fatalf("scatterplot did not keep configured axis titles:\n%s", text)
	}
}
