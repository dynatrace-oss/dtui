package tui

import (
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderHistogramTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	if len(st.records) == 0 {
		return []string{theme.Dim.Render("∅ no buckets")}
	}
	rangeField, valueField := dashboardHistogramFields(st)
	type bucket struct {
		label string
		value float64
	}
	var buckets []bucket
	maxValue := 0.0
	for _, rec := range st.records {
		value, ok := catalog.FloatValue(rec[valueField])
		if !ok {
			continue
		}
		label := catalog.SafeText(catalog.FormatValue(rec[rangeField]))
		if bounds, ok := rec[rangeField].(map[string]any); ok {
			label = dashboardRangeLabel(bounds)
		}
		buckets = append(buckets, bucket{label: label, value: value})
		maxValue = math.Max(maxValue, value)
	}
	if len(buckets) == 0 {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	limit := min(len(buckets), max(1, width/4))
	if len(buckets) > limit {
		buckets = buckets[:limit]
	}
	chartH := dashboardChartCanvasHeight(maxLines-2, zoomed)
	if maxValue == 0 {
		maxValue = 1
	}
	barCellW := max(1, min(3, (width-len(buckets))/len(buckets)))
	labelCellW := max(1, min(8, (width-1)/len(buckets)))
	rangeUnit := ""
	compactRanges, commonRangeUnit := false, true
	for _, item := range buckets {
		unit := dashboardRangeUnit(item.label)
		if unit == "" || (rangeUnit != "" && unit != rangeUnit) {
			commonRangeUnit = false
			break
		}
		rangeUnit = unit
		if ansi.StringWidth(item.label) > labelCellW {
			compactRanges = true
		}
	}
	if !commonRangeUnit || rangeUnit == "" {
		compactRanges = false
	}
	var out []string
	for rowIndex := range chartH {
		row := chartH - rowIndex
		var line strings.Builder
		line.WriteByte(' ')
		for i, item := range buckets {
			height := int(math.Round(item.value / maxValue * float64(chartH)))
			if item.value > 0 {
				height = max(1, height)
			}
			glyph := " "
			if height >= row {
				glyph = "█"
			}
			line.WriteString(theme.SeriesAt(0).Render(strings.Repeat(glyph, barCellW)))
			if i < len(buckets)-1 {
				line.WriteByte(' ')
			}
		}
		out = append(out, line.String())
	}
	labels := make([]string, len(buckets))
	longestLabelWidth := 0
	for i, item := range buckets {
		label := item.label
		if compactRanges {
			label = strings.ReplaceAll(strings.TrimSuffix(label, rangeUnit), "–", "-")
		}
		labels[i] = label
		longestLabelWidth = max(longestLabelWidth, ansi.StringWidth(label))
	}
	barPitch := barCellW + 1
	labelEvery := max(1, (longestLabelWidth+barPitch-1)/barPitch)
	var labelLine strings.Builder
	labelColumn := 0
	for i := 0; i < len(labels); i += labelEvery {
		label := labels[i]
		labelStart := 1 + i*barPitch
		labelWidth := ansi.StringWidth(label)
		if labelStart < labelColumn || labelStart+labelWidth > width {
			continue
		}
		labelLine.WriteString(strings.Repeat(" ", labelStart-labelColumn))
		labelLine.WriteString(label)
		labelColumn = labelStart + labelWidth
	}
	out = append(out, labelLine.String())
	axisLabel := valueField
	if compactRanges {
		axisLabel += " · " + rangeUnit + " bins"
	}
	out = append(out, " "+theme.Dim.Render(axisLabel))
	return clampLines(out, maxLines)
}

func dashboardHistogramFields(st *tileRenderState) (string, string) {
	if st == nil {
		return "", ""
	}
	rangeField, valueField := "", ""
	vs := st.entry.Tile.VisualizationSettings
	if vs.Histogram != nil && len(vs.Histogram.DataMappings) > 0 {
		rangeField = vs.Histogram.DataMappings[0].RangeAxis
		valueField = vs.Histogram.DataMappings[0].ValueAxis
	}
	if valueField == "" {
		_, valueField = pickCategoryValueCols(st.records)
	}
	if rangeField == "" && len(st.records) > 0 {
		for _, key := range sortedKeys(st.records[0]) {
			if _, ok := st.records[0][key].(map[string]any); ok {
				rangeField = key
				break
			}
		}
	}
	return rangeField, valueField
}

func dashboardHistogramHasBuckets(st *tileRenderState) bool {
	if st == nil {
		return false
	}
	_, valueField := dashboardHistogramFields(st)
	for _, record := range st.records {
		if _, ok := catalog.FloatValue(record[valueField]); ok {
			return true
		}
	}
	return false
}

func dashboardRangeLabel(bounds map[string]any) string {
	start := catalog.SafeText(catalog.FormatValue(bounds["start"]))
	end := catalog.SafeText(catalog.FormatValue(bounds["end"]))
	if start == "" {
		start = "?"
	}
	if end == "" {
		end = "?"
	}
	if a, ok := catalog.FloatValue(bounds["start"]); ok {
		if b, ok := catalog.FloatValue(bounds["end"]); ok && (math.Abs(a) >= 1e6 || math.Abs(b) >= 1e6) {
			start, end = dashboardDurationRangeBound(bounds["start"], a), dashboardDurationRangeBound(bounds["end"], b)
		}
	}
	return dashboardCompactRange(start, end)
}

func dashboardCompactRange(start, end string) string {
	for _, unit := range []string{"µs", "ms", "ns", "s"} {
		if strings.HasSuffix(end, unit) && (start == "0" || strings.HasSuffix(start, unit)) {
			return strings.TrimSuffix(start, unit) + "–" + strings.TrimSuffix(end, unit) + unit
		}
	}
	return start + "–" + end
}

func dashboardRangeUnit(label string) string {
	for _, unit := range []string{"µs", "ms", "ns", "s"} {
		if !strings.HasSuffix(label, unit) {
			continue
		}
		prefix := strings.TrimSuffix(label, unit)
		if strings.Contains(prefix, "µs") || strings.Contains(prefix, "ms") ||
			strings.Contains(prefix, "ns") || (unit == "s" && strings.Contains(prefix, "m")) {
			return ""
		}
		return unit
	}
	return ""
}

func dashboardDurationRangeBound(value any, numeric float64) string {
	if numeric == 0 {
		return "0"
	}
	formatted := catalog.FormatNs(value)
	formatted = strings.ReplaceAll(formatted, ".0ms", "ms")
	formatted = strings.ReplaceAll(formatted, ".00s", "s")
	return formatted
}
