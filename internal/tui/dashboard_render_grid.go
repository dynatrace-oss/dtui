package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func (v *dashboardView) renderGrid(width, bodyH int) string {
	var allLines []string
	focusStart, focusEnd := 0, 0
	v.tileRanges = make([]dashboardLineRange, len(v.tiles))

	for _, idxs := range v.rowIndices {
		// Keep narrow terminal cards side-by-side when each still has a body
		// column after borders and padding.
		availableWidth := max(0, width-max(0, len(idxs)-1))
		sideBySide := len(idxs) > 1 && availableWidth/len(idxs) >= 12
		if !sideBySide {
			for _, idx := range idxs {
				start := len(allLines)
				card := v.renderTileCard(idx, width, false)
				cardLines := strings.Split(card, "\n")
				allLines = append(allLines, cardLines...)
				v.tileRanges[idx] = dashboardLineRange{start: start, end: len(allLines) - 1}
				if idx == v.focus {
					focusStart, focusEnd = start, len(allLines)-1
				}
			}
			continue
		}

		// Proportional widths from 24-col grid weights.
		totalW := 0
		for _, idx := range idxs {
			totalW += max(1, v.tiles[idx].entry.Layout.W)
		}
		if totalW <= 0 {
			totalW = len(idxs)
		}
		gap := len(idxs) - 1
		avail := max(0, width-gap)
		widths := make([]int, len(idxs))
		used := 0
		for i, idx := range idxs {
			if i == len(idxs)-1 {
				widths[i] = max(1, avail-used)
			} else {
				remainingCards := len(idxs) - i - 1
				maxWidth := max(12, avail-used-remainingCards*12)
				w := avail * max(1, v.tiles[idx].entry.Layout.W) / max(1, totalW)
				w = max(12, min(maxWidth, w))
				widths[i] = w
				used += w
			}
		}

		cards := make([]string, len(idxs))
		bodyLines := make([][]string, len(idxs))
		targetBodyHeight := 0
		rowHasFocus := false
		for i, idx := range idxs {
			st := v.tiles[idx]
			innerW := max(8, widths[i]-4)
			bodyLines[i] = renderTileBody(st, innerW, cardBodyMaxLines(st.entry, false), false)
			targetBodyHeight = max(targetBodyHeight, len(bodyLines[i]))
			if idx == v.focus {
				rowHasFocus = true
			}
		}
		for i, idx := range idxs {
			cards[i] = v.renderTileCardWithBody(idx, widths[i], bodyLines[i], targetBodyHeight)
		}
		// Join cards horizontally with a 1-space gutter.
		joined := cards[0]
		for i := 1; i < len(cards); i++ {
			joined = lipgloss.JoinHorizontal(lipgloss.Top, joined, " ", cards[i])
		}
		start := len(allLines)
		joinedLines := strings.Split(joined, "\n")
		allLines = append(allLines, joinedLines...)
		for _, idx := range idxs {
			v.tileRanges[idx] = dashboardLineRange{start: start, end: len(allLines) - 1}
		}
		if rowHasFocus {
			focusStart, focusEnd = start, len(allLines)-1
		}
	}

	// Keep focused tile in view.
	if focusStart < v.scrollY {
		v.scrollY = focusStart
	} else if focusEnd >= v.scrollY+bodyH {
		v.scrollY = focusEnd - bodyH + 1
	}
	maxScroll := max(0, len(allLines)-bodyH)
	if v.scrollY > maxScroll {
		v.scrollY = maxScroll
	}
	if v.scrollY < 0 {
		v.scrollY = 0
	}
	end := min(len(allLines), v.scrollY+bodyH)
	return strings.Join(allLines[v.scrollY:end], "\n")
}

func (v *dashboardView) renderTileCard(idx, cardW int, zoomed bool) string {
	st := v.tiles[idx]
	innerW := max(8, cardW-4) // border (2) + horizontal padding (2)
	maxLines := cardBodyMaxLines(st.entry, zoomed)
	bodyLines := renderTileBody(st, innerW, maxLines, zoomed)
	return v.renderTileCardWithBody(idx, cardW, bodyLines, len(bodyLines))
}

