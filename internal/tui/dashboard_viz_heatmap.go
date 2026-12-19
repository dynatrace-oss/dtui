package tui

import (
	"math"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderHeatmapTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	if hasTimeseriesShape(st.records) {
		return renderTimeseriesHeatmap(st, width, maxLines, zoomed)
	}
	if len(st.records) == 0 {
		return []string{theme.Dim.Render("∅ no heatmap cells")}
	}
	xField, yField, valField := dashboardHeatmapFields(st)
	xs, ys := []string{}, []string{}
	xSeen, ySeen := map[string]bool{}, map[string]bool{}
	values := map[string]float64{}
	minValue, maxValue := math.Inf(1), math.Inf(-1)
	for _, rec := range st.records {
		x, y := catalog.SafeText(catalog.FormatValue(rec[xField])), catalog.SafeText(catalog.FormatValue(rec[yField]))
		value, ok := catalog.FloatValue(rec[valField])
		if !ok || x == "" || y == "" {
			continue
		}
		if !xSeen[x] {
			xs = append(xs, x)
			xSeen[x] = true
		}
		if !ySeen[y] {
			ys = append(ys, y)
			ySeen[y] = true
		}
		values[y+"\x00"+x] = value
		minValue = math.Min(minValue, value)
		maxValue = math.Max(maxValue, value)
	}
	if len(xs) == 0 || len(ys) == 0 {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	labelW := min(12, max(4, width/4))
	xLabels := dashboardHeatmapLabels(xs)
	maxColumns := max(1, (width-labelW-1)/2)
	if len(xs) > maxColumns {
		xs, xLabels = dashboardSampleHeatmapColumns(xs, xLabels, maxColumns)
	}
	cellW := max(1, min(8, (width-labelW-1)/len(xs)-1))
	rowLimit := maxLines - 1
	if zoomed {
		rowLimit = min(rowLimit, dashboardZoomChartMaxRows)
	}
	if len(ys) > rowLimit {
		ys = ys[:max(1, rowLimit)]
	}
	shades := []string{" ", "░", "▒", "▓", "█"}
	var out []string
	out = append(out, " "+strings.Repeat(" ", labelW)+" "+dashboardHeatmapLabelRow(xLabels, cellW))
	for _, y := range ys {
		line := " " + padRight(ansi.Truncate(y, labelW, "…"), labelW) + " "
		for _, x := range xs {
			value, ok := values[y+"\x00"+x]
			shade := shades[0]
			if ok {
				ratio := 0.5
				if maxValue > minValue {
					ratio = (value - minValue) / (maxValue - minValue)
				}
				idx := min(len(shades)-1, int(math.Round(ratio*float64(len(shades)-1))))
				if value > 0 {
					idx = max(1, idx)
				}
				shade = shades[idx]
			}
			line += theme.Class("ok", padRight(shade, cellW))
		}
		out = append(out, line)
	}
	return clampLines(out, maxLines)
}

func dashboardHeatmapFields(st *tileRenderState) (string, string, string) {
	if st == nil || len(st.records) == 0 {
		return "", "", ""
	}
	vs := st.entry.Tile.VisualizationSettings
	xField, yField, valField := "", "", ""
	if vs.DataMapping != nil {
		xField, yField, valField = vs.DataMapping.X, vs.DataMapping.Y, vs.DataMapping.BucketValue
		if valField == "" {
			valField = vs.DataMapping.Value
		}
	}
	if xField == "" || yField == "" || valField == "" {
		xField, valField = pickCategoryValueCols(st.records)
		for _, key := range sortedKeys(st.records[0]) {
			if key != xField && key != valField {
				if _, ok := catalog.FloatValue(st.records[0][key]); !ok {
					yField = key
					break
				}
			}
		}
	}
	return xField, yField, valField
}

func dashboardHeatmapHasCells(st *tileRenderState) bool {
	xField, yField, valueField := dashboardHeatmapFields(st)
	for _, record := range st.records {
		x := catalog.SafeText(catalog.FormatValue(record[xField]))
		y := catalog.SafeText(catalog.FormatValue(record[yField]))
		if _, ok := catalog.FloatValue(record[valueField]); ok && x != "" && y != "" {
			return true
		}
	}
	return false
}

func dashboardHeatmapLabelRow(labels []string, cellW int) string {
	if len(labels) == 0 || cellW <= 0 {
		return ""
	}
	longest := 1
	for _, label := range labels {
		longest = max(longest, ansi.StringWidth(label))
	}
	labelEvery := max(1, (longest+cellW-1)/cellW)
	var line strings.Builder
	for index := 0; index < len(labels); {
		label := ""
		span := 1
		if index%labelEvery == 0 {
			label = labels[index]
			span = max(1, (ansi.StringWidth(label)+cellW-1)/cellW)
		}
		if index+span > len(labels) {
			span = len(labels) - index
			label = ""
		}
		line.WriteString(label)
		line.WriteString(strings.Repeat(" ", max(0, span*cellW-ansi.StringWidth(label))))
		index += span
	}
	return line.String()
}

func renderTimeseriesHeatmap(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	series := extractTimeseries(st.records, st.entry.Tile.VisualizationSettings)
	if len(series) == 0 {
		return []string{theme.Dim.Render("∅ no timeseries values")}
	}
	if maxLines < 1 {
		return nil
	}
	nameW := max(5, min(12, width/4))
	cols := max(1, width-nameW-2)
	startLabel, endLabel := "", ""
	if len(st.records) > 0 {
		startLabel, endLabel = extractTimeframeLabels(st.records[0])
	}
	rows := maxLines
	if startLabel != "" {
		rows--
	}
	if zoomed {
		rows = min(rows, dashboardZoomChartMaxRows)
	}
	if len(series) > rows {
		series = series[:rows]
	}
	minValue, maxValue := math.Inf(1), math.Inf(-1)
	for _, s := range series {
		for _, value := range s.values {
			if !math.IsNaN(value) {
				minValue = math.Min(minValue, value)
				maxValue = math.Max(maxValue, value)
			}
		}
	}
	shades := []string{" ", "░", "▒", "▓", "█"}
	var out []string
	if startLabel != "" {
		out = append(out, theme.Dim.Render(strings.Repeat(" ", nameW+2)+dashboardTimeAxisLabelsForRecord(startLabel, endLabel, cols, st.records[0])))
	}
	for _, s := range series {
		line := " " + padRight(ansi.Truncate(s.name, nameW, "…"), nameW) + " "
		values := resampleSeriesNearestNeighbor(s.values, cols)
		for _, value := range values {
			if math.IsNaN(value) {
				line += " "
				continue
			}
			ratio := 0.5
			if maxValue > minValue {
				ratio = (value - minValue) / (maxValue - minValue)
			}
			idx := min(len(shades)-1, int(math.Round(ratio*float64(len(shades)-1))))
			if value > 0 {
				idx = max(1, idx)
			}
			line += theme.Class("ok", shades[idx])
		}
		out = append(out, line)
	}
	return clampLines(out, maxLines)
}

func dashboardHeatmapLabels(labels []string) []string {
	times := make([]time.Time, len(labels))
	var minTime, maxTime time.Time
	validCount := 0
	for i, label := range labels {
		parsed, err := time.Parse(time.RFC3339Nano, label)
		if err != nil {
			continue
		}
		times[i] = parsed
		if validCount == 0 || parsed.Before(minTime) {
			minTime = parsed
		}
		if validCount == 0 || parsed.After(maxTime) {
			maxTime = parsed
		}
		validCount++
	}
	if validCount == 0 {
		return labels
	}
	multiDay := maxTime.Sub(minTime) > 24*time.Hour
	formatted := make([]string, len(labels))
	for i, label := range labels {
		switch {
		case times[i].IsZero():
			formatted[i] = label
		case multiDay:
			formatted[i] = times[i].Local().Format("Jan 02 15h")
		default:
			formatted[i] = times[i].Local().Format("15:04")
		}
	}
	return formatted
}

func dashboardSampleHeatmapColumns(keys, labels []string, target int) ([]string, []string) {
	if target <= 0 || len(keys) <= target {
		return keys, labels
	}
	if target == 1 {
		return []string{keys[len(keys)-1]}, []string{labels[len(labels)-1]}
	}
	sampledKeys, sampledLabels := make([]string, target), make([]string, target)
	step := float64(len(keys)-1) / float64(target-1)
	for i := range target {
		index := int(math.Round(float64(i) * step))
		sampledKeys[i], sampledLabels[i] = keys[index], labels[index]
	}
	return sampledKeys, sampledLabels
}
