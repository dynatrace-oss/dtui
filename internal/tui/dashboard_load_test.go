package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/exec"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func syntheticDashboardDoc(t *testing.T, tileCount int) *catalog.DashboardDoc {
	t.Helper()
	tiles := make(map[string]any, tileCount)
	layouts := make(map[string]any, tileCount)
	for i := 1; i <= tileCount; i++ {
		id := fmt.Sprint(i)
		slug := fmt.Sprintf("tile-%02d", i)
		tiles[id] = map[string]any{
			"type":                  "data",
			"title":                 slug,
			"query":                 fmt.Sprintf(`fetch spans | filter tile == %q`, slug),
			"visualization":         "singleValue",
			"visualizationSettings": map[string]any{"singleValue": map[string]any{"recordField": "count"}},
		}
		layouts[id] = map[string]any{"x": 0, "y": i - 1, "w": 24, "h": 1}
	}
	raw, err := json.Marshal(map[string]any{
		"version": 21,
		"tiles":   tiles,
		"layouts": layouts,
	})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := catalog.ParseDashboardDoc(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func dashboardVariableTestDoc() *catalog.DashboardDoc {
	return &catalog.DashboardDoc{
		Variables: []catalog.DashboardVariable{
			{Key: "Base", Type: "text", DefaultValue: catalog.DashboardValue{"alpha"}},
			{Key: "Dependent", Type: "query", Input: `fetch spans | filter region == $Base | fields dependent_option`},
			{Key: "Independent", Type: "query", Input: `fetch spans | fields independent_option`},
		},
		Tiles: map[string]catalog.DashboardTile{
			"1": {Type: "data", Title: "Base tile", Query: `fetch spans | filter service == $Base | fields tile_base`, Visualization: "singleValue"},
			"2": {Type: "data", Title: "Dependent tile", Query: `fetch spans | filter service == $Dependent | fields tile_dependent`, Visualization: "singleValue"},
			"3": {Type: "data", Title: "Independent tile", Query: `fetch spans | filter service == $Independent | fields tile_independent`, Visualization: "singleValue"},
		},
		Layouts: map[string]catalog.DashboardLayout{
			"1": {X: 0, Y: 0, W: 8, H: 1},
			"2": {X: 8, Y: 0, W: 8, H: 1},
			"3": {X: 16, Y: 0, W: 8, H: 1},
		},
	}
}

func newDashboardVariableTestView(t *testing.T, runFn func(string) ([]map[string]any, error)) *dashboardView {
	t.Helper()
	v := newDashboardView(&dataSource{runFn: runFn}, "dashboard-synthetic-vars", "Synthetic variables", nil, catalog.DefaultTimeframe)
	v.doc = dashboardVariableTestDoc()
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()
	return v
}

func TestDashboardLoadBeginGenerationRecreatesViewContextAndAdvancesSequence(t *testing.T) {
	tests := []struct {
		name string
		ctx  func(*dashboardView)
	}{
		{
			name: "nil view context",
			ctx: func(v *dashboardView) {
				v.viewCancel()
				v.viewCtx = nil
			},
		},
		{
			name: "cancelled view context",
			ctx: func(v *dashboardView) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				v.viewCtx = ctx
				v.viewCancel = cancel
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v := newDashboardView(&dataSource{}, "dashboard-synthetic-generation-context", "Generation context", nil, catalog.DefaultTimeframe)
			tc.ctx(v)
			seq := v.seq
			v.beginGeneration()
			t.Cleanup(func() {
				if v.generationCancel != nil {
					v.generationCancel()
				}
				if v.viewCancel != nil {
					v.viewCancel()
				}
			})

			if v.seq != seq+1 {
				t.Fatalf("generation sequence = %d, want %d", v.seq, seq+1)
			}
			if v.viewCtx == nil || v.viewCtx.Err() != nil {
				t.Fatalf("view context = %v, want active context", v.viewCtx)
			}
			if v.generationCtx == nil || v.generationCtx.Err() != nil {
				t.Fatalf("generation context = %v, want active context", v.generationCtx)
			}
		})
	}
}

func TestDashboardLoadVisibleTileRangesIncludeTheirBoundaries(t *testing.T) {
	v := &dashboardView{
		width:             20,
		height:            6,
		focus:             -1,
		scrollY:           5,
		tileSetGeneration: 1,
		tiles:             make([]*tileRenderState, 2),
		tileRanges: []dashboardLineRange{
			{start: 0, end: 5},
			{start: 16, end: 17},
		},
		tileRangeCache: dashboardViewportCache{
			width:      20,
			height:     6,
			generation: 1,
			valid:      true,
		},
	}

	if got, want := v.visibleTileIndices(), []int{0, 1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("visible tiles at inclusive range boundaries = %v, want %v", got, want)
	}
}

func TestDashboardLoadSchedulingStartsIndexZeroAndRespectsLimit(t *testing.T) {
	previousNow := catalog.Now
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	v := newDashboardView(&dataSource{}, "dashboard-synthetic-schedule-boundary", "Schedule boundary", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.width, v.height, v.focus = 20, 6, -1
	v.tileRanges = []dashboardLineRange{{start: 0, end: 5}}
	v.tileRangeCache = dashboardViewportCache{
		width:      20,
		height:     6,
		generation: v.tileSetGeneration,
		valid:      true,
	}
	v.beginGeneration()
	v.tileQueriesPrepared = true
	t.Cleanup(func() {
		if v.generationCancel != nil {
			v.generationCancel()
		}
		if v.viewCancel != nil {
			v.viewCancel()
		}
	})

	if cmd := v.scheduleVisibleTiles(nil); cmd == nil {
		t.Fatal("first visible tile returned no query command")
	}
	if v.inFlight != 1 || !v.tiles[0].loading {
		t.Fatalf("first visible tile state = inFlight:%d loading:%v; want 1 and true", v.inFlight, v.tiles[0].loading)
	}
	if !v.tiles[0].loadingSince.Equal(now) {
		t.Fatalf("tile loading started at %s, want dispatch time %s", v.tiles[0].loadingSince, now)
	}

	v.inFlight = maxConcurrentDashboardQueries
	v.tileQueue = []int{0}
	v.tiles[0].queued = true
	v.tiles[0].loading = false
	if cmd := v.dispatchTiles(); cmd != nil {
		t.Fatal("dispatch returned a command at the concurrency limit")
	}
	if v.inFlight != maxConcurrentDashboardQueries || len(v.tileQueue) != 1 {
		t.Fatalf("dispatch at the concurrency limit changed inFlight=%d queue=%v", v.inFlight, v.tileQueue)
	}
}

func TestDashboardLoadingTileElapsedTextUsesPinnedClock(t *testing.T) {
	previousNow := catalog.Now
	start := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	now := start
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	st := &tileRenderState{
		entry:        catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Type: "data"}},
		loading:      true,
		loadingSince: start,
	}
	for _, tc := range []struct {
		name    string
		elapsed time.Duration
		suffix  string
	}{
		{name: "below threshold", elapsed: 2999 * time.Millisecond, suffix: "query…"},
		{name: "at threshold", elapsed: 3 * time.Second, suffix: "3s"},
		{name: "whole seconds", elapsed: 12*time.Second + 999*time.Millisecond, suffix: "12s"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now = start.Add(tc.elapsed)
			got := ansi.Strip(strings.Join(renderTileBody(st, 80, 6, true), "\n"))
			if !strings.Contains(got, "running query…") || !strings.HasSuffix(got, tc.suffix) {
				t.Errorf("loading tile text = %q, want running query text ending in %q", got, tc.suffix)
			}
		})
	}
}

