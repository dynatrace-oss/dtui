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

func renderTopListTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	catCol, valCol := pickCategoryValueCols(st.records)
	if valCol == "" {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	type item struct {
		name  string
		value float64
	}
	var items []item
	for _, rec := range st.records {
		value, ok := catalog.FloatValue(rec[valCol])
		if !ok {
			continue
		}
		name := "—"
		if catCol != "" {
			name = catalog.SafeText(catalog.FormatValue(rec[catCol]))
		}
		items = append(items, item{name: name, value: value})
	}
	maxValue := 0.0
	for _, item := range items {
		maxValue = math.Max(maxValue, item.value)
	}
	if maxValue == 0 {
		maxValue = 1
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].value > items[j].value })
	limit := maxLines
	if len(items) > limit {
		items = items[:limit]
	}
	names := make([]string, len(items))
	values := make([]string, len(items))
	for i, item := range items {
		names[i] = item.name
		values[i] = catalog.FormatDashboardNumber(item.value, findUnitOverride(st.entry.Tile.VisualizationSettings.UnitsOverrides, valCol))
	}
	nameW := dashboardLabelWidth(names, width)
	valueW := dashboardValueWidth(values, width)
	rankW := ansi.StringWidth(fmt.Sprintf("%d. ", len(items)))
	barW := max(1, width-nameW-valueW-rankW-3)
	var out []string
	for i, item := range items {
		bar := renderDashboardGradientBar(item.value, maxValue, barW)
		name := padRight(ansi.Truncate(item.name, nameW, "…"), nameW)
		value := padRight(ansi.Truncate(values[i], valueW, "…"), valueW)
		out = append(out, fmt.Sprintf(" %d. %s %s %s", i+1, name, bar, theme.Number.Render(value)))
	}
	return out
}

func renderHoneycombTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	vs := st.entry.Tile.VisualizationSettings
	valueField := ""
	fields := []string(nil)
	if vs.Honeycomb != nil {
		valueField = vs.Honeycomb.DataMappings.Value
		fields = append(fields, vs.Honeycomb.DisplayedFields...)
	}
	if vs.DataMapping != nil {
		if valueField == "" {
			valueField = vs.DataMapping.Value
		}
		if len(fields) == 0 {
			fields = append(fields, vs.DataMapping.DisplayedFields...)
		}
	}
	if len(st.records) == 0 {
		return []string{theme.Dim.Render("∅ no cells")}
	}
	if valueField == "" {
		_, valueField = pickCategoryValueCols(st.records)
	}
	minValue, maxValue := math.Inf(1), 0.0
	for _, rec := range st.records {
		if value, ok := catalog.FloatValue(rec[valueField]); ok {
			minValue = math.Min(minValue, value)
			maxValue = math.Max(maxValue, value)
		}
	}
	if math.IsInf(minValue, 1) {
		minValue = 0
	}
	columns := max(1, width/24)
	if zoomed {
		columns = max(1, width/34)
	}
	limit := len(st.records)
	if !zoomed {
		limit = min(limit, maxLines*columns)
	}
	cellW := max(1, (width-1-(columns-1)*2)/columns)
	var out []string
	for start := 0; start < limit; start += columns {
		end := min(limit, start+columns)
		var line strings.Builder
		line.WriteByte(' ')
		for i := start; i < end; i++ {
			rec := st.records[i]
			value, ok := catalog.FloatValue(rec[valueField])
			if !ok {
				value = 0
			}
			labelParts := make([]string, 0, len(fields))
			for _, field := range fields {
				if cell, ok := rec[field]; ok && cell != nil {
					labelParts = append(labelParts, catalog.SafeText(catalog.FormatValue(cell)))
				}
			}
			label := fmt.Sprint(i + 1)
			if len(labelParts) > 0 {
				label = strings.Join(labelParts, " · ")
			}
			ratio := 0.0
			if maxValue > 0 {
				ratio = value / maxValue
			}
			ratio = math.Max(0, math.Min(1, ratio))
			cls, matched := evalFieldThreshold(valueField, value, vs.Thresholds)
			if !matched {
				cls, matched = evalDashboardColoring(vs.Coloring, valueField, value)
			}
			if !matched {
				palette := ""
				if vs.Honeycomb != nil {
					palette = strings.ToLower(vs.Honeycomb.ColorPalette)
				}
				switch {
				case strings.Contains(palette, "red-green") && ratio < .25:
					cls = "crit"
				case strings.Contains(palette, "red-green") && ratio < .65:
					cls = "warn"
				case strings.Contains(palette, "red-green"):
					cls = "ok"
				case ratio >= .75:
					cls = "crit"
				case ratio >= .5:
					cls = "warn"
				default:
					cls = "ok"
				}
			}
			valueText := catalog.FormatDashboardNumber(value, findUnitOverride(vs.UnitsOverrides, valueField))
			markerW := ansi.StringWidth("⬢")
			valueW := min(ansi.StringWidth(valueText), max(1, cellW-markerW-1))
			labelW := max(1, cellW-markerW-1-valueW)
			cell := "⬢" + ansi.Truncate(label, labelW, "…") + " " +
				ansi.Truncate(valueText, valueW, "…")
			line.WriteString(padRight(dashboardClass(cls, cell), cellW))
			if i < end-1 {
				line.WriteString("  ")
			}
		}
		out = append(out, line.String())
	}
	out = append(out, " "+theme.Dim.Render(fmt.Sprintf("%s → %s",
		catalog.FormatDashboardNumber(minValue, findUnitOverride(vs.UnitsOverrides, valueField)),
		catalog.FormatDashboardNumber(maxValue, findUnitOverride(vs.UnitsOverrides, valueField)))))
	return clampLines(out, maxLines)
}
