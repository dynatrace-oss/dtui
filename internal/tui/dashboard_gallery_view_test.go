package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/exec"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func TestDashboardGalleryFixedHeightZoomFitsViewport(t *testing.T) {
	v := dashboardGalleryView(t)
	fixedHeightSlugs := []string{
		"single-plain", "single-sparkline", "single-trend", "single-threshold",
		"meter-custom", "meter-field", "gauge",
		"line-multi", "line-multi-legend", "area-series", "bar-series", "band-series",
		"bars-vertical-grouped", "bars-vertical-stacked",
		"pie-relative", "pie-absolute", "donut",
		"histogram", "heatmap-records", "heatmap-timeseries", "scatterplot",
	}
	sizes := []struct {
		width  int
		height int
	}{
		{width: 100, height: 30},
		{width: 80, height: 24},
	}
	for _, size := range sizes {
		for _, slug := range fixedHeightSlugs {
			index := dashboardGallerySlugIndex(slug)
			v.focus = index
			v.zoomed = true
			v.zoomScroll = 0
			screen := ansi.Strip(v.View(size.width, size.height))
			lines := strings.Split(screen, "\n")
			if len(lines) > size.height {
				t.Errorf("%s zoom at %dx%d has %d lines", slug, size.width, size.height, len(lines))
			}
			for lineIndex, line := range lines {
				if width := ansi.StringWidth(line); width > size.width {
					t.Errorf("%s zoom at %dx%d line %d has width %d", slug, size.width, size.height, lineIndex+1, width)
				}
			}
		}
	}
}

func TestDashboardScrollableZoomReachesRowsBeyondTwoHundred(t *testing.T) {
	for _, rowCount := range []int{250, 1000} {
		records := make([]map[string]any, rowCount)
		for i := range records {
			records[i] = map[string]any{"row": fmt.Sprintf("row-%04d", i)}
		}
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{ID: "scrollable", Tile: catalog.DashboardTile{
				Type: "data", Title: "Scrollable rows", Visualization: "table",
			}},
			records:   records,
			hasLoaded: true,
		}
		view := &dashboardView{
			tiles: []*tileRenderState{state}, focus: 0, zoomed: true, zoomScroll: 1 << 20,
		}
		screen := ansi.Strip(view.renderZoomedTile(80, 20))
		lastRow := fmt.Sprintf("row-%04d", rowCount-1)
		if !strings.Contains(screen, lastRow) {
			t.Errorf("%d-row table zoom does not reach its final row:\n%s", rowCount, screen)
		}
		if view.zoomScroll <= 200 {
			t.Errorf("%d-row table zoom scroll = %d, want to reach beyond line 200", rowCount, view.zoomScroll)
		}
	}

	records := make([]map[string]any, 250)
	for i := range records {
		records[i] = map[string]any{"row": fmt.Sprintf("row-%04d", i)}
	}
	line := &tileRenderState{
		entry: catalog.DashboardTileEntry{ID: "line-fallback", Tile: catalog.DashboardTile{
			Type: "data", Title: "Line fallback", Visualization: "lineChart",
		}},
		records:   records,
		hasLoaded: true,
	}
	if dashboardZoomUsesFixedHeight(line) {
		t.Fatal("line tile falling back to a table was classified as fixed-height")
	}
	view := &dashboardView{
		tiles: []*tileRenderState{line}, focus: 0, zoomed: true, zoomScroll: 1 << 20,
	}
	screen := ansi.Strip(view.renderZoomedTile(80, 20))
	if !strings.Contains(screen, "row-0249") || view.zoomScroll <= 200 {
		t.Fatalf("line tile table fallback cannot scroll beyond row 200: scroll=%d\n%s",
			view.zoomScroll, screen)
	}

	for _, visualization := range []string{"scatterplot", "histogram"} {
		state := &tileRenderState{
			entry: catalog.DashboardTileEntry{ID: "table-fallback", Tile: catalog.DashboardTile{
				Type: "data", Visualization: visualization,
			}},
			records: records,
		}
		if dashboardZoomUsesFixedHeight(state) {
			t.Errorf("%s tile falling back to a table was classified as fixed-height", visualization)
		}
	}
}

type dashboardCountedTableValue struct {
	value    string
	calls    *int
	rowCalls map[string]int
}

func (value dashboardCountedTableValue) String() string {
	*value.calls++
	if value.rowCalls != nil {
		value.rowCalls[value.value]++
	}
	return value.value
}

