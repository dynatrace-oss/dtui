package tui

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/exec"

	"gopkg.in/yaml.v3"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func dashboardGalleryApp(t *testing.T) *app {
	t.Helper()
	raw, err := os.ReadFile("testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	a := testApp(t, "dashboards")
	a.opts.Environment = "https://synthetic.example.invalid"
	a.ds.sources = map[string]Source{
		"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
			return []map[string]any{{"id": id, "name": "Synthetic gallery", "content": string(raw)}}, nil
		},
	}
	a.ds.runFn = dashboardGalleryRun
	seedRows(t, a, []map[string]any{{
		"id": "dashboard-synthetic-001", "name": "Synthetic gallery", "type": "dashboard", "shared": false,
	}})
	return a
}

func pressGallery(a *app, msg tea.KeyMsg) {
	_, cmd := a.Update(msg)
	driveGalleryAppCmd(a, cmd)
}

func assertDashboardGallerySnapshots(t *testing.T, prefix string, a *app) {
	t.Helper()
	for _, size := range snapshotSizes {
		_, cmd := a.Update(tea.WindowSizeMsg{Width: size.w, Height: size.h})
		driveGalleryAppCmd(a, cmd)
		_ = screen(a)
		if dashboard, ok := a.top().(*dashboardView); ok {
			driveGalleryAppCmd(a, dashboard.Update(spinnerTickMsg{}))
		}
		assertSnapshot(t, fmt.Sprintf("%s-%dx%d", prefix, size.w, size.h), screen(a))
	}
}

func TestDashboardGallerySnapshots(t *testing.T) {
	pinSnapshotClock(t)
	a := dashboardGalleryApp(t)
	v := openGalleryInApp(t, a)

	assertDashboardGallerySnapshots(t, "dashboard-gallery-grid-top", a)
	pressGallery(a, key("G"))
	assertDashboardGallerySnapshots(t, "dashboard-gallery-grid-end", a)

	v.focus = 1
	pressGallery(a, key("enter"))
	assertDashboardGallerySnapshots(t, "dashboard-gallery-zoom", a)
	pressGallery(a, key("esc"))
	pressGallery(a, key("v"))
	assertDashboardGallerySnapshots(t, "dashboard-gallery-picker", a)
	pressGallery(a, key("esc"))

	v.focus = 1
	pressGallery(a, tea.KeyMsg{Type: tea.KeyCtrlQ})
	assertDashboardGallerySnapshots(t, "dashboard-gallery-dql", a)

	gallery := v
	driveCmd(gallery, gallery.Update(bodySizeMsg{width: 160, height: 46}))
	for i := range gallery.tiles {
		gallery.focus = i
		gallery.zoomed = true
		driveCmd(gallery, gallery.scheduleVisibleTiles(nil))
		driveCmd(gallery, gallery.Update(spinnerTickMsg{}))
	}
	gallery.focus = 0
	gallery.scrollY = 0
	gallery.zoomScroll = 0
	if gallery.Busy() {
		t.Fatal("gallery dashboard still has pending tiles")
	}
	for i, entry := range gallery.doc.OrderedTiles() {
		if dashboardGallerySlugs[i] == "loading" {
			gallery.tiles[i].loading = true
			gallery.tiles[i].hasLoaded = false
		}
		gallery.focus = i
		gallery.zoomed = true
		gallery.zoomScroll = 0
		_ = gallery.View(100, 30)
		driveCmd(gallery, gallery.Update(spinnerTickMsg{}))
		assertSnapshot(t, "dashboard-tile-"+dashboardGallerySlugs[i]+"-zoom-100x30",
			ansi.Strip(gallery.View(100, 30)))
		if dashboardGallerySlugs[i] == "line-multi-legend" || dashboardGallerySlugs[i] == "area-series" {
			assertSnapshot(t, "dashboard-tile-"+dashboardGallerySlugs[i]+"-zoom-160x50",
				ansi.Strip(gallery.View(160, 50)))
		}
		gallery.zoomed = false
		layout := entry.Layout
		if layout.W <= 0 {
			layout.W = 24
		}
		cardW := max(1, layout.W*160/24)
		card := dashboardTileCardForSnapshot(gallery, i, cardW)
		assertSnapshot(t, "dashboard-tile-"+dashboardGallerySlugs[i]+"-grid-160x50",
			card)
	}
}

