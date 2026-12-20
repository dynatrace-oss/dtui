package tui

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/exec"
	"github.com/Dynatrace/dtctl/pkg/output"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

// tileRenderState carries one tile's fetched data and status for rendering.
type tileRenderState struct {
	entry              catalog.DashboardTileEntry
	dql                string // resolved DQL after variable substitution
	records            []map[string]any
	queryNotices       []exec.QueryNotification
	loading            bool
	loadingSince       time.Time
	queued             bool
	err                error
	notices            int
	mdCaches           [2]markdownRenderCache
	hasLoaded          bool
	segments           []exec.FilterSegmentRef
	queryFingerprint   string
	loadingFingerprint string
	loadedFingerprint  string
	loadingDispatchID  uint64
	showSegmentBadge   bool
	timeframeLabel     string
	timeframeBadge     string
	timeframeStart     string
	timeframeEnd       string
	markdownStyle      string
	mdRequested        [2]markdownRenderCacheKey
	mdPending          [2]*markdownRenderJob
	mdInFlight         map[markdownRenderCacheKey]uint64
	mdPreparedRaw      string
	mdPreparedText     string
	mdPreparedLimit    int
	mdPreparedClipped  bool
	mdPreparedValid    bool
	tableVisibleWindow dashboardTableVisibleWindow
}

type markdownRenderCacheKey struct {
	width         int
	zoomed        bool
	input         string
	style         string
	originalBytes int
	truncated     bool
}

type markdownRenderJob struct {
	key markdownRenderCacheKey
}

type markdownRenderMsg struct {
	view               *dashboardView
	documentGeneration uint64
	tileIndex          int
	state              *tileRenderState
	dispatchID         uint64
	key                markdownRenderCacheKey
	output             string
	err                error
}

type markdownRenderCache struct {
	key      markdownRenderCacheKey
	rendered string
	valid    bool
}

var dashboardHexColorRe = regexp.MustCompile(`#([0-9a-fA-F]{6})`)

// renderTileBody renders the inner content of a dashboard tile (excluding its
// outer card border and header) within width x maxLines. When zoomed is true,
// tables and charts get fuller detail and line limits relax.
func renderTileBody(st *tileRenderState, width, maxLines int, zoomed bool, viewport ...int) []string {
	width = max(8, width)
	maxLines = max(1, maxLines)
	scrollOffset, viewportHeight := 0, maxLines
	if len(viewport) > 0 {
		scrollOffset = max(0, viewport[0])
	}
	if len(viewport) > 1 {
		viewportHeight = max(1, viewport[1])
	}
	if st.err != nil {
		errLines := strings.Split(wrap(catalog.SafeText(st.err.Error()), width-2), "\n")
		out := make([]string, 0, len(errLines))
		for i, line := range errLines {
			prefix := "  "
			if i == 0 {
				prefix = "✗ "
			}
			out = append(out, theme.Error.Render(prefix+line))
		}
		return fitDashboardBodyLines(out, width, maxLines, zoomed)
	}

	switch st.entry.Tile.Type {
	case "markdown":
		return fitDashboardBodyLines(renderMarkdownTile(st, width, maxLines, zoomed), width, maxLines, zoomed)
	case "code":
		lines := wrapDashboardNotice("code tile (JavaScript not executed in read-only TUI)", width, theme.Dim.Render)
		lines = append(lines, wrapDashboardNotice("press 'o' to open this dashboard in the browser", width, theme.Dim.Render)...)
		return fitDashboardBodyLines(lines, width, maxLines, zoomed)
	case "davis", "davisCopilot", "prompt":
		lines := wrapDashboardNotice(catalog.SafeText(st.entry.Tile.Type)+" tile (analysis is not executed)", width, theme.Dim.Render)
		lines = append(lines, wrapDashboardNotice("press 'o' to open this dashboard in the browser", width, theme.Dim.Render)...)
		return fitDashboardBodyLines(lines, width, maxLines, zoomed)
	case "slo":
		id := catalog.SafeText(st.entry.Tile.Input)
		if id == "" {
			id = "—"
		}
		lines := wrapDashboardNotice("SLO "+id, width, theme.FactLabel.Render)
		lines = append(lines, wrapDashboardNotice("press 'o' to view in Dashboards or ':slos' for live SLO status", width, theme.Dim.Render)...)
		return fitDashboardBodyLines(lines, width, maxLines, zoomed)
	case "data":
		if st.loading {
			label := theme.Spin() + " running query…"
			if !st.loadingSince.IsZero() {
				elapsed := catalog.Now().Sub(st.loadingSince)
				if elapsed >= 3*time.Second {
					label += fmt.Sprintf(" %ds", int(elapsed/time.Second))
				}
			}
			return fitDashboardBodyLines([]string{theme.Spinner.Render(label)}, width, maxLines, zoomed)
		}
		if !st.hasLoaded {
			label := "scroll or zoom to load"
			if st.queued {
				label = "queued…"
			}
			return fitDashboardBodyLines([]string{theme.Dim.Render(label)}, width, maxLines, zoomed)
		}
		if len(st.records) == 0 {
			if partialNotice(st.queryNotices) {
				if notice, ok := noticeFor(st.queryNotices); ok {
					lines := wrapDashboardNotice("⚠ "+notice.text, width, theme.Error.Render)
					return fitDashboardBodyLines(lines, width, maxLines, zoomed)
				}
			}
			return fitDashboardBodyLines([]string{theme.Dim.Render("∅ no data in timeframe")}, width, maxLines, zoomed)
		}
		var noticeLines []string
		if zoomed {
			if notice, ok := noticeFor(st.queryNotices); ok {
				noticeLines = wrapDashboardNotice("⚠ "+notice.text, width, theme.Error.Render)
			}
		}
		var lines []string
		if zoomed {
			lines = renderDataTileInViewport(
				st, width, maxLines, scrollOffset, viewportHeight, len(noticeLines),
			)
		} else {
			lines = renderDataTile(st, width, maxLines, false)
		}
		lines = append(noticeLines, lines...)
		return fitDashboardBodyLines(lines, width, maxLines, zoomed)
	default:
		return fitDashboardBodyLines(
			[]string{theme.Dim.Render("unsupported tile type: " + catalog.SafeText(st.entry.Tile.Type))},
			width, maxLines, zoomed,
		)
	}
}