func TestDashboardMarkdownAsyncFallbackCoversLoadPath(t *testing.T) {
	content, err := json.Marshal(map[string]any{
		"version": 22,
		"tiles": map[string]any{
			"1": map[string]any{"type": "markdown", "title": "Synthetic nested markdown",
				"content": strings.Repeat("> ", 128) + "synthetic"},
			"2": map[string]any{"type": "markdown", "title": "Synthetic data URI",
				"content": "![synthetic](data:image/png;base64," + strings.Repeat("A", 2*1024) + ")"},
			"3": map[string]any{"type": "markdown", "title": "Synthetic token",
				"content": strings.Repeat("x", 200*1024)},
			"4": map[string]any{"type": "markdown", "title": "Synthetic repeated quotes",
				"content": strings.Repeat(strings.Repeat("> ", 8)+"synthetic block\n", 300)},
			"5": map[string]any{"type": "markdown", "title": "Synthetic normal markdown",
				"content": "A **synthetic-glamour-output-marker** with readable output."},
		},
		"layouts": map[string]any{
			"1": map[string]any{"x": 0, "y": 0, "w": 24, "h": 4},
			"2": map[string]any{"x": 0, "y": 4, "w": 24, "h": 4},
			"3": map[string]any{"x": 0, "y": 8, "w": 24, "h": 4},
			"4": map[string]any{"x": 0, "y": 12, "w": 24, "h": 4},
			"5": map[string]any{"x": 0, "y": 16, "w": 24, "h": 4},
		},
	})
	if err != nil {
		t.Fatalf("marshal synthetic dashboard: %v", err)
	}
	v := newDashboardView(&dataSource{}, "dashboard-synthetic-complex-markdown", "Synthetic markdown", nil, catalog.DefaultTimeframe)
	v.Update(bodySizeMsg{width: 80, height: 24})
	v.loadDocument()
	t.Cleanup(func() {
		if v.generationCancel != nil {
			v.generationCancel()
		}
		if v.viewCancel != nil {
			v.viewCancel()
		}
	})

	generation := v.documentGeneration
	cmd := v.Update(dataMsg{
		owner: dashDocOwner{v: v},
		seq:   v.seq,
		records: []map[string]any{{
			"name": "Synthetic markdown", "content": string(content),
		}},
	})
	if v.documentGeneration <= generation {
		t.Fatalf("document generation after parsing a document = %d, want greater than %d",
			v.documentGeneration, generation)
	}
	gridPlaceholder := ansi.Strip(v.View(100, 60))
	if count := strings.Count(gridPlaceholder, "rendering markdown…"); count != 5 {
		t.Fatalf("grid shows %d asynchronous placeholders, want 5:\n%s", count, gridPlaceholder)
	}
	driveCmd(v, cmd)
	driveCmd(v, v.Update(spinnerTickMsg{}))

	grid := ansi.Strip(v.View(100, 60))
	if count := strings.Count(grid, "shown as plain text (markdown too complex)"); count != 3 {
		t.Fatalf("grid shows %d plain-text notes, want three pathological tiles:\n%s", count, grid)
	}
	if !strings.Contains(grid, "[image: synthetic]") {
		t.Fatalf("data URI markdown image did not show its visible placeholder:\n%s", grid)
	}
	if !strings.Contains(grid, "synthetic-glamour-output-marker") {
		t.Fatalf("normal tile did not show Glamour output:\n%s", grid)
	}

	for _, index := range []int{0, 2, 3} {
		v.focus, v.zoomed = index, true
		zoomPlaceholder := ansi.Strip(v.View(100, 60))
		if !strings.Contains(zoomPlaceholder, "rendering markdown…") {
			t.Fatalf("zoomed tile %d did not show the asynchronous placeholder:\n%s", index, zoomPlaceholder)
		}
		driveCmd(v, v.Update(spinnerTickMsg{}))
		zoom := ansi.Strip(v.View(100, 60))
		if !strings.Contains(zoom, "shown as plain text (markdown too complex)") {
			t.Fatalf("zoomed pathological tile %d lacks the fallback note:\n%s", index, zoom)
		}
	}
}

func TestDashboardLoadDirtyVariablesLeaveNonDataTilesLoaded(t *testing.T) {
	doc := syntheticDashboardDoc(t, 2)
	doc.Variables = []catalog.DashboardVariable{{Key: "Scope", Type: "text"}}
	for _, id := range []string{"1", "2"} {
		tile := doc.Tiles[id]
		tile.Query = "fetch spans | filter scope == $Scope"
		if id == "2" {
			tile.Type = "markdown"
		}
		doc.Tiles[id] = tile
	}

	v := newDashboardView(&dataSource{}, "dashboard-synthetic-dirty-tile-types", "Dirty tile types", nil, catalog.DefaultTimeframe)
	v.doc = doc
	v.buildTiles()
	v.knownVarKeys = map[string]bool{"Scope": true}
	for _, st := range v.tiles {
		st.hasLoaded = true
		st.records = []map[string]any{{"value": "loaded"}}
		st.loadedFingerprint = "loaded"
	}

	v.invalidateTilesForDirtyVariables(map[string]bool{"Scope": true})
	if v.tiles[0].hasLoaded || v.tiles[0].records != nil {
		t.Fatal("dirty variable did not invalidate the data tile")
	}
	if !v.tiles[1].hasLoaded || len(v.tiles[1].records) != 1 {
		t.Fatal("dirty variable invalidated the non-data tile")
	}
}

func TestDashboardLoadsOnlyVisibleTilesAndLookahead(t *testing.T) {
	var queries []string
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			queries = append(queries, dql)
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-42", "Synthetic 42", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 42)
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 80, height: 20})
	v.beginGeneration()

	cmd := v.startTileQueries()
	want := map[string]bool{}
	lookaheadEnd := v.scrollY + 2*max(2, v.height-1) - 1
	for idx, r := range v.tileRanges {
		if r.start <= lookaheadEnd && r.end >= v.scrollY {
			want[dashboardQuerySlug(v.doc.QueryForTile(v.tiles[idx].entry.Tile))] = true
		}
	}
	wantInFlight := min(maxConcurrentDashboardQueries, len(want))
	if v.inFlight != wantInFlight {
		t.Fatalf("initial in-flight tile queries = %d, want %d (visible/lookahead tile count %d)", v.inFlight, wantInFlight, len(want))
	}
	driveCmd(v, cmd)

	got := map[string]bool{}
	for _, query := range queries {
		got[dashboardQuerySlug(query)] = true
	}
	for slug := range got {
		if !want[slug] {
			t.Errorf("tile outside the initial visible/lookahead range %q was queried", slug)
		}
	}
	if len(got) >= 42 {
		t.Fatalf("initial viewport queried all %d tiles", len(got))
	}

	before := len(queries)
	driveCmd(v, v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}}))
	if len(queries) <= before {
		t.Fatal("scrolling to the end did not query newly visible tiles")
	}
	if !strings.Contains(strings.Join(queries[before:], "\n"), `tile == "tile-42"`) {
		t.Fatalf("end-of-grid query not issued after scrolling: %v", queries[before:])
	}
	if v.inFlight > maxConcurrentDashboardQueries {
		t.Fatalf("in-flight tile queries = %d, exceeds limit %d", v.inFlight, maxConcurrentDashboardQueries)
	}

	refreshable := make(map[int]bool)
	for idx, st := range v.tiles {
		refreshable[idx] = st.hasLoaded || st.loading || st.queued
	}
	before = len(queries)
	refresh := v.Refresh()
	wantRefresh := map[string]bool{}
	lookaheadEnd = v.scrollY + 2*max(2, v.height-1) - 1
	for idx, r := range v.tileRanges {
		if r.start <= lookaheadEnd && r.end >= v.scrollY && refreshable[idx] {
			wantRefresh[dashboardQuerySlug(v.doc.QueryForTile(v.tiles[idx].entry.Tile))] = true
		}
	}
	driveCmd(v, refresh)
	gotRefresh := map[string]bool{}
	for _, query := range queries[before:] {
		gotRefresh[dashboardQuerySlug(query)] = true
	}
	if len(gotRefresh) != len(wantRefresh) {
		var loaded []int
		for idx, st := range v.tiles {
			if st.hasLoaded {
				loaded = append(loaded, idx)
			}
		}
		t.Fatalf("refresh queried %d tiles, want %d loaded tiles in range: got %v, want %v (scrollY=%d loaded=%v)",
			len(gotRefresh), len(wantRefresh), gotRefresh, wantRefresh, v.scrollY, loaded)
	}
	for slug := range wantRefresh {
		if !gotRefresh[slug] {
			t.Errorf("refresh did not re-query in-range loaded tile %q", slug)
		}
	}
}

