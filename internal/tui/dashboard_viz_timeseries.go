package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

// --- timeseries (lineChart / areaChart / barChart) ---------------------------

type dashSeries struct {
	name   string
	values []float64
	unit   *catalog.DashboardUnitOverride
}

func hasTimeseriesShape(records []map[string]any) bool {
	if len(records) == 0 {
		return false
	}
	for _, rec := range records {
		if len(firstNumericArray(rec)) > 0 {
			return true
		}
	}
	return false
}

func renderTimeseriesTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	viz := st.entry.Tile.Visualization
	if viz == "barChart" {
		return renderTimeseriesBarTile(st, width, maxLines, zoomed)
	}
	if viz == "bandChart" {
		if band := renderBandChartTile(st, width, maxLines, zoomed); len(band) > 0 {
			return band
		}
	}
	vs := st.entry.Tile.VisualizationSettings
	series := extractTimeseries(st.records, vs)
	if len(series) == 0 {
		return []string{theme.Dim.Render("∅ no timeseries values")}
	}
	if maxLines < 1 {
		return nil
	}

	const maxSeries = 8
	omitted := 0
	if len(series) > maxSeries {
		omitted = len(series) - maxSeries
		series = series[:maxSeries]
	}

	yAxisW := min(9, max(1, width-2))
	chartW := max(1, width-yAxisW-1)

	showLegend := vs.Legend == nil || vs.Legend.ShowLegend == nil || *vs.Legend.ShowLegend
	startLbl, endLbl := extractTimeframeLabels(st.records[0])
	axisLines := 0
	if startLbl != "" {
		axisLines = 1
	}
	hint := ""
	if omitted > 0 {
		hint = fmt.Sprintf(" +%d series", omitted)
	}
	legendLines := 0
	if showLegend {
		legendLines = len(series)
	}
	if hint != "" {
		legendLines++
	}
	chartH := maxLines - axisLines - legendLines
	useCompactLegend := false
	dropLegend := false
	var compactLegend []string
	if showLegend && (chartH < 3 || width < 24) {
		compactLegend = dashboardCompactSeriesLegend(series, width)
		chartH = maxLines - axisLines - len(compactLegend)
		if hint != "" {
			chartH--
		}
		if chartH < 3 {
			dropLegend = true
			compactLegend = nil
			hint = fmt.Sprintf(" +%d series", len(series)+omitted)
			chartH = maxLines - axisLines - 1
		} else {
			useCompactLegend = true
		}
	}
	if !showLegend {
		chartH = maxLines - axisLines
		if hint != "" {
			chartH--
		}
	}
	if chartH < 1 {
		axisLines = 0
		hint = ""
		dropLegend = true
		useCompactLegend = false
		compactLegend = nil
		chartH = maxLines
	}
	chartH = dashboardChartCanvasHeight(chartH, zoomed)

	// Compute shared Y range across plotted series.
	minV, maxV := math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for _, v := range s.values {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			if v < minV {
				minV = v
			}
			if v > maxV {
				maxV = v
			}
		}
	}
	if math.IsInf(minV, 1) || math.IsInf(maxV, -1) {
		return []string{theme.Dim.Render("∅ all points null")}
	}
	if viz == "areaChart" {
		minV = 0
		maxV = dashboardStackedAreaMax(series)
		if maxV <= 0 {
			maxV = 1
		}
	} else if maxV == minV {
		maxV = minV + 1
	}

	// Plot primary series on braille canvas (and overlay up to 3 series).
	var canvas []string
	if viz == "areaChart" {
		canvas = renderDashboardStackedAreaGraph(series, chartW, chartH)
	} else {
		canvas = renderDashboardSeriesGraph(series, chartW, chartH, minV, maxV, false)
	}

	unit := series[0].unit
	topLbl := fmt.Sprintf("%*s", yAxisW, ansi.Truncate(catalog.FormatDashboardAxisNumber(maxV, unit), yAxisW, "…"))
	botLbl := fmt.Sprintf("%*s", yAxisW, ansi.Truncate(catalog.FormatDashboardAxisNumber(minV, unit), yAxisW, "…"))
	middleRow := len(canvas) / 2
	middleValue := math.FMA(-float64(middleRow)/float64(max(1, len(canvas)-1)), maxV-minV, maxV)
	midLbl := fmt.Sprintf("%*s", yAxisW, ansi.Truncate(catalog.FormatDashboardAxisNumber(middleValue, unit), yAxisW, "…"))
	blankLbl := strings.Repeat(" ", yAxisW)

	var out []string
	for i, row := range canvas {
		lbl := blankLbl
		tick := "│"
		switch i {
		case 0:
			lbl = topLbl
			tick = "┤"
		case middleRow:
			if len(canvas) >= 5 {
				lbl = midLbl
				tick = "┤"
			}
		case len(canvas) - 1:
			lbl = botLbl
			tick = "┤"
		}
		out = append(out, theme.Dim.Render(lbl+tick)+theme.Chart.Render(row))
	}

	if axisLines > 0 {
		out = append(out, theme.Dim.Render(strings.Repeat(" ", yAxisW+1)+dashboardTimeAxisLabelsForRecord(startLbl, endLbl, chartW, st.records[0])))
	}

	if showLegend && !dropLegend {
		if useCompactLegend {
			out = append(out, compactLegend...)
		} else {
			for i, s := range series {
				lastV, avgV := seriesLastAvg(s.values)
				dot := theme.SeriesAt(i).Render("●")
				stats := fmt.Sprintf("last %s  avg %s",
					catalog.FormatDashboardNumber(lastV, s.unit),
					catalog.FormatDashboardNumber(avgV, s.unit))
				statsW := min(ansi.StringWidth(stats), max(1, width-6))
				stats = ansi.Truncate(stats, statsW, "…")
				nameMax := max(1, width-statsW-5)
				name := ansi.Truncate(catalog.SafeText(s.name), nameMax, "…")
				out = append(out, fmt.Sprintf(" %s %s  %s", dot, name, theme.Dim.Render(stats)))
			}
		}
	}
	if hint != "" {
		out = append(out, theme.Dim.Render(hint))
	}
	return clampLines(out, maxLines)
}

