package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

type dashboardCategory struct {
	label  string
	values []float64
}

func renderCategoricalBarTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	categories, fields := dashboardCategories(st)
	if len(categories) == 0 || len(fields) == 0 {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	cfg := st.entry.Tile.VisualizationSettings.ChartSettings
	settings := catalog.DashboardCategoricalChartCfg{}
	if cfg != nil && cfg.CategoricalBarChartSettings != nil {
		settings = *cfg.CategoricalBarChartSettings
	}
	if strings.EqualFold(settings.Layout, "vertical") {
		return renderCategoricalColumns(categories, fields, settings, st.entry.Tile.VisualizationSettings, width, maxLines, zoomed)
	}
	return renderCategoricalBars(categories, fields, settings, st.entry.Tile.VisualizationSettings, width, maxLines, zoomed)
}

func dashboardCategories(st *tileRenderState) ([]dashboardCategory, []string) {
	if len(st.records) == 0 {
		return nil, nil
	}
	vs := st.entry.Tile.VisualizationSettings
	var categories, fields []string
	if vs.ChartSettings != nil && vs.ChartSettings.CategoricalBarChartSettings != nil {
		cfg := vs.ChartSettings.CategoricalBarChartSettings
		categories = append(categories, cfg.CategoryAxis...)
		fields = append(fields, cfg.ValueAxis...)
	}
	first := st.records[0]
	if len(categories) == 0 && vs.DataMapping != nil {
		categories = append(categories, vs.DataMapping.DisplayedFields...)
	}
	if len(categories) == 0 {
		for _, key := range sortedKeys(first) {
			if _, ok := catalog.FloatValue(first[key]); !ok {
				if _, arr := first[key].([]any); !arr {
					if _, obj := first[key].(map[string]any); !obj && key != "timeframe" && key != "interval" {
						categories = append(categories, key)
					}
				}
			}
		}
	}
	if len(fields) == 0 {
		for _, key := range sortedKeys(first) {
			if _, ok := catalog.FloatValue(first[key]); ok {
				fields = append(fields, key)
			}
		}
	}
	items := make([]dashboardCategory, 0, len(st.records))
	for _, rec := range st.records {
		parts := make([]string, 0, len(categories))
		for _, key := range categories {
			if value, ok := rec[key]; ok && value != nil {
				parts = append(parts, catalog.SafeText(catalog.FormatValue(value)))
			}
		}
		if len(parts) == 0 {
			parts = []string{"—"}
		}
		values := make([]float64, len(fields))
		for i, key := range fields {
			values[i], _ = catalog.FloatValue(rec[key])
		}
		items = append(items, dashboardCategory{label: strings.Join(parts, " · "), values: values})
	}
	return items, fields
}

