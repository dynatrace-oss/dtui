package tui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Dynatrace/dtctl/pkg/exec"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

type dashDocOwner struct{ v *dashboardView }

type dashVarOwner struct {
	v          *dashboardView
	key        string
	dispatchID uint64
}

type dashTileOwner struct {
	v          *dashboardView
	idx        int
	dispatchID uint64
}

type dashVarState struct {
	def                catalog.DashboardVariable
	options            []string
	selected           []string
	allSel             bool
	queryFingerprint   string
	loadingFingerprint string
	loadedFingerprint  string
	loadingDispatchID  uint64
	resolved           bool
	loading            bool
	err                error
	blockedReason      string
	cycle              bool
	budgetFallback     bool
}

func (vs *dashVarState) blocked() bool {
	return vs.blockedReason != ""
}

func (vs *dashVarState) pinnedDefault() bool {
	return vs.cycle || vs.budgetFallback
}

type varPickerMode int

const (
	varPickerOff varPickerMode = iota
	varPickerSelectVar
	varPickerSelectOpt
	varPickerEditText
)

// dashboardView renders a Dynatrace dashboard document (document API) as a
// scrollable, keyboard-navigable grid of live DQL data tiles, markdown tiles,
// and interactive variables. Strictly read-only (ADR-0011).
type dashboardView struct {
	ds *dataSource
	id string
	// name starts from the list row and updates from the fetched document.
	name string
	rec  map[string]any // list-row metadata for links/fallback

	tf               catalog.Timeframe
	tfOverridden     bool
	viewCtx          context.Context
	viewCancel       context.CancelFunc
	generationCtx    context.Context
	generationCancel context.CancelFunc
	generationNow    time.Time
	suspended        bool

	doc        *catalog.DashboardDoc
	docLoading bool
	docErr     error

	vars         []*dashVarState
	varByKey     map[string]*dashVarState
	knownVarKeys map[string]bool
	blockedVars  map[string]string

	tiles               []*tileRenderState
	hasMarkdownTiles    bool
	rowIndices          [][]int // visual layout rows -> indices into tiles
	tileRanges          []dashboardLineRange
	tileSetGeneration   uint64
	tileRangeCache      dashboardViewportCache
	tileQueue           []int
	inFlight            int
	queryDispatchID     uint64
	markdownInFlight    int
	markdownDispatchID  uint64
	variableQueriesRun  int
	tileQueriesPrepared bool

	focus      int // focused tile index
	scrollY    int // vertical scroll offset in lines (grid mode)
	zoomed     bool
	zoomScroll int

	// Variable picker overlay state.
	varMode    varPickerMode
	varCursor  int
	optCursor  int
	optChecked map[string]bool
	textBuf    string

	width              int
	height             int
	seq                int
	documentGeneration uint64
	markdownStyle      string
}

func (v *dashboardView) nextQueryDispatchID() uint64 {
	v.queryDispatchID++
	return v.queryDispatchID
}

func newDashboardView(ds *dataSource, id, name string, rec map[string]any, tf catalog.Timeframe) *dashboardView {
	if name == "" {
		name = id
	}
	viewCtx, viewCancel := context.WithCancel(context.Background())
	return &dashboardView{
		ds:         ds,
		id:         id,
		name:       name,
		rec:        rec,
		tf:         tf,
		viewCtx:    viewCtx,
		viewCancel: viewCancel,
		varByKey:   map[string]*dashVarState{},
	}
}

func (v *dashboardView) generationTime() time.Time {
	if !v.generationNow.IsZero() {
		return v.generationNow
	}
	return catalog.Now()
}

func (v *dashboardView) Init() tea.Cmd { return v.Refresh() }