func TestDashboardDispatchDropsTilesPushedPastLookahead(t *testing.T) {
	queuedIndex := maxConcurrentDashboardQueries
	queuedID := fmt.Sprintf("tile-%02d", queuedIndex+1)
	var queries []string
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			queries = append(queries, dql)
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-lookahead-growth", "Lookahead growth", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, maxConcurrentDashboardQueries+1)
	table := v.doc.Tiles["1"]
	table.Visualization = "table"
	v.doc.Tiles["1"] = table
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 80, height: 24})
	v.beginGeneration()

	_ = v.startTileQueries()
	if !v.tiles[queuedIndex].queued {
		t.Fatalf("tile %s was not queued in the initial viewport/lookahead: %+v", queuedID, v.tiles[queuedIndex])
	}
	if v.inFlight != maxConcurrentDashboardQueries {
		t.Fatalf("initial in-flight queries = %d, want %d", v.inFlight, maxConcurrentDashboardQueries)
	}

	rows := make([]map[string]any, 10)
	for i := range rows {
		rows[i] = map[string]any{"name": fmt.Sprintf("row-%d", i), "value": fmt.Sprint(i)}
	}
	cmd := v.handleData(dataMsg{
		owner:   dashTileOwner{v: v, idx: 0, dispatchID: v.tiles[0].loadingDispatchID},
		seq:     v.seq,
		records: rows,
	})
	if v.tiles[queuedIndex].loading {
		t.Fatalf("tile %s started after the table result pushed it out of lookahead", queuedID)
	}
	if v.tiles[queuedIndex].queued {
		t.Fatalf("tile %s remained queued after leaving lookahead", queuedID)
	}
	driveCmd(v, cmd)
	for _, query := range queries {
		if strings.Contains(query, fmt.Sprintf("tile == %q", queuedID)) {
			t.Fatalf("tile %s query started after it left lookahead: %q", queuedID, query)
		}
	}
}

func TestDashboardUpdateDoesNotRestartLiveGeneration(t *testing.T) {
	var queries []string
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			queries = append(queries, dql)
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-live-generation", "Live generation", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 80, height: 24})
	v.beginGeneration()
	initial := v.dispatchPendingVarsOrTiles()
	if initial == nil || v.inFlight != 1 || !v.tiles[0].loading {
		t.Fatalf("initial query did not start: cmd=%v inFlight=%d loading=%v", initial != nil, v.inFlight, v.tiles[0].loading)
	}

	seq := v.seq
	for i := 0; i < 5; i++ {
		if cmd := v.Update(bodySizeMsg{width: 80, height: 24}); cmd != nil {
			t.Fatalf("live generation update %d returned a new query command", i)
		}
		if v.seq != seq {
			t.Fatalf("live generation update %d changed seq from %d to %d", i, seq, v.seq)
		}
		if v.inFlight != 1 || !v.tiles[0].loading {
			t.Fatalf("live generation update %d changed in-flight state: inFlight=%d loading=%v", i, v.inFlight, v.tiles[0].loading)
		}
	}
	if len(queries) != 0 {
		t.Fatalf("live generation updates dispatched queries: %v", queries)
	}
}

func loadedDashboardTileForMutationTest(t *testing.T) (*dashboardView, *int) {
	t.Helper()
	queryCount := 0
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			queryCount++
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-loaded-tile", "Loaded tile", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 80, height: 24})
	v.beginGeneration()
	driveCmd(v, v.dispatchPendingVarsOrTiles())
	if queryCount != 1 || !v.tiles[0].hasLoaded {
		t.Fatalf("fixture did not load its tile: queries=%d state=%+v", queryCount, v.tiles[0])
	}
	return v, &queryCount
}

func TestDashboardPrepareTileQueriesPreservesUnchangedLoadedTile(t *testing.T) {
	v, queryCount := loadedDashboardTileForMutationTest(t)
	st := v.tiles[0]
	fingerprint := st.loadedFingerprint
	v.prepareTileQueries()
	if !st.hasLoaded || st.loadedFingerprint != fingerprint {
		t.Fatalf("unchanged prepare cleared loaded tile: hasLoaded=%v fingerprint=%q want %q", st.hasLoaded, st.loadedFingerprint, fingerprint)
	}
	if len(st.records) != 1 || st.records[0]["count"] != "1" {
		t.Fatalf("unchanged prepare cleared records: %v", st.records)
	}
	if *queryCount != 1 {
		t.Fatalf("unchanged prepare dispatched %d queries, want 1 total", *queryCount)
	}
}

func TestDashboardLoadedTilesDoNotRedispatchOnUpdates(t *testing.T) {
	v, queryCount := loadedDashboardTileForMutationTest(t)
	seq := v.seq
	for i := 0; i < 4; i++ {
		if cmd := v.Update(bodySizeMsg{width: 80, height: 24}); cmd != nil {
			t.Fatalf("loaded tile update %d returned a query command", i)
		}
		if v.seq != seq {
			t.Fatalf("loaded tile update %d changed seq from %d to %d", i, seq, v.seq)
		}
		if *queryCount != 1 {
			t.Fatalf("loaded tile update %d dispatched %d queries, want 1 total", i, *queryCount)
		}
		if !v.tiles[0].hasLoaded {
			t.Fatalf("loaded tile update %d cleared the tile's loaded state", i)
		}
	}
}