func renderCategoricalBars(items []dashboardCategory, fields []string, cfg catalog.DashboardCategoricalChartCfg, vs catalog.DashboardVizSettings, width, maxLines int, zoomed bool) []string {
	stacked := strings.EqualFold(cfg.GroupMode, "stacked")
	peak := 0.0
	for _, item := range items {
		if stacked {
			sum := 0.0
			for _, value := range item.values {
				sum += math.Max(0, value)
			}
			peak = math.Max(peak, sum)
			continue
		}
		for _, value := range item.values {
			peak = math.Max(peak, math.Max(0, value))
		}
	}
	limit := maxLines
	if len(items) > limit {
		items = items[:max(1, limit-1)]
	}
	labels := make([]string, 0, len(items)*max(1, len(fields)))
	values := make([]string, 0, len(items)*max(1, len(fields)))
	for _, item := range items {
		for i, value := range item.values {
			label := item.label
			if len(item.values) > 1 && !strings.EqualFold(cfg.GroupMode, "stacked") {
				label += " · " + fields[i]
			}
			labels = append(labels, label)
			field := fields[min(i, len(fields)-1)]
			values = append(values, catalog.FormatDashboardNumber(value, findUnitOverride(vs.UnitsOverrides, field)))
		}
		if stacked && len(item.values) > 1 {
			total := 0.0
			for _, value := range item.values {
				total += math.Max(0, value)
			}
			values = append(values, catalog.FormatDashboardNumber(total,
				findUnitOverride(vs.UnitsOverrides, fields[0])))
		}
	}
	if peak == 0 {
		peak = 1
	}
	labelW := dashboardLabelWidth(labels, width)
	valueW := dashboardValueWidth(values, width)
	barW := max(1, width-labelW-valueW-3)
	var out []string
	for _, item := range items {
		label := ansi.Truncate(item.label, labelW, "…")
		total := 0.0
		for _, value := range item.values {
			total += math.Max(0, value)
		}
		if stacked && len(item.values) > 1 {
			line := " " + padRight(label, labelW) + " "
			remaining := dashboardScaledCells(total, peak, barW)
			for i, value := range item.values {
				width := dashboardScaledCells(value, peak, barW)
				width = min(width, remaining)
				remaining -= width
				line += theme.SeriesAt(i).Render(strings.Repeat("█", width))
			}
			line += theme.Dim.Render(strings.Repeat("░", remaining))
			value := catalog.FormatDashboardNumber(total, findUnitOverride(vs.UnitsOverrides, fields[0]))
			line += " " + theme.Number.Render(padRight(ansi.Truncate(value, valueW, "…"), valueW))
			out = append(out, line)
		} else {
			for i, value := range item.values {
				fieldLabel := label
				if len(item.values) > 1 {
					fieldLabel = ansi.Truncate(item.label+" · "+fields[i], labelW, "…")
				}
				bar := theme.SeriesAt(i).Render(padRight(strings.Repeat("█", dashboardScaledCells(value, peak, barW)), barW))
				valueText := catalog.FormatDashboardNumber(value, findUnitOverride(vs.UnitsOverrides, fields[i]))
				line := " " + padRight(fieldLabel, labelW) + " " + bar +
					" " + theme.Number.Render(padRight(ansi.Truncate(valueText, valueW, "…"), valueW))
				out = append(out, line)
			}
		}
	}
	if len(fields) > 1 {
		out = append(out, dashboardSeriesLegend(fields, width))
	}
	if cfg.CategoryAxisLabel != "" {
		out = append([]string{" " + theme.Dim.Render(catalog.SafeText(cfg.CategoryAxisLabel))}, out...)
	}
	if cfg.ValueAxisLabel != "" {
		out = append(out, " "+theme.Dim.Render(catalog.SafeText(cfg.ValueAxisLabel)))
	}
	return clampLines(out, maxLines)
}