func (v *dashboardView) renderTileCardWithBody(idx, cardW int, bodyLines []string, targetBodyHeight int) string {
	st := v.tiles[idx]
	focused := idx == v.focus
	innerW := max(8, cardW-4) // border (2) + horizontal padding (2)
	if len(bodyLines) < targetBodyHeight {
		bodyLines = append(bodyLines, make([]string, targetBodyHeight-len(bodyLines))...)
	}
	// Tile header line inside card.
	titleText := dashboardTileTitle(st.entry)
	badge, titleMax := dashboardGridHeaderBadge(st, innerW, titleText)
	if badge == "" {
		titleMax = innerW
	}
	titleStyle := theme.PanelTitle2
	if focused {
		titleStyle = theme.PanelTitle
	}
	hdr := titleStyle.Render(ansi.Truncate(titleText, max(1, titleMax), "…"))
	if badge != "" {
		hdr += " " + theme.Dim.Render(badge)
	}

	content := hdr + "\n" + strings.Join(bodyLines, "\n")
	borderColor := theme.Border
	if focused {
		borderColor = theme.Accent
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderColor).
		Padding(0, 1).
		Width(max(10, cardW-2))
	return box.Render(content)
}

func dashboardGridHeaderBadge(st *tileRenderState, innerW int, titleText string) (string, int) {
	base := catalog.SafeText(tileVizBadge(st.entry.Tile))
	titleReserve := min(ansi.StringWidth(titleText), max(8, innerW*2/3))
	badgeWidth := innerW - titleReserve - 1

	timeframe := ""
	if st.timeframeLabel != "" {
		gridLabel := st.timeframeBadge
		if gridLabel == "" {
			gridLabel = st.timeframeLabel
		}
		timeframe = "⏱" + catalog.SafeText(gridLabel)
	}
	segment := st.showSegmentBadge
	count := ""
	if st.entry.Tile.Type == "data" && st.hasLoaded && st.err == nil {
		count = fmt.Sprint(len(st.records))
	}
	_, warning := noticeFor(st.queryNotices)

	renderBadge := func(viz string, includeCount bool) string {
		parts := []string{viz}
		if timeframe != "" {
			parts = append(parts, timeframe)
		}
		if segment {
			parts = append(parts, "S")
		}
		if includeCount && count != "" {
			parts = append(parts, count)
		}
		if warning {
			parts = append(parts, "⚠")
		}
		return "[" + strings.Join(parts, " ") + "]"
	}

	badge := renderBadge(base, true)
	if ansi.StringWidth(badge) > badgeWidth {
		badge = renderBadge(base, false)
	}
	if ansi.StringWidth(badge) > badgeWidth && strings.HasPrefix(base, "unsupported viz ") {
		badge = renderBadge(strings.TrimPrefix(base, "unsupported viz ")+"?", false)
	}
	if ansi.StringWidth(badge) > badgeWidth {
		if warning {
			badge = "[⚠]"
			titleReserve = max(1, innerW-ansi.StringWidth(badge)-1)
			return badge, titleReserve
		}
		return "", innerW
	}
	return badge, titleReserve
}

func cardBodyMaxLines(entry catalog.DashboardTileEntry, zoomed bool) int {
	if zoomed {
		return 200
	}
	typeDefault := 8
	switch entry.Tile.Type {
	case "markdown":
		typeDefault = 6
	case "code", "slo":
		typeDefault = 3
	}
	switch entry.Tile.Visualization {
	case "singleValue", "meterBar", "gauge":
		typeDefault = 3
	case "lineChart", "areaChart", "barChart", "bandChart":
		typeDefault = 9
	case "categoricalBarChart", "pieChart", "donutChart", "honeycomb", "topList",
		"histogram", "heatmap", "scatterplot", "treemap":
		typeDefault = 8
	}
	layoutLines := 16
	if entry.Layout.H < 9 {
		layoutLines = 2*max(0, entry.Layout.H) - 2
	}
	return max(typeDefault, layoutLines)
}

func tileVizBadge(t catalog.DashboardTile) string {
	if t.Type != "data" {
		return t.Type
	}
	switch t.Visualization {
	case "lineChart":
		return "line"
	case "areaChart":
		return "area"
	case "bandChart":
		return "band"
	case "barChart":
		return "bar"
	case "categoricalBarChart":
		return "bars"
	case "singleValue":
		return "value"
	case "pieChart":
		return "pie"
	case "donutChart":
		return "donut"
	case "meterBar":
		return "meter"
	case "gauge":
		return "gauge"
	case "topList":
		return "top"
	case "honeycomb":
		return "honeycomb"
	case "histogram":
		return "hist"
	case "heatmap":
		return "heat"
	case "scatterplot":
		return "scatter"
	case "treemap":
		return "tree"
	case "choropleth", "dotMap", "bubbleMap", "connectionMap":
		return "map"
	case "raw":
		return "raw"
	case "recordList":
		return "records"
	case "recordView":
		return "record"
	case "table":
		return "table"
	case "":
		return "data"
	default:
		return "unsupported viz " + t.Visualization
	}
}