func TestDashboardSuspendCancelsAndResumesVisibleTiles(t *testing.T) {
	previousNow := catalog.Now
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	var mu sync.Mutex
	queryCounts := map[string]int{}
	started := make(chan context.Context, 1)
	finished := make(chan tea.Msg, 1)
	ds := &dataSource{
		runContextFn: func(ctx context.Context, dql string) ([]map[string]any, error) {
			slug := dashboardQuerySlug(dql)
			mu.Lock()
			queryCounts[slug]++
			call := queryCounts[slug]
			mu.Unlock()
			if slug == "tile-02" && call == 1 {
				started <- ctx
				<-ctx.Done()
				return nil, ctx.Err()
			}
			return []map[string]any{{"count": "1"}}, nil
		},
	}
	v := newDashboardView(ds, "dashboard-synthetic-suspend", "Suspend", nil, catalog.DefaultTimeframe)
	t.Cleanup(func() {
		if v.generationCancel != nil {
			v.generationCancel()
		}
		if v.viewCancel != nil {
			v.viewCancel()
		}
	})
	v.doc = syntheticDashboardDoc(t, 42)
	v.buildTiles()
	v.initVariables()
	v.width, v.height = 80, 20
	v.beginGeneration()

	initialCmd := v.startTileQueries()
	if initialCmd == nil {
		t.Fatal("visible tile query returned no command")
	}
	initialMsg, ok := initialCmd().(tea.BatchMsg)
	if !ok || len(initialMsg) < 2 {
		t.Fatalf("initial visible tile commands = %T, want at least two batched queries", initialMsg)
	}
	firstResult := initialMsg[0]()
	firstMsg, ok := firstResult.(dataMsg)
	if !ok {
		t.Fatalf("first tile query returned %T, want dataMsg", firstResult)
	}
	v.Update(firstMsg)
	go func() { finished <- initialMsg[1]() }()

	var oldContext context.Context
	select {
	case oldContext = <-started:
	case <-time.After(time.Second):
		t.Fatal("second tile query did not start")
	}

	a := &app{stack: []viewModel{&homeView{}, v}, width: 80, height: 24}
	a.handleKey(key("esc"))
	select {
	case <-oldContext.Done():
	case <-time.After(time.Second):
		t.Fatal("popping the dashboard did not cancel its active query")
	}
	cancelledMsg := <-finished
	a.dispatch(cancelledMsg)

	resumeCmd := a.handleKey(key("-"))
	var drive func(tea.Cmd)
	drive = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		switch msg := cmd().(type) {
		case tea.BatchMsg:
			for _, child := range msg {
				drive(child)
			}
		case dataMsg:
			drive(a.dispatch(msg))
		}
	}
	drive(resumeCmd)

	mu.Lock()
	defer mu.Unlock()
	if got := queryCounts["tile-01"]; got != 1 {
		t.Errorf("already-loaded first tile queried %d times, want once", got)
	}
	if got := queryCounts["tile-02"]; got != 2 {
		t.Errorf("cancelled second tile queried %d times, want cancellation plus one resumed query", got)
	}
	for _, idx := range v.visibleTileIndices() {
		slug := dashboardQuerySlug(v.doc.QueryForTile(v.tiles[idx].entry.Tile))
		if queryCounts[slug] == 0 {
			t.Errorf("visible tile %q was not queried after returning", slug)
		}
	}
}

func TestDashboardVariableEditRequeriesOnlyDependents(t *testing.T) {
	pinSnapshotClock(t)
	var queries []string
	v := newDashboardVariableTestView(t, func(dql string) ([]map[string]any, error) {
		queries = append(queries, dql)
		switch {
		case strings.Contains(dql, "dependent_option"):
			return []map[string]any{{"dependent_option": "dependent-service"}}, nil
		case strings.Contains(dql, "independent_option"):
			return []map[string]any{{"independent_option": "independent-service"}}, nil
		default:
			return []map[string]any{{"count": "1"}}, nil
		}
	})
	driveCmd(v, v.dispatchPendingVarsOrTiles())
	if !v.tiles[0].hasLoaded || !v.tiles[1].hasLoaded || !v.tiles[2].hasLoaded {
		t.Fatal("initial tile queries did not finish")
	}

	before := len(queries)
	v.varByKey["Base"].selected = []string{"beta"}
	driveCmd(v, v.recomputeAfterVarChange("Base"))
	updated := queries[before:]
	if len(updated) != 3 {
		t.Fatalf("variable edit issued %d queries, want dependent variable + 2 dependent tiles: %v", len(updated), updated)
	}
	if !strings.Contains(updated[0], `region == "beta"`) && !strings.Contains(updated[1], `region == "beta"`) && !strings.Contains(updated[2], `region == "beta"`) {
		t.Errorf("dependent query variable was not resolved with the changed value: %v", updated)
	}
	for _, query := range updated {
		for _, independent := range []string{"independent_option", "tile_independent"} {
			if strings.Contains(query, independent) {
				t.Errorf("independent query was re-run after editing Base: %s", query)
			}
		}
	}
	if !v.tiles[0].hasLoaded || !v.tiles[1].hasLoaded || !v.tiles[2].hasLoaded {
		t.Fatal("loaded tiles were not available after dependent re-query")
	}
}