func (v *dashboardView) Refresh() tea.Cmd {
	if v.suspended {
		if v.doc != nil {
			v.invalidateTileQueries()
			for _, vs := range v.vars {
				if vs.def.Type == "query" && !vs.blocked() && !vs.pinnedDefault() {
					vs.resolved = false
					vs.loading = false
					vs.err = nil
				}
			}
		}
		return nil
	}
	if v.doc == nil || v.docLoading {
		return v.loadDocument()
	}
	refreshable := make(map[int]bool)
	for i, st := range v.tiles {
		if st.hasLoaded || st.loading || st.queued {
			refreshable[i] = true
		}
	}
	if len(refreshable) == 0 {
		refreshable = nil
	}
	dirtyVariables := v.queryVariablesWithChangedFingerprint()
	dirtyVariables = v.variableDirtyClosure(dirtyVariables)
	v.beginGeneration()
	hasPendingVariable := false
	for _, vs := range v.vars {
		if vs.def.Type == "query" && !vs.blocked() && !vs.pinnedDefault() && vs.loading {
			vs.loading = false
			vs.resolved = false
			vs.err = nil
			vs.loadingFingerprint = ""
		}
	}
	v.resetDirtyQueryVariables(dirtyVariables)
	v.invalidateTilesForDirtyVariables(dirtyVariables)
	for _, vs := range v.vars {
		if vs.def.Type == "query" && !vs.blocked() && !vs.pinnedDefault() && !vs.resolved {
			hasPendingVariable = true
		}
	}
	v.tileQueriesPrepared = false
	if hasPendingVariable {
		return v.dispatchPendingVarsOrTiles()
	}
	v.prepareTileQueries()
	return v.scheduleVisibleTiles(refreshable)
}

func (v *dashboardView) SetTimeframe(tf catalog.Timeframe) tea.Cmd {
	v.tf = tf
	v.tfOverridden = true
	if v.suspended {
		if v.doc != nil {
			v.invalidateTileQueries()
			for _, vs := range v.vars {
				if vs.def.Type == "query" && !vs.blocked() && !vs.pinnedDefault() {
					vs.resolved = false
					vs.loading = false
					vs.err = nil
				}
			}
		}
		return nil
	}
	if v.doc == nil {
		return v.loadDocument()
	}
	v.beginGeneration()
	v.invalidateTileQueries()
	return v.reloadVarsAndTiles()
}

func (v *dashboardView) Busy() bool {
	if v.docLoading || v.inFlight > 0 || len(v.tileQueue) > 0 || v.markdownInFlight > 0 {
		return true
	}
	for _, vs := range v.vars {
		if vs.loading {
			return true
		}
	}
	for _, st := range v.tiles {
		for _, job := range st.mdPending {
			if job != nil {
				return true
			}
		}
	}
	return false
}

func (v *dashboardView) InputActive() bool {
	return v.varMode != varPickerOff
}

func (v *dashboardView) Crumb() string {
	return "dashboard: " + catalog.SafeText(v.name)
}

func (v *dashboardView) Echo() string {
	if t := v.focusedTile(); t != nil && t.entry.Tile.Type == "data" && t.dql != "" {
		return v.ds.echoQueryWithOpts(t.dql, queryOpts{
			timeframeStart: t.timeframeStart,
			timeframeEnd:   t.timeframeEnd,
			segments:       t.segments,
			segmentsSet:    true,
		})
	}
	return "dtctl get dashboard " + catalog.ShellSingleQuote(v.id)
}

func (v *dashboardView) DQL() string {
	if t := v.focusedTile(); t != nil && t.entry.Tile.Type == "data" {
		if t.dql != "" {
			return t.dql
		}
		if v.doc != nil {
			return v.doc.QueryForTile(t.entry.Tile)
		}
		return t.entry.Tile.Query
	}
	return ""
}

func (v *dashboardView) Selection() (map[string]any, *catalog.Entity) {
	return map[string]any{
		"type": "dashboard",
		"id":   v.id,
		"name": v.name,
	}, nil
}

func (v *dashboardView) YankText() (text, label string, ok bool) {
	if t := v.focusedTile(); t != nil {
		if t.entry.Tile.Type == "data" && t.dql != "" {
			return t.dql, "tile DQL", true
		}
		if t.entry.Tile.Type == "markdown" && t.entry.Tile.Content != "" {
			return t.entry.Tile.Content, "markdown", true
		}
	}
	return v.id, "dashboard id", true
}

func (v *dashboardView) Hints() []keyHint {
	if v.varMode != varPickerOff {
		switch v.varMode {
		case varPickerSelectVar:
			return []keyHint{{Key: "j/k", Desc: "variable"}, {Key: "enter", Desc: "edit"}, {Key: "esc", Desc: "close"}}
		case varPickerSelectOpt:
			return []keyHint{{Key: "j/k", Desc: "option"}, {Key: "space", Desc: "toggle"}, {Key: "a", Desc: "all"}, {Key: "enter", Desc: "apply"}, {Key: "esc", Desc: "back"}}
		case varPickerEditText:
			return []keyHint{{Key: "enter", Desc: "apply"}, {Key: "esc", Desc: "back"}}
		}
	}
	if v.zoomed {
		return []keyHint{
			{Key: "j/k", Desc: "scroll"},
			{Key: "ctrl+q", Desc: "DQL"},
			{Key: "c", Desc: "copy"},
			{Key: "o", Desc: "browser"},
			{Key: "esc", Desc: "back to grid"},
		}
	}
	hints := []keyHint{
		{Key: "j/k", Desc: "tile"},
		{Key: "enter", Desc: "zoom"},
	}
	if len(v.editableVisibleVars()) > 0 {
		hints = append(hints, keyHint{Key: "v", Desc: "vars"})
	}
	hints = append(hints,
		keyHint{Key: "ctrl+q", Desc: "DQL"},
		keyHint{Key: "o", Desc: "browser"},
		keyHint{Key: "pgdn", Desc: "page down"},
		keyHint{Key: "pgup", Desc: "page up"},
	)
	return hints
}

