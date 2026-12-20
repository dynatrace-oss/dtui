package tui

import (
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func TestDashboardVariablePickerBoundaryStates(t *testing.T) {
	newView := func(vars ...*dashVarState) *dashboardView {
		byKey := make(map[string]*dashVarState, len(vars))
		for _, vs := range vars {
			byKey[vs.def.Key] = vs
		}
		view := &dashboardView{
			ds:       &dataSource{},
			doc:      &catalog.DashboardDoc{},
			vars:     vars,
			varByKey: byKey,
			varMode:  varPickerSelectOpt,
		}
		t.Cleanup(func() {
			if view.generationCancel != nil {
				view.generationCancel()
			}
			if view.viewCancel != nil {
				view.viewCancel()
			}
		})
		return view
	}

	multiple := true
	emptyMulti := &dashVarState{
		def:      catalog.DashboardVariable{Key: "multi", Type: "csv", Multiple: &multiple},
		resolved: true,
	}
	multiView := newView(emptyMulti)
	multiView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if emptyMulti.allSel || len(emptyMulti.selected) != 0 {
		t.Errorf("empty multi-select became all-selected: %+v", emptyMulti)
	}

	emptySingle := &dashVarState{
		def:      catalog.DashboardVariable{Key: "single", Type: "csv"},
		resolved: true,
	}
	singleView := newView(emptySingle)
	singleView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if len(emptySingle.selected) != 0 {
		t.Errorf("empty single-select acquired a value: %v", emptySingle.selected)
	}

	text := &dashVarState{
		def:      catalog.DashboardVariable{Key: "text", Type: "text"},
		selected: []string{"é"},
		resolved: true,
	}
	textView := newView(text)
	textView.varMode = varPickerEditText
	textView.openVarEditor(text)
	textView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyBackspace})
	if textView.textBuf != "" {
		t.Fatalf("backspace did not remove the final Unicode character: %q", textView.textBuf)
	}
	textView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyBackspace})
	emptyText := &dashVarState{def: catalog.DashboardVariable{Key: "empty", Type: "text"}}
	emptyTextView := newView(emptyText)
	emptyTextView.openVarEditor(emptyText)
	if emptyTextView.textBuf != "" {
		t.Errorf("opening an empty text variable produced %q", emptyTextView.textBuf)
	}

	options := &dashVarState{
		def:      catalog.DashboardVariable{Key: "options", Type: "csv", Multiple: &multiple},
		options:  []string{"alpha", "beta"},
		selected: []string{"alpha"},
		resolved: true,
	}
	optionsView := newView(options)
	optionsView.openVarEditor(options)
	optionsView.optCursor = 1
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	if optionsView.optCursor != 1 {
		t.Errorf("option cursor moved past the last option: %d", optionsView.optCursor)
	}
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if optionsView.optCursor != 0 {
		t.Errorf("option cursor did not move to the first option: %d", optionsView.optCursor)
	}
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	if optionsView.optCursor != 0 {
		t.Errorf("option cursor moved before the first option: %d", optionsView.optCursor)
	}
	optionsView.optCursor = len(options.options)
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if optionsView.optChecked["beta"] || optionsView.optChecked[""] {
		t.Errorf("out-of-range option cursor changed the selection: %v", optionsView.optChecked)
	}
	optionsView.optCursor = 0
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if optionsView.optChecked["alpha"] {
		t.Error("space did not toggle the first selected option off")
	}
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if !optionsView.optChecked["alpha"] {
		t.Error("space did not toggle the first option back on")
	}
	optionsView.optCursor = -1
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeySpace})
	if optionsView.optChecked["alpha"] != true {
		t.Errorf("negative option cursor changed the selection: %v", optionsView.optChecked)
	}
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEsc})
	if optionsView.varMode != varPickerOff {
		t.Errorf("escape from the only variable did not close the picker: %v", optionsView.varMode)
	}
	optionsView.openVarEditor(options)
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	optionsView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !options.allSel || !slices.Equal(options.selected, []string{"alpha", "beta"}) {
		t.Errorf("select all did not retain every option: all=%t selected=%v", options.allSel, options.selected)
	}
	partial := &dashVarState{
		def:      catalog.DashboardVariable{Key: "partial", Type: "csv", Multiple: &multiple},
		options:  []string{"alpha", "beta"},
		selected: []string{"alpha"},
		resolved: true,
	}
	partialView := newView(partial)
	partialView.openVarEditor(partial)
	partialView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if partial.allSel || !slices.Equal(partial.selected, []string{"alpha"}) {
		t.Errorf("partial multi-select state = all:%t selected:%v", partial.allSel, partial.selected)
	}
	singleOption := &dashVarState{
		def:      catalog.DashboardVariable{Key: "one", Type: "csv"},
		options:  []string{"alpha"},
		resolved: true,
	}
	singleOptionView := newView(singleOption)
	singleOptionView.openVarEditor(singleOption)
	singleOptionView.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEnter})
	if !slices.Equal(singleOption.selected, []string{"alpha"}) {
		t.Errorf("single select at cursor zero chose %v, want [alpha]", singleOption.selected)
	}

	hidden := false
	visible := &dashVarState{def: catalog.DashboardVariable{Key: "hidden", Type: "csv", Visible: &hidden}}
	hintsView := newView(visible)
	hintsView.varMode = varPickerOff
	for _, hint := range hintsView.Hints() {
		if hint.Key == "v" {
			t.Fatalf("hidden variable added a variable-picker hint: %+v", hintsView.Hints())
		}
	}
	visible.def.Visible = nil
	found := false
	for _, hint := range hintsView.Hints() {
		found = found || hint.Key == "v"
	}
	if !found {
		t.Errorf("visible editable variable did not add a picker hint: %+v", hintsView.Hints())
	}
	second := &dashVarState{def: catalog.DashboardVariable{Key: "other", Type: "csv"}}
	multiPicker := newView(options, second)
	multiPicker.openVarEditor(options)
	multiPicker.handleVarPickerKey(tea.KeyMsg{Type: tea.KeyEsc})
	if multiPicker.varMode != varPickerSelectVar {
		t.Errorf("escape from one of several variables returned to mode %v", multiPicker.varMode)
	}

	tile := &tileRenderState{}
	focusView := &dashboardView{tiles: []*tileRenderState{tile}, focus: 0}
	if focusView.focusedTile() != tile {
		t.Fatal("focusedTile did not return the focused tile")
	}
	for _, focus := range []int{-1, 1} {
		focusView.focus = focus
		if focusView.focusedTile() != nil {
			t.Errorf("focusedTile(%d) should be nil", focus)
		}
	}
}