func renderDataTileInViewport(
	st *tileRenderState,
	width, maxLines, scrollOffset, viewportHeight, precedingLines int,
) []string {
	previous := st.tableVisibleWindow
	scrollOffset = min(
		max(0, scrollOffset),
		max(0, precedingLines+1+len(st.records)-max(1, viewportHeight)),
	)
	start := min(len(st.records), max(0, scrollOffset-precedingLines-1))
	remaining := len(st.records[start:])
	visibleRows := min(max(1, viewportHeight), remaining)
	end := start + min(remaining, visibleRows+4)
	st.tableVisibleWindow = dashboardTableVisibleWindow{start: start, end: end, active: true}
	defer func() {
		st.tableVisibleWindow = previous
	}()
	return renderDataTile(st, width, maxLines, true)
}

func wrapDashboardNotice(text string, width int, render func(...string) string) []string {
	wrapped := wrapLines(catalog.SafeText(text), max(1, width))
	lines := make([]string, len(wrapped))
	for i, line := range wrapped {
		lines[i] = render(line)
	}
	return lines
}

func fitDashboardLines(lines []string, width, maxLines int) []string {
	width = max(1, width)
	if len(lines) > maxLines {
		lines = clampLinesWithMore(lines, maxLines)
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = ansi.Truncate(line, width, "…")
	}
	return out
}

func fitDashboardBodyLines(lines []string, width, maxLines int, zoomed bool) []string {
	if !zoomed {
		return fitDashboardLines(lines, width, maxLines)
	}
	if width < 1 {
		width = 1
	}
	out := make([]string, len(lines))
	for i, line := range lines {
		out[i] = ansi.Truncate(line, width, "…")
	}
	return out
}

func renderDataTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	viz := st.entry.Tile.Visualization
	switch viz {
	case "singleValue":
		return renderSingleValueTile(st, width, maxLines)
	case "meterBar", "gauge":
		return renderMeterTile(st, width, maxLines, viz == "gauge")
	case "lineChart", "areaChart", "bandChart":
		if hasTimeseriesShape(st.records) {
			return renderTimeseriesTile(st, width, maxLines, zoomed)
		}
		return renderTableTile(st, width, maxLines, zoomed)
	case "barChart":
		if hasTimeseriesShape(st.records) {
			return renderTimeseriesTile(st, width, maxLines, zoomed)
		}
		return renderCategoricalTile(st, width, maxLines, zoomed, false)
	case "categoricalBarChart":
		return renderCategoricalBarTile(st, width, maxLines, zoomed)
	case "honeycomb":
		return renderHoneycombTile(st, width, maxLines, zoomed)
	case "pieChart", "donutChart":
		return renderPieTile(st, width, maxLines, zoomed, viz == "donutChart")
	case "topList":
		return renderTopListTile(st, width, maxLines, zoomed)
	case "histogram":
		return renderHistogramTile(st, width, maxLines, zoomed)
	case "heatmap":
		return renderHeatmapTile(st, width, maxLines, zoomed)
	case "scatterplot":
		return renderScatterplotTile(st, width, maxLines, zoomed)
	case "treemap":
		return renderTreemapTile(st, width, maxLines, zoomed)
	case "choropleth", "dotMap", "bubbleMap", "connectionMap":
		return renderMapTableTile(st, width, maxLines, zoomed)
	case "raw":
		return renderRawTile(st, width, maxLines, zoomed)
	case "recordList", "recordView":
		return renderRecordCardsTile(st, width, maxLines, zoomed)
	case "table":
		return renderTableTile(st, width, maxLines, zoomed)
	default:
		return renderTableTile(st, width, maxLines, zoomed)
	}
}