func (v *dashboardView) focusedTile() *tileRenderState {
	if v.focus >= 0 && v.focus < len(v.tiles) {
		return v.tiles[v.focus]
	}
	return nil
}

// --- Update ------------------------------------------------------------------

func (v *dashboardView) Update(msg tea.Msg) tea.Cmd {
	v.markdownStyle = glamourMarkdownStyle()
	for _, st := range v.tiles {
		st.markdownStyle = v.markdownStyle
	}
	if result, ok := msg.(markdownRenderMsg); ok {
		if v.suspended || (v.generationCtx != nil && v.generationCtx.Err() != nil) {
			v.handleMarkdownRender(result)
			return nil
		}
		v.handleMarkdownRender(result)
		return v.finishUpdate(nil)
	}
	if size, ok := msg.(bodySizeMsg); ok {
		v.width, v.height = size.width, size.height
	}
	var cmd tea.Cmd
	switch {
	case v.suspended:
		if _, ok := msg.(dataMsg); ok {
			return nil
		}
		v.suspended = false
		resume := v.resumeGeneration()
		if _, ok := msg.(bodySizeMsg); ok {
			return v.finishUpdate(resume)
		}
		cmd = tea.Batch(resume, v.updateMessage(msg))
	case v.generationCtx != nil && v.generationCtx.Err() != nil:
		resume := v.resumeGeneration()
		if _, ok := msg.(bodySizeMsg); ok {
			return v.finishUpdate(resume)
		}
		cmd = tea.Batch(resume, v.updateMessage(msg))
	default:
		cmd = v.updateMessage(msg)
	}
	return v.finishUpdate(cmd)
}

func (v *dashboardView) finishUpdate(cmd tea.Cmd) tea.Cmd {
	if v.hasMarkdownTiles {
		v.primeMarkdownJobsForCurrentScreen()
	}
	markdownJobs := v.drainMarkdownJobs()
	if cmd == nil {
		return markdownJobs
	}
	if markdownJobs == nil {
		return cmd
	}
	return tea.Batch(cmd, markdownJobs)
}

func (v *dashboardView) updateMessage(msg tea.Msg) tea.Cmd {
	switch m := msg.(type) {
	case bodySizeMsg:
		return v.scheduleVisibleTiles(nil)
	case dataMsg:
		return v.handleData(m)
	case markdownRenderMsg:
		v.handleMarkdownRender(m)
		return nil
	case tea.KeyMsg:
		return v.handleKey(m)
	}
	return nil
}