func TestDashboardStaleTileCompletionDoesNotReleaseCurrentQuery(t *testing.T) {
	queryCount := 0
	v := newDashboardView(&dataSource{
		runFn: func(string) ([]map[string]any, error) {
			queryCount++
			return []map[string]any{{"count": fmt.Sprint(queryCount)}}, nil
		},
	}, "dashboard-stale-completion", "Stale completion", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.Update(bodySizeMsg{width: 80, height: 24})
	v.beginGeneration()

	runQuery := func(cmd tea.Cmd) dataMsg {
		t.Helper()
		var run func(tea.Cmd) dataMsg
		run = func(cmd tea.Cmd) dataMsg {
			if cmd == nil {
				t.Fatal("query command is nil")
			}
			switch msg := cmd().(type) {
			case tea.BatchMsg:
				if len(msg) != 1 {
					t.Fatalf("query batch has %d commands, want one", len(msg))
				}
				return run(msg[0])
			case dataMsg:
				return msg
			default:
				t.Fatalf("query command returned %T, want dataMsg", msg)
				return dataMsg{}
			}
		}
		return run(cmd)
	}

	firstResult := runQuery(v.dispatchPendingVarsOrTiles())
	v.Update(firstResult)
	state := v.tiles[0]
	state.hasLoaded = false
	state.records = nil
	secondResult := runQuery(v.scheduleVisibleTiles(nil))
	if !state.loading || v.inFlight != 1 {
		t.Fatalf("second query state: loading=%t inFlight=%d, want true/1", state.loading, v.inFlight)
	}

	firstResult.records = []map[string]any{{"count": "stale"}}
	v.Update(firstResult)
	if !state.loading || v.inFlight != 1 || state.hasLoaded || len(state.records) != 0 {
		t.Fatalf("stale completion changed current query state: loading=%t inFlight=%d loaded=%t records=%v",
			state.loading, v.inFlight, state.hasLoaded, state.records)
	}

	v.Update(secondResult)
	if state.loading || v.inFlight != 0 || !state.hasLoaded ||
		catalog.Str(state.records[0], "count") != "2" {
		t.Fatalf("current completion was not consumed: loading=%t inFlight=%d loaded=%t records=%v",
			state.loading, v.inFlight, state.hasLoaded, state.records)
	}
}

func TestDashboardRefreshUsesSegmentAwareVariableFingerprints(t *testing.T) {
	previousNow := catalog.Now
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	optionsByRun := [][]map[string]any{
		{{"option": "old-value"}},
		{{"option": "new-value"}},
		{{"option": "new-value"}, {"option": "other-value"}},
		{{"option": "new-value"}, {"option": "other-value"}},
	}
	var variableOptions []exec.DQLExecuteOptions
	v := newDashboardView(&dataSource{
		segments: []exec.FilterSegmentRef{{
			ID: "global-segment",
			Variables: []exec.FilterSegmentVariable{
				{Name: "environment", Values: []string{"old"}},
			},
		}},
		runOptionsFn: func(_ context.Context, dql string, opts exec.DQLExecuteOptions) ([]map[string]any, error) {
			if strings.Contains(dql, "fields option") {
				variableOptions = append(variableOptions, opts)
				idx := len(variableOptions) - 1
				return optionsByRun[idx], nil
			}
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-segment-options", "Segment options", nil, catalog.DefaultTimeframe)
	v.doc = &catalog.DashboardDoc{
		Settings: catalog.DashboardSettings{
			DefaultSegments: catalog.DashboardSegmentsConfig{
				Enabled: true,
				Value: []catalog.DashboardSegmentRef{{
					ID: "dashboard-default-segment",
					Variables: []catalog.DashboardSegmentVariable{
						{Name: "zone", Values: []string{"north"}},
					},
				}},
			},
		},
		Variables: []catalog.DashboardVariable{{
			Key:   "Scope",
			Type:  "query",
			Input: "fetch spans | fields option",
		}},
		Tiles: map[string]catalog.DashboardTile{
			"1": {Type: "data", Title: "Scoped", Query: "fetch spans | filter scope == $Scope | fields count", Visualization: "singleValue"},
		},
		Layouts: map[string]catalog.DashboardLayout{"1": {X: 0, Y: 0, W: 24, H: 1}},
	}
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()
	driveCmd(v, v.dispatchPendingVarsOrTiles())

	assertVariableSegments := func(index int, want []exec.FilterSegmentRef) {
		t.Helper()
		if index >= len(variableOptions) {
			t.Errorf("variable query options recorded %d times, need index %d", len(variableOptions), index)
			return
		}
		if got := variableOptions[index].Segments; !reflect.DeepEqual(got, want) {
			t.Errorf("variable query segment options = %+v, want %+v", got, want)
		}
	}
	segments := func(globalID, environment string) []exec.FilterSegmentRef {
		return []exec.FilterSegmentRef{
			{
				ID: globalID,
				Variables: []exec.FilterSegmentVariable{
					{Name: "environment", Values: []string{environment}},
				},
			},
			{
				ID: "dashboard-default-segment",
				Variables: []exec.FilterSegmentVariable{
					{Name: "zone", Values: []string{"north"}},
				},
			},
		}
	}
	assertVariableSegments(0, segments("global-segment", "old"))
	if got := v.varByKey["Scope"].selected; !reflect.DeepEqual(got, []string{"old-value"}) {
		t.Errorf("initial query-variable selection = %v, want old-value", got)
	}

	v.ds.segments = []exec.FilterSegmentRef{{
		ID: "global-segment",
		Variables: []exec.FilterSegmentVariable{
			{Name: "environment", Values: []string{"new"}},
		},
	}}
	driveCmd(v, v.Refresh())
	if len(variableOptions) != 2 {
		t.Errorf("segment binding change ran %d variable queries, want 2 total", len(variableOptions))
	}
	assertVariableSegments(1, segments("global-segment", "new"))
	if got := v.varByKey["Scope"].selected; !reflect.DeepEqual(got, []string{"new-value"}) {
		t.Errorf("selection after segment change = %v, want new-value", got)
	}

	v.ds.segments = []exec.FilterSegmentRef{{
		ID: "global-segment-next",
		Variables: []exec.FilterSegmentVariable{
			{Name: "environment", Values: []string{"next"}},
		},
	}}
	driveCmd(v, v.Refresh())
	if len(variableOptions) != 3 {
		t.Errorf("segment ID change ran %d variable queries, want 3 total", len(variableOptions))
	}
	assertVariableSegments(2, segments("global-segment-next", "next"))
	if got := v.varByKey["Scope"].selected; !reflect.DeepEqual(got, []string{"new-value"}) {
		t.Errorf("refresh discarded a selection still in the options: %v", got)
	}

	now = now.Add(time.Second)
	before := len(variableOptions)
	driveCmd(v, v.Refresh())
	if got := len(variableOptions); got != before {
		t.Errorf("plain refresh re-ran a resolved query variable: count %d -> %d", before, got)
	}

	v.tf = catalog.Timeframe{Label: "3h", Dur: 3 * time.Hour}
	driveCmd(v, v.Refresh())
	if len(variableOptions) != before+1 {
		t.Errorf("timeframe definition change ran %d variable queries, want %d", len(variableOptions), before+1)
	}
}

func TestDashboardVariableEditRequeriesTransitiveDependents(t *testing.T) {
	pinSnapshotClock(t)
	var queries []string
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			queries = append(queries, dql)
			switch {
			case strings.Contains(dql, "first_option"):
				return []map[string]any{{"first_option": "first-value"}}, nil
			case strings.Contains(dql, "second_option"):
				return []map[string]any{{"second_option": "second-value"}}, nil
			case strings.Contains(dql, "independent_option"):
				return []map[string]any{{"independent_option": "independent-value"}}, nil
			default:
				return []map[string]any{{"count": "1"}}, nil
			}
		},
	}, "dashboard-synthetic-variable-closure", "Variable closure", nil, catalog.DefaultTimeframe)
	v.doc = &catalog.DashboardDoc{
		Variables: []catalog.DashboardVariable{
			{Key: "Base", Type: "text", DefaultValue: catalog.DashboardValue{"alpha"}},
			{Key: "First", Type: "query", Input: `fetch spans | filter region == $Base | fields first_option`},
			{Key: "Second", Type: "query", Input: `fetch spans | filter first == $First | fields second_option`},
			{Key: "Independent", Type: "query", Input: `fetch spans | fields independent_option`},
		},
		Tiles: map[string]catalog.DashboardTile{
			"1": {Type: "data", Title: "Dependent", Query: `fetch spans | filter second == $Second | fields tile_dependent`, Visualization: "singleValue"},
			"2": {Type: "data", Title: "Independent", Query: `fetch spans | filter independent == $Independent | fields tile_independent`, Visualization: "singleValue"},
		},
		Layouts: map[string]catalog.DashboardLayout{
			"1": {X: 0, Y: 0, W: 12, H: 1},
			"2": {X: 12, Y: 0, W: 12, H: 1},
		},
	}
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()
	driveCmd(v, v.dispatchPendingVarsOrTiles())

	before := len(queries)
	v.varByKey["Base"].selected = []string{"beta"}
	driveCmd(v, v.recomputeAfterVarChange("Base"))
	updated := queries[before:]
	for _, needle := range []string{"region == \"beta\"", "first_option", "second_option", "tile_dependent"} {
		if !strings.Contains(strings.Join(updated, "\n"), needle) {
			t.Errorf("transitive dependent work omitted %q: %v", needle, updated)
		}
	}
	for _, needle := range []string{"independent_option", "tile_independent"} {
		if strings.Contains(strings.Join(updated, "\n"), needle) {
			t.Errorf("independent query was reissued for %q: %v", needle, updated)
		}
	}
	if len(updated) != 3 {
		t.Errorf("variable edit issued %d queries, want 3 transitive dependent queries: %v", len(updated), updated)
	}
}

func TestDashboardApplyDefaultSelectionKeepsAvailableChoice(t *testing.T) {
	vs := &dashVarState{
		def: catalog.DashboardVariable{
			Key: "Choice", Type: "query", DefaultValue: catalog.DashboardValue{"fallback"},
		},
		options:  []string{"old-value", "fallback"},
		selected: []string{"old-value"},
	}
	applyDefaultSelection(vs)
	if !reflect.DeepEqual(vs.selected, []string{"old-value"}) {
		t.Fatalf("selection = %v, want the still-available old-value", vs.selected)
	}
}

func TestDashboardApplyDefaultSelectionRetainsAllOnRefresh(t *testing.T) {
	multipleEnabled := true
	all := &dashVarState{
		def:      catalog.DashboardVariable{Key: "All", Type: "query", Multiple: &multipleEnabled},
		options:  []string{"a", "b", "c"},
		selected: []string{"a", "b"},
		allSel:   true,
	}
	applyDefaultSelection(all)
	if !reflect.DeepEqual(all.selected, []string{"a", "b", "c"}) || !all.allSel {
		t.Errorf("All selection after refresh = %v, allSel=%t; want [a b c], true",
			all.selected, all.allSel)
	}

	partial := &dashVarState{
		def:      catalog.DashboardVariable{Key: "Partial", Type: "query", Multiple: &multipleEnabled},
		options:  []string{"a", "c"},
		selected: []string{"a"},
	}
	applyDefaultSelection(partial)
	if !reflect.DeepEqual(partial.selected, []string{"a"}) || partial.allSel {
		t.Errorf("partial selection after refresh = %v, allSel=%t; want [a], false",
			partial.selected, partial.allSel)
	}
}

func TestDashboardApplyDefaultSelectionDoesNotPromotePartialSelection(t *testing.T) {
	multipleEnabled := true
	vs := &dashVarState{
		def:      catalog.DashboardVariable{Key: "Segments", Type: "query", Multiple: &multipleEnabled},
		options:  []string{"api", "worker"},
		selected: []string{"api"},
	}
	for _, step := range []struct {
		name    string
		options []string
	}{
		{name: "initial scope", options: []string{"api", "worker"}},
		{name: "narrowed scope", options: []string{"api"}},
		{name: "widened scope", options: []string{"api", "worker"}},
	} {
		t.Run(step.name, func(t *testing.T) {
			vs.options = step.options
			applyDefaultSelection(vs)
			if !reflect.DeepEqual(vs.selected, []string{"api"}) || vs.allSel {
				t.Errorf("selection = %v, allSel=%t; want [api], false",
					vs.selected, vs.allSel)
			}
		})
	}
}

func TestDashboardApplyDefaultSelectionKeepsUnavailableDeclaredDefaults(t *testing.T) {
	multipleEnabled := true
	single := &dashVarState{
		def:      catalog.DashboardVariable{Key: "Single", Type: "query", DefaultValue: catalog.DashboardValue{"declared-single"}},
		options:  []string{"available-single"},
		selected: []string{"stale-single"},
	}
	multiple := &dashVarState{
		def:      catalog.DashboardVariable{Key: "Multiple", Type: "query", Multiple: &multipleEnabled, DefaultValue: catalog.DashboardValue{"declared-multiple"}},
		options:  []string{"available-multiple"},
		selected: []string{"stale-multiple"},
	}

	applyDefaultSelection(single)
	applyDefaultSelection(multiple)

	if !reflect.DeepEqual(single.selected, []string{"declared-single"}) {
		t.Errorf("single selection = %v, want unavailable declared default", single.selected)
	}
	if !reflect.DeepEqual(multiple.selected, []string{"declared-multiple"}) {
		t.Errorf("multiple selection = %v, want unavailable declared default", multiple.selected)
	}
}

func TestDashboardVariableEditRedispatchesPendingQueriesAndIgnoresStaleResults(t *testing.T) {
	var queries []string
	v := newDashboardVariableTestView(t, func(dql string) ([]map[string]any, error) {
		queries = append(queries, dql)
		switch {
		case strings.Contains(dql, "dependent_option"):
			return []map[string]any{{"dependent_option": "dependent-service"}}, nil
		case strings.Contains(dql, "independent_option"):
			return []map[string]any{{"independent_option": "independent-service"}}, nil
		default:
			return []map[string]any{{"count": "1"}}, nil
		}
	})
	oldCommand := v.dispatchPendingVarsOrTiles()
	oldGeneration := v.seq
	if !v.varByKey["Dependent"].loading || !v.varByKey["Independent"].loading {
		t.Fatal("initial query variables were not dispatched")
	}

	v.varByKey["Base"].selected = []string{"beta"}
	currentCommand := v.recomputeAfterVarChange("Base")
	if v.seq == oldGeneration {
		t.Fatal("variable edit did not advance the generation")
	}
	if !v.varByKey["Dependent"].loading || !v.varByKey["Independent"].loading {
		t.Fatal("pending variable queries were not redispatched in the current generation")
	}
	_ = oldCommand

	v.Update(dataMsg{
		owner:   dashVarOwner{v: v, key: "Independent", dispatchID: v.varByKey["Independent"].loadingDispatchID},
		seq:     oldGeneration,
		records: []map[string]any{{"independent_option": "stale-result"}},
	})
	if !v.varByKey["Independent"].loading || v.varByKey["Independent"].resolved {
		t.Fatal("stale variable result changed current-generation state")
	}

	driveCmd(v, currentCommand)
	if !v.varByKey["Independent"].resolved || !v.varByKey["Dependent"].resolved {
		t.Fatal("current-generation variable queries did not resolve")
	}
	if len(queries) < 5 {
		t.Fatalf("current generation did not run both variable queries and visible tiles: %v", queries)
	}
	if !v.tiles[0].hasLoaded {
		t.Fatal("tile query was stranded after the variable edit")
	}
}

func TestDashboardVariableCyclesUseDefaultsAndStillRunTiles(t *testing.T) {
	var queries []string
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			queries = append(queries, dql)
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-cycle", "Synthetic cycle", nil, catalog.DefaultTimeframe)
	v.doc = &catalog.DashboardDoc{
		Variables: []catalog.DashboardVariable{
			{Key: "First", Type: "query", Input: `fetch spans | filter name == $Second`, DefaultValue: catalog.DashboardValue{"first-default"}},
			{Key: "Second", Type: "query", Input: `fetch spans | filter name == $First`, DefaultValue: catalog.DashboardValue{"second-default"}},
		},
		Tiles: map[string]catalog.DashboardTile{
			"1": {Type: "data", Title: "Cycle fallback", Query: `fetch spans | filter first == $First and second == $Second | fields count`, Visualization: "singleValue"},
		},
		Layouts: map[string]catalog.DashboardLayout{"1": {X: 0, Y: 0, W: 24, H: 1}},
	}
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()

	for key, want := range map[string]string{"First": "first-default", "Second": "second-default"} {
		vs := v.varByKey[key]
		if !vs.cycle || !vs.resolved || len(vs.selected) != 1 || vs.selected[0] != want {
			t.Errorf("cycle variable %s = %+v, want resolved default %q", key, vs, want)
		}
	}
	if !strings.Contains(ansi.Strip(v.renderVarsBar(120)), "cycle; default") {
		t.Fatal("variable bar did not display a cycle error notice")
	}

	driveCmd(v, v.dispatchPendingVarsOrTiles())
	if len(queries) != 1 || !strings.Contains(queries[0], `first == "first-default"`) ||
		!strings.Contains(queries[0], `second == "second-default"`) {
		t.Fatalf("cycle defaults were not used by the tile query: %v", queries)
	}
	if !v.tiles[0].hasLoaded {
		t.Fatal("cycle prevented the dashboard tile from running")
	}
}

func TestDashboardCycleDefaultsStayPinnedAfterTimeframeChange(t *testing.T) {
	tileQueries := 0
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			if strings.Contains(dql, "| fields count") {
				tileQueries++
			}
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-cycle-timeframe", "Synthetic cycle timeframe", nil, catalog.DefaultTimeframe)
	v.doc = &catalog.DashboardDoc{
		Variables: []catalog.DashboardVariable{
			{Key: "First", Type: "query", Input: `fetch spans | filter name == $Second`, DefaultValue: catalog.DashboardValue{"first-default"}},
			{Key: "Second", Type: "query", Input: `fetch spans | filter name == $First`, DefaultValue: catalog.DashboardValue{"second-default"}},
		},
		Tiles: map[string]catalog.DashboardTile{
			"1": {Type: "data", Title: "Cycle fallback", Query: `fetch spans | filter first == $First and second == $Second | fields count`, Visualization: "singleValue"},
		},
		Layouts: map[string]catalog.DashboardLayout{"1": {X: 0, Y: 0, W: 24, H: 1}},
	}
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()
	driveCmd(v, v.dispatchPendingVarsOrTiles())
	if tileQueries != 1 {
		t.Fatalf("initial tile queries = %d, want 1", tileQueries)
	}

	tf := catalog.DefaultTimeframe
	tf.Label = "synthetic-next-window"
	driveCmd(v, v.SetTimeframe(tf))

	if tileQueries != 2 || !v.tiles[0].hasLoaded {
		t.Fatalf("after timeframe change, tile queries = %d and loaded = %v; want 2 and true", tileQueries, v.tiles[0].hasLoaded)
	}
	for _, key := range []string{"First", "Second"} {
		if !v.varByKey[key].cycle || !v.varByKey[key].resolved {
			t.Errorf("cycle variable %s was not kept resolved: %+v", key, v.varByKey[key])
		}
	}
}

func dashboardQueryBudgetDoc(queryVarCount int) *catalog.DashboardDoc {
	variables := make([]catalog.DashboardVariable, 0, queryVarCount)
	for i := 1; i <= queryVarCount; i++ {
		variables = append(variables, catalog.DashboardVariable{
			Key:          fmt.Sprintf("Var%02d", i),
			Type:         "query",
			Input:        fmt.Sprintf("fetch spans | fields option_%02d", i),
			DefaultValue: catalog.DashboardValue{fmt.Sprintf("default_%02d", i)},
		})
	}
	return &catalog.DashboardDoc{
		Variables: variables,
		Tiles: map[string]catalog.DashboardTile{
			"1": {Type: "data", Title: "Independent tile", Query: "fetch spans | fields count", Visualization: "singleValue"},
		},
		Layouts: map[string]catalog.DashboardLayout{"1": {X: 0, Y: 0, W: 24, H: 1}},
	}
}

func TestDashboardVariableQueryBudgetSharesTenSlotsAndFallsBackAfterTen(t *testing.T) {
	var variableQueries int
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			if strings.Contains(dql, "fields option_") {
				variableQueries++
				return []map[string]any{{"option": "choice"}}, nil
			}
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-budget", "Synthetic budget", nil, catalog.DefaultTimeframe)
	v.doc = dashboardQueryBudgetDoc(12)
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()

	first := v.dispatchPendingVarsOrTiles()
	if first == nil {
		t.Fatal("initial dashboard work returned no command")
	}
	msg := first()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("initial dashboard command = %T, want a query batch", msg)
	}
	if len(batch) > maxConcurrentDashboardQueries || v.inFlight > maxConcurrentDashboardQueries {
		t.Fatalf("initial work scheduled %d commands and %d in flight, want at most %d",
			len(batch), v.inFlight, maxConcurrentDashboardQueries)
	}

	maxInFlight := v.inFlight
	var run func(tea.Cmd)
	run = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		if v.inFlight > maxInFlight {
			maxInFlight = v.inFlight
		}
		if v.inFlight > maxConcurrentDashboardQueries {
			t.Fatalf("dashboard has %d queries in flight, limit is %d", v.inFlight, maxConcurrentDashboardQueries)
		}
		result := cmd()
		if batch, ok := result.(tea.BatchMsg); ok {
			if len(batch) > maxConcurrentDashboardQueries {
				t.Fatalf("query batch has %d commands, limit is %d", len(batch), maxConcurrentDashboardQueries)
			}
			for _, sub := range batch {
				run(sub)
			}
			return
		}
		run(v.Update(result))
	}
	for _, sub := range batch {
		run(sub)
	}

	if maxInFlight > maxConcurrentDashboardQueries || v.inFlight != 0 {
		t.Fatalf("maximum in-flight = %d, final = %d; want <= %d and 0",
			maxInFlight, v.inFlight, maxConcurrentDashboardQueries)
	}
	if got := strings.Count(ansi.Strip(v.renderVarsBar(1000)), "budget; default"); got != 2 {
		t.Fatalf("variable bar has %d budget notices, want 2: %q", got, ansi.Strip(v.renderVarsBar(1000)))
	}
	if variableQueries != 10 {
		t.Fatalf("variable queries = %d, want exactly 10", variableQueries)
	}
}