func TestDashboardDataMessagesKeepBoundsAndCounters(t *testing.T) {
	newView := func() *dashboardView {
		view := newDashboardView(&dataSource{}, "synthetic", "Original", nil, catalog.DefaultTimeframe)
		view.seq = 1
		t.Cleanup(func() {
			if view.generationCancel != nil {
				view.generationCancel()
			}
			if view.viewCancel != nil {
				view.viewCancel()
			}
		})
		return view
	}

	t.Run("document name", func(t *testing.T) {
		for _, tc := range []struct {
			recordName string
			wantName   string
		}{
			{recordName: "", wantName: "Original"},
			{recordName: "Loaded name", wantName: "Loaded name"},
		} {
			view := newView()
			view.handleData(dataMsg{
				seq:   view.seq,
				owner: dashDocOwner{v: view},
				records: []map[string]any{{
					"name":    tc.recordName,
					"content": `{"version":21,"tiles":{},"layouts":{}}`,
				}},
			})
			if view.name != tc.wantName {
				t.Errorf("record name %q produced dashboard name %q, want %q",
					tc.recordName, view.name, tc.wantName)
			}
		}
	})

	t.Run("variable result cannot decrement an empty counter", func(t *testing.T) {
		view := newView()
		view.doc = &catalog.DashboardDoc{}
		vs := &dashVarState{
			def:                catalog.DashboardVariable{Key: "query", Type: "query"},
			loading:            true,
			loadingFingerprint: "fingerprint",
			loadingDispatchID:  1,
		}
		view.vars = []*dashVarState{vs}
		view.varByKey = map[string]*dashVarState{"query": vs}
		view.handleData(dataMsg{
			seq:   view.seq,
			owner: dashVarOwner{v: view, key: "query", dispatchID: 1},
		})
		if view.inFlight != 0 || vs.loading || !vs.resolved {
			t.Errorf("variable completion left inFlight=%d loading=%t resolved=%t",
				view.inFlight, vs.loading, vs.resolved)
		}
	})

	t.Run("tile result cannot decrement an empty counter", func(t *testing.T) {
		view := newView()
		view.doc = &catalog.DashboardDoc{}
		view.tiles = []*tileRenderState{{
			loading:           true,
			loadingDispatchID: 1,
			entry: catalog.DashboardTileEntry{
				Tile: catalog.DashboardTile{Type: "markdown"},
			},
		}}
		view.tileQueriesPrepared = true
		view.handleData(dataMsg{
			seq:   view.seq,
			owner: dashTileOwner{v: view, idx: 0, dispatchID: 1},
		})
		if view.inFlight != 0 || !view.tiles[0].hasLoaded {
			t.Errorf("tile completion left inFlight=%d loaded=%t",
				view.inFlight, view.tiles[0].hasLoaded)
		}
	})

	t.Run("tile index at length is ignored", func(t *testing.T) {
		view := newView()
		st := &tileRenderState{
			loading: true,
			records: []map[string]any{{"value": "old"}},
		}
		view.tiles = []*tileRenderState{st}
		view.inFlight = 3
		view.handleData(dataMsg{
			seq:   view.seq,
			owner: dashTileOwner{v: view, idx: len(view.tiles)},
			records: []map[string]any{{
				"value": "unexpected",
			}},
		})
		if !st.loading || st.hasLoaded || view.inFlight != 3 ||
			catalog.Str(st.records[0], "value") != "old" {
			t.Errorf("out-of-range tile result changed state: tile=%+v inFlight=%d", st, view.inFlight)
		}
	})
}

func TestDashboardGridPageMovementKeepsTheNearestColumn(t *testing.T) {
	view := &dashboardView{
		height: 10,
		tiles: []*tileRenderState{
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 5}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 12}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 3}}},
			{entry: catalog.DashboardTileEntry{Layout: catalog.DashboardLayout{X: 7}}},
		},
		rowIndices: [][]int{{0, 1}, {2, 3}},
	}
	view.moveGridPage(1)
	if view.focus != 2 {
		t.Fatalf("page-down chose tile %d, want first tile at the tied nearest column", view.focus)
	}
	view.moveGridPage(1)
	if view.focus != 2 {
		t.Errorf("page-down past the final row moved focus to %d", view.focus)
	}
	view.focus = -1
	view.moveGridPage(-1)
	if view.focus != -1 {
		t.Errorf("page movement changed invalid focus to %d", view.focus)
	}
	view.focus = 0
	view.moveGridPage(0)
	if view.focus != 0 {
		t.Errorf("zero-direction page movement changed focus to %d", view.focus)
	}
}

func dashboardMutationGraphBits(lines []string) [][]uint8 {
	graph := make([][]uint8, len(lines))
	for y, line := range lines {
		for _, cell := range ansi.Strip(line) {
			if cell < 0x2800 || cell > 0x28ff {
				continue
			}
			graph[y] = append(graph[y], uint8(cell-0x2800))
		}
	}
	return graph
}

func dashboardMutationPixelSet(graph [][]uint8, x, y int) bool {
	if y < 0 || y >= len(graph)*4 || x < 0 || len(graph) == 0 || x >= len(graph[0])*2 {
		return false
	}
	return graph[y/4][x/2]&brailleDotBit(x%2, y%4) != 0
}

func TestDashboardLineRasterizerCoversBothDirections(t *testing.T) {
	tests := []struct {
		name string
		from [2]int
		to   [2]int
		want [][2]int
	}{
		{
			name: "shallow rising",
			from: [2]int{0, 0},
			to:   [2]int{5, 3},
			want: [][2]int{{0, 0}, {1, 1}, {2, 1}, {3, 2}, {4, 2}, {5, 3}},
		},
		{
			name: "shallow falling",
			from: [2]int{5, 0},
			to:   [2]int{0, 3},
			want: [][2]int{{5, 0}, {4, 1}, {3, 1}, {2, 2}, {1, 2}, {0, 3}},
		},
		{
			name: "vertical",
			from: [2]int{2, 0},
			to:   [2]int{2, 7},
			want: [][2]int{{2, 0}, {2, 1}, {2, 2}, {2, 3}, {2, 4}, {2, 5}, {2, 6}, {2, 7}},
		},
		{
			name: "single point",
			from: [2]int{3, 4},
			to:   [2]int{3, 4},
			want: [][2]int{{3, 4}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pixels := make([][]uint8, 2)
			owners := make([][]int, 2)
			for y := range pixels {
				pixels[y] = make([]uint8, 3)
				owners[y] = make([]int, 3)
			}
			drawDashboardLine(pixels, owners,
				tt.from[0], tt.from[1], tt.to[0], tt.to[1], 7)

			want := make(map[[2]int]bool, len(tt.want))
			for _, point := range tt.want {
				want[point] = true
			}
			for y := 0; y < 8; y++ {
				for x := 0; x < 6; x++ {
					got := dashboardMutationPixelSet(pixels, x, y)
					if got != want[[2]int{x, y}] {
						t.Errorf("pixel (%d,%d) present = %v, want %v", x, y, got, want[[2]int{x, y}])
					}
					if got && owners[y/4][x/2] != 7 {
						t.Errorf("pixel (%d,%d) owner = %d, want 7", x, y, owners[y/4][x/2])
					}
				}
			}
		})
	}
}

func TestDashboardSeriesGraphBreaksNullGapsAndClampsValues(t *testing.T) {
	gapLines := renderDashboardSeriesGraph(
		[]dashSeries{{name: "gapped", values: []float64{0, math.NaN(), 1}}},
		2,
		2,
		0,
		1,
		false,
	)
	gapGraph := dashboardMutationGraphBits(gapLines)
	dots := 0
	for _, row := range gapGraph {
		for _, cell := range row {
			dots += bits.OnesCount8(cell)
		}
	}
	if dots != 2 || !dashboardMutationPixelSet(gapGraph, 0, 7) ||
		!dashboardMutationPixelSet(gapGraph, 3, 0) ||
		dashboardMutationPixelSet(gapGraph, 1, 7) ||
		dashboardMutationPixelSet(gapGraph, 2, 0) {
		t.Errorf("line graph connected points across a null gap or misplaced endpoints: %q", gapLines)
	}

	clampedLines := renderDashboardSeriesGraph(
		[]dashSeries{{name: "outside", values: []float64{-1, 0, 1, 2}}},
		2,
		2,
		0,
		1,
		false,
	)
	clampedGraph := dashboardMutationGraphBits(clampedLines)
	if !dashboardMutationPixelSet(clampedGraph, 0, 7) ||
		!dashboardMutationPixelSet(clampedGraph, 1, 7) ||
		!dashboardMutationPixelSet(clampedGraph, 2, 0) ||
		!dashboardMutationPixelSet(clampedGraph, 3, 0) {
		t.Errorf("line graph did not clamp out-of-range values to the plot bounds: %q", clampedLines)
	}
}

