package tui

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/Dynatrace/dtctl/pkg/output"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

// mdLinkRe strips Markdown links `[label](url)` -> `label` in table cells.
var mdLinkRe = regexp.MustCompile(`\[([^\]]+)\]\(([^)]+)\)`)

var dashboardImageAltEscaper = strings.NewReplacer(
	"\\", "\\\\",
	"[", "\\[",
	"]", "\\]",
	"*", "\\*",
	"_", "\\_",
	"`", "\\`",
)

const (
	minGridMarkdownBytes               = 4096
	maxZoomMarkdownBytes               = 16 * 1024
	markdownImagePreparationSlackBytes = 1024
	maxConcurrentMarkdownRenders       = 2
)

var renderMarkdownForTile = renderGlamourMarkdown
var dashboardMarkdownImagePreparer = prepareDashboardMarkdownImages

type dashboardMarkdownPreparation struct {
	text         string
	clipped      bool
	bytesVisited int
}

func renderMarkdownTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	original := st.entry.Tile.Content
	raw := strings.TrimSpace(original)
	if raw == "" {
		return []string{theme.Dim.Render("(empty markdown)")}
	}
	inputLimit := dashboardMarkdownInputLimit(width, maxLines, zoomed)
	prepared := st.mdPreparedText
	preparedClipped := st.mdPreparedClipped
	if !st.mdPreparedValid || st.mdPreparedRaw != original || st.mdPreparedLimit != inputLimit {
		preparation := dashboardMarkdownImagePreparer(original, inputLimit)
		prepared = preparation.text
		preparedClipped = preparation.clipped
		st.mdPreparedRaw = original
		st.mdPreparedText = prepared
		st.mdPreparedLimit = inputLimit
		st.mdPreparedClipped = preparedClipped
		st.mdPreparedValid = true
	}
	input, truncatedByRenderLimit := truncateDashboardMarkdown(
		strings.TrimSpace(prepared),
		inputLimit,
	)
	truncated := preparedClipped || truncatedByRenderLimit
	cacheIndex := 0
	if zoomed {
		cacheIndex = 1
	}
	style := st.markdownStyle
	if style == "" {
		style = "light"
	}
	key := markdownRenderCacheKey{
		width:         width,
		zoomed:        zoomed,
		input:         input,
		style:         style,
		originalBytes: len(original),
		truncated:     truncated,
	}
	st.mdRequested[cacheIndex] = key
	cache := &st.mdCaches[cacheIndex]
	if cache.valid && cache.key == key {
		lines := strings.Split(cache.rendered, "\n")
		if zoomed {
			return lines
		}
		return clampLinesWithMore(lines, maxLines)
	}

	if pending := st.mdPending[cacheIndex]; pending != nil && pending.key != key {
		st.mdPending[cacheIndex] = nil
	}
	if _, running := st.mdInFlight[key]; !running && st.mdPending[cacheIndex] == nil {
		st.mdPending[cacheIndex] = &markdownRenderJob{key: key}
	}
	lines := []string{theme.Dim.Render("rendering markdown…")}
	if zoomed {
		return lines
	}
	return clampLinesWithMore(lines, maxLines)
}

func prepareDashboardMarkdownImages(markdown string, inputLimit int) dashboardMarkdownPreparation {
	preparedLimit := max(0, inputLimit) + markdownImagePreparationSlackBytes
	return rewriteDashboardDataURIImagesWithStats(markdown, preparedLimit)
}

func replaceDashboardDataURIImages(markdown string) string {
	return rewriteDashboardDataURIImages(markdown, len(markdown))
}

// rewriteDashboardDataURIImages rewrites complete inline images; reference-style
// images and images with parenthesized titles are intentionally unchanged.
func rewriteDashboardDataURIImages(markdown string, preparedLimit int) string {
	return rewriteDashboardDataURIImagesWithStats(markdown, preparedLimit).text
}