func dashboardTileCardForSnapshot(v *dashboardView, index, width int) string {
	viewWidth, viewHeight := v.width, v.height
	v.width, v.height = 0, 0
	card := v.renderTileCard(index, width, false)
	if strings.Contains(ansi.Strip(card), "rendering markdown…") {
		driveCmd(v, v.drainMarkdownJobs())
		card = v.renderTileCard(index, width, false)
	}
	v.width, v.height = viewWidth, viewHeight
	return ansi.Strip(card)
}

func TestDashboardGalleryModelFlowAndReadOnlyBrowserHandoff(t *testing.T) {
	pinSnapshotClock(t)
	a := dashboardGalleryApp(t)
	var queries []string
	a.ds.runFn = func(dql string) ([]map[string]any, error) {
		queries = append(queries, dql)
		return dashboardGalleryRun(dql)
	}
	v := openGalleryInApp(t, a)
	pressGallery(a, key("G"))
	pressGallery(a, key("g"))
	pressGallery(a, key("l"))
	if v.focus != 1 {
		t.Fatalf("l focus = %d, want 1", v.focus)
	}
	pressGallery(a, key("j"))
	if v.focus != 2 {
		t.Fatalf("j focus = %d, want 2", v.focus)
	}
	pressGallery(a, key("k"))
	pressGallery(a, key("h"))
	if v.focus != 0 {
		t.Fatalf("k/h focus = %d, want 0", v.focus)
	}
	pressGallery(a, key("enter"))
	if !v.zoomed {
		t.Fatal("enter did not zoom the focused tile")
	}
	pressGallery(a, key("esc"))
	if v.zoomed {
		t.Fatal("escape did not return from zoom")
	}
	tileQuery := func() string {
		for i := len(queries) - 1; i >= 0; i-- {
			if strings.Contains(queries[i], "tile == \"variable-modifiers\"") {
				return queries[i]
			}
		}
		return ""
	}
	initial := tileQuery()
	for _, want := range []string{
		`service == "checkout"`,
		`array("synthetic", "staging")`,
		`"""timeout"""`,
		"`service.name`",
		"| limit 10",
	} {
		if !strings.Contains(initial, want) {
			t.Errorf("initial tile query missing %q:\n%s", want, initial)
		}
	}
	from, to := catalog.TimeframeBounds(v.tf, catalog.Now())
	for _, want := range []string{from, to} {
		if !strings.Contains(initial, want) {
			t.Errorf("initial tile query missing timeframe bound %q:\n%s", want, initial)
		}
	}

	selectVariable := func(name string) *dashVarState {
		vars := v.editableVisibleVars()
		idx := -1
		for i, state := range vars {
			if state.def.Key == name {
				idx = i
				break
			}
		}
		if idx < 0 {
			t.Fatalf("editable variable %q not found", name)
		}
		pressGallery(a, key("v"))
		for i := 0; i < idx; i++ {
			pressGallery(a, key("j"))
		}
		pressGallery(a, key("enter"))
		return vars[idx]
	}

	selectVariable("Service")
	pressGallery(a, key("j"))
	pressGallery(a, key("enter"))
	pressGallery(a, key("G"))
	if got := tileQuery(); !strings.Contains(got, `service == "payments"`) {
		t.Errorf("query variable change was not substituted:\n%s", got)
	}

	selectVariable("Environment")
	pressGallery(a, key("a"))
	pressGallery(a, key("j"))
	pressGallery(a, key(" "))
	pressGallery(a, key("enter"))
	if got := tileQuery(); !strings.Contains(got, `array("staging")`) {
		t.Errorf("multi-value CSV variable change was not substituted:\n%s", got)
	}

	beforeTimeframe := len(queries)
	pressGallery(a, key("t"))
	pressGallery(a, key("1"))
	if a.tf.Label != "30m" {
		t.Fatalf("global timeframe = %q, want 30m", a.tf.Label)
	}
	if len(queries) <= beforeTimeframe {
		t.Fatal("global timeframe change did not re-query dashboard tiles")
	}
	afterTimeframe := tileQuery()
	from, to = catalog.TimeframeBounds(a.tf, catalog.Now())
	for _, want := range []string{from, to} {
		if !strings.Contains(afterTimeframe, want) {
			t.Errorf("global timeframe query missing %q:\n%s", want, afterTimeframe)
		}
	}

	v.focus = 0
	var opened []string
	a.opts.OpenURL = func(url string) error {
		opened = append(opened, url)
		return nil
	}
	pressGallery(a, key("o"))
	if len(opened) != 1 || !strings.Contains(opened[0], "/ui/apps/dynatrace.dashboards/dashboard/dashboard-synthetic-001") {
		t.Fatalf("browser handoff URLs = %v", opened)
	}
	for _, forbidden := range []string{"delete", "update", "edit"} {
		if strings.Contains(strings.ToLower(opened[0]), forbidden) {
			t.Errorf("browser handoff contains mutation route %q: %s", forbidden, opened[0])
		}
	}
	pressGallery(a, key("esc"))
	if _, ok := a.top().(*tableView); !ok {
		t.Fatalf("escape returned to %T, want dashboard list", a.top())
	}
}