func (v *dashboardView) handleData(msg dataMsg) tea.Cmd {
	if msg.seq != v.seq {
		return nil
	}
	switch owner := msg.owner.(type) {
	case dashDocOwner:
		if owner.v != v {
			return nil
		}
		v.docLoading = false
		if msg.err != nil {
			v.docErr = msg.err
			return nil
		}
		if len(msg.records) == 0 {
			v.docErr = fmt.Errorf("dashboard %q not found", v.id)
			return nil
		}
		rec := msg.records[0]
		if n := catalog.Str(rec, "name"); n != "" {
			v.name = n
		}
		doc, err := catalog.ParseDashboardDoc([]byte(catalog.Str(rec, "content")))
		if err != nil {
			v.docErr = err
			return nil
		}
		v.documentGeneration++
		v.doc = doc
		if !v.tfOverridden && doc.Settings.DefaultTimeframe != nil && doc.Settings.DefaultTimeframe.Enabled {
			if parsed, ok := catalog.ParseDashboardTimeframe(
				doc.Settings.DefaultTimeframe.Value.From,
				doc.Settings.DefaultTimeframe.Value.To,
				v.generationTime(),
			); ok {
				v.tf = parsed
			}
		}
		v.buildTiles()
		v.initVariables()
		return v.dispatchPendingVarsOrTiles()

	case dashVarOwner:
		if owner.v != v {
			return nil
		}
		vs := v.varByKey[owner.key]
		if vs == nil || !vs.loading || owner.dispatchID == 0 ||
			vs.loadingDispatchID != owner.dispatchID {
			return nil
		}
		vs.loadingDispatchID = 0
		if v.inFlight > 0 {
			v.inFlight--
		}
		vs.loading = false
		vs.resolved = true
		vs.err = msg.err
		vs.loadedFingerprint = vs.loadingFingerprint
		vs.loadingFingerprint = ""
		if msg.err == nil {
			vs.options = catalog.ExtractVariableOptions(msg.records)
			applyDefaultSelection(vs)
		}
		return v.dispatchPendingVarsOrTiles()

	case dashTileOwner:
		if owner.v != v {
			return nil
		}
		if owner.idx < 0 || owner.idx >= len(v.tiles) {
			return nil
		}
		st := v.tiles[owner.idx]
		if !st.loading || owner.dispatchID == 0 ||
			st.loadingDispatchID != owner.dispatchID {
			return nil
		}
		st.loadingDispatchID = 0
		st.loading = false
		st.hasLoaded = true
		st.loadedFingerprint = st.loadingFingerprint
		st.loadingFingerprint = ""
		st.records = msg.records
		st.queryNotices = append([]exec.QueryNotification(nil), msg.notices...)
		st.err = msg.err
		st.notices = len(msg.notices)
		v.invalidateTileRangeCache()
		if v.inFlight > 0 {
			v.inFlight--
		}
		return v.dispatchPendingVarsOrTiles()
	}
	return nil
}

// --- Keys --------------------------------------------------------------------

func (v *dashboardView) handleKey(msg tea.KeyMsg) tea.Cmd {
	if v.varMode != varPickerOff {
		return v.handleVarPickerKey(msg)
	}
	if v.zoomed {
		switch msg.String() {
		case "esc", "z", "enter":
			v.zoomed = false
			v.zoomScroll = 0
			return v.claimGridKey()
		case "j", "down":
			v.zoomScroll++
			return claimKey
		case "k", "up":
			if v.zoomScroll > 0 {
				v.zoomScroll--
			}
			return claimKey
		case "pgdn", "pgdown", "ctrl+d":
			v.zoomScroll += max(1, v.height/2)
			return claimKey
		case "pgup", "pageup", "ctrl+u":
			v.zoomScroll = max(0, v.zoomScroll-max(1, v.height/2))
			return claimKey
		case "g":
			v.zoomScroll = 0
			return claimKey
		}
		return nil
	}

	switch msg.String() {
	case "j", "down", "tab", "l", "right":
		if len(v.tiles) > 0 && v.focus < len(v.tiles)-1 {
			v.focus++
		}
		return v.claimGridKey()
	case "k", "up", "shift+tab", "h", "left":
		if v.focus > 0 {
			v.focus--
		}
		return v.claimGridKey()
	case "g":
		v.focus = 0
		v.scrollY = 0
		return v.claimGridKey()
	case "G":
		if len(v.tiles) > 0 {
			v.focus = len(v.tiles) - 1
		}
		return v.claimGridKey()
	case "pgdn", "pgdown", "ctrl+d":
		v.moveGridPage(1)
		return v.claimGridKey()
	case "pgup", "pageup", "ctrl+u":
		v.moveGridPage(-1)
		return v.claimGridKey()
	case "enter", "z":
		if len(v.tiles) > 0 {
			v.zoomed = true
			v.zoomScroll = 0
			return v.claimGridKey()
		}
	case "v":
		editable := v.editableVisibleVars()
		if len(editable) == 0 {
			return status("no editable variables on this dashboard")
		}
		v.varCursor = 0
		if len(editable) == 1 && editable[0].def.Type != "code" {
			v.openVarEditor(editable[0])
		} else {
			v.varMode = varPickerSelectVar
		}
		return claimKey
	}
	return nil
}