func TestDashboardStackedAreaFillsBothSeriesAndRejectsEmptyCanvas(t *testing.T) {
	series := []dashSeries{
		{name: "base", values: []float64{1, 1}},
		{name: "top", values: []float64{3, 3}},
	}
	lines := renderDashboardStackedAreaGraph(series, 2, 2)
	if len(lines) != 2 {
		t.Fatalf("stacked area rows = %d, want 2: %q", len(lines), lines)
	}
	for row, line := range lines {
		runes := []rune(ansi.Strip(line))
		if len(runes) != 2 {
			t.Fatalf("stacked area row %d has %d cells, want 2: %q", row, len(runes), line)
		}
		for col, cell := range runes {
			if got := uint8(cell - 0x2800); got != 0xff {
				t.Errorf("stacked area cell (%d,%d) bits = %#x, want full stacked coverage", col, row, got)
			}
		}
	}
	topGlyph := string([]rune(ansi.Strip(lines[0]))[0])
	bottomGlyph := string([]rune(ansi.Strip(lines[1]))[0])
	if !strings.Contains(lines[0], theme.SeriesAt(1).Render(topGlyph)) ||
		!strings.Contains(lines[1], theme.SeriesAt(0).Render(bottomGlyph)) {
		t.Errorf("stacked area did not retain the owning series colors: %q", lines)
	}
	for _, tc := range []struct {
		series []dashSeries
		width  int
		height int
	}{
		{series: series, width: 0, height: 2},
		{series: series, width: 2, height: 0},
		{width: 2, height: 2},
	} {
		if got := renderDashboardStackedAreaGraph(tc.series, tc.width, tc.height); got != nil {
			t.Errorf("invalid stacked area canvas (%d×%d) = %q, want nil", tc.width, tc.height, got)
		}
	}
}

func TestDashboardBandChartHandlesReversedBoundsAndOutOfBandAverages(t *testing.T) {
	st := &tileRenderState{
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
			"lo":  []any{"8", "8", "8", "8"},
			"avg": []any{"6", "2", "10", "6"},
			"hi":  []any{"4", "4", "4", "4"},
		}},
	}
	lines := renderBandChartTile(st, 20, 6, true)
	if len(lines) != 6 {
		t.Fatalf("band output lines = %d, want 5 plot rows plus legend: %q", len(lines), lines)
	}
	rows := make([][]rune, 5)
	for row := range rows {
		rows[row] = []rune(ansi.Strip(lines[row]))
	}
	const plotStart = 10
	if rows[2][plotStart] != '█' || rows[2][plotStart+9] != '█' {
		t.Errorf("in-band average marks are missing: %q", lines)
	}
	for _, col := range []int{3, 6} {
		for row := range rows {
			if rows[row][plotStart+col] == '█' {
				t.Errorf("out-of-band average at column %d was drawn on row %d: %q", col, row, lines)
			}
		}
	}
	if !strings.Contains(ansi.Strip(lines[0]), "10") ||
		!strings.Contains(ansi.Strip(lines[4]), "2") {
		t.Errorf("band axis range omitted the average series extrema: %q", lines)
	}
}

func TestDashboardVerticalCategoriesAndPercentageOmissionBoundaries(t *testing.T) {
	vertical := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "categoricalBarChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						CategoryAxis: []string{"service"},
						ValueAxis:    []string{"count"},
						Layout:       "vertical",
					},
				},
			},
		}},
		records: []map[string]any{
			{"service": "small", "count": "1"},
			{"service": "large", "count": "100"},
			{"service": "middle", "count": "50"},
		},
	}
	columns := renderCategoricalBarTile(vertical, 40, 6, true)
	wantFilled := []int{0, 12, 12, 24, 36}
	if len(columns) < len(wantFilled) {
		t.Fatalf("vertical category chart has %d plot rows: %q", len(columns), columns)
	}
	for row, want := range wantFilled {
		if got := strings.Count(ansi.Strip(columns[row]), "█"); got != want {
			t.Errorf("vertical chart row %d has %d filled cells, want %d:\n%s",
				row, got, want, ansi.Strip(strings.Join(columns, "\n")))
		}
	}

	categorical := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "categoricalBarChart"}},
		records: []map[string]any{
			{"service": "alpha", "count": "4"},
			{"service": "zero", "count": "0"},
			{"service": "negative", "count": "-2"},
			{"service": "tail", "count": "1"},
			{"service": "invalid", "count": "not-a-number"},
		},
	}
	lines := renderCategoricalTile(categorical, 60, 3, true, true)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if len(lines) != 3 || !strings.Contains(text, "4 (80%)") ||
		!strings.Contains(text, "0 (0%)") ||
		!strings.Contains(text, "+2 more categories") ||
		strings.Contains(text, "negative") || strings.Contains(text, "tail") ||
		strings.Contains(text, "invalid") {
		t.Errorf("categorical chart percentages or omitted-row count are wrong:\n%s", text)
	}

	nonpositive := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "categoricalBarChart"}},
		records: []map[string]any{
			{"service": "negative", "count": "-2"},
			{"service": "zero", "count": "0"},
		},
	}
	nonpositiveText := ansi.Strip(strings.Join(renderCategoricalTile(nonpositive, 60, 4, true, true), "\n"))
	if strings.Contains(nonpositiveText, "%") {
		t.Errorf("nonpositive categories were given percentages without a positive total:\n%s", nonpositiveText)
	}
}