func TestDashboardVariableAndTileQueriesShareTenSlots(t *testing.T) {
	v := newDashboardView(&dataSource{
		runFn: func(string) ([]map[string]any, error) {
			return []map[string]any{{"option": "choice"}, {"count": "1"}}, nil
		},
	}, "dashboard-synthetic-mixed-budget", "Synthetic mixed budget", nil, catalog.DefaultTimeframe)
	wantVariables := maxConcurrentDashboardQueries - 1
	v.doc = dashboardQueryBudgetDoc(wantVariables)
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 120, height: 36})
	v.beginGeneration()

	cmd := v.dispatchPendingVarsOrTiles()
	if cmd == nil {
		t.Fatal("initial dashboard work returned no command")
	}
	msg := cmd()
	batch, ok := msg.(tea.BatchMsg)
	if !ok {
		t.Fatalf("initial dashboard command = %T, want a mixed query batch", msg)
	}
	if len(batch) != maxConcurrentDashboardQueries || v.inFlight != maxConcurrentDashboardQueries {
		t.Fatalf("mixed work scheduled %d commands and %d in flight, want %d of each",
			len(batch), v.inFlight, maxConcurrentDashboardQueries)
	}
	var variables, tiles int
	for _, sub := range batch {
		result, ok := sub().(dataMsg)
		if !ok {
			t.Fatalf("query returned %T, want dataMsg", result)
		}
		switch result.owner.(type) {
		case dashVarOwner:
			variables++
		case dashTileOwner:
			tiles++
		}
	}
	if variables != wantVariables || tiles != 1 {
		t.Fatalf("mixed query batch has %d variable and %d tile queries, want %d and 1", variables, tiles, wantVariables)
	}
}