func (v *dashboardView) moveGridPage(direction int) {
	if len(v.rowIndices) == 0 || direction == 0 {
		return
	}
	currentRow := 0
	for rowIndex, row := range v.rowIndices {
		for _, idx := range row {
			if idx == v.focus {
				currentRow = rowIndex
				goto found
			}
		}
	}
found:
	pageRows := max(1, (v.height-4)/6)
	targetRow := max(0, min(len(v.rowIndices)-1, currentRow+direction*pageRows))
	if targetRow == currentRow {
		return
	}
	if v.focus < 0 || v.focus >= len(v.tiles) {
		return
	}
	currentX := v.tiles[v.focus].entry.Layout.X
	bestIdx, bestDistance := v.rowIndices[targetRow][0], int(^uint(0)>>1)
	for _, idx := range v.rowIndices[targetRow] {
		distance := v.tiles[idx].entry.Layout.X - currentX
		if distance < 0 {
			distance = -distance
		}
		if distance < bestDistance {
			bestIdx, bestDistance = idx, distance
		}
	}
	v.focus = bestIdx
}

func (v *dashboardView) editableVisibleVars() []*dashVarState {
	var out []*dashVarState
	for _, vs := range v.vars {
		if vs.def.IsVisible() && (vs.def.IsEditable() || vs.def.Type == "code") {
			out = append(out, vs)
		}
	}
	return out
}

func (v *dashboardView) openVarEditor(vs *dashVarState) {
	if vs.def.Type == "code" {
		return
	}
	if vs.def.Type == "text" {
		v.textBuf = ""
		if len(vs.selected) > 0 {
			v.textBuf = vs.selected[0]
		}
		v.varMode = varPickerEditText
		return
	}
	v.optCursor = 0
	v.optChecked = map[string]bool{}
	for _, s := range vs.selected {
		v.optChecked[s] = true
	}
	v.varMode = varPickerSelectOpt
}

func (v *dashboardView) handleVarPickerKey(msg tea.KeyMsg) tea.Cmd {
	editable := v.editableVisibleVars()
	if len(editable) == 0 {
		v.varMode = varPickerOff
		return claimKey
	}
	if v.varCursor >= len(editable) {
		v.varCursor = len(editable) - 1
	}
	cur := editable[v.varCursor]

	switch v.varMode {
	case varPickerSelectVar:
		switch msg.String() {
		case "esc":
			v.varMode = varPickerOff
		case "j", "down":
			if v.varCursor < len(editable)-1 {
				v.varCursor++
			}
		case "k", "up":
			if v.varCursor > 0 {
				v.varCursor--
			}
		case "enter":
			if cur.def.Type == "code" {
				return status("code variable uses its default value only")
			}
			v.openVarEditor(cur)
		}
		return claimKey

	case varPickerSelectOpt:
		switch msg.String() {
		case "esc":
			if len(editable) == 1 {
				v.varMode = varPickerOff
			} else {
				v.varMode = varPickerSelectVar
			}
		case "j", "down":
			if v.optCursor < len(cur.options)-1 {
				v.optCursor++
			}
		case "k", "up":
			if v.optCursor > 0 {
				v.optCursor--
			}
		case " ":
			if cur.def.IsMultiple() && v.optCursor >= 0 && v.optCursor < len(cur.options) {
				opt := cur.options[v.optCursor]
				v.optChecked[opt] = !v.optChecked[opt]
			}
		case "a":
			if cur.def.IsMultiple() {
				allOn := len(v.optChecked) == len(cur.options)
				v.optChecked = map[string]bool{}
				if !allOn {
					for _, opt := range cur.options {
						v.optChecked[opt] = true
					}
				}
			}
		case "enter":
			if cur.def.IsMultiple() {
				var sel []string
				for _, opt := range cur.options {
					if v.optChecked[opt] {
						sel = append(sel, opt)
					}
				}
				cur.selected = sel
				cur.allSel = len(cur.options) > 0 && len(sel) == len(cur.options)
			} else if v.optCursor >= 0 && v.optCursor < len(cur.options) {
				cur.selected = []string{cur.options[v.optCursor]}
			}
			v.varMode = varPickerOff
			return v.recomputeAfterVarChange(cur.def.Key)
		}
		return claimKey

	case varPickerEditText:
		switch msg.Type {
		case tea.KeyEsc:
			if len(editable) == 1 {
				v.varMode = varPickerOff
			} else {
				v.varMode = varPickerSelectVar
			}
		case tea.KeyEnter:
			cur.selected = []string{v.textBuf}
			v.varMode = varPickerOff
			return v.recomputeAfterVarChange(cur.def.Key)
		case tea.KeyBackspace:
			runes := []rune(v.textBuf)
			if len(runes) > 0 {
				v.textBuf = string(runes[:len(runes)-1])
			}
		case tea.KeyRunes:
			v.textBuf += string(msg.Runes)
		case tea.KeySpace:
			v.textBuf += " "
		}
		return claimKey
	}
	return claimKey
}