func TestDashboardHistogramAndHeatmapValueBoundaries(t *testing.T) {
	pinSnapshotClock(t)
	histogram := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "histogram",
			VisualizationSettings: catalog.DashboardVizSettings{
				Histogram: &catalog.DashboardHistogram{DataMappings: []catalog.DashboardHistogramMapping{
					{RangeAxis: "range", ValueAxis: "count"},
				}},
			},
		}},
		records: []map[string]any{
			{"range": map[string]any{"start": "0", "end": "1"}, "count": "0"},
			{"range": map[string]any{"start": "1", "end": "2"}, "count": "50"},
			{"range": map[string]any{"start": "2", "end": "3"}, "count": "0.1"},
			{"range": map[string]any{"start": "3", "end": "4"}, "count": "100"},
			{"range": map[string]any{"start": "4", "end": "5"}, "count": "5"},
		},
	}
	histogramLines := renderHistogramTile(histogram, 30, 6, true)
	if len(histogramLines) != 6 {
		t.Fatalf("histogram lines = %d, want 4 plot rows, labels, and axis: %q",
			len(histogramLines), histogramLines)
	}
	for row, want := range []int{3, 3, 6, 12} {
		if got := strings.Count(ansi.Strip(histogramLines[row]), "█"); got != want {
			t.Errorf("histogram row %d has %d filled cells, want %d:\n%s",
				row, got, want, ansi.Strip(strings.Join(histogramLines, "\n")))
		}
	}
	histogramText := ansi.Strip(strings.Join(histogramLines, "\n"))
	for _, label := range []string{"0–1", "1–2", "2–3", "3–4", "4–5", "count"} {
		if !strings.Contains(histogramText, label) {
			t.Errorf("histogram lost Grail range/value label %q:\n%s", label, histogramText)
		}
	}

	heatmap := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "bucket", Y: "service", Value: "count"},
			},
		}},
		records: []map[string]any{
			{"bucket": "negative", "service": "api", "count": "-5"},
			{"bucket": "zero", "service": "api", "count": "0"},
			{"bucket": "small", "service": "api", "count": "1"},
			{"bucket": "large", "service": "api", "count": "10"},
		},
	}
	heatmapLines := renderHeatmapTile(heatmap, 64, 4, true)
	heatmapRow := ansi.Strip(heatmapLines[1])
	if strings.Count(heatmapRow, "░") != 1 ||
		strings.Count(heatmapRow, "▒") != 1 ||
		strings.Count(heatmapRow, "█") != 1 {
		t.Errorf("heatmap did not distinguish zero, small, and maximum values: %q", heatmapRow)
	}

	exactDay := []string{"2026-12-14T00:00:00Z", "2026-12-15T00:00:00Z", "not-a-time"}
	exactDayLabels := dashboardHeatmapLabels(exactDay)
	if exactDayLabels[0] != "00:00" || exactDayLabels[1] != "00:00" ||
		exactDayLabels[2] != "not-a-time" {
		t.Errorf("exactly one-day heatmap labels = %v", exactDayLabels)
	}
	multiDay := []string{"2026-12-14T00:00:00Z", "2026-12-15T00:00:01Z"}
	multiDayLabels := dashboardHeatmapLabels(multiDay)
	for i, label := range multiDay {
		parsed, err := time.Parse(time.RFC3339Nano, label)
		if err != nil {
			t.Fatal(err)
		}
		if got, want := multiDayLabels[i], parsed.Local().Format("Jan 02 15h"); got != want {
			t.Errorf("multi-day heatmap label %d = %q, want %q", i, got, want)
		}
	}
}

func TestDashboardScatterplotExpandsConstantRangesAndInfersFields(t *testing.T) {
	constant := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "scatterplot",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "x", Y: "y"},
			},
		}},
		records: []map[string]any{{"x": "5", "y": "2"}},
	}
	lines := renderScatterplotTile(constant, 20, 6, true)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if len(lines) != 6 || !strings.Contains(text, "y") ||
		!strings.Contains(text, "3") || !strings.Contains(text, "2") ||
		!strings.Contains(text, "x 5 → 6") {
		t.Fatalf("constant scatter axes were not expanded: %q", lines)
	}
	if strings.Count(text, "•") != 1 {
		t.Errorf("constant point did not render as one visible lower-left marker: %q", lines)
	}

	inferred := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "scatterplot"}},
		records: []map[string]any{{
			"z": "4",
			"b": "3",
			"a": "1",
		}},
	}
	inferredText := ansi.Strip(strings.Join(renderScatterplotTile(inferred, 20, 6, true), "\n"))
	if !strings.Contains(inferredText, "b") || !strings.Contains(inferredText, "a") ||
		!strings.Contains(inferredText, "3") || !strings.Contains(inferredText, "4") {
		t.Errorf("scatterplot did not infer the first sorted numeric fields:\n%s", inferredText)
	}
}

func TestDashboardGridSideBySideThresholdUsesFullCardWidths(t *testing.T) {
	makeTile := func(id, title string) *tileRenderState {
		return &tileRenderState{
			entry: catalog.DashboardTileEntry{
				ID: id,
				Tile: catalog.DashboardTile{
					Type:          "data",
					Title:         title,
					Visualization: "singleValue",
				},
				Layout: catalog.DashboardLayout{W: 12, H: 4},
			},
			records: []map[string]any{{"value": "1"}},
		}
	}
	view := &dashboardView{
		tiles:      []*tileRenderState{makeTile("a", "First"), makeTile("b", "Second")},
		rowIndices: [][]int{{0, 1}},
		focus:      0,
	}
	view.renderGrid(24, 40)
	if view.tileRanges[0].start == view.tileRanges[1].start ||
		view.tileRanges[0].end >= view.tileRanges[1].start {
		t.Fatalf("24-column grid unexpectedly placed two 12-column cards side-by-side: %+v",
			view.tileRanges)
	}

	grid := view.renderGrid(25, 40)
	if view.tileRanges[0].start != view.tileRanges[1].start ||
		view.tileRanges[0].end != view.tileRanges[1].end {
		t.Errorf("25-column grid failed to place cards side-by-side at the 12-column threshold: %+v",
			view.tileRanges)
	}
	for _, line := range strings.Split(grid, "\n") {
		if ansi.StringWidth(line) > 25 {
			t.Errorf("side-by-side grid line exceeds terminal width: %q", line)
		}
	}
}

func TestDashboardPieZeroTotalAndHiddenLegend(t *testing.T) {
	zero := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "pieChart"}},
		records: []map[string]any{
			{"service": "alpha", "count": "0"},
			{"service": "beta", "count": "0"},
		},
	}
	zeroText := ansi.Strip(strings.Join(renderPieTile(zero, 40, 6, true, false), "\n"))
	if !strings.Contains(zeroText, "total 0") ||
		!strings.Contains(zeroText, "all values are 0") ||
		strings.Contains(zeroText, "alpha") || strings.Contains(zeroText, "beta") {
		t.Errorf("zero-total pie should show a zero total notice without slices:\n%s", zeroText)
	}

	showLegend := false
	hidden := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "donutChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records: []map[string]any{
			{"service": "alpha", "count": "3"},
			{"service": "beta", "count": "1"},
		},
	}
	hiddenText := ansi.Strip(strings.Join(renderPieTile(hidden, 40, 6, true, true), "\n"))
	if !strings.Contains(hiddenText, "total 4") ||
		strings.Contains(hiddenText, "alpha") || strings.Contains(hiddenText, "beta") {
		t.Errorf("hidden donut legend still shows category names:\n%s", hiddenText)
	}
}

func TestDashboardPieGroupingAndWidthCorrection(t *testing.T) {
	showLegend := true
	grouped := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "donutChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CircleChartSettings: &catalog.DashboardCircleChartCfg{
						GroupingThresholdType:  "number-of-slices",
						GroupingThresholdValue: 2,
						ValueType:              "absolute",
					},
				},
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records: []map[string]any{
			{"service": "alpha", "count": "3"},
			{"service": "beta", "count": "2"},
			{"service": "gamma", "count": "1"},
		},
	}
	groupedText := ansi.Strip(strings.Join(renderPieTile(grouped, 60, 8, true, true), "\n"))
	for _, want := range []string{"total 6", "alpha", "3", "beta", "2", "Other", "1"} {
		if !strings.Contains(groupedText, want) {
			t.Errorf("number-of-slices grouping omitted %q:\n%s", want, groupedText)
		}
	}
	if strings.Contains(groupedText, "%") || strings.Contains(groupedText, "gamma") {
		t.Errorf("absolute-value grouping retained a percentage or grouped slice:\n%s", groupedText)
	}

	hideLegend := false
	many := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &hideLegend},
			},
		}},
		records: make([]map[string]any, 12),
	}
	for i := range many.records {
		many.records[i] = map[string]any{"service": string(rune('a' + i)), "count": "1"}
	}
	lines := renderPieTile(many, 10, 4, true, false)
	if len(lines) != 1 {
		t.Fatalf("legend-free pie output has %d lines, want one bar: %q", len(lines), lines)
	}
	bar := ansi.Strip(lines[0])
	filled := strings.Count(bar, "█") + strings.Count(bar, "▓") +
		strings.Count(bar, "▒") + strings.Count(bar, "░")
	if filled != 8 || ansi.StringWidth(bar) != 9 {
		t.Errorf("small pie width correction produced %d slice cells in %d columns, want 8 in 9: %q",
			filled, ansi.StringWidth(bar), bar)
	}
}

