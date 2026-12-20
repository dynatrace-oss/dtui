package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func (v *dashboardView) renderZoomedTile(width, bodyH int) string {
	st := v.focusedTile()
	if st == nil {
		return ""
	}
	innerW := max(12, width-4)

	titleText := dashboardTileTitle(st.entry)
	headerState := *st
	headerState.timeframeBadge = ""
	headerState.hasLoaded = false
	headerContentWidth := max(1, width-1)
	badge, titleWidth := dashboardGridHeaderBadge(&headerState, max(1, headerContentWidth-1), titleText)
	if badge == "" {
		titleWidth = headerContentWidth
	}
	title := ansi.Truncate(titleText, max(1, titleWidth), "…")
	hdr := " " + theme.OverlayTitle.Render(title)
	if badge != "" {
		hdr += "  " + theme.Badge.Render(catalog.SafeText(badge))
	}
	var lines []string
	lines = append(lines, hdr)
	if st.entry.Tile.Description != "" {
		lines = append(lines, " "+theme.Dim.Render(ansi.Truncate(catalog.SafeText(st.entry.Tile.Description), width-2, "…")))
	}
	if dropLine := dashboardTileSettingDropLine(st, width-2); dropLine != "" {
		lines = append(lines, dropLine)
	}
	lines = append(lines, theme.Rule.Render(strings.Repeat("─", width)))
	maxLines := int(^uint(0) >> 1)
	if dashboardZoomUsesFixedHeight(st) {
		maxLines = max(1, bodyH-lipgloss.Height(strings.Join(lines, "\n")))
	}
	bodyStart := len(lines)
	bodyScroll := max(0, v.zoomScroll-bodyStart)
	bodyLines := renderTileBody(st, innerW, maxLines, true, bodyScroll, bodyH)
	lines = append(lines, bodyLines...)

	maxScroll := max(0, len(lines)-bodyH)
	if v.zoomScroll > maxScroll {
		v.zoomScroll = maxScroll
	}
	end := min(len(lines), v.zoomScroll+bodyH)
	return strings.Join(lines[v.zoomScroll:end], "\n")
}

func dashboardTileSettingDropLine(st *tileRenderState, width int) string {
	if len(st.entry.Tile.SettingDrops) == 0 {
		return ""
	}
	const maxPaths = 3
	visible := min(len(st.entry.Tile.SettingDrops), maxPaths)
	paths := make([]string, 0, visible+1)
	for _, path := range st.entry.Tile.SettingDrops[:visible] {
		paths = append(paths, strings.Join(strings.Fields(catalog.SafeText(path)), " "))
	}
	const prefix = " settings unreadable: "
	remaining := len(st.entry.Tile.SettingDrops) - len(paths)
	suffix := ""
	if remaining > 0 {
		suffix = fmt.Sprintf(", +%d more", remaining)
	}
	pathWidth := width - ansi.StringWidth(prefix) - ansi.StringWidth(suffix)
	if pathWidth < 1 {
		return theme.Dim.Render(ansi.Truncate(prefix+suffix, max(1, width), "…"))
	}
	pathList := ansi.Truncate(strings.Join(paths, ", "), pathWidth, "…")
	return theme.Dim.Render(prefix + pathList + suffix)
}

func dashboardTileTitle(entry catalog.DashboardTileEntry) string {
	if title := catalog.SafeText(entry.Tile.Title); title != "" {
		return title
	}
	if entry.Tile.Type == "markdown" {
		return "Markdown"
	}
	return "Tile " + catalog.SafeText(entry.ID)
}