func TestDashboardZoomTableFormatsOnlyVisibleRows(t *testing.T) {
	formatted := 0
	formattedRows := make(map[string]int)
	records := make([]map[string]any, 1000)
	for i := range records {
		records[i] = map[string]any{
			"row": dashboardCountedTableValue{
				value:    fmt.Sprintf("row-%04d", i),
				calls:    &formatted,
				rowCalls: formattedRows,
			},
		}
	}
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{ID: "counted-table", Tile: catalog.DashboardTile{
			Type: "data", Title: "Counted rows", Visualization: "table",
		}},
		records:   records,
		hasLoaded: true,
	}
	view := &dashboardView{tiles: []*tileRenderState{state}, focus: 0, zoomed: true, zoomScroll: 500}

	screen := ansi.Strip(view.renderZoomedTile(80, 10))
	if !strings.Contains(screen, "row-0500") {
		t.Fatalf("visible table window did not include the row at scroll offset 500:\n%s", screen)
	}
	if formatted > 40 {
		t.Fatalf("zoom formatted %d row values, want only the visible window plus width sample", formatted)
	}

	formatted = 0
	clear(formattedRows)
	renderDataTileInViewport(state, 80, 10, 500, 6, 0)
	for _, tc := range []struct {
		row  string
		want int
	}{
		{row: "row-0000", want: 1},
		{row: "row-0019", want: 1},
		{row: "row-0498", want: 0},
		{row: "row-0499", want: 1},
		{row: "row-0508", want: 1},
		{row: "row-0509", want: 0},
	} {
		if got := formattedRows[tc.row]; got != tc.want {
			t.Errorf("%s formatting count = %d, want %d", tc.row, got, tc.want)
		}
	}
	if formatted != 30 {
		t.Errorf("bounded viewport formatted %d row values, want 30", formatted)
	}
}

func TestDashboardZoomRenderNeverOffersEnterToZoom(t *testing.T) {
	pinSnapshotClock(t)
	view := dashboardGalleryView(t)
	for _, size := range []struct {
		width  int
		height int
	}{{width: 100, height: 30}, {width: 80, height: 24}, {width: 80, height: 10}, {width: 30, height: 8}} {
		for index, slug := range dashboardGallerySlugs {
			view.focus = index
			view.zoomScroll = 0
			screen := ansi.Strip(view.renderZoomedTile(size.width, size.height))
			if strings.Contains(screen, "enter to zoom") {
				t.Errorf("%s zoom render at %dx%d asks the user to enter zoom:\n%s",
					slug, size.width, size.height, screen)
			}
		}
	}
}

func TestDashboardZoomWarningScrollsAt80x10(t *testing.T) {
	state := dashboardGalleryTileState(t, "line-multi")
	state.queryNotices = scanLimitNotices()
	state.entry.Tile.Description = "Synthetic scan-limit warning viewport"
	state.entry.Tile.SettingDrops = []string{"synthetic.setting"}
	view := dashboardGalleryView(t)
	view.doc.Version = 17
	for key, tile := range view.doc.Tiles {
		tile.SettingDrops = []string{"synthetic.setting"}
		view.doc.Tiles[key] = tile
		break
	}
	view.tiles = []*tileRenderState{state}
	view.focus = 0
	view.zoomed = true

	notice, ok := noticeFor(state.queryNotices)
	if !ok {
		t.Fatal("scan-limit notice was not actionable")
	}
	noticeLines := wrapDashboardNotice("⚠ "+notice.text, 76, theme.Error.Render)
	if len(noticeLines) < 2 {
		t.Fatalf("scan-limit notice did not wrap at 80 columns: %q", notice.text)
	}

	shortBody := ansi.Strip(strings.Join(renderTileBody(state, 76, 2, true), "\n"))
	if strings.Contains(shortBody, "enter to zoom") ||
		!strings.Contains(shortBody, ansi.Strip(noticeLines[len(noticeLines)-1])) {
		t.Fatalf("short zoom body truncated its wrapped warning or added a zoom prompt:\n%s", shortBody)
	}

	before := ansi.Strip(view.View(80, 10))
	t.Logf("80x10 zoom before scrolling:\n%s", before)
	if !strings.Contains(before, "⚠ partial result") {
		t.Fatalf("80x10 zoom omitted its scan-limit warning:\n%s", before)
	}
	if strings.Contains(before, "enter to zoom") {
		t.Fatalf("80x10 zoom emitted a grid-only prompt:\n%s", before)
	}

	view.zoomScroll = 1 << 20
	after := ansi.Strip(view.View(80, 10))
	t.Logf("80x10 zoom after scrolling to the end:\n%s", after)
	lastWarningLine := ansi.Strip(noticeLines[len(noticeLines)-1])
	if !strings.Contains(after, lastWarningLine) {
		t.Fatalf("scrolling to the end did not reach the final warning line %q:\n%s",
			lastWarningLine, after)
	}
	if strings.Contains(after, "enter to zoom") {
		t.Fatalf("80x10 zoom emitted a grid-only prompt after scrolling:\n%s", after)
	}
}