func TestDashboardCategoricalInferenceAndStackedLayouts(t *testing.T) {
	inferred := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "categoricalBarChart"}},
		records: []map[string]any{
			{
				"interval": "1m", "timeframe": map[string]any{"start": "a"},
				"metadata": map[string]any{"source": "synthetic"},
				"samples":  []any{"1", "2"}, "region": "east", "service": "api", "count": "8",
			},
			{
				"interval": "1m", "timeframe": map[string]any{"start": "b"},
				"metadata": map[string]any{"source": "synthetic"},
				"samples":  []any{"3"}, "region": nil, "service": nil, "count": "0",
			},
		},
	}
	categories, fields := dashboardCategories(inferred)
	if len(categories) != 2 || categories[0].label != "east · api" ||
		categories[1].label != "—" || !strings.EqualFold(strings.Join(fields, ","), "count") ||
		categories[0].values[0] != 8 || categories[1].values[0] != 0 {
		t.Fatalf("category inference included metadata or lost row values: categories=%+v fields=%v",
			categories, fields)
	}

	items := []dashboardCategory{
		{label: "api", values: []float64{8, 2}},
		{label: "worker", values: []float64{3, 1}},
	}
	fields = []string{"errors", "requests"}
	grouped := renderCategoricalBars(items, fields, catalog.DashboardCategoricalChartCfg{
		CategoryAxisLabel: "service",
		ValueAxisLabel:    "count",
	}, catalog.DashboardVizSettings{}, 60, 8, true)
	groupedText := ansi.Strip(strings.Join(grouped, "\n"))
	for _, want := range []string{"service", "api · errors", "api · requests", "worker · errors", "worker · requests", "count"} {
		if !strings.Contains(groupedText, want) {
			t.Errorf("grouped bars omitted %q:\n%s", want, groupedText)
		}
	}

	stacked := renderCategoricalBars(items, fields, catalog.DashboardCategoricalChartCfg{
		GroupMode: "stacked",
	}, catalog.DashboardVizSettings{}, 60, 8, true)
	stackedText := ansi.Strip(strings.Join(stacked, "\n"))
	if len(stacked) != 3 || !strings.Contains(stackedText, "api") ||
		!strings.Contains(stackedText, "worker") || !strings.Contains(stackedText, "10") ||
		!strings.Contains(stackedText, "4") || strings.Contains(stackedText, "api · errors") {
		t.Errorf("stacked bars did not render category totals and a field legend:\n%s", stackedText)
	}

	columns := renderCategoricalColumns(items, fields, catalog.DashboardCategoricalChartCfg{
		GroupMode: "stacked",
	}, catalog.DashboardVizSettings{}, 40, 6, true)
	wantCells := []int{0, 19, 19, 38}
	if len(columns) < len(wantCells) {
		t.Fatalf("stacked columns have %d plot rows: %q", len(columns), columns)
	}
	for row, want := range wantCells {
		if got := strings.Count(ansi.Strip(columns[row]), "█"); got != want {
			t.Errorf("stacked column row %d has %d filled cells, want %d:\n%s",
				row, got, want, ansi.Strip(strings.Join(columns, "\n")))
		}
	}
}

func TestDashboardHistogramFallbackAndEmptyBucketCases(t *testing.T) {
	fallback := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "histogram"}},
		records: []map[string]any{
			{"range": map[string]any{"start": "0", "end": "1"}, "count": "4"},
			{"range": map[string]any{"start": "1", "end": "2"}, "count": "0"},
		},
	}
	lines := renderHistogramTile(fallback, 40, 6, true)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(text, "0–1") || !strings.Contains(text, "1–2") ||
		!strings.Contains(text, "count") || strings.Count(text, "█") != 12 {
		t.Errorf("histogram did not infer range/value fields or preserve zero buckets:\n%s", text)
	}

	zero := &tileRenderState{
		entry: fallback.entry,
		records: []map[string]any{
			{"range": map[string]any{"start": "0", "end": "1"}, "count": "0"},
			{"range": map[string]any{"start": "1", "end": "2"}, "count": "0"},
		},
	}
	zeroText := ansi.Strip(strings.Join(renderHistogramTile(zero, 40, 6, true), "\n"))
	if strings.Contains(zeroText, "█") {
		t.Errorf("all-zero histogram rendered filled buckets:\n%s", zeroText)
	}

	invalid := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "histogram",
			VisualizationSettings: catalog.DashboardVizSettings{
				Histogram: &catalog.DashboardHistogram{DataMappings: []catalog.DashboardHistogramMapping{
					{RangeAxis: "range", ValueAxis: "count"},
				}},
			},
		}},
		records: []map[string]any{{
			"range": map[string]any{"start": "0", "end": "1"},
			"count": "unknown",
		}},
	}
	invalidText := ansi.Strip(strings.Join(renderHistogramTile(invalid, 40, 6, true), "\n"))
	if !strings.Contains(invalidText, "COUNT") || !strings.Contains(invalidText, "unknown") {
		t.Errorf("histogram without numeric buckets should retain its table fallback:\n%s", invalidText)
	}
}

func TestDashboardHistogramLabelsShareBarColumnsInGridAndZoom(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "histogram",
			VisualizationSettings: catalog.DashboardVizSettings{
				Histogram: &catalog.DashboardHistogram{DataMappings: []catalog.DashboardHistogramMapping{
					{RangeAxis: "range", ValueAxis: "count"},
				}},
			},
		}},
	}
	for i := range 18 {
		start, end := fmt.Sprintf("bucket-%02d", i), fmt.Sprintf("bucket-%02d", i+1)
		state.records = append(state.records, map[string]any{
			"range": map[string]any{"start": start, "end": end},
			"count": i + 1,
		})
	}

	var gridLabelStarts []int
	for _, zoomed := range []bool{false, true} {
		lines := renderHistogramTile(state, 64, 10, zoomed)
		barRuns := dashboardHistogramTextRuns(ansi.Strip(lines[len(lines)-3]), func(r rune) bool { return r == '█' })
		labelLine := ansi.Strip(lines[len(lines)-2])
		labelRuns := dashboardHistogramTextRuns(labelLine, func(r rune) bool { return r != ' ' })
		if len(labelRuns) == 0 || len(labelRuns) >= len(barRuns) {
			t.Fatalf("zoomed=%t labels were not thinned: %q", zoomed, labelLine)
		}
		if strings.Contains(labelLine, "…") {
			t.Errorf("zoomed=%t histogram labels were truncated: %q", zoomed, labelLine)
		}
		previousEnd := -1
		for _, label := range labelRuns {
			if label.start+label.width > 64 || label.start < previousEnd {
				t.Errorf("zoomed=%t histogram labels overlap or do not fit: %q", zoomed, labelLine)
			}
			previousEnd = label.start + label.width
			matchesBar := false
			for _, bar := range barRuns {
				if label.start == bar.start {
					matchesBar = true
					break
				}
			}
			if !matchesBar {
				t.Errorf("zoomed=%t label at column %d does not align with a bar: %q",
					zoomed, label.start, labelLine)
			}
		}
		if len(barRuns) == 0 || labelRuns[len(labelRuns)-1].start == barRuns[len(barRuns)-1].start {
			t.Errorf("zoomed=%t labeled a bin whose label cannot fit: %q", zoomed, labelLine)
		}
		starts := make([]int, len(labelRuns))
		for i, run := range labelRuns {
			starts[i] = run.start
		}
		switch {
		case !zoomed:
			gridLabelStarts = starts
		case len(starts) != len(gridLabelStarts):
			t.Errorf("grid label starts %v differ from zoom starts %v", gridLabelStarts, starts)
		default:
			for i := range starts {
				if starts[i] != gridLabelStarts[i] {
					t.Errorf("grid label starts %v differ from zoom starts %v", gridLabelStarts, starts)
					break
				}
			}
		}
	}
}