const dashboardZoomChartMaxRows = 24

func dashboardZoomUsesFixedHeight(st *tileRenderState) bool {
	if st == nil || st.entry.Tile.Type != "data" {
		return false
	}
	switch st.entry.Tile.Visualization {
	case "lineChart", "areaChart", "bandChart":
		return hasTimeseriesShape(st.records)
	case "heatmap":
		return hasTimeseriesShape(st.records) || dashboardHeatmapHasCells(st)
	case "scatterplot":
		xField, yField := dashboardScatterplotFields(st)
		return xField != "" && yField != ""
	case "histogram":
		return dashboardHistogramHasBuckets(st)
	case "singleValue", "meterBar", "gauge":
		return true
	case "barChart":
		return hasTimeseriesShape(st.records)
	case "pieChart", "donutChart":
		_, valueField := pickCategoryValueCols(st.records)
		return valueField != ""
	case "categoricalBarChart":
		categories, fields := dashboardCategories(st)
		if len(categories) == 0 || len(fields) == 0 {
			return false
		}
		settings := st.entry.Tile.VisualizationSettings.ChartSettings
		return settings != nil && settings.CategoricalBarChartSettings != nil &&
			strings.EqualFold(settings.CategoricalBarChartSettings.Layout, "vertical")
	default:
		return false
	}
}

func dashboardChartCanvasHeight(height int, zoomed bool) int {
	if zoomed {
		height = min(height, dashboardZoomChartMaxRows)
	}
	return max(1, height)
}

func dashboardCompactAxisLabel(value float64, unit *catalog.DashboardUnitOverride, width int) string {
	if width < 1 {
		return ""
	}
	label := catalog.FormatDashboardAxisNumber(value, unit)
	if ansi.StringWidth(label) <= width {
		return label
	}
	number := catalog.FormatDashboardAxisNumber(value, nil)
	suffix := dashboardCompactAxisUnit(unit)
	if suffix != "" {
		label = number + suffix
		if ansi.StringWidth(label) <= width {
			return label
		}
	}
	if ansi.StringWidth(number) <= width {
		return number
	}
	for precision := 3; precision > 0; precision-- {
		label = strconv.FormatFloat(value, 'g', precision, 64)
		if ansi.StringWidth(label) <= width {
			return label
		}
	}
	return ""
}

func dashboardCompactAxisUnit(unit *catalog.DashboardUnitOverride) string {
	if unit == nil {
		return ""
	}
	switch strings.ToLower(unit.BaseUnit) {
	case "nanosecond":
		return "ns"
	case "microsecond":
		return "µs"
	case "millisecond":
		return "ms"
	case "second":
		return "s"
	case "byte":
		return "B"
	case "kilobyte":
		return "kB"
	case "kibibyte":
		return "KiB"
	case "megabyte":
		return "MB"
	case "mebibyte":
		return "MiB"
	case "gigabyte":
		return "GB"
	case "gibibyte":
		return "GiB"
	case "percent":
		return "%"
	}
	words := strings.Fields(strings.TrimSpace(unit.Suffix))
	if len(words) == 0 {
		return ""
	}
	if len(words) > 1 {
		var abbreviation strings.Builder
		for _, word := range words {
			word = strings.Trim(word, "/-_")
			if word != "" {
				abbreviation.WriteRune([]rune(word)[0])
			}
		}
		return strings.ToLower(abbreviation.String())
	}
	runes := []rune(words[0])
	if len(runes) > 3 {
		return string(runes[:3])
	}
	return words[0]
}

func dashboardPadAxisLabel(label string, width int) string {
	return strings.Repeat(" ", max(0, width-ansi.StringWidth(label))) + label
}

func padRight(s string, w int) string {
	sw := ansi.StringWidth(s)
	if sw >= w {
		return s
	}
	return s + strings.Repeat(" ", w-sw)
}