func TestDashboardScopeChangeInvalidatesOffscreenTileBeforeItRenders(t *testing.T) {
	var firstTileQueries int
	newScope := false
	v := newDashboardView(&dataSource{
		runFn: func(dql string) ([]map[string]any, error) {
			if strings.Contains(dql, `tile == "tile-01"`) {
				firstTileQueries++
				row := "old-scope-row"
				if newScope {
					row = "new-scope-row"
				}
				return []map[string]any{{"status": row}}, nil
			}
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-segment-refresh", "Synthetic segment refresh", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 42)
	firstTile := v.doc.Tiles["1"]
	firstTile.Visualization = "table"
	v.doc.Tiles["1"] = firstTile
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 80, height: 20})
	v.beginGeneration()
	driveCmd(v, v.dispatchPendingVarsOrTiles())
	if firstTileQueries != 1 || len(v.tiles[0].records) == 0 {
		t.Fatalf("initial tile query count = %d, records = %+v; want one loaded result", firstTileQueries, v.tiles[0].records)
	}

	driveCmd(v, v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}}))
	for _, idx := range v.visibleTileIndices() {
		if idx == 0 {
			t.Fatal("tile 1 remained in range after scrolling to the end")
		}
	}

	newScope = true
	v.ds.segments = []exec.FilterSegmentRef{{ID: "segment-synthetic-next"}}
	driveCmd(v, v.Refresh())
	if v.tiles[0].hasLoaded || len(v.tiles[0].records) != 0 {
		t.Fatalf("offscreen tile retained stale rows after scope change: loaded=%v records=%+v",
			v.tiles[0].hasLoaded, v.tiles[0].records)
	}
	if rendered := ansi.Strip(v.renderTileCard(0, 80, false)); strings.Contains(rendered, "old-scope-row") {
		t.Fatalf("stale offscreen rows still render after scope change: %q", rendered)
	}
	if got := len(v.tiles[0].segments); got != 1 || v.tiles[0].segments[0].ID != "segment-synthetic-next" {
		t.Fatalf("offscreen tile segments = %+v, want the new global segment", v.tiles[0].segments)
	}

	driveCmd(v, v.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'g'}}))
	if !v.tiles[0].hasLoaded || firstTileQueries != 2 {
		t.Fatalf("returning tile loaded=%v with %d queries; want a fresh second query", v.tiles[0].hasLoaded, firstTileQueries)
	}
	if !strings.Contains(ansi.Strip(v.renderTileCard(0, 80, false)), "new-scope-row") {
		t.Fatal("tile did not render the result for the new segment scope")
	}
}