func renderCategoricalColumns(items []dashboardCategory, fields []string, cfg catalog.DashboardCategoricalChartCfg, vs catalog.DashboardVizSettings, width, maxLines int, zoomed bool) []string {
	if len(items) == 0 || len(fields) == 0 || maxLines < 1 {
		return nil
	}
	stacked := strings.EqualFold(cfg.GroupMode, "stacked") && len(fields) > 1
	barsPerGroup := len(fields)
	if stacked {
		barsPerGroup = 1
	}
	maxValue := 0.0
	for _, item := range items {
		if stacked {
			sum := 0.0
			for _, value := range item.values {
				sum += math.Max(0, value)
			}
			maxValue = math.Max(maxValue, sum)
		} else {
			for _, value := range item.values {
				maxValue = math.Max(maxValue, math.Max(0, value))
			}
		}
	}
	maxItems := max(1, (width-1)/(barsPerGroup+1))
	if len(items) > maxItems {
		items = items[:maxItems]
	}
	if maxValue == 0 {
		maxValue = 1
	}
	footerLines := 1
	if cfg.CategoryAxisLabel != "" {
		footerLines++
	}
	if cfg.ValueAxisLabel != "" {
		footerLines++
	}
	if len(fields) > 1 {
		footerLines++
	}
	groupGaps := max(0, len(items)-1)
	availableBarWidth := max(1, width-1-groupGaps)
	barW := max(1, availableBarWidth/(len(items)*barsPerGroup))
	if !zoomed {
		barW = min(12, barW)
	}
	groupWidth := barW * barsPerGroup
	gapWidths := make([]int, groupGaps)
	for i := range gapWidths {
		gapWidths[i] = 1
	}
	if zoomed && len(gapWidths) > 0 {
		extraGapWidth := max(0, width-1-groupWidth*len(items)-groupGaps)
		for i := range gapWidths {
			gapWidths[i] += extraGapWidth / len(gapWidths)
			if i < extraGapWidth%len(gapWidths) {
				gapWidths[i]++
			}
		}
	}
	annotationLines := 0
	if zoomed && maxLines-footerLines >= 2 {
		annotationLines = 1
	}
	chartH := dashboardChartCanvasHeight(maxLines-footerLines-annotationLines, zoomed)
	plotH := chartH
	if annotationLines > 0 {
		chartH++
	}
	var out []string
	for rowIndex := range chartH {
		var line strings.Builder
		line.WriteString(" ")
		for i, item := range items {
			if stacked {
				total := 0.0
				for _, value := range item.values {
					total += math.Max(0, value)
				}
				height := dashboardScaledCells(total, maxValue, plotH)
				topRow := plotH - height
				annotationRow, barStartRow := topRow-1, topRow
				if annotationLines > 0 {
					annotationRow, barStartRow = topRow, topRow+1
				}
				valueText := catalog.FormatDashboardNumber(total, findUnitOverride(vs.UnitsOverrides, fields[0]))
				switch {
				case rowIndex == annotationRow && ansi.StringWidth(valueText) <= groupWidth:
					line.WriteString(theme.Number.Render(dashboardCenterText(valueText, groupWidth)))
				case rowIndex >= barStartRow:
					plotRow := rowIndex
					if annotationLines > 0 {
						plotRow--
					}
					position := float64(plotH-1-plotRow) / float64(plotH) * maxValue
					cumulative := 0.0
					seriesIdx := 0
					for j, value := range item.values {
						cumulative += math.Max(0, value)
						if position < cumulative {
							seriesIdx = j
							break
						}
					}
					line.WriteString(theme.SeriesAt(seriesIdx).Render(strings.Repeat("█", groupWidth)))
				default:
					line.WriteString(strings.Repeat(" ", groupWidth))
				}
			} else {
				for j, value := range item.values {
					height := dashboardScaledCells(value, maxValue, plotH)
					topRow := plotH - height
					annotationRow, barStartRow := topRow-1, topRow
					if annotationLines > 0 {
						annotationRow, barStartRow = topRow, topRow+1
					}
					valueText := catalog.FormatDashboardNumber(value, findUnitOverride(vs.UnitsOverrides, fields[j]))
					switch {
					case rowIndex == annotationRow && ansi.StringWidth(valueText) <= barW:
						line.WriteString(theme.Number.Render(dashboardCenterText(valueText, barW)))
					case rowIndex >= barStartRow:
						line.WriteString(theme.SeriesAt(j).Render(strings.Repeat("█", barW)))
					default:
						line.WriteString(strings.Repeat(" ", barW))
					}
				}
			}
			if i < len(items)-1 {
				line.WriteString(strings.Repeat(" ", gapWidths[i]))
			}
		}
		out = append(out, line.String())
	}
	labels := make([]string, len(items))
	for i, item := range items {
		labels[i] = padRight(ansi.Truncate(item.label, groupWidth, "…"), groupWidth)
	}
	var labelLine strings.Builder
	labelLine.WriteByte(' ')
	for i, label := range labels {
		labelLine.WriteString(label)
		if i < len(items)-1 {
			labelLine.WriteString(strings.Repeat(" ", gapWidths[i]))
		}
	}
	out = append(out, labelLine.String())
	if cfg.CategoryAxisLabel != "" {
		out = append([]string{" " + theme.Dim.Render(catalog.SafeText(cfg.CategoryAxisLabel))}, out...)
	}
	if len(fields) > 1 {
		out = append(out, dashboardSeriesLegend(fields, width))
	}
	if cfg.ValueAxisLabel != "" {
		out = append(out, " "+theme.Dim.Render(catalog.SafeText(cfg.ValueAxisLabel)))
	}
	return clampLines(out, maxLines)
}