func rewriteDashboardDataURIImagesWithStats(markdown string, preparedLimit int) dashboardMarkdownPreparation {
	preparedLimit = max(0, preparedLimit)
	scanLimit := min(len(markdown), preparedLimit)
	for scanLimit > 0 && scanLimit < len(markdown) && !utf8.RuneStart(markdown[scanLimit]) {
		scanLimit--
	}
	scan := markdown[:scanLimit]
	preparation := dashboardMarkdownPreparation{clipped: scanLimit < len(markdown)}
	var out strings.Builder
	out.Grow(min(scanLimit, preparedLimit))
	i := 0
	for i < len(scan) {
		if out.Len() >= preparedLimit {
			break
		}
		if scan[i] != '!' || i+1 >= len(scan) || scan[i+1] != '[' {
			_, size := utf8.DecodeRuneInString(scan[i:])
			next := i + size
			preparation.bytesVisited += next - i
			if !appendDashboardMarkdownPrefix(&out, scan[i:next], preparedLimit) {
				preparation.clipped = true
				break
			}
			i = next
			continue
		}
		escaped, backslashesVisited := dashboardMarkdownEscapedAt(scan, i)
		preparation.bytesVisited += backslashesVisited
		if escaped {
			_, size := utf8.DecodeRuneInString(scan[i:])
			next := i + size
			preparation.bytesVisited += next - i
			if !appendDashboardMarkdownPrefix(&out, scan[i:next], preparedLimit) {
				preparation.clipped = true
				break
			}
			i = next
			continue
		}
		end, rawAlt, destination, scannedTo, ok := parseDashboardInlineImage(scan, i)
		scannedTo = min(scanLimit, scannedTo)
		preparation.bytesVisited += scannedTo - i
		if !ok {
			if scannedTo == len(scan) && scanLimit < len(markdown) {
				preparation.clipped = true
				break
			}
			if !appendDashboardMarkdownPrefix(&out, scan[i:scannedTo], preparedLimit) {
				preparation.clipped = true
				break
			}
			i = scannedTo
			continue
		}
		if !strings.HasPrefix(strings.ToLower(destination), "data:") {
			if !appendDashboardMarkdownPrefix(&out, scan[i:end], preparedLimit) {
				preparation.clipped = true
				break
			}
			i = end
			continue
		}
		alt := strings.Join(strings.Fields(catalog.SafeText(rawAlt)), " ")
		placeholder := "[image]"
		if alt != "" {
			alt = dashboardImageAltEscaper.Replace(alt)
			placeholder = "[image: " + alt + "]"
		}
		if !appendDashboardMarkdownPrefix(&out, placeholder, preparedLimit) {
			preparation.clipped = true
			break
		}
		i = end
	}
	preparation.clipped = preparation.clipped || i < len(scan)
	preparation.text = out.String()
	return preparation
}

func appendDashboardMarkdownPrefix(out *strings.Builder, text string, limit int) bool {
	remaining := limit - out.Len()
	if len(text) <= remaining {
		out.WriteString(text)
		return true
	}
	cut := max(0, remaining)
	for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut--
	}
	out.WriteString(text[:cut])
	return false
}

func parseDashboardInlineImage(markdown string, start int) (int, string, string, int, bool) {
	furthest := min(len(markdown), start+2)
	if start+1 >= len(markdown) || markdown[start] != '!' || markdown[start+1] != '[' {
		return 0, "", "", furthest, false
	}
	altStart := start + 2
	furthest = altStart
	depth := 1
	var i int
	escaped := false
	for offset := range len(markdown) - altStart {
		i = altStart + offset
		furthest = i + 1
		if (markdown[i] == '\n' || markdown[i] == '\r') &&
			dashboardMarkdownParagraphBreakAt(markdown, i) {
			return 0, "", "", furthest, false
		}
		if escaped {
			escaped = false
			continue
		}
		switch markdown[i] {
		case '\\':
			escaped = true
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				goto altComplete
			}
		}
	}
	return 0, "", "", furthest, false