func TestDashboardZoomTitleFitsWideAndNarrowViewports(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type: "data", Title: strings.Repeat("界", 60), Visualization: "table",
		}},
	}
	view := &dashboardView{tiles: []*tileRenderState{state}, focus: 0, zoomed: true}
	for _, size := range []struct {
		width  int
		height int
	}{{width: 80, height: 24}, {width: 30, height: 8}} {
		screen := ansi.Strip(view.renderZoomedTile(size.width, size.height))
		lines := strings.Split(screen, "\n")
		if len(lines) == 0 {
			t.Fatalf("zoom at %dx%d rendered no title", size.width, size.height)
		}
		for i, line := range lines {
			if got := ansi.StringWidth(line); got > size.width {
				t.Errorf("zoom at %dx%d line %d has width %d:\n%s", size.width, size.height, i+1, got, screen)
			}
		}
		if !strings.Contains(lines[0], "…") || !strings.Contains(lines[0], "[table]") {
			t.Errorf("zoom at %dx%d did not title-truncate while retaining its badge:\n%s",
				size.width, size.height, screen)
		}
	}
}

func TestDashboardZoomQueryNoticeWrapsAndKeepsMitigation(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type: "data", Visualization: "table",
		}},
		records:   []map[string]any{{"value": "1"}},
		hasLoaded: true,
		queryNotices: []exec.QueryNotification{{
			Severity:         "WARNING",
			NotificationType: "SCAN_LIMIT_GBYTES",
		}},
	}
	lines := renderTileBody(state, 76, 8, true)
	if len(lines) < 3 ||
		!strings.Contains(ansi.Strip(lines[0]), "⚠ partial result") {
		t.Fatalf("zoom query notice did not wrap to preserve its mitigation:\n%s",
			ansi.Strip(strings.Join(lines, "\n")))
	}
	notice := strings.Join(strings.Fields(ansi.Strip(strings.Join(lines[:2], " "))), " ")
	if !strings.Contains(notice, "narrow the timeframe (t) to scan less") {
		t.Fatalf("wrapped query notice lost its mitigation: %q", notice)
	}
}

func TestDashboardGalleryZoomShowsChartAxesAndLegend(t *testing.T) {
	pinSnapshotClock(t)
	v := dashboardGalleryView(t)
	timeseriesSlugs := []string{
		"line-multi", "line-multi-legend", "area-series", "bar-series", "band-series", "heatmap-timeseries",
	}
	for _, size := range []struct {
		width  int
		height int
	}{{width: 100, height: 30}, {width: 80, height: 24}} {
		for _, slug := range timeseriesSlugs {
			index := dashboardGallerySlugIndex(slug)
			v.focus = index
			v.zoomed = true
			v.zoomScroll = 0
			screen := ansi.Strip(v.View(size.width, size.height))
			if !strings.Contains(screen, "Dec 13 23:00") {
				t.Errorf("%s zoom at %dx%d is missing its time axis", slug, size.width, size.height)
			}
		}

		index := dashboardGallerySlugIndex("line-multi-legend")
		v.focus = index
		v.zoomed = true
		v.zoomScroll = 0
		screen := ansi.Strip(v.View(size.width, size.height))
		series := extractTimeseries(v.tiles[index].records, v.tiles[index].entry.Tile.VisualizationSettings)
		if len(series) == 0 {
			t.Fatal("line-multi-legend has no timeseries")
		}
		if last := series[len(series)-1].name; !strings.Contains(screen, catalog.SafeText(last)) {
			t.Errorf("line-multi-legend zoom at %dx%d is missing last legend entry %q", size.width, size.height, last)
		}

		index = dashboardGallerySlugIndex("scatterplot")
		v.focus = index
		v.zoomed = true
		v.zoomScroll = 0
		screen = ansi.Strip(v.View(size.width, size.height))
		st := v.tiles[index]
		xLabel := st.entry.Tile.VisualizationSettings.DataMapping.X
		if axes := st.entry.Tile.VisualizationSettings.Axes; axes != nil &&
			axes.XAxis != nil && axes.XAxis.Label != "" {
			xLabel = axes.XAxis.Label
		}
		if !strings.Contains(screen, xLabel) {
			t.Errorf("scatterplot zoom at %dx%d is missing x-axis label %q", size.width, size.height, xLabel)
		}
	}
}