func TestDashboardCtrlQCarriesTileSegments(t *testing.T) {
	a := dashboardGalleryApp(t)
	a.ds.segments = []exec.FilterSegmentRef{{ID: "segment-synthetic-global"}}
	v := openGalleryInApp(t, a)
	v.focus = mustTileIndex(t, v.doc, "43")
	tile := v.tiles[v.focus]
	segments := append([]exec.FilterSegmentRef(nil), tile.segments...)
	if len(segments) != 2 || segments[0].ID != "segment-synthetic-global" ||
		segments[1].ID != "segment-synthetic-tile" || len(segments[1].Variables) != 1 ||
		segments[1].Variables[0].Name != "environment" || len(segments[1].Variables[0].Values) != 1 ||
		segments[1].Variables[0].Values[0] != "staging" {
		t.Fatalf("tile segments = %+v, want global + tile override", segments)
	}
	wantEcho := "dtctl query " + catalog.ShellSingleQuote(tile.dql) +
		" --default-timeframe-start " + catalog.ShellSingleQuote(tile.timeframeStart) +
		" --default-timeframe-end " + catalog.ShellSingleQuote(tile.timeframeEnd) +
		" -S 'segment-synthetic-global' -S 'segment-synthetic-tile?environment=staging'"
	if got := v.Echo(); got != wantEcho {
		t.Fatalf("dashboard copied command = %q, want %q", got, wantEcho)
	}

	pressGallery(a, tea.KeyMsg{Type: tea.KeyCtrlQ})
	qv, ok := a.top().(*queryView)
	if !ok {
		t.Fatalf("ctrl+q opened %T, want queryView", a.top())
	}
	if !qv.segmentsSet || len(qv.results.queryOptions.segments) != 2 {
		t.Fatalf("query view segment options = %+v", qv.results.queryOptions)
	}
	pressGallery(a, key("enter"))
	if got := qv.DQL(); !strings.Contains(got, `tile == "segments-override"`) || strings.Contains(got, "-S ") {
		t.Errorf("revealed DQL = %q, want raw tile DQL", got)
	}
	echo := qv.Echo()
	if echo != wantEcho {
		t.Errorf("revealed query echo = %q, want %q", echo, wantEcho)
	}
}

func TestDashboardCtrlQUsesEffectiveTileTimeframe(t *testing.T) {
	a := dashboardGalleryApp(t)
	v := openGalleryInApp(t, a)
	v.focus = mustTileIndex(t, v.doc, "42")
	tile := v.tiles[v.focus]
	if tile.timeframeStart == "" || tile.timeframeEnd == "" {
		t.Fatalf("tile timeframe bounds were not prepared: %+v", tile)
	}
	wantEcho := "dtctl query " + catalog.ShellSingleQuote(tile.dql) +
		" --default-timeframe-start " + catalog.ShellSingleQuote(tile.timeframeStart) +
		" --default-timeframe-end " + catalog.ShellSingleQuote(tile.timeframeEnd)
	for _, segment := range tile.segments {
		arg := segment.ID
		if len(segment.Variables) > 0 {
			bindings := make([]string, 0, len(segment.Variables))
			for _, variable := range segment.Variables {
				bindings = append(bindings, variable.Name+"="+strings.Join(variable.Values, ","))
			}
			arg += "?" + strings.Join(bindings, "&")
		}
		wantEcho += " -S " + catalog.ShellSingleQuote(arg)
	}
	if got := v.Echo(); got != wantEcho {
		t.Fatalf("dashboard copied command = %q, want %q", got, wantEcho)
	}

	pressGallery(a, tea.KeyMsg{Type: tea.KeyCtrlQ})
	qv, ok := a.top().(*queryView)
	if !ok {
		t.Fatalf("ctrl+q opened %T, want queryView", a.top())
	}
	opts := qv.results.queryOptions
	if opts == nil || opts.timeframeStart != tile.timeframeStart || opts.timeframeEnd != tile.timeframeEnd {
		t.Fatalf("query view timeframe options = %+v, want %s..%s", opts, tile.timeframeStart, tile.timeframeEnd)
	}
	pressGallery(a, key("enter"))
	if got := qv.Echo(); got != wantEcho {
		t.Errorf("revealed query echo = %q, want %q", got, wantEcho)
	}
}