func TestDashboardTileLoadFingerprintIncludesEffectiveOptions(t *testing.T) {
	base := &tileRenderState{
		dql:            "fetch spans",
		timeframeStart: "start",
		timeframeEnd:   "end",
		segments: []exec.FilterSegmentRef{{
			ID: "segment-synthetic",
			Variables: []exec.FilterSegmentVariable{{
				Name:   "environment",
				Values: []string{"staging"},
			}},
		}},
	}
	want := tileLoadFingerprint(base)
	clone := func() *tileRenderState {
		out := *base
		out.segments = append([]exec.FilterSegmentRef(nil), base.segments...)
		out.segments[0].Variables = append([]exec.FilterSegmentVariable(nil), base.segments[0].Variables...)
		out.segments[0].Variables[0].Values = append([]string(nil), base.segments[0].Variables[0].Values...)
		return &out
	}
	tests := []struct {
		name   string
		mutate func(*tileRenderState)
	}{
		{name: "DQL", mutate: func(st *tileRenderState) { st.dql = "fetch logs" }},
		{name: "timeframe start", mutate: func(st *tileRenderState) { st.timeframeStart = "other-start" }},
		{name: "timeframe end", mutate: func(st *tileRenderState) { st.timeframeEnd = "other-end" }},
		{name: "segment ID", mutate: func(st *tileRenderState) { st.segments[0].ID = "segment-other" }},
		{name: "segment variable", mutate: func(st *tileRenderState) { st.segments[0].Variables[0].Values[0] = "production" }},
		{name: "max records", mutate: func(st *tileRenderState) { st.entry.Tile.QuerySettings.MaxResultRecords = 25 }},
		{name: "scan limit", mutate: func(st *tileRenderState) { st.entry.Tile.QuerySettings.DefaultScanLimitGbytes = 2.5 }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st := clone()
			tc.mutate(st)
			if got := tileLoadFingerprint(st); got == want {
				t.Errorf("fingerprint did not change after changing %s", tc.name)
			}
		})
	}
}

func TestDashboardTileTimeframeFingerprintStaysStableWithinGeneration(t *testing.T) {
	previousNow := catalog.Now
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	v := newDashboardView(&dataSource{}, "dashboard-synthetic-generation-clock", "Generation clock", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.beginGeneration()
	t.Cleanup(func() {
		if v.generationCancel != nil {
			v.generationCancel()
		}
		if v.viewCancel != nil {
			v.viewCancel()
		}
	})
	v.prepareTileQueries()
	firstFingerprint := v.tiles[0].queryFingerprint

	now = now.Add(time.Second)
	v.prepareTileQueries()
	if got := v.tiles[0].queryFingerprint; got != firstFingerprint {
		t.Fatalf("tile fingerprint changed within one generation as the clock advanced: %q != %q",
			got, firstFingerprint)
	}
}

func TestDashboardSegmentRefreshDefersSuspendedViewUntilRestore(t *testing.T) {
	queryCount := 0
	v := newDashboardView(&dataSource{
		runFn: func(string) ([]map[string]any, error) {
			queryCount++
			return []map[string]any{{"count": "1"}}, nil
		},
	}, "dashboard-synthetic-suspended-segments", "Synthetic suspended segments", nil, catalog.DefaultTimeframe)
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.initVariables()
	v.Update(bodySizeMsg{width: 80, height: 20})
	v.beginGeneration()
	driveCmd(v, v.dispatchPendingVarsOrTiles())
	if queryCount != 1 {
		t.Fatalf("initial query count = %d, want 1", queryCount)
	}

	v.Suspend()
	a := &app{
		ds:     v.ds,
		stack:  []viewModel{&problemOverview{}},
		prev:   []viewModel{v},
		width:  80,
		height: 24,
	}
	driveCmd(v, a.applySegments([]SegmentOption{{UID: "segment-synthetic-refresh"}}))
	if queryCount != 1 || !v.suspended {
		t.Fatalf("segment refresh ran %d queries and suspended=%v; want 1 and true", queryCount, v.suspended)
	}

	_, restore := a.Update(key("-"))
	driveCmd(v, restore)
	if queryCount != 2 || v.suspended {
		t.Fatalf("restoring dashboard ran %d queries and suspended=%v; want 2 and false", queryCount, v.suspended)
	}
}

func TestDashboardRefreshCancelsPreviousGenerationContext(t *testing.T) {
	started := make(chan context.Context, 1)
	v := newDashboardView(&dataSource{
		runContextFn: func(ctx context.Context, _ string) ([]map[string]any, error) {
			started <- ctx
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}, "dashboard-synthetic-cancel", "Synthetic cancel", nil, catalog.DefaultTimeframe)
	defer func() {
		if v.generationCancel != nil {
			v.generationCancel()
		}
		v.viewCancel()
	}()
	v.doc = syntheticDashboardDoc(t, 1)
	v.buildTiles()
	v.Update(bodySizeMsg{width: 80, height: 20})

	first := v.Refresh()
	if first == nil {
		t.Fatal("first refresh returned no tile query")
	}
	go first()
	var oldContext context.Context
	select {
	case oldContext = <-started:
	case <-time.After(time.Second):
		t.Fatal("tile query did not start")
	}

	oldGeneration := v.seq
	_ = v.Refresh()
	if v.seq == oldGeneration {
		t.Fatal("refresh did not start a new generation")
	}
	select {
	case <-oldContext.Done():
	default:
		t.Fatal("refresh did not cancel the previous generation context")
	}
}