func dashboardGallerySlugIndex(slug string) int {
	for i, candidate := range dashboardGallerySlugs {
		if candidate == slug {
			return i
		}
	}
	return -1
}

func TestDashboardColorRuleColorSpecsAndCSSFallback(t *testing.T) {
	doc, err := catalog.ParseDashboardDoc([]byte(`{
		"tiles": {"1": {"visualizationSettings": {"coloring": {"colorRules": [
			{"field":"status","comparator":"=","value":"ready","customColor":"#00ff00"},
			{"field":"status","comparator":"=","value":"ready","customColor":{"Default":"var(--dt-color-red-default, #00ff00)"}},
			{"field":"status","comparator":"=","value":"ready","color":{"Default":"var(--dt-color-blue-default, #ff0000)"}},
			{"field":"status","comparator":"=","value":"ready","color":{"z":"#ff0000","a":"#00ff00"}},
			{"field":"status","comparator":"=","value":"ready","color":"#00ff00"}
		]}}}}
	}`))
	if err != nil {
		t.Fatalf("ParseDashboardDoc: %v", err)
	}
	rules := doc.Tiles["1"].VisualizationSettings.Coloring.ColorRules
	for _, tc := range []struct {
		name string
		rule int
		want string
	}{
		{name: "string custom color", rule: 0, want: "ok"},
		{name: "object custom color uses fallback", rule: 1, want: "ok"},
		{name: "object color uses fallback", rule: 2, want: "crit"},
		{name: "object color sorts keys", rule: 3, want: "ok"},
		{name: "string color", rule: 4, want: "ok"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class, matched := evalDashboardColoring(
				&catalog.DashboardColoring{ColorRules: []catalog.DashboardColorRule{rules[tc.rule]}},
				"status",
				"ready",
			)
			if !matched || class != tc.want {
				t.Errorf("color rule %d = (%q, %t), want (%q, true)", tc.rule, class, matched, tc.want)
			}
		})
	}
	for _, tc := range []struct {
		color string
		want  string
	}{
		{color: "var(--dt-color-red-default, #00ff00)", want: "ok"},
		{color: "var(--dt-color-blue-default, #ff0000)", want: "crit"},
	} {
		if got := dashboardColorClass(tc.color); got != tc.want {
			t.Errorf("dashboardColorClass(%q) = %q, want %q", tc.color, got, tc.want)
		}
	}
}