func dashboardCenterText(text string, width int) string {
	text = ansi.Truncate(text, width, "…")
	gap := max(0, width-ansi.StringWidth(text))
	left := gap / 2
	return strings.Repeat(" ", left) + text + strings.Repeat(" ", gap-left)
}

func dashboardSeriesLegend(fields []string, width int) string {
	var parts []string
	for i, field := range fields {
		parts = append(parts, theme.SeriesAt(i).Render("●")+" "+catalog.SafeText(field))
	}
	return ansi.Truncate(" "+strings.Join(parts, "  "), width, "…")
}

// --- categoricalBarChart / pieChart / donutChart -----------------------------

func renderCategoricalTile(st *tileRenderState, width, maxLines int, zoomed, showPct bool) []string {
	vs := st.entry.Tile.VisualizationSettings
	catCol, valCol := pickCategoryValueCols(st.records)
	if valCol == "" {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	uo := findUnitOverride(vs.UnitsOverrides, valCol)

	type item struct {
		label string
		val   float64
	}
	var items []item
	var maxV, total float64
	for _, rec := range st.records {
		v, ok := catalog.FloatValue(rec[valCol])
		if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		lbl := "—"
		if catCol != "" {
			if s := catalog.SafeText(catalog.FormatValue(rec[catCol])); s != "" {
				lbl = s
			}
		}
		items = append(items, item{label: lbl, val: v})
		if v > maxV {
			maxV = v
		}
		if v > 0 {
			total += v
		}
	}
	if len(items) == 0 {
		return []string{theme.Dim.Render("∅ no numeric values")}
	}
	if maxV <= 0 {
		maxV = 1
	}

	limit := maxLines
	omitted := 0
	if len(items) > limit {
		if limit > 1 {
			omitted = len(items) - (limit - 1)
			items = items[:limit-1]
		} else {
			omitted = len(items) - limit
			items = items[:limit]
		}
	}

	labelW := width / 3
	if labelW < 10 {
		labelW = 10
	}
	if labelW > 24 {
		labelW = 24
	}
	valW := 10
	if showPct {
		valW = 16
	}
	barW := width - labelW - valW - 4
	if barW < 6 {
		barW = 6
	}
	if barW > 36 {
		barW = 36
	}

	var out []string
	for _, it := range items {
		lbl := ansi.Truncate(it.label, labelW, "…")
		lblPad := lbl + strings.Repeat(" ", max(0, labelW-ansi.StringWidth(lbl)))
		bar := renderDashboardGradientBar(it.val, maxV, barW)
		numStr := catalog.FormatDashboardNumber(it.val, uo)
		if showPct && total > 0 {
			numStr = fmt.Sprintf("%s (%.0f%%)", numStr, (it.val/total)*100)
		}
		if cls, ok := evalFieldThreshold(catCol, it.label, vs.Thresholds); ok {
			lblPad = dashboardClass(cls, lblPad)
		}
		out = append(out, fmt.Sprintf(" %s %s %s", lblPad, bar, theme.Number.Render(padRight(ansi.Truncate(numStr, valW, "…"), valW))))
	}
	if omitted > 0 {
		out = append(out, theme.Dim.Render(fmt.Sprintf(" … +%d more categories", omitted)))
	}
	return out
}

func pickCategoryValueCols(records []map[string]any) (catCol, valCol string) {
	if len(records) == 0 {
		return "", ""
	}
	rec := records[0]
	for _, k := range sortedKeys(rec) {
		if k == "timeframe" || k == "interval" {
			continue
		}
		if _, isNum := catalog.FloatValue(rec[k]); isNum {
			if valCol == "" {
				valCol = k
			}
		} else if _, isArr := rec[k].([]any); !isArr {
			if _, isMap := rec[k].(map[string]any); !isMap && catCol == "" {
				catCol = k
			}
		}
	}
	return catCol, valCol
}
