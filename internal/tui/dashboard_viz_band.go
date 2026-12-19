package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderTimeseriesBarTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	series := extractTimeseries(st.records, st.entry.Tile.VisualizationSettings)
	if len(series) == 0 {
		return []string{theme.Dim.Render("∅ no timeseries values")}
	}
	if maxLines < 1 {
		return nil
	}
	maxValue := 0.0
	buckets := 0
	for _, s := range series {
		buckets = max(buckets, len(s.values))
		for _, value := range s.values {
			if !math.IsNaN(value) {
				maxValue = math.Max(maxValue, value)
			}
		}
	}
	if maxValue <= 0 {
		maxValue = 1
	}
	yAxisW := min(9, max(1, width-2))
	chartW := max(1, width-yAxisW-1)
	startLabel, endLabel := "", ""
	if len(st.records) > 0 {
		startLabel, endLabel = extractTimeframeLabels(st.records[0])
	}
	axisLines := 0
	if startLabel != "" {
		axisLines = 1
	}
	legendLines := 0
	if len(series) > 1 {
		legendLines = 1
	}
	chartH := dashboardChartCanvasHeight(maxLines-axisLines-legendLines, zoomed)
	middleRow := chartH / 2
	middleValue := maxValue * float64(chartH-middleRow) / float64(max(1, chartH))
	maxBuckets := max(1, (chartW+1)/(len(series)+1))
	bucketLimit := min(buckets, maxBuckets)
	seriesValues := make([][]float64, len(series))
	for i := range series {
		seriesValues[i] = resampleSeries(series[i].values, bucketLimit)
	}
	var out []string
	for rowIndex := range chartH {
		row := chartH - rowIndex
		var line strings.Builder
		labelValue := 0.0
		label := strings.Repeat(" ", yAxisW)
		tick := "│"
		switch {
		case rowIndex == 0:
			labelValue = maxValue
			tick = "┤"
		case chartH >= 5 && rowIndex == middleRow:
			labelValue = middleValue
			tick = "┤"
		case rowIndex == chartH-1:
			labelValue = 0
			tick = "┤"
		}
		if tick == "┤" {
			label = fmt.Sprintf("%*s", yAxisW, ansi.Truncate(catalog.FormatDashboardAxisNumber(labelValue, series[0].unit), yAxisW, "…"))
		}
		line.WriteString(theme.Dim.Render(label + tick))
		for bucket := 0; bucket < bucketLimit; bucket++ {
			for i, values := range seriesValues {
				glyph := " "
				if bucket < len(values) && !math.IsNaN(values[bucket]) &&
					int(math.Floor(math.Max(0, values[bucket])/maxValue*float64(chartH))) >= row {
					glyph = "█"
				}
				line.WriteString(theme.SeriesAt(i).Render(glyph))
			}
			if bucket < bucketLimit-1 {
				line.WriteByte(' ')
			}
		}
		rowText := line.String()
		if got := ansi.StringWidth(rowText); got < width {
			rowText += strings.Repeat(" ", width-got)
		}
		out = append(out, rowText)
	}
	if len(series) > 1 {
		names := make([]string, 0, len(series))
		for _, s := range series {
			names = append(names, catalog.SafeText(s.name))
		}
		out = append(out, dashboardSeriesLegend(names, width))
	}
	if startLabel != "" {
		out = append(out, theme.Dim.Render(strings.Repeat(" ", yAxisW+1)+dashboardTimeAxisLabelsForRecord(startLabel, endLabel, chartW, st.records[0])))
	}
	return clampLines(out, maxLines)
}

func renderBandChartTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	series := extractTimeseries(st.records, st.entry.Tile.VisualizationSettings)
	low, high, avg := -1, -1, -1
	vs := st.entry.Tile.VisualizationSettings
	var lowerField, upperField string
	var averageFields []string
	if vs.ChartSettings != nil {
		if cfg := vs.ChartSettings.BandChartSettings; cfg != nil {
			lowerField, upperField = cfg.Lower, cfg.Upper
		}
		if mapping := vs.ChartSettings.FieldMapping; mapping != nil {
			averageFields = mapping.LeftAxisValues
			if lowerField == "" {
				lowerField = mapping.Lower
				if lowerField == "" {
					lowerField = mapping.LowerField
				}
			}
			if upperField == "" {
				upperField = mapping.Upper
				if upperField == "" {
					upperField = mapping.UpperField
				}
			}
		}
	}
	for i, item := range series {
		field := dashboardSeriesField(item.name)
		if lowerField != "" && strings.EqualFold(field, lowerField) {
			low = i
		}
		if upperField != "" && strings.EqualFold(field, upperField) {
			high = i
		}
		for _, candidate := range averageFields {
			if strings.EqualFold(field, candidate) {
				avg = i
			}
		}
	}
	for i, item := range series {
		field := dashboardSeriesField(item.name)
		if low < 0 && dashboardBandBoundName(field, true) {
			low = i
		}
		if high < 0 && dashboardBandBoundName(field, false) {
			high = i
		}
		if avg < 0 && dashboardAverageSeriesName(field) {
			avg = i
		}
	}
	if avg < 0 {
		for i := range series {
			if i != low && i != high {
				avg = i
				break
			}
		}
	}
	if low < 0 || high < 0 {
		return nil
	}
	count := min(len(series[low].values), len(series[high].values))
	if count == 0 {
		return nil
	}
	minValue, maxValue := math.Inf(1), math.Inf(-1)
	for _, idx := range []int{low, high, avg} {
		if idx < 0 {
			continue
		}
		for _, value := range series[idx].values {
			if !math.IsNaN(value) {
				minValue, maxValue = math.Min(minValue, value), math.Max(maxValue, value)
			}
		}
	}
	if maxValue <= minValue {
		maxValue = minValue + 1
	}
	yAxisW := min(9, max(1, width-2))
	chartW := max(1, width-yAxisW-1)
	if maxLines < 1 {
		return nil
	}
	startLabel, endLabel := "", ""
	if len(st.records) > 0 {
		startLabel, endLabel = extractTimeframeLabels(st.records[0])
	}
	axisLines := 0
	if startLabel != "" {
		axisLines = 1
	}
	chartH := dashboardChartCanvasHeight(maxLines-axisLines-1, zoomed)
	lows := resampleSeries(series[low].values, chartW)
	highs := resampleSeries(series[high].values, chartW)
	avgs := []float64(nil)
	if avg >= 0 {
		avgs = resampleSeries(series[avg].values, chartW)
	}
	unitSeries := low
	if avg >= 0 {
		unitSeries = avg
	}
	middleRow := chartH / 2
	middleValue := math.FMA(-float64(middleRow)/float64(max(1, chartH-1)), maxValue-minValue, maxValue)
	middleLabel := dashboardPadAxisLabel(dashboardCompactAxisLabel(middleValue, series[unitSeries].unit, yAxisW), yAxisW)
	topLabel := dashboardPadAxisLabel(dashboardCompactAxisLabel(maxValue, series[unitSeries].unit, yAxisW), yAxisW)
	bottomLabel := dashboardPadAxisLabel(dashboardCompactAxisLabel(minValue, series[unitSeries].unit, yAxisW), yAxisW)
	var out []string
	for row := range chartH {
		yValue := math.FMA(-float64(row)/float64(max(1, chartH-1)), maxValue-minValue, maxValue)
		var line strings.Builder
		axisLabel, tick := strings.Repeat(" ", yAxisW), "│"
		switch {
		case row == 0:
			axisLabel, tick = topLabel, "┤"
		case chartH >= 5 && row == chartH/2:
			axisLabel, tick = middleLabel, "┤"
		case row == chartH-1:
			axisLabel, tick = bottomLabel, "┤"
		}
		line.WriteString(theme.Dim.Render(axisLabel + tick))
		for col := range chartW {
			glyph := " "
			if col < len(lows) && col < len(highs) && !math.IsNaN(lows[col]) && !math.IsNaN(highs[col]) {
				lower, upper := math.Min(lows[col], highs[col]), math.Max(lows[col], highs[col])
				if yValue <= upper && yValue >= lower {
					glyph = "▒"
				}
				if col < len(avgs) && !math.IsNaN(avgs[col]) &&
					avgs[col] >= lower && avgs[col] <= upper &&
					row == int(math.Round((maxValue-avgs[col])/math.Max(1e-12, maxValue-minValue)*float64(chartH-1))) {
					glyph = "█"
				}
			}
			switch {
			case glyph == "█" && avg >= 0:
				line.WriteString(theme.SeriesAt(avg).Render(glyph))
			case glyph == "▒":
				line.WriteString(theme.SeriesAt(low).Render(glyph))
			default:
				line.WriteString(glyph)
			}
		}
		out = append(out, line.String())
	}
	if axisLines > 0 {
		out = append(out, theme.Dim.Render(strings.Repeat(" ", yAxisW+1)+dashboardTimeAxisLabelsForRecord(startLabel, endLabel, chartW, st.records[0])))
	}
	legend := series[low].name + " – " + series[high].name
	if avg >= 0 {
		legend += " · " + series[avg].name
	}
	out = append(out, " "+theme.Dim.Render(legend))
	return clampLines(out, maxLines)
}

func dashboardSeriesField(name string) string {
	if separator := strings.LastIndex(name, " · "); separator >= 0 {
		return name[separator+len(" · "):]
	}
	return name
}

func dashboardBandBoundName(name string, lower bool) bool {
	tokens := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '_' || r == '.' || r == '-' || r == ' '
	})
	for _, token := range tokens {
		if lower {
			switch token {
			case "lo", "low", "lower", "min", "minimum":
				return true
			}
		} else {
			switch token {
			case "hi", "high", "upper", "max", "maximum":
				return true
			}
		}
	}
	return false
}

func dashboardAverageSeriesName(name string) bool {
	tokens := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == '_' || r == '.' || r == '-' || r == ' '
	})
	for _, token := range tokens {
		switch token {
		case "avg", "average", "mean", "value":
			return true
		}
	}
	return false
}