type dashboardHistogramTextRun struct {
	start int
	width int
}

func dashboardHistogramTextRuns(text string, isActive func(rune) bool) []dashboardHistogramTextRun {
	var runs []dashboardHistogramTextRun
	column, runStart, runWidth := 0, -1, 0
	for _, char := range text {
		width := ansi.StringWidth(string(char))
		if isActive(char) {
			if runStart < 0 {
				runStart = column
			}
			runWidth += width
		} else if runStart >= 0 {
			runs = append(runs, dashboardHistogramTextRun{start: runStart, width: runWidth})
			runStart, runWidth = -1, 0
		}
		column += width
	}
	if runStart >= 0 {
		runs = append(runs, dashboardHistogramTextRun{start: runStart, width: runWidth})
	}
	return runs
}

func TestDashboardHeatmapConstantAndTimeseriesNullCells(t *testing.T) {
	constant := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "heatmap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{X: "bucket", Y: "service", Value: "count"},
			},
		}},
		records: []map[string]any{
			{"bucket": "a", "service": "api", "count": "0"},
			{"bucket": "b", "service": "api", "count": "0"},
		},
	}
	constantLines := renderHeatmapTile(constant, 40, 4, true)
	if got := strings.Count(ansi.Strip(constantLines[1]), "▒"); got != 2 {
		t.Errorf("constant heatmap should shade both equal zero cells at midpoint, got %d:\n%s",
			got, ansi.Strip(strings.Join(constantLines, "\n")))
	}

	series := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "heatmap"}},
		records: []map[string]any{{
			"cpu": []any{"0", nil, "2"},
			"mem": []any{"1", "3"},
		}},
	}
	lines := renderTimeseriesHeatmap(series, 20, 8, true)
	if len(lines) != 2 {
		t.Fatalf("timeseries heatmap rows = %d, want 2: %q", len(lines), lines)
	}
	cpu, memory := []rune(ansi.Strip(lines[0])), []rune(ansi.Strip(lines[1]))
	const valueStart = 7
	if len(cpu) <= valueStart || cpu[valueStart] != ' ' || cpu[len(cpu)-1] != '▓' {
		t.Errorf("timeseries heatmap did not preserve a null gap and the positive CPU value: %q", lines[0])
	}
	for i, cell := range cpu[valueStart:] {
		if i < 9 && cell != ' ' {
			t.Errorf("timeseries heatmap filled a zero or null CPU bucket: %q", lines[0])
			break
		}
		if i >= 9 && cell != '▓' {
			t.Errorf("timeseries heatmap did not repeat the positive CPU bucket: %q", lines[0])
			break
		}
	}
	if len(memory) <= valueStart || memory[valueStart] != '░' ||
		memory[len(memory)-1] != '█' ||
		strings.ContainsRune(string(memory), '▒') ||
		strings.ContainsRune(string(memory), '▓') {
		t.Errorf("timeseries heatmap interpolated between source buckets: %q", lines[1])
	}

	allNull := &tileRenderState{
		entry: series.entry,
		records: []map[string]any{{
			"cpu": []any{nil, nil},
		}},
	}
	if got := ansi.Strip(strings.Join(renderTimeseriesHeatmap(allNull, 20, 4, true), "\n")); got != "∅ no timeseries values" {
		t.Errorf("all-null timeseries heatmap = %q", got)
	}
}

func TestDashboardTimeseriesHeatmapRepeatsBucketsWithoutWideningNulls(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "heatmap"}},
		records: []map[string]any{{
			"service":  "checkout",
			"requests": []any{"1", nil, "9"},
		}},
	}
	lines := renderTimeseriesHeatmap(state, 20, 8, false)
	if len(lines) != 1 {
		t.Fatalf("heatmap rows = %d, want one: %q", len(lines), lines)
	}
	cells := []rune(ansi.Strip(lines[0]))[7:]
	nullCells := 0
	for _, cell := range cells {
		if cell == ' ' {
			nullCells++
		}
	}
	if nullCells != 6 {
		t.Fatalf("nearest-neighbour heatmap has %d null cells, want the six cells for one bucket: %q",
			nullCells, ansi.Strip(lines[0]))
	}
}

func TestDashboardTreemapFiltersInvalidRowsAndScalesAllVisibleValues(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "treemap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{Nodes: "service", Value: "count"},
			},
		}},
		records: []map[string]any{
			{"service": "small", "count": "3"},
			{"service": "negative", "count": "-2"},
			{"service": "large", "count": "9"},
			{"service": "invalid", "count": "many"},
			{"service": "zero", "count": "0"},
		},
	}
	lines := renderTreemapTile(state, 32, 2, true)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if len(lines) != 2 || !strings.Contains(text, "large") ||
		!strings.Contains(text, "small") || !strings.Contains(text, "75.0%") ||
		!strings.Contains(text, "25.0%") ||
		strings.Contains(text, "negative") || strings.Contains(text, "invalid") ||
		strings.Contains(text, "zero") {
		t.Errorf("treemap did not filter invalid values, sort, or fit percentages:\n%s", text)
	}
	largeBar, smallBar := -1, -1
	for _, line := range lines {
		plain := ansi.Strip(line)
		switch {
		case strings.Contains(plain, "large"):
			largeBar = strings.Count(plain, "█")
		case strings.Contains(plain, "small"):
			smallBar = strings.Count(plain, "█")
		}
	}
	if largeBar <= smallBar || smallBar <= 0 {
		t.Errorf("treemap bars are not scaled to the largest row: large=%d small=%d\n%s",
			largeBar, smallBar, text)
	}
}

func TestDashboardTimeseriesSeriesLimitsAndConstantRange(t *testing.T) {
	showLegend := false
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "lineChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records: []map[string]any{{
			"alpha": []any{"1", "2"},
			"beta":  []any{"2", "3"},
			"zeta":  []any{"100", "100"},
			"gamma": []any{"3", "2"},
		}},
	}
	compact := renderTimeseriesTile(state, 32, 4, false)
	compactText := ansi.Strip(strings.Join(compact, "\n"))
	if len(compact) > 4 || strings.Contains(compactText, "more series") ||
		!strings.Contains(ansi.Strip(compact[0]), "100") ||
		!strings.Contains(ansi.Strip(compact[len(compact)-1]), "1") {
		t.Errorf("hidden-legend grid chart did not plot all series or scale their range:\n%s", compactText)
	}
	zoomed := renderTimeseriesTile(state, 32, 4, true)
	zoomedText := ansi.Strip(strings.Join(zoomed, "\n"))
	if strings.Contains(zoomedText, "more series") ||
		!strings.Contains(ansi.Strip(zoomed[0]), "100") {
		t.Errorf("zoomed line chart did not include all series in its range:\n%s", zoomedText)
	}

	constant := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: state.entry.Tile},
		records: []map[string]any{{
			"value": []any{"5", "5"},
		}},
	}
	constantLines := renderTimeseriesTile(constant, 40, 4, true)
	if !strings.Contains(ansi.Strip(constantLines[0]), "6") ||
		!strings.Contains(ansi.Strip(constantLines[len(constantLines)-1]), "5") {
		t.Errorf("constant line series did not receive a nonzero display range: %q", constantLines)
	}
}