func TestDashboardSingleValueColorRulesAndViewNavigation(t *testing.T) {
	coloring := &catalog.DashboardColoring{ColorRules: []catalog.DashboardColorRule{
		{Field: "errors", Comparator: "≥", Value: 0, Color: catalog.DashboardColorSpec{"Default": "#00ff00"}},
		{Field: "errors", Comparator: "≥", Value: 50, Color: catalog.DashboardColorSpec{"Default": "#ff0000"}},
	}}
	class, ok := evalDashboardColoring(coloring, "errors", "104")
	if !ok || class != dashboardColorClass("#ff0000") {
		t.Fatalf("last matching color rule = %q, want %q", class, dashboardColorClass("#ff0000"))
	}
	if first := dashboardColorClass("#00ff00"); first == class {
		t.Fatalf("test colors map to the same theme class %q", class)
	}
	cfg := &catalog.DashboardSingleValueCfg{RecordField: "errors", ColorThresholdTarget: "background"}
	expectedStyle := theme.Badge.Foreground(theme.Ink).Background(theme.Red).Render("104")
	st := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type:          "data",
			Visualization: "singleValue",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{Value: "errors"},
				SingleValue: cfg,
				Coloring:    coloring,
			},
		}},
		records:   []map[string]any{{"errors": "104"}},
		hasLoaded: true,
	}
	rendered := strings.Join(renderTileBody(st, 40, 6, true), "\n")
	if !strings.Contains(rendered, expectedStyle) {
		t.Errorf("single value did not apply the expected colored background block: %q", rendered)
	}
	thresholdTile := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Type:          "data",
			Visualization: "singleValue",
			VisualizationSettings: catalog.DashboardVizSettings{
				SingleValue: &catalog.DashboardSingleValueCfg{
					RecordField: "errors", ColorThresholdTarget: "background",
				},
				Thresholds: []catalog.DashboardThreshold{{
					Field: "errors",
					Rules: []catalog.DashboardThresholdRule{{
						Comparator: ">=", Value: 50, Color: catalog.DashboardColorSpec{"Default": "red"},
					}},
				}},
			},
		}},
		records:   []map[string]any{{"errors": "104"}},
		hasLoaded: true,
	}
	thresholdClass, thresholdMatched := evalFieldThreshold(
		"errors",
		thresholdTile.records[0]["errors"],
		thresholdTile.entry.Tile.VisualizationSettings.Thresholds,
	)
	if !thresholdMatched || thresholdClass != "err" {
		t.Fatalf("single-value threshold result = %q, matched %t; want err", thresholdClass, thresholdMatched)
	}
	thresholdExpected := theme.Badge.Foreground(theme.Ink).Background(theme.Red).Render("104")
	thresholdRendered := strings.Join(renderTileBody(thresholdTile, 40, 6, true), "\n")
	if !strings.Contains(thresholdRendered, thresholdExpected) {
		t.Errorf("single value did not apply threshold styling %q: %q", thresholdExpected, thresholdRendered)
	}

	trend := dashboardGalleryTileState(t, "single-trend")
	trendText := ansi.Strip(strings.Join(renderTileBody(trend, 60, 8, true), "\n"))
	if !strings.Contains(trendText, "▲") || !strings.Contains(trendText, "%") {
		t.Errorf("single-value trend arrow missing for numeric-array field:\n%s", trendText)
	}

	v := dashboardGalleryView(t)
	markdownIndex := mustTileIndex(t, v.doc, "1")
	gridCard := ansi.Strip(v.renderTileCard(markdownIndex, 80, false))
	v.focus, v.zoomed = markdownIndex, true
	zoom := ansi.Strip(v.renderZoomedTile(80, 20))
	if !strings.Contains(gridCard, "Markdown") || !strings.Contains(zoom, "Markdown") {
		t.Errorf("Markdown fallback title differs between grid and zoom:\ngrid=%s\nzoom=%s", gridCard, zoom)
	}
	hintCount := 0
	for _, hint := range v.Hints() {
		if hint.Key == "r" {
			hintCount++
		}
	}
	if hintCount > 0 {
		t.Errorf("dashboard contributes duplicate refresh hint: %+v", v.Hints())
	}

	segmentApp := dashboardGalleryApp(t)
	raw, err := os.ReadFile("testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	settings, ok := doc["settings"].(map[string]any)
	if !ok {
		t.Fatal("gallery settings missing")
	}
	settings["defaultSegments"] = map[string]any{"enabled": false, "value": []any{}}
	raw, err = json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	segmentApp.ds.sources["dashboard-doc"] = func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
		return []map[string]any{{"id": id, "name": "Synthetic gallery", "content": string(raw)}}, nil
	}
	segmentApp.ds.segments = []exec.FilterSegmentRef{{ID: "synthetic-global"}}
	segmentView := openGalleryInApp(t, segmentApp)
	globalSegmentTile := mustTileIndex(t, segmentView.doc, "2")
	card := ansi.Strip(segmentView.renderTileCard(globalSegmentTile, 80, false))
	if strings.Contains(card, tileVizBadge(segmentView.tiles[globalSegmentTile].entry.Tile)+" S") {
		t.Errorf("global-only segments should not add a tile S badge: %s", card)
	}
	tileSegment := mustTileIndex(t, segmentView.doc, "43")
	card = ansi.Strip(segmentView.renderTileCard(tileSegment, 80, false))
	if !strings.Contains(card, tileVizBadge(segmentView.tiles[tileSegment].entry.Tile)+" S") {
		t.Errorf("tile-selected segments should add the tile S badge: %s", card)
	}
	segmentApp.Update(tea.WindowSizeMsg{Width: 160, Height: 50})
	footer := ansi.Strip(segmentApp.renderFooter())
	if count := strings.Count(footer, "r refresh"); count != 1 {
		t.Errorf("footer refresh hint count = %d, want one: %s", count, footer)
	}

	v.zoomed = false
	v.focus = 0
	before := ansi.Strip(v.View(160, 50))
	beforeFocus := v.focus
	v.handleKey(tea.KeyMsg{Type: tea.KeyCtrlD})
	after := ansi.Strip(v.View(160, 50))
	if v.focus == beforeFocus || before == after {
		t.Errorf("ctrl+d did not move the grid page: focus %d → %d", beforeFocus, v.focus)
	}
	pagedFocus := v.focus
	v.handleKey(tea.KeyMsg{Type: tea.KeyCtrlU})
	_ = v.View(160, 50)
	if v.focus == pagedFocus {
		t.Errorf("ctrl+u did not move the grid page back from tile %d", pagedFocus)
	}
	beforeFocus = v.focus
	v.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pgdn")})
	if v.focus == beforeFocus {
		t.Errorf("pgdn did not move the grid page from tile %d", beforeFocus)
	}
	pagedFocus = v.focus
	v.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("pgup")})
	if v.focus == pagedFocus {
		t.Errorf("pgup did not move the grid page back from tile %d", pagedFocus)
	}
}

