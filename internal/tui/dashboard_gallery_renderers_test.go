package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestDashboardRendererFamilies(t *testing.T) {
	pinSnapshotClock(t)
	doc := dashboardGalleryDoc(t)
	cases := []struct {
		id   string
		want []string
	}{
		{"2", []string{"42.5"}},
		{"3", []string{"12"}},
		{"4", []string{"▲", "%"}},
		{"5", []string{"104"}},
		{"6", []string{"64"}},
		{"8", []string{"of 100 %"}},
		{"9", []string{}},
		{"10", []string{}},
		{"11", []string{}},
		{"12", []string{"lo", "hi", "avg"}},
		{"13", []string{"checkout", "synthetic"}},
		{"14", []string{"checkout"}},
		{"15", []string{"check"}},
		{"16", []string{"payme"}},
		{"17", []string{"payments", "0.3%"}},
		{"18", []string{"60", "Other"}},
		{"19", []string{"total", "◉"}},
		{"20", []string{"1."}},
		{"21", []string{"⬢"}},
		{"22", []string{"count", "1ms"}},
		{"23", []string{"23:00", "ERROR"}},
		{"24", []string{}},
		{"25", []string{"avg ms", "spans"}},
		{"26", []string{"checkout"}},
		{"27", []string{"map → table", "SYN"}},
		{"28", []string{"map → table", "Northport"}},
		{"29", []string{"map → table", "75"}},
		{"30", []string{"map → table", "→"}},
		{"31", []string{"LOGLEVEL", "SYNTHETIC sample"}},
		{"32", []string{`"service"`, "nested"}},
		{"33", []string{"record 1/2", "first"}},
		{"34", []string{"record 1/1", "detail"}},
		{"35", []string{"JavaScript not executed"}},
		{"36", []string{"analysis is not executed"}},
		{"37", []string{"analysis is not executed"}},
		{"38", []string{"analysis is not executed"}},
		{"39", []string{"SLO-SYNTHETIC-01"}},
		{"40", []string{"checkout"}},
		{"41", []string{"123"}},
		{"42", []string{"2"}},
		{"43", []string{"1"}},
		{"44", []string{"synthetic query error"}},
		{"45", []string{"no data"}},
		{"47", []string{"fallback"}},
	}
	for _, tt := range cases {
		t.Run(tt.id, func(t *testing.T) {
			entry := doc.OrderedTiles()[mustTileIndex(t, doc, tt.id)]
			records, err := dashboardGalleryRun(doc.QueryForTile(entry.Tile))
			st := &tileRenderState{entry: entry, records: records, hasLoaded: true, err: err}
			lines := renderTileBody(st, 100, 30, true)
			got := ansi.Strip(strings.Join(lines, "\n"))
			if strings.TrimSpace(got) == "" {
				t.Fatal("renderer returned empty output")
			}
			if len(tt.want) == 0 && len(got) < 10 {
				t.Errorf("chart renderer output is unexpectedly short: %q", got)
			}
			for _, want := range tt.want {
				if !strings.Contains(got, want) {
					t.Errorf("renderer output missing %q:\n%s", want, got)
				}
			}
			if entry.Tile.Visualization == "futureVisualization" && !strings.Contains(tileVizBadge(entry.Tile), "unsupported viz") {
				t.Errorf("unknown visualization badge = %q", tileVizBadge(entry.Tile))
			}
		})
	}
}
