package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardCategoryLabelsReserveBarsAndFitZoom(t *testing.T) {
	for _, slug := range []string{"top-list", "treemap", "map-choropleth", "bars-horizontal-grouped"} {
		t.Run(slug, func(t *testing.T) {
			st := dashboardGalleryTileState(t, slug)
			lines := renderTileBody(st, 100, 30, true)
			hasBar := false
			for _, line := range lines {
				if ansi.StringWidth(line) > 100 {
					t.Errorf("zoom line width = %d: %q", ansi.StringWidth(line), line)
				}
				stripped := ansi.Strip(line)
				hasBar = hasBar || strings.ContainsAny(stripped, "█▓▒░")
			}
			if !hasBar {
				t.Errorf("zoom renderer has no visible bar: %s", ansi.Strip(strings.Join(lines, "\n")))
			}
		})
	}
	if got := dashboardLabelWidth([]string{strings.Repeat("x", 100)}, 100); got > 40 {
		t.Errorf("category label width = %d, want at most 40%%", got)
	}
}

func TestDashboardCategoryScalesAcrossUnsortedGrailRows(t *testing.T) {
	records := []map[string]any{
		{"country": "DE", "users": "120"},
		{"country": "IL", "users": "55"},
		{"country": "JP", "users": "90"},
		{"country": "US", "users": "340"},
	}
	tinyRecords := append(append([]map[string]any(nil), records...), map[string]any{"country": "CA", "users": "1"})
	barState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "categoricalBarChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						CategoryAxis: []string{"country"},
						ValueAxis:    []string{"users"},
					},
				},
			},
		}},
		records: records,
	}
	limitedBars := renderCategoricalBarTile(barState, 80, 3, true)
	deLine := ""
	for _, line := range limitedBars {
		if strings.Contains(ansi.Strip(line), "DE") {
			deLine = ansi.Strip(line)
			break
		}
	}
	if deLine == "" {
		t.Fatalf("missing visible category row:\n%s", ansi.Strip(strings.Join(limitedBars, "\n")))
	}
	labelW := dashboardLabelWidth([]string{"DE", "IL"}, 80)
	valueW := dashboardValueWidth([]string{
		catalog.FormatDashboardNumber(120, nil),
		catalog.FormatDashboardNumber(55, nil),
	}, 80)
	barW := max(1, 80-labelW-valueW-3)
	if got := strings.Count(deLine, "█"); got == 0 || got >= barW/2 {
		t.Errorf("category bar used a visible-row maximum: %d filled cells of %d", got, barW)
	}

	alignedState := &tileRenderState{
		entry: barState.entry,
		records: []map[string]any{
			{"loglevel": "INFO", "count": "61060"},
			{"loglevel": "WARN", "count": "32265"},
			{"loglevel": "ERROR", "count": "104"},
		},
	}
	alignedState.entry.Tile.VisualizationSettings.ChartSettings.CategoricalBarChartSettings = &catalog.DashboardCategoricalChartCfg{
		CategoryAxis: []string{"loglevel"},
		ValueAxis:    []string{"count"},
	}
	barLines := renderCategoricalBarTile(alignedState, 80, 8, true)
	valueStarts := make([]int, 0, 3)
	var errorLine string
	expectedValues := map[string]float64{"INFO": 61060, "WARN": 32265, "ERROR": 104}
	for _, line := range barLines {
		plain := ansi.Strip(line)
		for label, value := range expectedValues {
			if !strings.Contains(plain, label) {
				continue
			}
			valueText := catalog.FormatDashboardNumber(value, nil)
			valuePos := strings.Index(plain, valueText)
			if valuePos < 0 {
				valueStarts = append(valueStarts, -1)
			} else {
				valueStarts = append(valueStarts, ansi.StringWidth(plain[:valuePos]))
			}
			if label == "ERROR" {
				errorLine = plain
			}
			break
		}
	}
	if len(valueStarts) != 3 || valueStarts[0] < 0 || valueStarts[0] != valueStarts[1] || valueStarts[1] != valueStarts[2] {
		t.Errorf("category values are not column-aligned: %v\n%s", valueStarts, ansi.Strip(strings.Join(barLines, "\n")))
	}
	if errorLine == "" {
		t.Fatalf("missing small positive category:\n%s", ansi.Strip(strings.Join(barLines, "\n")))
	}
	errorBarStart := strings.Index(errorLine, "ERROR") + len("ERROR") + 1
	errorCells := []rune(errorLine)
	if errorBarStart >= len(errorCells) || errorCells[errorBarStart] != '█' {
		t.Errorf("positive small category has no filled bar cell:\n%s", errorLine)
	}
	columnState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "categoricalBarChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						CategoryAxis: []string{"country"},
						ValueAxis:    []string{"users"},
						Layout:       "vertical",
					},
				},
			},
		}},
		records: []map[string]any{
			{"country": "IL", "users": "1"},
			{"country": "US", "users": "61060"},
		},
	}
	columnLines := renderCategoricalBarTile(columnState, 40, 8, true)
	if len(columnLines) < 7 || !strings.Contains(ansi.Strip(columnLines[5]), "█") {
		t.Errorf("positive vertical category value has no filled cell:\n%s", ansi.Strip(strings.Join(columnLines, "\n")))
	}
	columnState.records = records
	limitedColumns := renderCategoricalBarTile(columnState, 8, 8, true)
	if len(limitedColumns) < 6 || strings.Contains(ansi.Strip(limitedColumns[0]), "█") {
		t.Errorf("vertical category bars should scale against rows beyond the visible columns:\n%s",
			ansi.Strip(strings.Join(limitedColumns, "\n")))
	}

	topState := &tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "topList"}},
		records: tinyRecords,
	}
	topLines := renderTopListTile(topState, 100, 10, true)
	var usTopLine, deTopLine, caTopLine string
	for _, line := range topLines {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "US") {
			usTopLine = plain
		}
		if strings.Contains(plain, "DE") {
			deTopLine = plain
		}
		if strings.Contains(plain, "CA") {
			caTopLine = plain
		}
	}
	if usTopLine == "" || strings.Contains(usTopLine, "░") || strings.Count(usTopLine, "█") == 0 {
		t.Errorf("topList maximum is not scaled against all rows:\n%s", ansi.Strip(strings.Join(topLines, "\n")))
	}
	if strings.Count(deTopLine, "█") >= strings.Count(usTopLine, "█") {
		t.Errorf("topList values do not scale by the global maximum:\n%s", ansi.Strip(strings.Join(topLines, "\n")))
	}
	if strings.Count(caTopLine, "█") == 0 {
		t.Errorf("positive topList value has no filled cell:\n%s", ansi.Strip(strings.Join(topLines, "\n")))
	}

	treeState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "treemap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{Nodes: "country", Value: "users"},
			},
		}},
		records: tinyRecords,
	}
	treeLines := renderTreemapTile(treeState, 80, 10, true)
	treeText := ansi.Strip(strings.Join(treeLines, "\n"))
	if !strings.Contains(treeText, "US") || !strings.Contains(treeText, "56.1%") || strings.Contains(treeText, "56.…") {
		t.Errorf("treemap percentage was truncated or scaled incorrectly:\n%s", treeText)
	}
	var caTreeLine string
	for _, line := range treeLines {
		plain := ansi.Strip(line)
		if strings.Contains(plain, "CA") {
			caTreeLine = plain
		}
	}
	if strings.Count(caTreeLine, "█") == 0 {
		t.Errorf("positive treemap value has no filled cell:\n%s", treeText)
	}
	for _, line := range treeLines {
		if ansi.StringWidth(line) > 80 {
			t.Errorf("treemap row exceeds width: %q", line)
		}
	}

	mapState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "choropleth",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{CountryCode: "country", Dimension: "users"},
			},
		}},
		records: tinyRecords,
	}
	mapLines := renderMapTableTile(mapState, 80, 10, true)
	mapCells := map[string]int{}
	for _, line := range mapLines {
		plain := ansi.Strip(line)
		for _, country := range []string{"CA", "DE", "IL", "JP", "US"} {
			if strings.Contains(plain, country) {
				mapCells[country] = strings.Count(plain, "█")
			}
		}
	}
	if !(mapCells["US"] > mapCells["DE"] && mapCells["DE"] > mapCells["JP"] &&
		mapCells["JP"] > mapCells["IL"] && mapCells["IL"] > mapCells["CA"] && mapCells["CA"] > 0) {
		t.Errorf("choropleth bars were not scaled to the global maximum: %v\n%s", mapCells, ansi.Strip(strings.Join(mapLines, "\n")))
	}

	honeycombState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "honeycomb",
			VisualizationSettings: catalog.DashboardVizSettings{
				Honeycomb: &catalog.DashboardHoneycomb{
					DataMappings:    catalog.DashboardDataMapping{Value: "users"},
					DisplayedFields: []string{"country"},
					ColorPalette:    "red-green",
				},
			},
		}},
		records: tinyRecords,
	}
	honeycombLines := renderHoneycombTile(honeycombState, 68, 1, false)
	honeycombStyled := strings.Join(honeycombLines, "\n")
	if !strings.Contains(honeycombStyled, dashboardClass("warn", "⬢DE 120")) ||
		!strings.Contains(honeycombStyled, dashboardClass("crit", "⬢IL 55")) {
		t.Errorf("honeycomb colors did not use the all-row maximum:\n%s", ansi.Strip(honeycombStyled))
	}
}
