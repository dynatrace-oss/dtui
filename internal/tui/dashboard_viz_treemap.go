package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderTreemapTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	_, valueField := pickCategoryValueCols(st.records)
	nodeField := ""
	if st.entry.Tile.VisualizationSettings.DataMapping != nil {
		nodeField = st.entry.Tile.VisualizationSettings.DataMapping.Nodes
	}
	if nodeField == "" {
		nodeField, _ = pickCategoryValueCols(st.records)
	}
	if valueField == "" || nodeField == "" {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	type item struct {
		name  string
		value float64
	}
	var items []item
	total, maxValue := 0.0, 0.0
	for _, rec := range st.records {
		value, ok := catalog.FloatValue(rec[valueField])
		if !ok || value < 0 {
			continue
		}
		name := catalog.SafeText(catalog.FormatValue(rec[nodeField]))
		items = append(items, item{name: name, value: value})
		total += value
		maxValue = math.Max(maxValue, value)
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].value > items[j].value })
	if len(items) == 0 {
		return []string{theme.Dim.Render("∅ no treemap nodes")}
	}
	limit := maxLines
	if len(items) > limit {
		items = items[:limit]
	}
	names := make([]string, len(items))
	for i, item := range items {
		names[i] = item.name
	}
	percentW := min(6, max(1, width/3))
	nameW := min(dashboardLabelWidth(names, width), max(1, width-percentW-4))
	barW := max(1, width-nameW-percentW-3)
	var out []string
	for i, item := range items {
		bar := dashboardScaledCells(item.value, maxValue, barW)
		pct := 0.0
		if total > 0 {
			pct = item.value / total * 100
		}
		percentage := padRight(ansi.Truncate(fmt.Sprintf("%5.1f%%", pct), percentW, "…"), percentW)
		out = append(out, fmt.Sprintf(" %s %s %s",
			padRight(ansi.Truncate(item.name, nameW, "…"), nameW),
			theme.SeriesAt(i).Render(strings.Repeat("█", bar)), percentage))
	}
	return out
}