func dashboardCompactSeriesLegend(series []dashSeries, width int) []string {
	width = max(1, width)
	var lines []string
	current := ""
	for i, item := range series {
		name := catalog.SafeText(item.name)
		name = ansi.Truncate(name, max(1, width-3), "…")
		token := theme.SeriesAt(i).Render("●") + " " + name
		candidate := token
		if current != "" {
			candidate = current + "  " + token
		}
		if current != "" && ansi.StringWidth(candidate) > width {
			lines = append(lines, " "+current)
			current = token
		} else {
			current = candidate
		}
	}
	if current != "" {
		lines = append(lines, " "+current)
	}
	return lines
}

func dashboardTimeAxisLabels(start, end string, width int) string {
	width = max(1, width)
	duration := time.Duration(-1)
	if startTime, endTime, ok := dashboardTimeAxisDateTimes(start, end); ok {
		duration = endTime.Sub(startTime)
	}
	return dashboardTimeAxisLabelsWithDuration(start, end, width, duration)
}

func dashboardTimeAxisLabelsForRecord(start, end string, width int, record map[string]any) string {
	if duration, ok := dashboardTimeframeDuration(record); ok {
		return dashboardTimeAxisLabelsWithDuration(start, end, width, duration)
	}
	return dashboardTimeAxisLabels(start, end, width)
}

func dashboardTimeAxisLabelsWithDuration(start, end string, width int, duration time.Duration) string {
	width = max(1, width)
	if start == "" {
		start, end = end, ""
	}
	if ansi.StringWidth(start)+ansi.StringWidth(end)+1 > width {
		if startTime, endTime, ok := dashboardTimeAxisDateTimes(start, end); ok && duration >= 0 {
			if duration <= 24*time.Hour {
				start, end = startTime.Format("15:04"), endTime.Format("15:04")
			} else {
				start, end = startTime.Format("Jan 2"), endTime.Format("Jan 2")
			}
		}
	}
	if start == end {
		end = ""
	}
	if end != "" && ansi.StringWidth(start)+ansi.StringWidth(end)+1 > width {
		end = ""
	}
	if ansi.StringWidth(start) > width {
		start = ansi.Truncate(start, width, "…")
	}
	gap := max(0, width-ansi.StringWidth(start)-ansi.StringWidth(end))
	return start + strings.Repeat(" ", gap) + end
}

func dashboardTimeAxisDateTimes(start, end string) (time.Time, time.Time, bool) {
	const layout = "Jan 02 15:04"
	startTime, startErr := time.Parse(layout, start)
	endTime, endErr := time.Parse(layout, end)
	if startErr != nil || endErr != nil {
		return time.Time{}, time.Time{}, false
	}
	if endTime.Before(startTime) {
		endTime = endTime.AddDate(1, 0, 0)
	}
	return startTime, endTime, true
}

func extractTimeseries(records []map[string]any, vs catalog.DashboardVizSettings) []dashSeries {
	var wanted []string
	filterByAxis := false
	if vs.ChartSettings != nil && vs.ChartSettings.FieldMapping != nil {
		mapping := vs.ChartSettings.FieldMapping
		wanted = append(wanted, mapping.LeftAxisValues...)
		wanted = append(wanted, mapping.RightAxisValues...)
		wanted = append(wanted, mapping.Lower, mapping.Upper, mapping.LowerField, mapping.UpperField)
		filterByAxis = len(mapping.LeftAxisValues) > 0 || len(mapping.RightAxisValues) > 0
	}
	if vs.ChartSettings != nil && vs.ChartSettings.BandChartSettings != nil {
		wanted = append(wanted, vs.ChartSettings.BandChartSettings.Lower, vs.ChartSettings.BandChartSettings.Upper)
	}

	var out []dashSeries
	for _, rec := range records {
		dimLabel := recordDimensionLabel(rec, vs)
		arrFields := numericArrayFields(rec)
		if len(wanted) > 0 {
			var filtered []string
			for _, w := range wanted {
				if _, ok := rec[w]; ok && len(dashFloatSeries(rec[w])) > 0 {
					filtered = append(filtered, w)
				}
			}
			if len(filtered) > 0 && filterByAxis {
				arrFields = filtered
			}
		}
		for _, f := range arrFields {
			vals := dashFloatSeries(rec[f])
			if len(vals) == 0 {
				continue
			}
			name := f
			if dimLabel != "" {
				if len(arrFields) == 1 {
					name = dimLabel
				} else {
					name = dimLabel + " · " + f
				}
			}
			out = append(out, dashSeries{
				name:   name,
				values: vals,
				unit:   findUnitOverride(vs.UnitsOverrides, f),
			})
		}
	}
	if vs.ChartSettings != nil && len(vs.ChartSettings.HiddenLegendFields) > 0 {
		hidden := map[string]bool{}
		for _, field := range vs.ChartSettings.HiddenLegendFields {
			hidden[field] = true
		}
		filtered := out[:0]
		for _, item := range out {
			field := item.name
			if separator := strings.LastIndex(field, " · "); separator >= 0 {
				field = field[separator+len(" · "):]
			}
			if !hidden[item.name] && !hidden[field] {
				filtered = append(filtered, item)
			}
		}
		out = filtered
	}
	return out
}
