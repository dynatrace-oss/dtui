package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

type dashboardLineRange struct {
	start int
	end   int
}

type dashboardViewportCache struct {
	width       int
	height      int
	generation  uint64
	headerLines int
	valid       bool
}

// --- View --------------------------------------------------------------------

func (v *dashboardView) View(width, height int) string {
	v.width, v.height = width, height
	if width < 20 {
		width = 20
	}
	if height < 4 {
		height = 4
	}

	header, schemaNotice, varsBar, headerLines := v.renderChrome(width)
	var b strings.Builder
	b.WriteString(header + "\n")
	if schemaNotice != "" {
		b.WriteString(schemaNotice + "\n")
	}

	if varsBar != "" {
		b.WriteString(varsBar + "\n")
	}
	bodyH := max(2, height-headerLines)

	if v.docLoading {
		b.WriteString(" " + theme.Spinner.Render(theme.Spin()+" loading dashboard…"))
		return b.String()
	}
	if v.docErr != nil {
		b.WriteString(" " + theme.Error.Render("✗ "+wrap(catalog.SafeText(v.docErr.Error()), width-3)))
		return b.String()
	}
	if v.varMode != varPickerOff {
		b.WriteString(v.renderVarPicker(width, bodyH))
		return b.String()
	}
	if len(v.tiles) == 0 {
		b.WriteString("\n" + lipgloss.PlaceHorizontal(width, lipgloss.Center, theme.Dim.Render("∅ dashboard has no tiles")))
		return b.String()
	}
	if v.zoomed {
		b.WriteString(v.renderZoomedTile(width, bodyH))
		return b.String()
	}
	b.WriteString(v.renderGrid(width, bodyH))
	v.cacheTileRanges(width, height, headerLines)
	return b.String()
}

func (v *dashboardView) primeMarkdownJobsForCurrentScreen() {
	if !v.hasMarkdownTiles || v.width <= 0 || v.height <= 0 {
		return
	}
	if v.zoomed {
		st := v.focusedTile()
		if st == nil || st.entry.Tile.Type != "markdown" {
			return
		}
	}
	if v.docLoading || v.docErr != nil || v.varMode != varPickerOff || len(v.tiles) == 0 {
		return
	}
	width, height := max(20, v.width), max(4, v.height)
	_, _, _, headerLines := v.renderChrome(width)
	bodyH := max(2, height-headerLines)
	if v.zoomed {
		v.renderZoomedTile(width, bodyH)
		return
	}
	v.ensureTileRangeCache(width, height)
}

func (v *dashboardView) renderChrome(width int) (header, schemaNotice, varsBar string, headerLines int) {
	header = v.renderHeader(width)
	var notices []string
	if notice := v.renderSchemaNotice(width); notice != "" {
		notices = append(notices, notice)
	}
	if notice := v.renderSettingDropNotice(width); notice != "" {
		notices = append(notices, notice)
	}
	schemaNotice = strings.Join(notices, "\n")
	varsBar = v.renderVarsBar(width)
	headerLines = lipgloss.Height(header)
	if schemaNotice != "" {
		headerLines += lipgloss.Height(schemaNotice)
	}
	if varsBar != "" {
		headerLines += lipgloss.Height(varsBar)
	}
	return
}

func (v *dashboardView) renderSettingDropNotice(width int) string {
	if v.doc == nil || !catalog.DashboardDocVersionSupported(v.doc.Version) {
		return ""
	}
	total := 0
	for _, tile := range v.doc.Tiles {
		total += len(tile.SettingDrops)
	}
	if total == 0 {
		return ""
	}
	message := fmt.Sprintf(" %d tile settings unreadable; using defaults", total)
	return ansi.Truncate(theme.Dim.Render(message), width, "…")
}

func (v *dashboardView) cacheTileRanges(width, height, headerLines int) {
	v.tileRangeCache = dashboardViewportCache{
		width:       width,
		height:      height,
		generation:  v.tileSetGeneration,
		headerLines: headerLines,
		valid:       true,
	}
}

func (v *dashboardView) invalidateTileRangeCache() {
	v.tileRangeCache.valid = false
}

func (v *dashboardView) ensureTileRangeCache(width, height int) {
	cache := v.tileRangeCache
	if cache.valid && cache.width == width && cache.height == height &&
		cache.generation == v.tileSetGeneration && len(v.tileRanges) == len(v.tiles) {
		return
	}
	_, _, _, headerLines := v.renderChrome(width)
	v.renderGrid(width, max(2, height-headerLines))
	v.cacheTileRanges(width, height, headerLines)
}

func (v *dashboardView) adjustCachedGridScroll(bodyH int) {
	if v.focus >= 0 && v.focus < len(v.tileRanges) {
		focused := v.tileRanges[v.focus]
		if focused.start < v.scrollY {
			v.scrollY = focused.start
		} else if focused.end >= v.scrollY+bodyH {
			v.scrollY = focused.end - bodyH + 1
		}
	}
	totalLines := 0
	for _, r := range v.tileRanges {
		totalLines = max(totalLines, r.end+1)
	}
	if maxScroll := max(0, totalLines-bodyH); v.scrollY > maxScroll {
		v.scrollY = maxScroll
	}
	if v.scrollY < 0 {
		v.scrollY = 0
	}
}