func TestDashboardBandChartInfersAverageFromRemainingSeries(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "bandChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					BandChartSettings: &catalog.DashboardBandChartSettings{Lower: "low", Upper: "high"},
				},
			},
		}},
		records: []map[string]any{{
			"low":    []any{"1", "2"},
			"high":   []any{"3", "4"},
			"median": []any{"2", "3"},
		}},
	}
	lines := renderBandChartTile(state, 40, 6, true)
	text := ansi.Strip(strings.Join(lines, "\n"))
	if len(lines) < 5 || !strings.Contains(text, "median") ||
		!strings.Contains(strings.Join(lines, "\n"), theme.SeriesAt(2).Render("█")) {
		t.Errorf("band chart did not infer the remaining series as its average: %q", lines)
	}
}

func TestDashboardTableWidthSortingAndRowLimitEdges(t *testing.T) {
	widths := []int{2, 50, 8}
	fitColumnWidths(widths, 20)
	if widths[0] != 4 || widths[1] != 8 || widths[2] != 8 {
		t.Errorf("regular table width fit = %v, want [4 8 8]", widths)
	}
	zoomWidths := []int{2, 50, 8}
	fitTableZoomColumnWidths(zoomWidths, 20)
	if zoomWidths[0] != 4 || zoomWidths[1] != 12 || zoomWidths[2] != 4 {
		t.Errorf("zoom table width fit = %v, want [4 12 4]", zoomWidths)
	}
	singleWidth := []int{2}
	fitTableZoomColumnWidths(singleWidth, 6)
	if singleWidth[0] != 6 {
		t.Errorf("single zoom column width = %v, want [6]", singleWidth)
	}
	fitTableZoomColumnWidths(nil, 10)

	records := []map[string]any{
		{"service": "api", "count": "2", "region": "east", "hidden": "x"},
		{"service": "worker", "count": "10", "region": "west", "hidden": "y"},
		{"service": "queue", "count": "1", "region": "north", "hidden": "z"},
	}
	vs := catalog.DashboardVizSettings{Table: &catalog.DashboardTableCfg{
		ColumnOrder:   []string{"count", "service", "service", "missing"},
		HiddenColumns: catalog.DashboardColumnPaths{{"hidden"}},
		SortBy:        catalog.DashboardSortSpec{Field: "count", Direction: "descending"},
	}}
	columns := tableColumnsForTile(records, vs)
	if strings.Join(columns, ",") != "count,service,region" {
		t.Errorf("custom column ordering/hidden fields = %v", columns)
	}
	sorted := sortTableRecords(records, vs.Table)
	if sorted[0]["count"] != "10" || sorted[1]["count"] != "2" || sorted[2]["count"] != "1" {
		t.Errorf("numeric table sort was not descending: %v", sorted)
	}

	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization:         "table",
			VisualizationSettings: vs,
		}},
		records: records,
	}
	compact := renderTableTile(state, 40, 3, false)
	if len(compact) != 3 || !strings.Contains(ansi.Strip(compact[1]), "10") ||
		!strings.Contains(ansi.Strip(compact[2]), "+2 more rows") {
		t.Errorf("compact table row limit or numeric sort is wrong: %q", compact)
	}
	zoomed := renderTableTile(state, 40, 2, true)
	if len(zoomed) != 4 ||
		!strings.Contains(ansi.Strip(zoomed[1]), "10") ||
		!strings.Contains(ansi.Strip(zoomed[2]), "2") ||
		!strings.Contains(ansi.Strip(zoomed[3]), "1") {
		t.Errorf("zoom table did not keep all sorted rows reachable: %q", zoomed)
	}
}

func TestDashboardResamplingUsesFractionalIntervals(t *testing.T) {
	got := resampleSeries([]float64{0, 9, 18}, 4)
	want := []float64{0, 6, 12, 18}
	if len(got) != len(want) {
		t.Fatalf("resampled fractional interval length = %d, want %d: %v", len(got), len(want), got)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Errorf("resampled fractional interval %d = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestDashboardCategoricalTileFallbackPercentagesAndWidths(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "categoricalBarChart"}},
		records: []map[string]any{
			{"count": "2"},
			{"count": "1"},
			{"count": math.NaN()},
			{"count": math.Inf(1)},
		},
	}
	wide := renderCategoricalTile(state, 90, 4, true, true)
	if len(wide) != 2 ||
		!strings.Contains(ansi.Strip(wide[0]), "—") ||
		!strings.Contains(ansi.Strip(wide[0]), "2 (67%)") ||
		!strings.Contains(ansi.Strip(wide[1]), "1 (33%)") {
		t.Fatalf("numeric-only categories lost fallback labels or positive-total percentages: %q", wide)
	}
	if got := ansi.StringWidth(ansi.Strip(wide[0])); got != 79 {
		t.Errorf("wide categorical row has width %d, want the 24-label/36-bar/16-value layout (79)", got)
	}
	narrow := renderCategoricalTile(state, 20, 4, true, true)
	if len(narrow) != 2 {
		t.Fatalf("narrow categorical row count = %d, want 2: %q", len(narrow), narrow)
	}
	narrowText := ansi.Strip(narrow[0])
	if ansi.StringWidth(narrowText) != 35 || !strings.Contains(narrowText, "2 (67%)") {
		t.Errorf("narrow categorical row did not retain its minimum bar and percentage: %q", narrow[0])
	}

	nonZoom := &tileRenderState{
		entry:   state.entry,
		records: make([]map[string]any, 10),
	}
	for i := range nonZoom.records {
		nonZoom.records[i] = map[string]any{"count": string(rune('0' + i))}
	}
	compact := renderCategoricalTile(nonZoom, 60, 8, false, false)
	if len(compact) != 8 ||
		!strings.Contains(ansi.Strip(compact[len(compact)-1]), "+3 more categories") {
		t.Errorf("categorical tile did not honor its eight-line budget: %q", compact)
	}

	fallback := &tileRenderState{
		entry:   catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "categoricalBarChart"}},
		records: []map[string]any{{"service": "api", "status": "healthy"}},
	}
	fallbackText := ansi.Strip(strings.Join(renderCategoricalTile(fallback, 40, 6, true, false), "\n"))
	if !strings.Contains(fallbackText, "SERVICE") || !strings.Contains(fallbackText, "healthy") {
		t.Errorf("categorical tile without numeric fields should fall back to a table:\n%s", fallbackText)
	}
	invalid := &tileRenderState{
		entry: state.entry,
		records: []map[string]any{
			{"service": "api", "count": math.NaN()},
			{"service": "worker", "count": math.Inf(1)},
		},
	}
	invalidText := ansi.Strip(strings.Join(renderCategoricalTile(invalid, 40, 6, true, false), "\n"))
	if !strings.Contains(invalidText, "∅ no numeric values") {
		t.Errorf("non-finite categorical values should produce the empty numeric notice: %s", invalidText)
	}
}