func TestDashboardUnsupportedDocumentVersionShowsNotice(t *testing.T) {
	v := dashboardGalleryView(t)
	v.doc.Version = 22
	supportedView := ansi.Strip(v.View(100, 30))
	if strings.Contains(supportedView, "outside the supported versions") {
		t.Fatalf("supported dashboard version shows an unsupported-version notice:\n%s", supportedView)
	}
	v.doc.Version = 17
	belowRangeView := ansi.Strip(v.View(100, 30))
	wantBelowRange := "⚠ Dashboard document version 17 is outside the supported versions 19–22; parsed best-effort"
	if !strings.Contains(belowRangeView, wantBelowRange) {
		t.Fatalf("below-range dashboard version notice = %q, want %q", belowRangeView, wantBelowRange)
	}
	v.doc.Version = 23
	view := ansi.Strip(v.View(100, 30))
	wantAboveRange := "⚠ Dashboard document version 23 is outside the supported versions 19–22; parsed best-effort"
	if !strings.Contains(view, wantAboveRange) {
		t.Fatalf("unsupported dashboard version has no visible notice:\n%s", view)
	}
}

func TestDashboardQueryNoticesRenderOnlyWhenActionable(t *testing.T) {
	makeTile := func(notices []exec.QueryNotification) *tileRenderState {
		return &tileRenderState{
			entry: catalog.DashboardTileEntry{
				ID: "synthetic-query-notice",
				Tile: catalog.DashboardTile{
					Type: "data", Title: "Synthetic rows", Visualization: "table",
				},
			},
			records:      []map[string]any{{"synthetic_status": "synthetic-ready"}},
			queryNotices: notices,
			hasLoaded:    true,
			notices:      len(notices),
		}
	}

	infoTile := makeTile([]exec.QueryNotification{{
		Severity: "INFO", NotificationType: "SCAN_LIMIT_GBYTES",
	}})
	infoCard := ansi.Strip((&dashboardView{tiles: []*tileRenderState{infoTile}}).renderTileCard(0, 80, false))
	if strings.Contains(infoCard, "⚠") {
		t.Fatalf("INFO-only query notice raised a card warning: %s", infoCard)
	}

	warningTile := makeTile(scanLimitNotices())
	v := &dashboardView{tiles: []*tileRenderState{warningTile}, focus: 0, zoomed: true}
	warningCard := ansi.Strip(v.renderTileCard(0, 80, false))
	if !strings.Contains(warningCard, "⚠") {
		t.Fatalf("actionable query notice missing from card: %s", warningCard)
	}
	zoom := ansi.Strip(v.renderZoomedTile(100, 30))
	actionableNotice, ok := noticeFor(warningTile.queryNotices)
	if !ok {
		t.Fatal("scan-limit notice was not actionable")
	}
	noticeAt := strings.Index(zoom, "⚠ "+actionableNotice.text)
	rowAt := strings.Index(zoom, "synthetic-ready")
	if noticeAt < 0 || rowAt < 0 || noticeAt > rowAt {
		t.Fatalf("zoomed notice should precede its data row:\n%s", zoom)
	}
}

func TestDashboardTileMetadataAndClipping(t *testing.T) {
	v := dashboardGalleryView(t)
	timeCard := ansi.Strip(v.renderTileCard(mustTileIndex(t, v.doc, "42"), 80, false))
	if !strings.Contains(timeCard, "⏱-2h") {
		t.Errorf("tile timeframe badge missing: %s", timeCard)
	}
	segmentCard := ansi.Strip(v.renderTileCard(mustTileIndex(t, v.doc, "43"), 80, false))
	if !strings.Contains(segmentCard, " S") {
		t.Errorf("tile segment badge missing: %s", segmentCard)
	}
	v.focus = mustTileIndex(t, v.doc, "1")
	v.zoomed = true
	zoom := ansi.Strip(v.View(100, 30))
	if !strings.Contains(zoom, "Synthetic markdown sample") {
		t.Errorf("zoomed tile description missing: %s", zoom)
	}

	long := strings.Repeat("wide-synthetic-value-", 12)
	st := &tileRenderState{
		entry:     catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Type: "data", Visualization: "raw"}},
		records:   []map[string]any{{"value": long}},
		hasLoaded: true,
	}
	for _, line := range renderTileBody(st, 18, 6, true) {
		if width := ansi.StringWidth(ansi.Strip(line)); width > 18 {
			t.Errorf("rendered line width = %d, want <=18: %q", width, line)
		}
	}
}