func (v *dashboardView) renderHeader(width int) string {
	title := " " + theme.OverlayTitle.Render(catalog.SafeText(v.name))
	tfBadge := theme.Badge.Render(catalog.SafeText(v.tf.Label))
	var statusStr string
	if v.doc != nil {
		totalData, doneData := 0, 0
		for _, st := range v.tiles {
			if st.entry.Tile.Type == "data" {
				totalData++
				if st.hasLoaded {
					doneData++
				}
			}
		}
		if v.Busy() {
			statusStr = theme.Spinner.Render(fmt.Sprintf("%s %d/%d tiles", theme.Spin(), doneData, totalData))
		} else {
			statusStr = theme.Dim.Render(fmt.Sprintf("%d tiles", len(v.tiles)))
		}
	}
	line := title + "  " + tfBadge
	if statusStr != "" {
		line += "  " + statusStr
	}
	return ansi.Truncate(line, width, "…")
}

func (v *dashboardView) renderSchemaNotice(width int) string {
	if v.doc == nil || catalog.DashboardDocVersionSupported(v.doc.Version) {
		return ""
	}
	message := fmt.Sprintf(
		" ⚠ Dashboard document version %d is outside the supported versions %d–%d; parsed best-effort",
		v.doc.Version,
		catalog.DashboardDocMinimumSupportedVersion,
		catalog.DashboardDocSupportedVersion,
	)
	return ansi.Truncate(theme.Error.Render(message), width, "…")
}

func (v *dashboardView) renderVarsBar(width int) string {
	var parts []string
	for _, vs := range v.vars {
		if !vs.def.IsVisible() {
			continue
		}
		key := strings.Join(strings.Fields(catalog.SafeText(vs.def.Key)), " ")
		var valStr string
		switch {
		case vs.cycle:
			valStr = theme.Error.Render("cycle; default")
		case vs.budgetFallback:
			valStr = theme.Error.Render("budget; default")
		case vs.loading:
			valStr = theme.Spinner.Render(theme.Spin())
		case vs.err != nil:
			valStr = theme.Error.Render("err")
		case vs.def.IsMultiple() && vs.allSel && len(vs.options) > 0:
			valStr = theme.HeaderVal.Render(fmt.Sprintf("All (%d)", len(vs.options)))
		case len(vs.selected) == 0:
			valStr = theme.Dim.Render("∅")
		case len(vs.selected) == 1:
			value := strings.Join(strings.Fields(catalog.SafeText(vs.selected[0])), " ")
			valStr = theme.HeaderVal.Render(ansi.Truncate(value, 20, "…"))
		default:
			valStr = theme.HeaderVal.Render(fmt.Sprintf("%d selected", len(vs.selected)))
		}
		parts = append(parts, theme.Label.Render("$"+key)+"="+valStr)
	}
	if len(parts) == 0 {
		return ""
	}
	return ansi.Truncate(" "+strings.Join(parts, "  "), width, "…")
}

func (v *dashboardView) renderVarPicker(width, bodyH int) string {
	editable := v.editableVisibleVars()
	if len(editable) == 0 {
		return ""
	}
	var lines []string
	switch v.varMode {
	case varPickerSelectVar:
		lines = append(lines, theme.OverlayTitle.Render("Dashboard Variables"))
		lines = append(lines, "")
		for i, vs := range editable {
			prefix := "  "
			style := lipgloss.NewStyle()
			if i == v.varCursor {
				prefix = "▸ "
				style = theme.Selected
			}
			curVal := strings.Join(vs.selected, ", ")
			if vs.def.IsMultiple() && vs.allSel {
				curVal = fmt.Sprintf("All (%d)", len(vs.options))
			}
			varType := vs.def.Type
			if vs.def.Type == "code" {
				varType = "code variable — default only"
			}
			row := fmt.Sprintf("%s$%-18s (%s)  = %s", prefix, catalog.SafeText(vs.def.Key), catalog.SafeText(varType), ansi.Truncate(catalog.SafeText(curVal), 36, "…"))
			lines = append(lines, style.Render(row))
		}
	case varPickerSelectOpt:
		cur := editable[v.varCursor]
		lines = append(lines, theme.OverlayTitle.Render("$"+catalog.SafeText(cur.def.Key))+"  "+theme.Dim.Render("("+catalog.SafeText(cur.def.Type)+")"))
		lines = append(lines, "")
		if len(cur.options) == 0 {
			lines = append(lines, theme.Dim.Render("∅ no options returned"))
		} else {
			maxShow := max(5, bodyH-6)
			start := 0
			if v.optCursor >= maxShow {
				start = v.optCursor - maxShow + 1
			}
			end := min(len(cur.options), start+maxShow)
			for i := start; i < end; i++ {
				opt := cur.options[i]
				prefix := "  "
				style := lipgloss.NewStyle()
				if i == v.optCursor {
					prefix = "▸ "
					style = theme.Selected
				}
				box := ""
				if cur.def.IsMultiple() {
					if v.optChecked[opt] {
						box = "[x] "
					} else {
						box = "[ ] "
					}
				}
				lines = append(lines, style.Render(prefix+box+ansi.Truncate(catalog.SafeText(opt), max(10, width-14), "…")))
			}
		}
	case varPickerEditText:
		cur := editable[v.varCursor]
		lines = append(lines, theme.OverlayTitle.Render("Edit $"+catalog.SafeText(cur.def.Key)))
		lines = append(lines, "")
		lines = append(lines, "  "+theme.HeaderVal.Render(v.textBuf+"▌"))
	}
	return "\n" + lipgloss.PlaceHorizontal(width, lipgloss.Center, theme.OverlayBox.Render(strings.Join(lines, "\n")))
}