altComplete:
	if i == len(markdown)-1 || markdown[i+1] != '(' {
		return 0, "", "", furthest, false
	}
	rawAlt := markdown[altStart:i]
	i += 2
	furthest = i
	for i < len(markdown) && (markdown[i] == ' ' || markdown[i] == '\t') {
		i++
		furthest = i
	}
	if i >= len(markdown) {
		return 0, "", "", furthest, false
	}

	destinationStart := i
	destination := ""
	var plainStart int
	if markdown[i] == '<' {
		destinationStart++
		scanStart := i + 1
		escaped := false
		for offset := range len(markdown) - scanStart {
			i = scanStart + offset
			furthest = i + 1
			if escaped {
				escaped = false
				continue
			}
			switch markdown[i] {
			case '\\':
				escaped = true
			case '\n', '\r':
				return 0, "", "", furthest, false
			case '>':
				destination = markdown[destinationStart:i]
				i++
				furthest = i
				goto destinationComplete
			}
		}
		return 0, "", "", furthest, false
	}

	depth = 0
	plainStart = i
	escaped = false
	for offset := range len(markdown) - plainStart {
		i = plainStart + offset
		furthest = i + 1
		if escaped {
			escaped = false
			continue
		}
		switch markdown[i] {
		case '\\':
			escaped = true
		case '(':
			depth++
		case ')':
			if depth == 0 {
				goto plainDestinationComplete
			}
			depth--
		case ' ', '\t', '\n', '\r':
			goto plainDestinationComplete
		}
	}
	if escaped {
		i = len(markdown)
	}
plainDestinationComplete:
	if depth != 0 {
		return 0, "", "", furthest, false
	}
	destination = markdown[destinationStart:i]

destinationComplete:
	if destination == "" {
		return 0, "", "", furthest, false
	}
	for i < len(markdown) && (markdown[i] == ' ' || markdown[i] == '\t') {
		i++
		furthest = i
	}
	if i < len(markdown) && (markdown[i] == '"' || markdown[i] == '\'') {
		quote := markdown[i]
		i++
		furthest = i
		for i < len(markdown) {
			switch markdown[i] {
			case '\\':
				i += min(2, len(markdown)-i)
				furthest = i
			case '\n', '\r':
				return 0, "", "", i + 1, false
			default:
				if markdown[i] == quote {
					i++
					furthest = i
					goto titleComplete
				}
				i++
				furthest = i
			}
		}
		return 0, "", "", furthest, false
	}

titleComplete:
	for i < len(markdown) && (markdown[i] == ' ' || markdown[i] == '\t') {
		i++
		furthest = i
	}
	if i >= len(markdown) || markdown[i] != ')' {
		return 0, "", "", furthest, false
	}
	return i + 1, rawAlt, destination, i + 1, true
}

func dashboardMarkdownParagraphBreakAt(markdown string, index int) bool {
	next := index + 1
	if markdown[index] == '\r' && next < len(markdown) && markdown[next] == '\n' {
		next++
	}
	for next < len(markdown) && (markdown[next] == ' ' || markdown[next] == '\t') {
		next++
	}
	return next < len(markdown) && (markdown[next] == '\n' || markdown[next] == '\r')
}

func dashboardMarkdownEscapedAt(markdown string, index int) (bool, int) {
	backslashes := 0
	for i := index - 1; i >= 0 && markdown[i] == '\\'; i-- {
		backslashes++
	}
	return backslashes%2 == 1, backslashes
}

func (v *dashboardView) drainMarkdownJobs() tea.Cmd {
	if !v.hasMarkdownTiles {
		return nil
	}
	for tileIndex, st := range v.tiles {
		for cacheIndex, pending := range st.mdPending {
			if pending == nil {
				continue
			}
			key := pending.key
			if key.zoomed != v.zoomed || (key.zoomed && tileIndex != v.focus) ||
				st.mdRequested[cacheIndex] != key {
				st.mdPending[cacheIndex] = nil
				continue
			}
			if _, running := st.mdInFlight[key]; running {
				st.mdPending[cacheIndex] = nil
			}
		}
	}
	if v.markdownInFlight >= maxConcurrentMarkdownRenders {
		return nil
	}

	var cmds []tea.Cmd
	for _, tileIndex := range v.markdownDispatchOrder() {
		st := v.tiles[tileIndex]
		for cacheIndex, pending := range st.mdPending {
			if pending == nil {
				continue
			}
			key := pending.key
			if v.markdownInFlight >= maxConcurrentMarkdownRenders {
				return tea.Batch(cmds...)
			}
			st.mdPending[cacheIndex] = nil
			if st.mdInFlight == nil {
				st.mdInFlight = make(map[markdownRenderCacheKey]uint64)
			}
			v.markdownDispatchID++
			dispatchID := v.markdownDispatchID
			st.mdInFlight[key] = dispatchID
			v.markdownInFlight++
			state := st
			generation := v.documentGeneration
			index := tileIndex
			view := v
			cmds = append(cmds, func() tea.Msg {
				var output string
				var renderErr error
				func() {
					defer func() {
						if recovered := recover(); recovered != nil {
							renderErr = fmt.Errorf("markdown render panicked: %v", recovered)
						}
					}()
					output, renderErr = renderMarkdownForTile(key.input, key.width, key.style)
				}()
				return markdownRenderMsg{
					view:               view,
					documentGeneration: generation,
					tileIndex:          index,
					state:              state,
					dispatchID:         dispatchID,
					key:                key,
					output:             output,
					err:                renderErr,
				}
			})
		}
	}
	return tea.Batch(cmds...)
}