func dashboardScaledCells(value, maxValue float64, width int) int {
	if width <= 0 || value <= 0 || maxValue <= 0 {
		return 0
	}
	cells := int(math.Round(value / maxValue * float64(width)))
	if cells == 0 {
		cells = 1
	}
	return min(width, cells)
}

func renderDashboardGradientBar(value, maxValue float64, width int) string {
	if width <= 0 {
		return ""
	}
	if maxValue <= 0 {
		maxValue = 1
	}
	return output.RenderGradientBar(float64(dashboardScaledCells(value, maxValue, width)), float64(width), width)
}

func dashboardLabelWidth(labels []string, width int) int {
	longest := 1
	for _, label := range labels {
		longest = max(longest, ansi.StringWidth(label))
	}
	return min(longest, max(1, width*2/5))
}

func dashboardValueWidth(values []string, width int) int {
	longest := 1
	for _, value := range values {
		longest = max(longest, ansi.StringWidth(value))
	}
	return min(longest, max(1, min(10, width/3)))
}

// --- shared helpers ----------------------------------------------------------

func findUnitOverride(overrides []catalog.DashboardUnitOverride, field string) *catalog.DashboardUnitOverride {
	for i := range overrides {
		if overrides[i].Identifier == field {
			return &overrides[i]
		}
	}
	return nil
}

func evalFieldThreshold(field string, val any, thresholds []catalog.DashboardThreshold) (string, bool) {
	for _, th := range thresholds {
		if !th.Enabled() {
			continue
		}
		if th.Field != "" && !strings.EqualFold(th.Field, field) {
			continue
		}
		if cls, ok := catalog.EvalThreshold(val, th.Rules); ok {
			return cls, true
		}
	}
	return "", false
}

func dashboardClass(class, text string) string {
	switch class {
	case "crit", "err", "error":
		class = "error"
	case "info", "accent":
		class = "spark"
	}
	return theme.Class(class, text)
}

func dashboardValueClass(class, text string, cfg *catalog.DashboardSingleValueCfg) string {
	if cfg == nil || !strings.EqualFold(cfg.ColorThresholdTarget, "background") {
		return dashboardClass(class, text)
	}
	style := theme.Badge.Foreground(theme.Ink)
	switch strings.ToLower(class) {
	case "crit", "err", "error":
		style = style.Background(theme.Red)
	case "warn":
		style = style.Background(theme.Yellow)
	case "ok":
		style = style.Background(theme.Green)
	default:
		style = style.Background(theme.Accent)
	}
	return style.Render(text)
}

func evalDashboardColoring(coloring *catalog.DashboardColoring, field string, val any) (string, bool) {
	if coloring == nil {
		return "", false
	}
	var class string
	matched := false
	for _, rule := range coloring.ColorRules {
		if rule.Field != "" && !strings.EqualFold(rule.Field, field) {
			continue
		}
		if !dashboardColorRuleMatches(val, rule.Comparator, rule.Value) {
			continue
		}
		color, hasCustomColor := rule.CustomColor.PreferredValue()
		if !hasCustomColor {
			color, _ = rule.Color.PreferredValue()
		}
		class = dashboardColorClass(color)
		matched = true
	}
	return class, matched
}

func dashboardColorClass(color string) string {
	color = strings.ToLower(catalog.ResolveDashboardColor(color))
	switch {
	case strings.Contains(color, "red"):
		return "crit"
	case strings.Contains(color, "orange"), strings.Contains(color, "yellow"):
		return "warn"
	case strings.Contains(color, "green"):
		return "ok"
	case strings.Contains(color, "blue"):
		return "info"
	}
	if match := dashboardHexColorRe.FindStringSubmatch(color); len(match) > 1 {
		rgb, err := strconv.ParseInt(match[1], 16, 32)
		if err == nil {
			r, g, b := int(rgb>>16), int((rgb>>8)&0xff), int(rgb&0xff)
			switch {
			case r > g*3/2 && r > b*3/2:
				return "crit"
			case g > r*3/2 && g > b*3/2:
				return "ok"
			case r > 190 && g > 130 && b < 100:
				return "warn"
			case b > r && b > g:
				return "info"
			default:
				return "accent"
			}
		}
	}
	return "info"
}

