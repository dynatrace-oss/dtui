package tui

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"weak"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

type dashboardWeakFixture struct {
	app       *app
	dashboard weak.Pointer[dashboardView]
}

func TestDashboardViewIsReleasedAfterPreviousStackIsReplaced(t *testing.T) {
	fixture := driveDashboardToPreviousStack(t)
	for range 3 {
		runtime.GC()
	}
	if got := fixture.dashboard.Value(); got != nil {
		t.Fatal("dashboard view remains reachable after a.prev was replaced")
	}
	runtime.KeepAlive(fixture.app)
}

func TestDashboardViewIsReleasedAfterStackTruncation(t *testing.T) {
	fixture := driveDashboardToTruncatedStack(t)
	for range 3 {
		runtime.GC()
	}
	if got := fixture.dashboard.Value(); got != nil {
		t.Fatal("dashboard view remains reachable after the truncated stack was replaced")
	}
	runtime.KeepAlive(fixture.app)
}

func TestAppMinusAfterEscRestoresDashboard(t *testing.T) {
	a := testApp(t, "dashboards")
	dashboard := newDashboardView(a.ds, "dashboard-synthetic-toggle", "Synthetic toggle", nil, a.tf)
	dashboard.doc = &catalog.DashboardDoc{
		Tiles:   map[string]catalog.DashboardTile{},
		Layouts: map[string]catalog.DashboardLayout{},
	}
	a.stack = append(a.stack, dashboard)

	_, _ = a.Update(key("esc"))
	if !dashboard.suspended || !viewStackContains(a.prev, dashboard) {
		t.Fatal("Esc did not suspend and retain the dashboard in the previous stack")
	}

	_, _ = a.Update(key("-"))
	if a.top() != dashboard {
		t.Fatalf("'-' restored %T, want the dashboard", a.top())
	}
}