func TestDashboardEmptyPartialResultsShowNotice(t *testing.T) {
	cases := []struct {
		name    string
		notices []exec.QueryNotification
		want    string
	}{
		{name: "scan limit", notices: scanLimitNotices(), want: "partial result"},
		{
			name: "timeout",
			notices: []exec.QueryNotification{{
				Severity:         "WARNING",
				NotificationType: "FETCH_TIMEOUT",
			}},
			want: "fetch timed out",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := &tileRenderState{
				entry:        catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Type: "data", Visualization: "table"}},
				hasLoaded:    true,
				queryNotices: tc.notices,
			}
			body := ansi.Strip(strings.Join(renderTileBody(st, 80, 8, false), "\n"))
			if !strings.Contains(body, tc.want) || strings.Contains(body, "no data in timeframe") {
				t.Errorf("empty partial result body = %q, want notice %q", body, tc.want)
			}
		})
	}
}

func TestDashboardZoomScrollReachesLastTableRowAndMarkdownParagraph(t *testing.T) {
	records := make([]map[string]any, 40)
	for i := range records {
		records[i] = map[string]any{"row": fmt.Sprintf("synthetic-row-%02d", i)}
	}
	table := &tileRenderState{
		entry: catalog.DashboardTileEntry{
			ID:   "synthetic-table",
			Tile: catalog.DashboardTile{Type: "data", Title: "Table", Visualization: "table"},
		},
		records:   records,
		hasLoaded: true,
	}
	v := &dashboardView{tiles: []*tileRenderState{table}, focus: 0, zoomed: true, height: 8}
	for range 40 {
		v.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})
		v.renderZoomedTile(60, 8)
	}
	tableEnd := ansi.Strip(v.renderZoomedTile(60, 8))
	if !strings.Contains(tableEnd, "synthetic-row-39") {
		t.Errorf("zoomed table end missing final row:\n%s", tableEnd)
	}

	paragraphs := make([]string, 40)
	for i := range paragraphs {
		paragraphs[i] = fmt.Sprintf("synthetic paragraph %02d", i)
	}
	markdown := &tileRenderState{
		entry: catalog.DashboardTileEntry{
			ID: "synthetic-markdown",
			Tile: catalog.DashboardTile{
				Type: "markdown", Title: "Markdown", Content: strings.Join(paragraphs, "\n\n"),
			},
		},
	}
	v.tiles[0] = markdown
	v.hasMarkdownTiles = true
	v.zoomScroll = 0
	v.documentGeneration = 1
	v.markdownStyle = glamourMarkdownStyle()
	markdown.markdownStyle = v.markdownStyle
	_ = v.renderZoomedTile(60, 8)
	driveCmd(v, v.drainMarkdownJobs())
	for range 40 {
		v.handleKey(tea.KeyMsg{Type: tea.KeyPgDown})
		v.renderZoomedTile(60, 8)
	}
	markdownEnd := ansi.Strip(v.renderZoomedTile(60, 8))
	if !strings.Contains(markdownEnd, "synthetic paragraph 39") {
		t.Errorf("zoomed markdown end missing final paragraph:\n%s", markdownEnd)
	}
}

func TestDashboardVariableBadgeAndFallbackIDTextIsSafe(t *testing.T) {
	v := dashboardGalleryView(t)
	if len(v.vars) == 0 {
		t.Fatal("gallery fixture has no variables")
	}
	hostile := "\x1b]52;c;synthetic\x07"
	v.vars[0].def.Key = "key" + hostile
	v.vars[0].selected = []string{"value" + hostile}
	if got := v.renderVarsBar(120); strings.Contains(got, hostile) {
		t.Errorf("variable bar contains unsafe text: %q", got)
	}
	v.tf.Label = "timeframe" + hostile
	if got := v.renderHeader(120); strings.Contains(got, hostile) {
		t.Errorf("timeframe badge contains unsafe text: %q", got)
	}

	entry := catalog.DashboardTileEntry{
		ID:   hostile,
		Tile: catalog.DashboardTile{Type: "unsupported" + hostile},
	}
	if got := dashboardTileTitle(entry); strings.Contains(got, hostile) {
		t.Errorf("fallback title contains unsafe text: %q", got)
	}
	v.tiles = []*tileRenderState{{entry: entry}}
	v.focus = 0
	if card := v.renderTileCard(0, 60, false); strings.Contains(card, hostile) {
		t.Errorf("tile card badge contains unsafe text: %q", card)
	}
}

