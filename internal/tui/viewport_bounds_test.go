package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardListAndViewFitTerminalBounds(t *testing.T) {
	sizes := []struct {
		width  int
		height int
	}{
		{width: 120, height: 40},
		{width: 80, height: 24},
	}
	metadata := strings.Repeat("synthetic-metadata-", 256)

	for _, size := range sizes {
		t.Run(fmt.Sprintf("dashboards-list-%dx%d", size.width, size.height), func(t *testing.T) {
			a := testApp(t, "dashboards")
			rows := make([]map[string]any, 12)
			for i := range rows {
				rows[i] = map[string]any{
					"id":       fmt.Sprintf("dashboard-synthetic-%03d-%s", i, metadata),
					"name":     metadata,
					"owner":    metadata,
					"shared":   "false",
					"modified": "2026-12-14T12:00:00Z",
					"version":  strings.Repeat("148", 128),
					"tags":     []any{metadata},
				}
			}
			seedRows(t, a, rows)
			_, _ = a.Update(tea.WindowSizeMsg{Width: size.width, Height: size.height})
			view := a.top().(*tableView)
			assertFrameFitsTerminal(t, "dashboards list", view.View(size.width, size.height), size.width, size.height)
		})

		t.Run(fmt.Sprintf("dashboard-%dx%d", size.width, size.height), func(t *testing.T) {
			v := newDashboardView(
				&dataSource{},
				"dashboard-synthetic-bounds",
				metadata,
				map[string]any{"owner": metadata, "version": strings.Repeat("148", 128)},
				catalog.DefaultTimeframe,
			)
			v.doc = syntheticDashboardDoc(t, 2)
			for id, tile := range v.doc.Tiles {
				tile.Title = metadata
				v.doc.Tiles[id] = tile
			}
			v.buildTiles()
			for _, tile := range v.tiles {
				tile.hasLoaded = true
				tile.records = []map[string]any{{"count": metadata, "value": metadata}}
			}
			assertFrameFitsTerminal(t, "dashboard", v.View(size.width, size.height), size.width, size.height)
		})
	}
}

func assertFrameFitsTerminal(t *testing.T, label, frame string, width, height int) {
	t.Helper()
	lines := strings.Split(frame, "\n")
	if len(lines) > height {
		t.Errorf("%s rendered %d lines at height %d", label, len(lines), height)
	}
	for i, line := range lines {
		if cells := ansi.StringWidth(line); cells > width {
			t.Errorf("%s line %d is %d cells wide at width %d", label, i+1, cells, width)
		}
	}
}