func driveDashboardToPreviousStack(t *testing.T) dashboardWeakFixture {
	t.Helper()

	doc, err := json.Marshal(map[string]any{
		"version": 21,
		"tiles": map[string]any{
			"1": map[string]any{
				"type": "markdown", "title": "Synthetic markdown",
				"content": "# Synthetic dashboard\n\nA small **markdown** tile.",
			},
			"2": map[string]any{
				"type": "data", "title": "Synthetic data one",
				"query":         "fetch synthetic.dashboard | fields value",
				"visualization": "singleValue",
				"visualizationSettings": map[string]any{
					"singleValue": map[string]any{"recordField": "value"},
				},
			},
			"3": map[string]any{
				"type": "data", "title": "Synthetic data two",
				"query":         "fetch synthetic.dashboard | fields payload",
				"visualization": "singleValue",
				"visualizationSettings": map[string]any{
					"singleValue": map[string]any{"recordField": "payload"},
				},
			},
		},
		"layouts": map[string]any{
			"1": map[string]any{"x": 0, "y": 0, "w": 24, "h": 4},
			"2": map[string]any{"x": 0, "y": 4, "w": 24, "h": 1},
			"3": map[string]any{"x": 0, "y": 5, "w": 24, "h": 1},
		},
	})
	if err != nil {
		t.Fatalf("marshal synthetic retention dashboard: %v", err)
	}

	a := testApp(t, "dashboards")
	a.ds.sources = map[string]Source{
		"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
			return []map[string]any{{
				"id": id, "name": "Synthetic retention dashboard", "content": string(doc),
			}}, nil
		},
	}
	largeRecords := make([]map[string]any, 96)
	for i := range largeRecords {
		largeRecords[i] = map[string]any{
			"value":   "synthetic-value",
			"payload": strings.Repeat("synthetic-record-", 1024),
			"ordinal": i,
		}
	}
	a.ds.runFn = func(string) ([]map[string]any, error) {
		return largeRecords, nil
	}
	seedRows(t, a, []map[string]any{{
		"id": "dashboard-synthetic-retention", "name": "Synthetic retention dashboard",
		"type": "dashboard",
	}})

	_, enterCmd := a.Update(key("enter"))
	enterMessages := collectDashboardAppCommandMessages(enterCmd)
	var navMsg tea.Msg
	for _, msg := range enterMessages {
		if _, ok := msg.(dashboardMsg); ok {
			navMsg = msg
			break
		}
	}
	if navMsg == nil {
		t.Fatal("Enter did not return a dashboard navigation message")
	}
	_, loadCmd := a.Update(navMsg)
	loadMessages := collectDashboardAppCommandMessages(loadCmd)
	var docMsg tea.Msg
	for _, msg := range loadMessages {
		if m, ok := msg.(dataMsg); ok {
			if _, isDoc := m.owner.(dashDocOwner); isDoc {
				docMsg = m
				break
			}
		}
	}
	if docMsg == nil {
		t.Fatal("dashboard document source returned no data message")
	}
	_, tileAndRenderCmd := a.Update(docMsg)
	lateResults := collectDashboardAppCommandMessages(tileAndRenderCmd)

	dashboard, ok := a.top().(*dashboardView)
	if !ok || dashboard.doc == nil {
		t.Fatalf("loaded top view = %T, want a loaded dashboardView", a.top())
	}
	if dashboard.inFlight == 0 || dashboard.markdownInFlight == 0 {
		t.Fatalf("pre-Esc jobs = query:%d markdown:%d; want both in flight",
			dashboard.inFlight, dashboard.markdownInFlight)
	}
	dashboardWeak := weak.Make(dashboard)

	if _, cmd := a.Update(key("esc")); cmd != nil {
		t.Fatalf("Esc returned a command after leaving the dashboard: %T", cmd)
	}
	if !dashboard.suspended {
		t.Fatal("dashboard was not suspended after Esc")
	}
	if !viewStackContains(a.prev, dashboard) || viewStackContains(a.stack, dashboard) {
		t.Fatal("plain Esc did not retain the dashboard only in a.prev")
	}

	lateQueries, lateRenders := 0, 0
	for _, msg := range lateResults {
		switch msg.(type) {
		case dataMsg:
			lateQueries++
		case markdownRenderMsg:
			lateRenders++
		default:
			continue
		}
		if _, cmd := a.Update(msg); cmd != nil {
			t.Errorf("late %T returned a command after leaving the dashboard", msg)
		}
	}
	if lateQueries == 0 || lateRenders == 0 {
		t.Fatalf("late results = %d tile queries, %d Markdown renders; want both",
			lateQueries, lateRenders)
	}
	if dashboard.inFlight != 0 || dashboard.markdownInFlight != 0 {
		t.Fatalf("late results left jobs in flight: query:%d markdown:%d",
			dashboard.inFlight, dashboard.markdownInFlight)
	}

	_, _ = a.Update(NavigateMsg{Target: "hosts"})
	if viewStackContains(a.stack, dashboard) || viewStackContains(a.prev, dashboard) {
		t.Fatal("normal navigation retained the dashboard in either stack")
	}
	dashboard = nil

	return dashboardWeakFixture{app: a, dashboard: dashboardWeak}
}

func driveDashboardToTruncatedStack(t *testing.T) dashboardWeakFixture {
	t.Helper()
	a := testApp(t, "problems")
	seedRows(t, a, []map[string]any{{"facet_test": "synthetic"}})
	target := a.top().(*tableView)
	dashboard := newDashboardView(a.ds, "dashboard-synthetic-truncation", "Synthetic truncation", nil, a.tf)
	covered := newHomeView(a.ds, a.tf)
	a.stack = []viewModel{target, dashboard, covered}
	dashboardWeak := weak.Make(dashboard)

	_, _ = a.Update(applyFacetMsg{field: "facet_test", value: "synthetic"})
	if a.top() != target || viewStackContains(a.stack, dashboard) {
		t.Fatal("facet action did not truncate the stack to its target table")
	}
	_, _ = a.Update(NavigateMsg{Target: "hosts"})
	if viewStackContains(a.stack, dashboard) || viewStackContains(a.prev, dashboard) {
		t.Fatal("normal navigation retained the truncated dashboard in either stack")
	}

	dashboard = nil
	return dashboardWeakFixture{app: a, dashboard: dashboardWeak}
}

func collectDashboardAppCommandMessages(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	switch m := msg.(type) {
	case tea.BatchMsg:
		var out []tea.Msg
		for _, sub := range m {
			out = append(out, collectDashboardAppCommandMessages(sub)...)
		}
		return out
	case spinnerTickMsg, refreshTickMsg:
		return nil
	default:
		return []tea.Msg{m}
	}
}

func viewStackContains(stack []viewModel, target viewModel) bool {
	for _, view := range stack {
		if view == target {
			return true
		}
	}
	return false
}