func dashboardColorRuleMatches(value any, comparator string, target any) bool {
	if a, ok := catalog.FloatValue(value); ok {
		if b, ok := catalog.FloatValue(target); ok {
			switch strings.TrimSpace(comparator) {
			case ">", "gt":
				return a > b
			case "≥", ">=", "gte":
				return a >= b
			case "<", "lt":
				return a < b
			case "≤", "<=", "lte":
				return a <= b
			case "=", "==", "eq":
				return a == b
			case "≠", "!=", "neq":
				return a != b
			}
		}
	}
	if comparator == "" {
		return target == nil
	}
	a, b := catalog.FormatValue(value), catalog.FormatValue(target)
	switch strings.TrimSpace(comparator) {
	case "=", "==", "eq":
		return a == b
	case "≠", "!=", "neq":
		return a != b
	default:
		return false
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func firstScalarField(rec map[string]any) string {
	// Prefer numeric fields first for singleValue tiles.
	if f := firstNumericField(rec); f != "" {
		return f
	}
	if fields := numericArrayFields(rec); len(fields) > 0 {
		return fields[0]
	}
	for _, k := range sortedKeys(rec) {
		if k == "timeframe" || k == "interval" {
			continue
		}
		if _, isArr := rec[k].([]any); isArr {
			continue
		}
		if _, isMap := rec[k].(map[string]any); isMap {
			continue
		}
		return k
	}
	return ""
}

func dashboardCompactTimeframeBadge(spec *catalog.DashboardTileTimeframe, tf catalog.Timeframe) string {
	if spec == nil {
		return ""
	}
	from := strings.TrimSpace(spec.From)
	if from == "" {
		return ""
	}
	if _, err := time.Parse(time.RFC3339, from); err != nil {
		lower := strings.ToLower(from)
		switch {
		case strings.HasPrefix(lower, "now()"):
			from = from[len("now()"):]
		case strings.HasPrefix(lower, "now"):
			from = from[len("now"):]
		}
		if from == "" {
			return "now"
		}
		return from
	}
	duration := tf.Dur.Round(time.Second)
	if duration <= 0 {
		return "custom"
	}
	hours := int64(duration / time.Hour)
	if hours > 0 {
		remainder := duration % time.Hour
		if remainder == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		minutes := int64(math.Round(float64(remainder) / float64(time.Minute)))
		if minutes >= 60 {
			hours++
			minutes = 0
		}
		if minutes > 0 {
			return fmt.Sprintf("%dh%dm", hours, minutes)
		}
		return fmt.Sprintf("%dh", hours)
	}
	minutes := int64(duration / time.Minute)
	if minutes > 0 {
		if duration%time.Minute == 0 {
			return fmt.Sprintf("%dm", minutes)
		}
		seconds := int64(math.Round(float64(duration%time.Minute) / float64(time.Second)))
		if seconds >= 60 {
			minutes++
			seconds = 0
		}
		if seconds > 0 {
			return fmt.Sprintf("%dm%ds", minutes, seconds)
		}
		return fmt.Sprintf("%dm", minutes)
	}
	seconds := int64(math.Ceil(duration.Seconds()))
	if seconds < 1 {
		seconds = 1
	}
	return fmt.Sprintf("%ds", seconds)
}

func firstNumericField(rec map[string]any) string {
	for _, k := range sortedKeys(rec) {
		if k == "timeframe" || k == "interval" {
			continue
		}
		if _, ok := catalog.FloatValue(rec[k]); ok {
			return k
		}
	}
	return ""
}

func numericArrayFields(rec map[string]any) []string {
	var fields []string
	for _, k := range sortedKeys(rec) {
		if len(dashFloatSeries(rec[k])) > 0 {
			fields = append(fields, k)
		}
	}
	return fields
}

func firstNumericArray(rec map[string]any) []float64 {
	for _, k := range sortedKeys(rec) {
		if arr := dashFloatSeries(rec[k]); len(arr) > 0 {
			return arr
		}
	}
	return nil
}

func dashFloatSeries(v any) []float64 {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	out := make([]float64, 0, len(arr))
	valid := 0
	for _, elem := range arr {
		if elem == nil {
			out = append(out, math.NaN())
			continue
		}
		f, ok := catalog.FloatValue(elem)
		if !ok {
			return nil // non-numeric array (e.g. string tags)
		}
		out = append(out, f)
		valid++
	}
	if valid == 0 {
		return nil
	}
	return out
}

func clampLines(lines []string, maxLines int) []string {
	if len(lines) <= maxLines {
		return lines
	}
	return lines[:maxLines]
}

func clampLinesWithMore(lines []string, maxLines int) []string {
	if len(lines) <= maxLines {
		return lines
	}
	if maxLines <= 1 {
		return lines[:1]
	}
	out := append([]string(nil), lines[:maxLines-1]...)
	out = append(out, theme.Dim.Render(fmt.Sprintf("… +%d more lines (enter to zoom)", len(lines)-maxLines+1)))
	return out
}