func TestDashboardPiePercentageGroupingAndRemainderDistribution(t *testing.T) {
	showLegend := true
	percentageGrouped := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CircleChartSettings: &catalog.DashboardCircleChartCfg{
						GroupingThresholdType:  "percentage",
						GroupingThresholdValue: 10,
					},
				},
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records: []map[string]any{
			{"service": "small", "count": "1"},
			{"service": "large", "count": "90"},
			{"service": "medium", "count": "9"},
		},
	}
	groupedText := ansi.Strip(strings.Join(renderPieTile(percentageGrouped, 60, 8, true, false), "\n"))
	if !strings.Contains(groupedText, "large") || !strings.Contains(groupedText, "90%") ||
		!strings.Contains(groupedText, "Other") || !strings.Contains(groupedText, "10%") ||
		strings.Contains(groupedText, "medium") || strings.Contains(groupedText, "small") {
		t.Errorf("percentage grouping did not fold both sub-10%% slices into Other:\n%s", groupedText)
	}

	hideLegend := false
	equalSlices := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &hideLegend},
			},
		}},
		records: []map[string]any{
			{"service": "alpha", "count": "1"},
			{"service": "beta", "count": "1"},
			{"service": "gamma", "count": "1"},
		},
	}
	lines := renderPieTile(equalSlices, 13, 4, true, false)
	if len(lines) != 1 {
		t.Fatalf("equal-slice pie without legend has %d lines, want one: %q", len(lines), lines)
	}
	bar := ansi.Strip(lines[0])
	if ansi.StringWidth(bar) != 12 ||
		strings.Count(bar, "█") != 4 ||
		strings.Count(bar, "▓") != 4 ||
		strings.Count(bar, "▒") != 3 {
		t.Errorf("pie did not distribute the spare cell across equal slices: %q", bar)
	}
}

func TestDashboardGroupedColumnsFitTheWidthAndOmitOverflow(t *testing.T) {
	items := []dashboardCategory{
		{label: "north", values: []float64{3, 0}},
		{label: "south", values: []float64{0, 6}},
		{label: "west", values: []float64{4, 4}},
	}
	lines := renderCategoricalColumns(items, []string{"errors", "requests"},
		catalog.DashboardCategoricalChartCfg{}, catalog.DashboardVizSettings{}, 8, 6, true)
	wantFilled := []int{0, 1, 2, 2}
	if len(lines) != 6 {
		t.Fatalf("narrow grouped columns have %d lines, want 4 plot rows, labels and legend: %q", len(lines), lines)
	}
	for row, want := range wantFilled {
		if got := strings.Count(ansi.Strip(lines[row]), "█"); got != want {
			t.Errorf("grouped column row %d has %d bars, want %d: %q", row, got, want, lines[row])
		}
	}
	text := ansi.Strip(strings.Join(lines, "\n"))
	if strings.Contains(text, "west") {
		t.Errorf("third category escaped the narrow chart's width cap:\n%s", text)
	}
}

func TestDashboardPiePreservesSlicesAtExactWidthAndPercentBoundaries(t *testing.T) {
	hideLegend := false
	makePie := func(records []map[string]any) *tileRenderState {
		return &tileRenderState{
			entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
				Visualization: "pieChart",
				VisualizationSettings: catalog.DashboardVizSettings{
					Legend: &catalog.DashboardLegend{ShowLegend: &hideLegend},
				},
			}},
			records: records,
		}
	}
	equalRecords := make([]map[string]any, 6)
	tinyRecords := make([]map[string]any, 6)
	for i, name := range []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta"} {
		equalRecords[i] = map[string]any{"service": name, "count": "1"}
		value := "1"
		if i == 0 {
			value = "10000"
		}
		tinyRecords[i] = map[string]any{"service": name, "count": value}
	}
	for _, tc := range []struct {
		name    string
		records []map[string]any
	}{
		{name: "equal slices", records: equalRecords},
		{name: "equal slices with one remainder cell", records: equalRecords[:5]},
		{name: "positive slices at minimum width", records: tinyRecords},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := renderPieTile(makePie(tc.records), 10, 4, true, false)
			if len(lines) != 1 {
				t.Fatalf("pie has %d lines, want a single bar: %q", len(lines), lines)
			}
			bar := ansi.Strip(lines[0])
			wantCounts := []int{3, 3, 1, 1}
			if tc.name == "equal slices with one remainder cell" {
				wantCounts = []int{3, 2, 2, 1}
			} else if tc.name == "positive slices at minimum width" {
				wantCounts = []int{4, 2, 1, 1}
			}
			gotCounts := []int{
				strings.Count(bar, "█"),
				strings.Count(bar, "▓"),
				strings.Count(bar, "▒"),
				strings.Count(bar, "░"),
			}
			if ansi.StringWidth(bar) != 9 || !slices.Equal(gotCounts, wantCounts) {
				t.Errorf("pie bar glyph counts = %v, want %v across eight cells: %q", gotCounts, wantCounts, bar)
			}
		})
	}

	showLegend := true
	percentEdges := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "pieChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				Legend: &catalog.DashboardLegend{ShowLegend: &showLegend},
			},
		}},
		records: []map[string]any{
			{"service": "largest", "count": "999"},
			{"service": "one-tenth-percent", "count": "1"},
			{"service": "zero", "count": "0"},
		},
	}
	edgeText := ansi.Strip(strings.Join(renderPieTile(percentEdges, 60, 6, true, false), "\n"))
	if !strings.Contains(edgeText, "one-tenth-percent") || !strings.Contains(edgeText, "0.1%") ||
		!strings.Contains(edgeText, "zero") || !strings.Contains(edgeText, "0.0%") ||
		strings.Contains(edgeText, "<0.1%") {
		t.Errorf("zero and exactly 0.1%% shares were formatted as tiny positive slices:\n%s", edgeText)
	}

	longLabel := strings.Repeat("long-service-", 4)
	labelState := makePie([]map[string]any{{"service": longLabel, "count": "1"}})
	showLabelLegend := true
	labelState.entry.Tile.VisualizationSettings.Legend.ShowLegend = &showLabelLegend
	labelLines := renderPieTile(labelState, 20, 4, true, false)
	wantLabel := ansi.Truncate(longLabel, 10, "…")
	if len(labelLines) != 2 || !strings.Contains(ansi.Strip(labelLines[1]), wantLabel) ||
		!strings.Contains(wantLabel, "…") || ansi.StringWidth(wantLabel) != 10 {
		t.Errorf("pie legend label did not honor its width budget of 10: %q", labelLines)
	}
}

func TestDashboardStackedColumnsAssignExactSeriesBoundary(t *testing.T) {
	oldProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI256)
	t.Cleanup(func() { lipgloss.SetColorProfile(oldProfile) })

	lines := renderCategoricalColumns(
		[]dashboardCategory{{label: "balanced", values: []float64{2, 2}}},
		[]string{"first", "second"},
		catalog.DashboardCategoricalChartCfg{GroupMode: "stacked"},
		catalog.DashboardVizSettings{},
		8,
		6,
		true,
	)
	if len(lines) < 4 {
		t.Fatalf("stacked columns have %d plot rows, want 4: %q", len(lines), lines)
	}
	topSeries := theme.SeriesAt(1).Render(strings.Repeat("█", 7))
	lowerSeries := theme.SeriesAt(0).Render(strings.Repeat("█", 7))
	if !strings.Contains(lines[1], topSeries) || strings.Contains(lines[1], lowerSeries) ||
		!strings.Contains(lines[2], lowerSeries) || strings.Contains(lines[2], topSeries) {
		t.Errorf("stacked column cells at the exact series boundary have the wrong owner:\n%q", lines[:4])
	}
}