func (v *dashboardView) markdownDispatchOrder() []int {
	order := make([]int, 0, len(v.tiles))
	seen := make(map[int]bool, len(v.tiles))
	appendTile := func(index int) {
		if index >= 0 && index < len(v.tiles) && !seen[index] {
			order = append(order, index)
			seen[index] = true
		}
	}
	if v.zoomed {
		appendTile(v.focus)
	}
	for _, index := range v.gridOnScreenTileIndices() {
		appendTile(index)
	}
	for index := range v.tiles {
		appendTile(index)
	}
	return order
}

func (v *dashboardView) handleMarkdownRender(msg markdownRenderMsg) {
	if msg.view != v || msg.dispatchID == 0 || msg.state == nil ||
		msg.state.mdInFlight[msg.key] != msg.dispatchID {
		return
	}
	delete(msg.state.mdInFlight, msg.key)
	v.markdownInFlight--
	if msg.view != v || msg.documentGeneration != v.documentGeneration ||
		msg.tileIndex < 0 || msg.tileIndex >= len(v.tiles) {
		return
	}
	st := v.tiles[msg.tileIndex]
	if st != msg.state {
		return
	}
	cacheIndex := 0
	if msg.key.zoomed {
		cacheIndex = 1
	}
	if msg.key.zoomed != v.zoomed || (msg.key.zoomed && v.focus != msg.tileIndex) ||
		st.mdRequested[cacheIndex] != msg.key {
		return
	}

	rendered := strings.TrimSpace(msg.output)
	var notes []string
	if msg.err != nil {
		rendered = wrap(catalog.SafeText(msg.key.input), msg.key.width)
		if errors.Is(msg.err, errMarkdownTooComplex) {
			notes = append(notes, "shown as plain text (markdown too complex)")
		}
	}
	if msg.key.truncated {
		notes = append(notes, fmt.Sprintf(
			"markdown truncated (showing %d of %d KB); press o for the full tile",
			markdownKilobytes(len(msg.key.input)),
			markdownKilobytes(msg.key.originalBytes),
		))
	}
	lines := strings.Split(rendered, "\n")
	if len(notes) > 0 {
		noteLines := make([]string, 0, len(notes))
		for _, note := range notes {
			for _, line := range wrapLines(note, msg.key.width) {
				noteLines = append(noteLines, theme.Dim.Render(line))
			}
		}
		lines = append(noteLines, lines...)
	}
	cache := &st.mdCaches[cacheIndex]
	cache.key = msg.key
	cache.rendered = strings.Join(lines, "\n")
	cache.valid = true
	v.invalidateTileRangeCache()
}

func dashboardMarkdownInputLimit(width, maxLines int, zoomed bool) int {
	if zoomed {
		return maxZoomMarkdownBytes
	}
	width = min(max(width, 1), 1000)
	maxLines = min(max(maxLines, 1), 200)
	return max(minGridMarkdownBytes, maxLines*width*8)
}

func markdownKilobytes(size int) int {
	if size == 0 {
		return 0
	}
	return (size-1)/1024 + 1
}

func truncateDashboardMarkdown(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	cut := max(0, limit)
	for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut--
	}
	if newline := strings.LastIndexByte(text[:cut], '\n'); newline >= 0 {
		cut = newline + 1
	}
	return text[:cut], true
}

// --- table / raw / recordList ------------------------------------------------

type dashboardTableVisibleWindow struct {
	start  int
	end    int
	active bool
}

func renderTableTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	vs := st.entry.Tile.VisualizationSettings
	records := sortTableRecords(st.records, vs.Table)
	cols := tableColumnsForTile(records, vs)
	if len(cols) == 0 {
		return []string{theme.Dim.Render("∅ empty record")}
	}
	mdCols := markdownColumns(vs)

	// Cap visible columns in compact card view so each column stays readable.
	maxCols := len(cols)
	if !zoomed {
		capCols := max(1, width/14)
		if maxCols > capCols {
			maxCols = capCols
		}
	}
	cols = cols[:maxCols]
	for len(cols) > 1 && width < 2+len(cols)*6+(len(cols)-1)*2 {
		cols = cols[:len(cols)-1]
	}

	// Compute column widths proportional to content, fitting into width.
	colW := make([]int, len(cols))
	for i, c := range cols {
		colW[i] = ansi.StringWidth(c)
	}
	sampleRows := min(len(records), 20)
	for r := range sampleRows {
		for i, c := range cols {
			cell := formatTableCell(records[r][c], c, vs, mdCols[c])
			if w := ansi.StringWidth(cell); w > colW[i] {
				colW[i] = w
			}
		}
	}
	sepW := (len(cols) - 1) * 2
	avail := width - 2 - sepW
	if avail < len(cols)*4 {
		avail = len(cols) * 4
	}

	// Header line.
	if zoomed {
		fitTableZoomColumnWidths(colW, avail)
	} else {
		fitColumnWidths(colW, avail)
	}
	hdrParts := make([]string, len(cols))
	for i, c := range cols {
		h := ansi.Truncate(strings.ToUpper(catalog.SafeText(c)), colW[i], "…")
		hdrParts[i] = theme.TableHeader.Render(padRight(h, colW[i]))
	}
	out := []string{" " + strings.Join(hdrParts, "  ")}

	rowCap := maxLines - 1
	if zoomed {
		rowCap = len(records)
	}
	omitted := 0
	rows := records
	if len(rows) > rowCap {
		if rowCap > 1 {
			omitted = len(rows) - (rowCap - 1)
			rows = rows[:rowCap-1]
		} else {
			omitted = len(rows) - rowCap
			rows = rows[:rowCap]
		}
	}

	for rowIndex, rec := range rows {
		if zoomed && st.tableVisibleWindow.active &&
			(rowIndex < st.tableVisibleWindow.start || rowIndex >= st.tableVisibleWindow.end) {
			out = append(out, "")
			continue
		}
		parts := make([]string, len(cols))
		for i, c := range cols {
			rawVal := rec[c]
			cell := formatTableCell(rawVal, c, vs, mdCols[c])
			trunc := padRight(ansi.Truncate(cell, colW[i], "…"), colW[i])
			if cls, ok := evalFieldThreshold(c, rawVal, vs.Thresholds); ok {
				trunc = dashboardClass(cls, trunc)
			} else if cls, ok := evalDashboardColoring(vs.Coloring, c, rawVal); ok {
				trunc = dashboardClass(cls, trunc)
			} else if cls := catalog.SeverityFieldClass(c, cell); cls != "" {
				trunc = dashboardClass(cls, trunc)
			}
			parts[i] = trunc
		}
		out = append(out, " "+strings.Join(parts, "  "))
	}
	if omitted > 0 && !zoomed {
		out = append(out, theme.Dim.Render(fmt.Sprintf(" … +%d more rows (enter to zoom)", omitted)))
	}
	return out
}

