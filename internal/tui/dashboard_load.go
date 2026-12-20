package tui

import (
	"context"
	"encoding/json"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Dynatrace/dtctl/pkg/exec"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

const (
	maxConcurrentDashboardQueries   = 10
	maxVariableQueriesPerGeneration = 10
)

type dashboardTileLoadFingerprint struct {
	DQL            string                  `json:"dql"`
	TimeframeStart string                  `json:"timeframeStart"`
	TimeframeEnd   string                  `json:"timeframeEnd"`
	Segments       []exec.FilterSegmentRef `json:"segments"`
	MaxRecords     int64                   `json:"maxRecords"`
	ScanLimitGB    float64                 `json:"scanLimitGB"`
}

func tileLoadFingerprint(st *tileRenderState) string {
	raw, _ := json.Marshal(dashboardTileLoadFingerprint{
		DQL:            st.dql,
		TimeframeStart: st.timeframeStart,
		TimeframeEnd:   st.timeframeEnd,
		Segments:       st.segments,
		MaxRecords:     st.entry.Tile.QuerySettings.MaxResultRecords,
		ScanLimitGB:    st.entry.Tile.QuerySettings.DefaultScanLimitGbytes,
	})
	return string(raw)
}

func (v *dashboardView) beginGeneration() {
	if v.generationCancel != nil {
		v.generationCancel()
	}
	if v.viewCtx == nil || v.viewCtx.Err() != nil {
		v.viewCtx, v.viewCancel = context.WithCancel(context.Background())
	}
	v.seq++
	v.generationCtx, v.generationCancel = context.WithCancel(v.viewCtx)
	v.generationNow = catalog.Now()
	v.tileQueue = nil
	v.inFlight = 0
	v.variableQueriesRun = 0
	for _, st := range v.tiles {
		st.loading = false
		st.queued = false
	}
}

func (v *dashboardView) Suspend() {
	v.suspended = true
	v.seq++
	if v.generationCancel != nil {
		v.generationCancel()
	}
	if v.viewCancel != nil {
		v.viewCancel()
	}
	v.generationCtx = nil
	v.generationCancel = nil
	v.viewCtx = nil
	v.viewCancel = nil
	v.tileQueue = nil
	v.invalidateTileRangeCache()
	v.inFlight = 0
	v.variableQueriesRun = 0
	for _, st := range v.tiles {
		st.loading = false
		st.queued = false
	}
	for _, vs := range v.vars {
		if vs.def.Type == "query" && !vs.blocked() && !vs.resolved {
			vs.loading = false
		}
	}
	if v.doc == nil {
		v.docLoading = false
	}
}

func (v *dashboardView) resumeGeneration() tea.Cmd {
	if v.doc == nil {
		return v.loadDocument()
	}
	v.beginGeneration()
	return v.dispatchPendingVarsOrTiles()
}

func (v *dashboardView) loadDocument() tea.Cmd {
	v.documentGeneration++
	for _, st := range v.tiles {
		st.mdPending = [2]*markdownRenderJob{}
	}
	v.beginGeneration()
	v.docLoading = true
	v.docErr = nil
	return v.ds.callContext(v.generationCtx, dashDocOwner{v}, v.seq, "dashboard-doc", catalog.Scope{}, v.id)
}

func (v *dashboardView) invalidateTileQueries() {
	v.tileQueriesPrepared = false
	v.invalidateTileRangeCache()
	v.tileQueue = nil
	v.inFlight = 0
	for _, st := range v.tiles {
		st.loading = false
		st.queued = false
		st.hasLoaded = false
		st.records = nil
		st.err = nil
		st.notices = 0
	}
}

func (v *dashboardView) claimGridKey() tea.Cmd {
	if cmd := v.scheduleVisibleTiles(nil); cmd != nil {
		return tea.Batch(claimKey, cmd)
	}
	return claimKey
}

func dashboardCatalogSegments(refs []exec.FilterSegmentRef) []catalog.DashboardSegmentRef {
	out := make([]catalog.DashboardSegmentRef, 0, len(refs))
	for _, ref := range refs {
		segment := catalog.DashboardSegmentRef{ID: ref.ID}
		for _, variable := range ref.Variables {
			segment.Variables = append(segment.Variables, catalog.DashboardSegmentVariable{
				Name:   variable.Name,
				Values: append([]string(nil), variable.Values...),
			})
		}
		out = append(out, segment)
	}
	return out
}

func dashboardExecSegments(refs []catalog.DashboardSegmentRef) []exec.FilterSegmentRef {
	out := make([]exec.FilterSegmentRef, 0, len(refs))
	for _, ref := range refs {
		segment := exec.FilterSegmentRef{ID: ref.ID}
		for _, variable := range ref.Variables {
			if variable.Name == "" || len(variable.Values) == 0 {
				continue
			}
			segment.Variables = append(segment.Variables, exec.FilterSegmentVariable{
				Name:   variable.Name,
				Values: append([]string(nil), variable.Values...),
			})
		}
		out = append(out, segment)
	}
	return out
}

func (v *dashboardView) variableQuerySegments() []exec.FilterSegmentRef {
	return dashboardExecSegments(catalog.DashboardSegmentsForTile(
		catalog.DashboardTile{},
		v.doc.Settings,
		dashboardCatalogSegments(v.ds.segments),
	))
}

func dashboardVariableLoadFingerprint(tf catalog.Timeframe, segments []exec.FilterSegmentRef) string {
	raw, _ := json.Marshal(struct {
		Timeframe catalog.Timeframe       `json:"timeframe"`
		Segments  []exec.FilterSegmentRef `json:"segments"`
	}{
		Timeframe: tf,
		Segments:  segments,
	})
	return string(raw)
}

func (v *dashboardView) queryVariablesWithChangedFingerprint() map[string]bool {
	dirty := make(map[string]bool)
	fingerprint := dashboardVariableLoadFingerprint(v.tf, v.variableQuerySegments())
	for _, vs := range v.vars {
		if vs.def.Type != "query" || vs.blocked() || vs.pinnedDefault() {
			continue
		}
		vs.queryFingerprint = fingerprint
		if vs.loading || !vs.resolved || vs.loadedFingerprint != fingerprint {
			dirty[vs.def.Key] = true
		}
	}
	return dirty
}

func (v *dashboardView) buildTiles() {
	rows := v.doc.LayoutRows()
	v.tileSetGeneration++
	v.tiles = nil
	v.hasMarkdownTiles = false
	v.tileRanges = nil
	v.tileRangeCache.valid = false
	v.tileQueriesPrepared = false
	v.rowIndices = make([][]int, 0, len(rows))
	for _, row := range rows {
		idxs := make([]int, 0, len(row))
		for _, entry := range row {
			idx := len(v.tiles)
			if entry.Tile.Type == "markdown" {
				v.hasMarkdownTiles = true
			}
			v.tiles = append(v.tiles, &tileRenderState{
				entry:         entry,
				markdownStyle: v.markdownStyle,
			})
			idxs = append(idxs, idx)
		}
		v.rowIndices = append(v.rowIndices, idxs)
	}
}

func (v *dashboardView) initVariables() {
	sorted := catalog.SortVariablesByDeps(v.doc.Variables)
	cyclic := catalog.CyclicVariables(v.doc.Variables)
	v.knownVarKeys = make(map[string]bool, len(v.doc.Variables))
	for _, def := range v.doc.Variables {
		v.knownVarKeys[def.Key] = true
	}
	v.blockedVars = catalog.BlockedDashboardVariables(v.doc.Variables)
	v.vars = make([]*dashVarState, 0, len(sorted))
	v.varByKey = make(map[string]*dashVarState, len(sorted))
	v.tileQueriesPrepared = false
	for _, def := range sorted {
		vs := &dashVarState{def: def}
		if reason, blocked := v.blockedVars[def.Key]; blocked {
			vs.blockedReason = reason
			vs.err = fmt.Errorf("%s", reason)
			vs.resolved = true
			if cyclic[def.Key] {
				applyDefaultSelection(vs)
				vs.cycle = true
			}
			v.vars = append(v.vars, vs)
			v.varByKey[def.Key] = vs
			continue
		}
		switch def.Type {
		case "text":
			val := ""
			if len(def.DefaultValue) > 0 {
				val = def.DefaultValue[0]
			}
			vs.selected = []string{val}
			vs.resolved = true
		case "code":
			if len(def.DefaultValue) > 0 {
				vs.selected = []string{def.DefaultValue[0]}
			}
			vs.resolved = true
		case "csv":
			vs.options = catalog.ParseCSVOptions(def.Input)
			applyDefaultSelection(vs)
			vs.resolved = true
		case "query":
			if cyclic[def.Key] {
				applyDefaultSelection(vs)
				vs.resolved = true
				vs.cycle = true
				vs.err = fmt.Errorf("dependency cycle; using default value")
			}
		default:
			vs.resolved = true
		}
		v.vars = append(v.vars, vs)
		v.varByKey[def.Key] = vs
	}
}

func applyDefaultSelection(vs *dashVarState) {
	def := vs.def
	if def.IsMultiple() {
		if vs.allSel {
			vs.selected = append([]string(nil), vs.options...)
			return
		}
		if len(vs.selected) > 0 {
			selected := make([]string, 0, len(vs.selected))
			for _, value := range vs.selected {
				if variableOptionExists(vs.options, value) {
					selected = append(selected, value)
				}
			}
			if len(selected) > 0 {
				vs.selected = selected
				vs.allSel = false
				return
			}
		}
		if def.DefaultValue.IsWildcard() || len(def.DefaultValue) == 0 {
			vs.selected = append([]string(nil), vs.options...)
			vs.allSel = true
			return
		}
		vs.selected = append([]string(nil), def.DefaultValue...)
		vs.allSel = false
		return
	}
	// Single-select.
	if len(vs.selected) > 0 && variableOptionExists(vs.options, vs.selected[0]) {
		return
	}
	if len(def.DefaultValue) > 0 && !def.DefaultValue.IsWildcard() {
		vs.selected = []string{def.DefaultValue[0]}
		return
	}
	if len(vs.options) > 0 {
		vs.selected = []string{vs.options[0]}
	} else {
		vs.selected = nil
	}
}

func variableOptionExists(options []string, value string) bool {
	for _, option := range options {
		if option == value {
			return true
		}
	}
	return false
}

func (v *dashboardView) reloadVarsAndTiles() tea.Cmd {
	v.tileQueue = nil
	v.inFlight = 0
	for _, st := range v.tiles {
		st.loading = false
	}
	for _, vs := range v.vars {
		if vs.def.Type == "query" && !vs.blocked() && !vs.pinnedDefault() {
			vs.resolved = false
			vs.loading = false
			vs.err = nil
			vs.loadingFingerprint = ""
		}
	}
	return v.dispatchPendingVarsOrTiles()
}

func (v *dashboardView) resolvedVarMap() map[string]catalog.DashboardVarValue {
	out := make(map[string]catalog.DashboardVarValue, len(v.vars))
	for _, vs := range v.vars {
		if !vs.resolved {
			continue
		}
		out[vs.def.Key] = catalog.DashboardVarValue{
			Values:   vs.selected,
			Multiple: vs.def.IsMultiple(),
		}
	}
	return out
}

func (v *dashboardView) dispatchPendingVarsOrTiles() tea.Cmd {
	var cmds []tea.Cmd
	start, end := catalog.TimeframeBounds(v.tf, v.generationTime())
	segments := v.variableQuerySegments()
	fingerprint := dashboardVariableLoadFingerprint(v.tf, segments)

	for _, vs := range v.vars {
		if vs.def.Type != "query" || vs.blocked() || vs.resolved || vs.pinnedDefault() || vs.loading {
			continue
		}
		vs.queryFingerprint = fingerprint
		if v.variableQueriesRun >= maxVariableQueriesPerGeneration {
			vs.options = nil
			vs.loading = false
			vs.resolved = true
			vs.err = nil
			vs.budgetFallback = true
			applyDefaultSelection(vs)
			continue
		}
		depsReady := true
		for _, dep := range catalog.DashboardVariableDeps(vs.def, v.knownVarKeys) {
			if dep == vs.def.Key {
				continue
			}
			if depState := v.varByKey[dep]; depState != nil && !depState.resolved {
				depsReady = false
				break
			}
		}
		if !depsReady {
			continue
		}
		if v.inFlight >= maxConcurrentDashboardQueries {
			continue
		}
		vs.loading = true
		vs.loadingFingerprint = fingerprint
		vs.loadingDispatchID = v.nextQueryDispatchID()
		v.inFlight++
		v.variableQueriesRun++
		varMap := catalog.WithTimeframeVars(v.resolvedVarMap(), start, end)
		q := catalog.SubstituteVariables(vs.def.Input, varMap)
		cmds = append(cmds, v.ds.queryWithOptsContext(v.generationCtx, dashVarOwner{
			v: v, key: vs.def.Key, dispatchID: vs.loadingDispatchID,
		}, v.seq, q, queryOpts{
			maxRecords:     1000,
			timeframeStart: start,
			timeframeEnd:   end,
			segments:       segments,
			segmentsSet:    true,
		}))
	}
	if tileCmd := v.startTileQueries(); tileCmd != nil {
		cmds = append(cmds, tileCmd)
	}
	return tea.Batch(cmds...)
}

func (v *dashboardView) startTileQueries() tea.Cmd {
	v.prepareTileQueries()
	return v.scheduleVisibleTilesPreservingQueue(nil)
}

func (v *dashboardView) prepareTileQueries() {
	now := v.generationTime()
	resolvedMap := v.resolvedVarMap()
	for _, st := range v.tiles {
		if st.entry.Tile.DecodeErr != "" {
			st.err = fmt.Errorf("%s", st.entry.Tile.DecodeErr)
			st.loading = false
			st.queued = false
			st.hasLoaded = true
			continue
		}
		if reason := v.tileBlockedReason(st); reason != "" {
			st.err = fmt.Errorf("%s", reason)
			st.loading = false
			st.queued = false
			st.hasLoaded = true
			continue
		}
		if st.entry.Tile.Type != "data" {
			continue
		}
		tf := v.tf
		st.timeframeLabel = ""
		st.timeframeBadge = ""
		if st.entry.Tile.Timeframe != nil && st.entry.Tile.Timeframe.Enabled {
			if override, ok := catalog.ParseDashboardTimeframe(st.entry.Tile.Timeframe.From, st.entry.Tile.Timeframe.To, now); ok {
				tf = override
				st.timeframeLabel = override.Label
				st.timeframeBadge = dashboardCompactTimeframeBadge(st.entry.Tile.Timeframe, override)
				if st.timeframeLabel == "" {
					st.timeframeLabel = "custom"
				}
			}
		}
		start, end := catalog.TimeframeBounds(tf, now)
		st.timeframeStart = start
		st.timeframeEnd = end
		st.dql = catalog.SubstituteVariables(v.doc.QueryForTile(st.entry.Tile), catalog.WithTimeframeVars(resolvedMap, start, end))
		if st.entry.Tile.Segments.Enabled {
			st.showSegmentBadge = len(st.entry.Tile.Segments.Value) > 0
		} else {
			st.showSegmentBadge = v.doc.Settings.DefaultSegments.Enabled &&
				len(v.doc.Settings.DefaultSegments.Value) > 0
		}
		st.segments = dashboardExecSegments(
			catalog.DashboardSegmentsForTile(st.entry.Tile, v.doc.Settings, dashboardCatalogSegments(v.ds.segments)),
		)
		fingerprint := tileLoadFingerprint(st)
		if st.loadedFingerprint != fingerprint && (st.hasLoaded || st.loadedFingerprint != "") {
			st.records = nil
			st.err = nil
			st.queryNotices = nil
			st.notices = 0
			st.hasLoaded = false
			st.loadedFingerprint = ""
			st.loadingFingerprint = ""
			v.invalidateTileRangeCache()
		}
		st.queryFingerprint = fingerprint
	}
	v.tileQueriesPrepared = true
}

func (v *dashboardView) tileVariablesResolved(st *tileRenderState) bool {
	for _, dep := range catalog.VariableDeps(v.doc.QueryForTile(st.entry.Tile), v.knownVarKeys) {
		if vs := v.varByKey[dep]; vs != nil && !vs.resolved {
			return false
		}
	}
	return true
}

func (v *dashboardView) tileBlockedReason(st *tileRenderState) string {
	if v.doc == nil {
		return ""
	}
	query := v.doc.QueryForTile(st.entry.Tile)
	for _, dep := range catalog.VariableDeps(query, v.knownVarKeys) {
		if reason, blocked := v.blockedVars[dep]; blocked {
			return fmt.Sprintf("variable $%s can't be read: %s", dep, reason)
		}
	}
	return ""
}

func (v *dashboardView) visibleTileIndices() []int {
	if v.zoomed {
		if v.focus >= 0 && v.focus < len(v.tiles) {
			return []int{v.focus}
		}
		return nil
	}
	if v.width <= 0 || v.height <= 0 || len(v.tiles) == 0 {
		return nil
	}
	width, height := max(20, v.width), max(4, v.height)
	v.ensureTileRangeCache(width, height)
	bodyH := max(2, height-v.tileRangeCache.headerLines)
	v.adjustCachedGridScroll(bodyH)
	start := v.scrollY
	end := start + bodyH*2 - 1
	var visible []int
	for idx, r := range v.tileRanges {
		if r.start <= end && r.end >= start {
			visible = append(visible, idx)
		}
	}
	return visible
}

func (v *dashboardView) gridOnScreenTileIndices() []int {
	if v.zoomed || v.width <= 0 || v.height <= 0 || v.docLoading || v.docErr != nil ||
		v.varMode != varPickerOff || len(v.tiles) == 0 {
		return nil
	}
	width, height := max(20, v.width), max(4, v.height)
	v.ensureTileRangeCache(width, height)
	bodyH := max(2, height-v.tileRangeCache.headerLines)
	v.adjustCachedGridScroll(bodyH)
	start := v.scrollY
	end := start + bodyH - 1
	var visible []int
	for idx, r := range v.tileRanges {
		if r.start <= end && r.end >= start {
			visible = append(visible, idx)
		}
	}
	return visible
}

func (v *dashboardView) scheduleVisibleTiles(eligible map[int]bool) tea.Cmd {
	return v.scheduleVisibleTilesWithQueuePolicy(eligible, false)
}

func (v *dashboardView) scheduleVisibleTilesPreservingQueue(eligible map[int]bool) tea.Cmd {
	return v.scheduleVisibleTilesWithQueuePolicy(eligible, true)
}

func (v *dashboardView) scheduleVisibleTilesWithQueuePolicy(eligible map[int]bool, preserveQueue bool) tea.Cmd {
	if !v.tileQueriesPrepared || v.generationCtx == nil || v.generationCtx.Err() != nil {
		return nil
	}
	visible := v.visibleTileIndices()
	visibleSet := make(map[int]bool, len(visible))
	for _, idx := range visible {
		visibleSet[idx] = true
	}
	queue := make([]int, 0, len(v.tileQueue))
	queued := make(map[int]bool, len(v.tileQueue))
	for _, idx := range v.tileQueue {
		if preserveQueue || visibleSet[idx] {
			queue = append(queue, idx)
			queued[idx] = true
		} else if idx >= 0 && idx < len(v.tiles) {
			v.tiles[idx].queued = false
		}
	}
	v.tileQueue = queue
	for _, idx := range visible {
		if idx < 0 || idx >= len(v.tiles) || queued[idx] || (eligible != nil && !eligible[idx]) {
			continue
		}
		st := v.tiles[idx]
		if st.entry.Tile.DecodeErr != "" || v.tileBlockedReason(st) != "" {
			continue
		}
		if st.entry.Tile.Type != "data" || !v.tileVariablesResolved(st) ||
			st.loading || (st.hasLoaded && eligible == nil) {
			continue
		}
		st.queued = true
		v.tileQueue = append(v.tileQueue, idx)
	}
	return v.dispatchTiles()
}

func (v *dashboardView) dispatchTiles() tea.Cmd {
	if len(v.tileQueue) == 0 || v.generationCtx == nil || v.generationCtx.Err() != nil {
		return nil
	}
	visible := make(map[int]bool)
	for _, idx := range v.visibleTileIndices() {
		visible[idx] = true
	}
	queue := make([]int, 0, len(v.tileQueue))
	for _, idx := range v.tileQueue {
		if visible[idx] {
			queue = append(queue, idx)
			continue
		}
		if idx >= 0 && idx < len(v.tiles) {
			v.tiles[idx].queued = false
		}
	}
	v.tileQueue = queue
	if len(v.tileQueue) == 0 || v.inFlight >= maxConcurrentDashboardQueries {
		return nil
	}
	var cmds []tea.Cmd
	for len(v.tileQueue) > 0 && v.inFlight < maxConcurrentDashboardQueries {
		idx := v.tileQueue[0]
		v.tileQueue = v.tileQueue[1:]
		st := v.tiles[idx]
		st.queued = false
		if st.entry.Tile.DecodeErr != "" {
			st.err = fmt.Errorf("%s", st.entry.Tile.DecodeErr)
			st.hasLoaded = true
			continue
		}
		if reason := v.tileBlockedReason(st); reason != "" {
			st.err = fmt.Errorf("%s", reason)
			st.hasLoaded = true
			continue
		}
		st.loading = true
		st.loadingSince = catalog.Now()
		st.loadingFingerprint = st.queryFingerprint
		st.loadingDispatchID = v.nextQueryDispatchID()
		v.invalidateTileRangeCache()
		v.inFlight++

		qopts := queryOpts{
			maxRecords:     st.entry.Tile.QuerySettings.MaxResultRecords,
			scanLimitGB:    st.entry.Tile.QuerySettings.DefaultScanLimitGbytes,
			timeframeStart: st.timeframeStart,
			timeframeEnd:   st.timeframeEnd,
			segments:       st.segments,
			segmentsSet:    true,
		}
		cmds = append(cmds, v.ds.queryWithOptsContext(v.generationCtx, dashTileOwner{
			v: v, idx: idx, dispatchID: st.loadingDispatchID,
		}, v.seq, st.dql, qopts))
	}
	return tea.Batch(cmds...)
}

func (v *dashboardView) recomputeAfterVarChange(changedKey string) tea.Cmd {
	v.beginGeneration()
	dirty := map[string]bool{changedKey: true}
	for _, vs := range v.vars {
		if vs.def.Type == "query" && !vs.blocked() && !vs.pinnedDefault() && vs.loading {
			vs.loading = false
			vs.loadingFingerprint = ""
		}
	}
	dirty = v.variableDirtyClosure(dirty)
	v.resetDirtyQueryVariables(dirty)
	v.invalidateTilesForDirtyVariables(dirty)
	v.tileQueriesPrepared = false
	return v.dispatchPendingVarsOrTiles()
}

func (v *dashboardView) variableDirtyClosure(dirty map[string]bool) map[string]bool {
	for changed := true; changed; {
		changed = false
		for _, vs := range v.vars {
			if vs.def.Type != "query" || vs.blocked() || vs.pinnedDefault() || dirty[vs.def.Key] {
				continue
			}
			for _, dep := range catalog.DashboardVariableDeps(vs.def, v.knownVarKeys) {
				if dirty[dep] {
					dirty[vs.def.Key] = true
					changed = true
					break
				}
			}
		}
	}
	return dirty
}

func (v *dashboardView) resetDirtyQueryVariables(dirty map[string]bool) {
	for _, vs := range v.vars {
		if vs.def.Type != "query" || vs.blocked() || vs.pinnedDefault() || !dirty[vs.def.Key] {
			continue
		}
		vs.resolved = false
		vs.loading = false
		vs.loadingFingerprint = ""
		vs.err = nil
	}
}

func (v *dashboardView) invalidateTilesForDirtyVariables(dirty map[string]bool) {
	for _, st := range v.tiles {
		if st.entry.Tile.Type != "data" {
			continue
		}
		for _, dep := range catalog.VariableDeps(v.doc.QueryForTile(st.entry.Tile), v.knownVarKeys) {
			if dirty[dep] {
				st.hasLoaded = false
				st.records = nil
				st.err = nil
				st.notices = 0
				st.queryNotices = nil
				st.loadedFingerprint = ""
				st.loadingFingerprint = ""
				v.invalidateTileRangeCache()
				break
			}
		}
	}
}
