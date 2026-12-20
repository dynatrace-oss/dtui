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

type dashboardPieSlice struct {
	label string
	value float64
}

func renderPieTile(st *tileRenderState, width, maxLines int, zoomed, donut bool) []string {
	catCol, valCol := pickCategoryValueCols(st.records)
	if len(st.records) == 0 || valCol == "" {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	items := make([]dashboardPieSlice, 0, len(st.records))
	total := 0.0
	for _, rec := range st.records {
		value, ok := catalog.FloatValue(rec[valCol])
		if !ok || value < 0 {
			continue
		}
		label := "—"
		if catCol != "" {
			label = catalog.SafeText(catalog.FormatValue(rec[catCol]))
		}
		items = append(items, dashboardPieSlice{label: label, value: value})
		total += value
	}
	if len(items) == 0 {
		return []string{theme.Dim.Render("∅ no numeric values")}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].value > items[j].value })
	vs := st.entry.Tile.VisualizationSettings
	cfg := catalog.DashboardCircleChartCfg{}
	if vs.ChartSettings != nil && vs.ChartSettings.CircleChartSettings != nil {
		cfg = *vs.ChartSettings.CircleChartSettings
	}
	if total == 0 {
		totalText := catalog.FormatDashboardNumber(0, findUnitOverride(vs.UnitsOverrides, valCol))
		return clampLines([]string{
			" ◉ " + theme.OverlayTitle.Render("total "+totalText),
			" ⚠ " + theme.Dim.Render("all values are 0"),
		}, maxLines)
	}
	threshold := cfg.GroupingThresholdValue
	if threshold > 0 {
		var kept []dashboardPieSlice
		other := 0.0
		for i, item := range items {
			group := false
			if cfg.GroupingThresholdType == "number-of-slices" {
				group = i >= int(threshold)
			} else if total > 0 {
				group = item.value/total*100 < threshold
			}
			if group {
				other += item.value
			} else {
				kept = append(kept, item)
			}
		}
		if other > 0 {
			kept = append(kept, dashboardPieSlice{label: "Other", value: other})
		}
		items = kept
	}
	barW := max(1, min(80, width-2))
	widths := dashboardPieSliceWidths(items, total, barW)
	var bar strings.Builder
	patterns := []string{"█", "▓", "▒", "░"}
	for i := range items {
		bar.WriteString(theme.SeriesAt(i).Render(strings.Repeat(patterns[i%len(patterns)], widths[i])))
	}
	var out []string
	if donut {
		out = append(out, " ◉ "+theme.OverlayTitle.Render("total "+catalog.FormatDashboardNumber(total, findUnitOverride(vs.UnitsOverrides, valCol))))
	}
	out = append(out, " "+bar.String())
	if vs.Legend == nil || vs.Legend.ShowLegend == nil || *vs.Legend.ShowLegend {
		for i, item := range items {
			label := ansi.Truncate(item.label, max(8, width/2), "…")
			value := catalog.FormatDashboardNumber(item.value, findUnitOverride(vs.UnitsOverrides, valCol))
			pct := item.value / total * 100
			percentage := fmt.Sprintf("%.1f%%", pct)
			if pct >= 10 && math.Round(pct) == pct {
				percentage = fmt.Sprintf("%.0f%%", pct)
			}
			if pct > 0 && pct < 0.1 {
				percentage = "<0.1%"
			}
			detail := fmt.Sprintf("%s (%s)", value, percentage)
			if strings.EqualFold(cfg.ValueType, "absolute") {
				detail = value
			}
			out = append(out, " "+theme.SeriesAt(i).Render("●")+" "+label+"  "+theme.Dim.Render(detail))
		}
	}
	return clampLines(out, maxLines)
}

func dashboardPieSliceWidths(items []dashboardPieSlice, total float64, width int) []int {
	widths := make([]int, len(items))
	if len(items) == 0 || total <= 0 || width <= 0 {
		return widths
	}
	positive := 0
	for _, item := range items {
		if item.value > 0 {
			positive++
		}
	}
	minimum := make([]int, len(items))
	if positive <= width {
		for i, item := range items {
			if item.value > 0 {
				minimum[i] = 1
			}
		}
	}
	exact := make([]float64, len(items))
	assigned := 0
	for i, item := range items {
		exact[i] = item.value / total * float64(width)
		widths[i] = max(minimum[i], int(math.Floor(exact[i])))
		assigned += widths[i]
	}
	for assigned > width {
		candidate := -1
		largestExcess := math.Inf(-1)
		for i := range widths {
			if widths[i] <= minimum[i] {
				continue
			}
			excess := float64(widths[i]) - exact[i]
			if candidate < 0 || excess > largestExcess {
				candidate = i
				largestExcess = excess
			}
		}
		if candidate < 0 {
			break
		}
		widths[candidate]--
		assigned--
	}
	used := make([]bool, len(items))
	for assigned < width {
		candidate := -1
		largestRemainder := math.Inf(-1)
		for i, item := range items {
			if item.value <= 0 || used[i] {
				continue
			}
			remainder := exact[i] - math.Floor(exact[i])
			if candidate < 0 || remainder > largestRemainder {
				candidate = i
				largestRemainder = remainder
			}
		}
		if candidate < 0 {
			break
		}
		widths[candidate]++
		used[candidate] = true
		assigned++
	}
	return widths
}