func TestDashboardVisibleTilesReuseRenderedRangeCache(t *testing.T) {
	v := dashboardGalleryView(t)
	v.View(80, 24)
	if len(v.tileRanges) == 0 {
		t.Fatal("dashboard view did not cache tile ranges")
	}
	sentinel := dashboardLineRange{start: 100_000, end: 100_000}
	v.tileRanges[0] = sentinel
	v.visibleTileIndices()
	if v.tileRanges[0] != sentinel {
		t.Fatalf("visible tile calculation re-rendered the grid: range = %+v, want cached %+v", v.tileRanges[0], sentinel)
	}

	generation := v.tileSetGeneration
	v.buildTiles()
	if v.tileSetGeneration != generation+1 {
		t.Fatalf("tile-set generation = %d, want %d after rebuilding", v.tileSetGeneration, generation+1)
	}
	v.visibleTileIndices()
	if len(v.tileRanges) != len(v.tiles) || v.tileRanges[0] == sentinel {
		t.Fatalf("tile-set change did not rebuild range cache: ranges = %+v", v.tileRanges)
	}
}

func TestDashboardVisibleLookaheadUsesRenderedSchemaNoticeHeight(t *testing.T) {
	v := dashboardGalleryView(t)
	v.doc.Version = 18
	v.View(80, 24)
	if len(v.tileRanges) == 0 {
		t.Fatal("dashboard view did not cache tile ranges")
	}
	headerLines := lipgloss.Height(v.renderHeader(80)) +
		lipgloss.Height(v.renderSchemaNotice(80)) +
		lipgloss.Height(v.renderVarsBar(80))
	bodyHeight := max(2, 24-headerLines)
	last := len(v.tileRanges) - 1
	sentinel := dashboardLineRange{
		start: 2 * bodyHeight,
		end:   2 * bodyHeight,
	}
	v.tileRanges[last] = sentinel
	for _, idx := range v.visibleTileIndices() {
		if idx == last {
			t.Fatalf("lookahead included tile at line %d beyond rendered viewport header height %d", 2*bodyHeight, headerLines)
		}
	}
	if v.tileRanges[last] != sentinel {
		t.Fatalf("visible tile calculation re-rendered schema-notice ranges: %+v", v.tileRanges[last])
	}
}

func TestDashboardVariableBarCollapsesWhitespace(t *testing.T) {
	v := dashboardGalleryView(t)
	if len(v.vars) == 0 {
		t.Fatal("gallery fixture has no variables")
	}
	v.vars[0].def.Key = "multi\n line"
	v.vars[0].selected = []string{"first\n\t second"}
	bar := ansi.Strip(v.renderVarsBar(120))
	if strings.Contains(bar, "\n") || !strings.Contains(bar, "$multi line=first second") {
		t.Fatalf("variable bar did not collapse key/value whitespace: %q", bar)
	}
}

func TestDashboardTileTimeframeGridBadgeIsCompact(t *testing.T) {
	now := catalog.Now()
	relativeSpec := &catalog.DashboardTileTimeframe{From: "-1d@d", To: "@d", Enabled: true}
	relative, ok := catalog.ParseDashboardTimeframe(relativeSpec.From, relativeSpec.To, now)
	if !ok {
		t.Fatal("failed to parse synthetic snapped timeframe")
	}
	if got := dashboardCompactTimeframeBadge(relativeSpec, relative); got != "-1d@d" {
		t.Errorf("relative grid timeframe badge = %q, want raw expression", got)
	}

	absoluteSpec := &catalog.DashboardTileTimeframe{
		From:    "2026-12-13T00:00:00Z",
		To:      "2026-12-14T00:00:00Z",
		Enabled: true,
	}
	absolute, ok := catalog.ParseDashboardTimeframe(absoluteSpec.From, absoluteSpec.To, now)
	if !ok {
		t.Fatal("failed to parse synthetic absolute timeframe")
	}
	if got := dashboardCompactTimeframeBadge(absoluteSpec, absolute); got != "24h" {
		t.Errorf("absolute grid timeframe badge = %q, want 24h", got)
	}

	v := dashboardGalleryView(t)
	index := mustTileIndex(t, v.doc, "42")
	st := v.tiles[index]
	st.entry.Tile.Timeframe = absoluteSpec
	st.timeframeLabel = absolute.Label
	st.timeframeBadge = dashboardCompactTimeframeBadge(absoluteSpec, absolute)
	grid := ansi.Strip(v.renderTileCard(index, 80, false))
	if !strings.Contains(grid, "⏱24h") || strings.Contains(grid, absolute.Label) {
		t.Errorf("grid card did not use a compact timeframe badge:\n%s", grid)
	}
	v.focus = index
	zoom := ansi.Strip(v.renderZoomedTile(100, 20))
	if !strings.Contains(zoom, absolute.Label) {
		t.Errorf("zoom header lost the full timeframe label %q:\n%s", absolute.Label, zoom)
	}
}