func TestEchoQueryWithSegmentsPreservesDQLNewlinesAndQuotesArguments(t *testing.T) {
	dql := "fetch spans\n| filter message == \"it's synthetic\""
	segments := []exec.FilterSegmentRef{{
		ID: "segment-'synthetic",
		Variables: []exec.FilterSegmentVariable{{
			Name:   "environment",
			Values: []string{"staging"},
		}},
	}}
	got := (&dataSource{}).echoQueryWithSegments(dql, segments)
	want := "dtctl query " + catalog.ShellSingleQuote(dql) +
		" -S " + catalog.ShellSingleQuote("segment-'synthetic?environment=staging")
	if got != want || !strings.Contains(got, "\n| filter") {
		t.Errorf("echo = %q, want multiline POSIX-quoted command %q", got, want)
	}
}

func TestEchoQueryUsesLosslessYAMLForUnsafeSegmentBindings(t *testing.T) {
	dql := "fetch spans\n| filter service.name == \"synthetic\""
	segments := []exec.FilterSegmentRef{{
		ID: "segment-synthetic",
		Variables: []exec.FilterSegmentVariable{
			{Name: "services", Values: []string{"api,worker"}},
			{Name: "filter", Values: []string{"a&b"}},
			{Name: "prefix", Values: []string{" padded"}},
			{Name: "expression", Values: []string{"x=y"}},
		},
	}}
	got := (&dataSource{}).echoQueryWithSegments(dql, segments)
	segmentsYAML, err := dashboardSegmentsYAML(segments)
	if err != nil {
		t.Fatalf("marshal segment YAML: %v", err)
	}
	wantPrefix := "printf '%s\\n' " + catalog.ShellSingleQuote(segmentsYAML) + " | dtctl query "
	if !strings.HasPrefix(got, wantPrefix) {
		t.Fatalf("unsafe segment command does not pipe YAML: %q", got)
	}
	var roundTrip []exec.FilterSegmentRef
	if err := yaml.Unmarshal([]byte(segmentsYAML), &roundTrip); err != nil {
		t.Fatalf("unmarshal generated segment YAML: %v\n%s", err, segmentsYAML)
	}
	if !reflect.DeepEqual(roundTrip, segments) {
		t.Fatalf("segment YAML round-trip = %+v, want %+v", roundTrip, segments)
	}
	if !strings.Contains(got, " | dtctl query "+catalog.ShellSingleQuote(dql)) ||
		!strings.HasSuffix(got, " --segments-file -") {
		t.Fatalf("unsafe segment command does not preserve DQL and segments file: %q", got)
	}
	if strings.Contains(got, " -S ") {
		t.Fatalf("unsafe segment command mixed -S with --segments-file: %q", got)
	}
}

func TestEchoQueryKeepsInlineSafeSegments(t *testing.T) {
	segments := []exec.FilterSegmentRef{{
		ID: "segment-synthetic",
		Variables: []exec.FilterSegmentVariable{{
			Name:   "environment",
			Values: []string{"staging"},
		}},
	}}
	got := (&dataSource{}).echoQueryWithSegments("fetch spans", segments)
	if !strings.Contains(got, " -S 'segment-synthetic?environment=staging'") ||
		strings.Contains(got, "--segments-file") {
		t.Fatalf("inline-safe segment command = %q, want -S without a segments file", got)
	}
}