func tableColumnsForTile(records []map[string]any, vs catalog.DashboardVizSettings) []string {
	hidden := map[string]bool{}
	if vs.Table != nil {
		for _, h := range vs.Table.HiddenColumns {
			if len(h) > 0 {
				hidden[strings.Join(h, ".")] = true
			}
		}
	}
	present := map[string]bool{}
	for _, rec := range records {
		for k := range rec {
			if !hidden[k] {
				present[k] = true
			}
		}
	}

	var cols []string
	seen := map[string]bool{}
	if vs.Table != nil && len(vs.Table.ColumnOrder) > 0 {
		for _, c := range catalog.ParseTableColumnOrder(vs.Table.ColumnOrder) {
			if present[c] && !seen[c] {
				cols = append(cols, c)
				seen[c] = true
			}
		}
	}
	var rest []string
	for k := range present {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Slice(rest, func(i, j int) bool {
		iNumeric := dashboardTableNumericField(records, rest[i])
		jNumeric := dashboardTableNumericField(records, rest[j])
		if iNumeric != jNumeric {
			return !iNumeric
		}
		return rest[i] < rest[j]
	})
	return append(cols, rest...)
}

func dashboardTableNumericField(records []map[string]any, field string) bool {
	for _, record := range records {
		if _, ok := catalog.FloatValue(record[field]); ok {
			return true
		}
		if values := dashFloatSeries(record[field]); len(values) > 0 {
			return true
		}
	}
	return false
}

func markdownColumns(vs catalog.DashboardVizSettings) map[string]bool {
	out := map[string]bool{}
	if vs.Table == nil {
		return out
	}
	for _, ov := range vs.Table.ColumnTypeOverrides {
		if strings.EqualFold(ov.Value, "markdown") {
			for _, f := range ov.Fields {
				out[f] = true
			}
		}
	}
	return out
}

func formatTableCell(val any, col string, vs catalog.DashboardVizSettings, isMD bool) string {
	if val == nil {
		return "—"
	}
	if dashboardDurationField(col) {
		if _, ok := catalog.FloatValue(val); ok {
			return catalog.FormatNs(val)
		}
	}
	if vs.Table != nil && vs.Table.EnableSparklines {
		if values := dashFloatSeries(val); len(values) > 1 {
			return output.RenderColoredSparkline(values, min(12, max(4, len(values))))
		}
	}
	if uo := findUnitOverride(vs.UnitsOverrides, col); uo != nil {
		if f, ok := catalog.FloatValue(val); ok {
			return catalog.FormatDashboardNumber(f, uo)
		}
	}
	if s, ok := val.(string); ok {
		if isTimestamp(s) {
			return catalog.FormatTime(s)
		}
		if isMD {
			s = mdLinkRe.ReplaceAllString(s, "$1")
		}
		return catalog.SafeText(strings.ReplaceAll(s, "\n", " "))
	}
	return catalog.SafeText(catalog.FormatValue(val))
}

func dashboardDurationField(field string) bool {
	field = strings.ToLower(strings.TrimSpace(field))
	return field == "duration" || strings.HasSuffix(field, ".duration") ||
		strings.HasSuffix(field, "_duration")
}

func dashboardRecordValue(field string, value any) string {
	if dashboardDurationField(field) {
		if _, ok := catalog.FloatValue(value); ok {
			return catalog.SafeText(catalog.FormatNs(value))
		}
	}
	return catalog.SafeText(catalog.FormatValue(value))
}

func sortTableRecords(records []map[string]any, cfg *catalog.DashboardTableCfg) []map[string]any {
	out := append([]map[string]any(nil), records...)
	if cfg == nil || cfg.SortBy.Field == "" {
		return out
	}
	field := cfg.SortBy.Field
	desc := strings.EqualFold(cfg.SortBy.Direction, "desc") || strings.EqualFold(cfg.SortBy.Direction, "descending")
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i][field], out[j][field]
		if av, ok := catalog.FloatValue(a); ok {
			if bv, ok := catalog.FloatValue(b); ok {
				if desc {
					return av > bv
				}
				return av < bv
			}
		}
		as, bs := strings.ToLower(catalog.FormatValue(a)), strings.ToLower(catalog.FormatValue(b))
		if desc {
			return as > bs
		}
		return as < bs
	})
	return out
}

func fitColumnWidths(colW []int, avail int) {
	sum := 0
	for i, w := range colW {
		if w < 4 {
			colW[i] = 4
		}
		if w > 40 {
			colW[i] = 40
		}
		sum += colW[i]
	}
	for sum > avail {
		maxIdx := 0
		for i := 1; i < len(colW); i++ {
			if colW[i] > colW[maxIdx] {
				maxIdx = i
			}
		}
		if colW[maxIdx] <= 4 {
			break
		}
		colW[maxIdx]--
		sum--
	}
}

func fitTableZoomColumnWidths(colW []int, avail int) {
	if len(colW) == 0 {
		return
	}
	if len(colW) == 1 {
		colW[0] = max(4, avail)
		return
	}
	last := len(colW) - 1
	fitColumnWidths(colW[:last], avail-4)
	used := 0
	for _, width := range colW[:last] {
		used += width
	}
	colW[last] = max(4, avail-used)
}
