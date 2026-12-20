package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Dynatrace/dtctl/pkg/exec"
	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardGalleryTypeDriftRendersWithoutPanicking(t *testing.T) {
	raw, err := os.ReadFile("testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	var gallery map[string]any
	if err := json.Unmarshal(raw, &gallery); err != nil {
		t.Fatal(err)
	}
	expectedTiles := len(gallery["tiles"].(map[string]any))
	replacements := []struct {
		label string
		value any
	}{
		{label: "integer", value: float64(1)},
		{label: "fractional", value: 216.578125},
		{label: "string", value: "x"},
		{label: "boolean", value: true},
		{label: "null", value: nil},
		{label: "array", value: []any{}},
		{label: "nested-array", value: []any{[]any{"a"}}},
		{label: "object", value: map[string]any{}},
		{label: "nested-object", value: map[string]any{"k": []any{float64(1)}}},
	}
	profiles := []struct {
		name string
		rows []map[string]any
	}{
		{name: "empty"},
		{name: "synthetic", rows: []map[string]any{{
			"value": 1, "count": 1, "name": "synthetic", "service": "synthetic",
			"requests": 1, "errors": 1, "timestamp": "2026-01-01T00:00:00Z",
		}}},
	}
	sizes := []struct {
		width  int
		height int
	}{
		{width: 160, height: 46},
		{width: 52, height: 18},
	}

	type driftedDashboard struct {
		label string
		raw   []byte
		doc   *catalog.DashboardDoc
	}
	uniqueDocs := make([]driftedDashboard, 0, len(replacements))
	for _, replacement := range replacements {
		drifted := dashboardGalleryWithTypeDrift(t, raw, replacement.value)
		doc, err := catalog.ParseDashboardDoc(drifted)
		if err != nil {
			t.Fatalf("%s drift: ParseDashboardDoc: %v", replacement.label, err)
		}
		if len(doc.Tiles) != expectedTiles {
			t.Fatalf("%s drift: tile count = %d, want %d", replacement.label, len(doc.Tiles), expectedTiles)
		}
		seen := false
		for _, previous := range uniqueDocs {
			if reflect.DeepEqual(doc, previous.doc) {
				seen = true
				break
			}
		}
		if !seen {
			uniqueDocs = append(uniqueDocs, driftedDashboard{
				label: replacement.label,
				raw:   drifted,
				doc:   doc,
			})
		}
	}

	for _, drifted := range uniqueDocs {
		for _, profile := range profiles {
			t.Run(fmt.Sprintf("%s/%s", drifted.label, profile.name), func(t *testing.T) {
				ds := &dataSource{
					sources: map[string]Source{
						"dashboard-doc": func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
							return []map[string]any{{"id": id, "name": "Synthetic drift", "content": string(drifted.raw)}}, nil
						},
					},
					runFn: func(string) ([]map[string]any, error) {
						return profile.rows, nil
					},
				}
				v := newDashboardView(ds, "dashboard-synthetic-drift", "Synthetic drift", nil, catalog.DefaultTimeframe)
				v.Update(bodySizeMsg{width: sizes[0].width, height: sizes[0].height})
				driveCmd(v, v.Init())
				if v.doc == nil {
					t.Fatalf("dashboard document did not load: %v", v.docErr)
				}
				if len(v.tiles) != expectedTiles {
					t.Fatalf("render tile count = %d, want %d", len(v.tiles), expectedTiles)
				}
				for _, size := range sizes {
					t.Run(fmt.Sprintf("%dx%d", size.width, size.height), func(t *testing.T) {
						v.Update(bodySizeMsg{width: size.width, height: size.height})
						for tileIndex := range v.tiles {
							v.focus = tileIndex
							v.zoomed = true
							v.zoomScroll = 0
							driveCmd(v, v.scheduleVisibleTiles(nil))
							_ = v.View(size.width, size.height)
							driveCmd(v, v.Update(spinnerTickMsg{}))
						}
						v.zoomed = false
						_ = v.View(size.width, size.height)
					})
				}
			})
		}
	}
}

func dashboardGalleryWithTypeDrift(t *testing.T, raw []byte, replacement any) []byte {
	t.Helper()
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	for _, tileValue := range root["tiles"].(map[string]any) {
		tile := tileValue.(map[string]any)
		tile["visualizationSettings"] = replacement
	}
	for id := range root["layouts"].(map[string]any) {
		root["layouts"].(map[string]any)[id] = replacement
	}
	drifted, err := json.Marshal(root)
	if err != nil {
		t.Fatal(err)
	}
	return drifted
}

type dashboardDispatchDriftPath struct {
	path          string
	tokens        []any
	scope         string
	tileID        string
	variableIndex int
}

type dashboardDispatchRequest struct {
	dql            string
	timeframeStart string
	timeframeEnd   string
	segments       []exec.FilterSegmentRef
	maxRecords     int64
	scanLimitGB    float64
}

func TestDashboardDocumentDefaultTimeframeReachesExecutor(t *testing.T) {
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	previousNow := catalog.Now
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	raw := []byte(`{
		"settings":{"defaultTimeframe":{"enabled":true,"value":{"from":"now()-5d","to":"now()-2d"}}},
		"tiles":{"1":{"type":"data","query":"fetch logs | fields timestamp"}}
	}`)
	view, requests, err := captureDashboardDocumentDispatch(t, raw)
	if err != nil {
		t.Fatalf("load dashboard document: %v", err)
	}
	if view.doc == nil || len(requests) != 1 {
		t.Fatalf("loaded doc=%v, requests=%+v; want one dispatched tile", view.doc != nil, requests)
	}
	tf, ok := catalog.ParseDashboardTimeframe("now()-5d", "now()-2d", now)
	if !ok {
		t.Fatal("synthetic default timeframe did not parse")
	}
	wantStart, wantEnd := catalog.TimeframeBounds(tf, now)
	if requests[0].timeframeStart != wantStart || requests[0].timeframeEnd != wantEnd {
		t.Errorf("executor timeframe = %q..%q, want document default %q..%q",
			requests[0].timeframeStart, requests[0].timeframeEnd, wantStart, wantEnd)
	}
}

func TestDashboardGalleryQueryDriftDispatchIsBlockedOrUsed(t *testing.T) {
	raw, err := os.ReadFile("testdata/dashboard-gallery.json")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	ensureDashboardDispatchQuerySettings(t, root)

	previousNow := catalog.Now
	now := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.UTC)
	catalog.Now = func() time.Time { return now }
	t.Cleanup(func() { catalog.Now = previousNow })

	replacements := []any{
		float64(1),
		216.578125,
		"x",
		true,
		nil,
		[]any{},
		[]any{[]any{"a"}},
		map[string]any{},
		map[string]any{"k": []any{float64(1)}},
	}
	paths := dashboardQueryDispatchDriftPaths(root)
	baselines := make(map[string][]dashboardDispatchRequest)
	for _, path := range paths {
		targetTiles := dashboardDispatchTargetTiles(root, path)
		targetKey := strings.Join(targetTiles, ",")
		baseline, ok := baselines[targetKey]
		if !ok {
			baselineRoot := compactDashboardDispatchDocument(root, targetTiles)
			baselineRaw, marshalErr := json.Marshal(baselineRoot)
			if marshalErr != nil {
				t.Fatalf("%s: marshal baseline: %v", path.path, marshalErr)
			}
			if path.scope == "document" {
				_, baseline, err = captureDashboardDocumentDispatch(t, baselineRaw)
			} else {
				baselineDoc, parseErr := catalog.ParseDashboardDoc(baselineRaw)
				if parseErr != nil {
					t.Fatalf("%s: parse baseline: %v", path.path, parseErr)
				}
				_, baseline, err = captureDashboardDispatch(t, baselineDoc)
			}
			if err != nil {
				t.Fatalf("%s: load baseline: %v", path.path, err)
			}
			baselines[targetKey] = baseline
		}

		for _, replacement := range replacements {
			driftedRoot := compactDashboardDispatchDocument(root, targetTiles)
			setDashboardDispatchPath(driftedRoot, path.tokens, replacement)
			driftedRaw, marshalErr := json.Marshal(driftedRoot)
			if marshalErr != nil {
				t.Errorf("%s=%s: marshal drifted document: %v", path.path, dashboardDispatchValueLabel(replacement), marshalErr)
				continue
			}
			var doc *catalog.DashboardDoc
			var view *dashboardView
			var requests []dashboardDispatchRequest
			var loadErr error
			if path.scope == "document" {
				view, requests, loadErr = captureDashboardDocumentDispatch(t, driftedRaw)
				doc = view.doc
				if doc == nil {
					if !dashboardDispatchParseErrorAllowed(path, loadErr) {
						t.Errorf("%s=%s: unexpected document load error: %v", path.path, dashboardDispatchValueLabel(replacement), loadErr)
					}
					continue
				}
			} else {
				var parseErr error
				doc, parseErr = catalog.ParseDashboardDoc(driftedRaw)
				if parseErr != nil {
					if !dashboardDispatchParseErrorAllowed(path, parseErr) {
						t.Errorf("%s=%s: unexpected document error: %v", path.path, dashboardDispatchValueLabel(replacement), parseErr)
					}
					continue
				}
				view, requests, loadErr = captureDashboardDispatch(t, doc)
			}
			if err := dashboardDispatchMutationDecoded(doc, driftedRoot, path); err != nil {
				t.Errorf("%s=%s: %v", path.path, dashboardDispatchValueLabel(replacement), err)
			}
			if loadErr != nil {
				t.Errorf("%s=%s: load drifted document: %v", path.path, dashboardDispatchValueLabel(replacement), loadErr)
				continue
			}
			if !dashboardDispatchBlocked(view, path) &&
				!sameDashboardDispatchRequests(requests, baseline) &&
				!dashboardDispatchValueKindValid(path, replacement) {
				t.Errorf("%s=%s: invalid query-affecting value was not blocked", path.path, dashboardDispatchValueLabel(replacement))
			}
		}
	}
	t.Logf("validated %d query-affecting paths with %d JSON substitutions each", len(paths), len(replacements))
}

func ensureDashboardDispatchQuerySettings(t *testing.T, root map[string]any) {
	t.Helper()
	tiles, _ := root["tiles"].(map[string]any)
	for _, id := range sortedDashboardMapKeys(tiles) {
		tile, _ := tiles[id].(map[string]any)
		if tile["type"] != "data" {
			continue
		}
		if _, ok := tile["query"].(string); !ok {
			continue
		}
		if _, ok := tile["querySettings"]; !ok {
			tile["querySettings"] = map[string]any{
				"maxResultRecords":       float64(100),
				"defaultScanLimitGbytes": float64(2.5),
			}
		}
		return
	}
	t.Fatal("gallery has no data tile for query settings drift")
}

func dashboardQueryDispatchDriftPaths(root map[string]any) []dashboardDispatchDriftPath {
	var paths []dashboardDispatchDriftPath
	add := func(path string, tokens []any, scope, tileID string, variableIndex int) {
		paths = append(paths, dashboardDispatchDriftPath{
			path: path, tokens: tokens, scope: scope, tileID: tileID, variableIndex: variableIndex,
		})
	}
	var collectTree func(string, []any, any, string, string, int)
	collectTree = func(path string, tokens []any, value any, scope, tileID string, variableIndex int) {
		add(path, tokens, scope, tileID, variableIndex)
		switch typed := value.(type) {
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				collectTree(path+"."+key, append(append([]any(nil), tokens...), key), typed[key], scope, tileID, variableIndex)
			}
		case []any:
			for index, child := range typed {
				collectTree(fmt.Sprintf("%s[%d]", path, index), append(append([]any(nil), tokens...), index), child, scope, tileID, variableIndex)
			}
		}
	}

	if tiles, ok := root["tiles"].(map[string]any); ok {
		ids := sortedDashboardMapKeys(tiles)
		for _, id := range ids {
			tile, ok := tiles[id].(map[string]any)
			if !ok {
				continue
			}
			for _, field := range []string{"type", "query", "input", "baseQueryKey"} {
				if _, ok := tile[field]; ok {
					add("tiles."+id+"."+field, []any{"tiles", id, field}, "tile", id, -1)
				}
			}
			for _, field := range []string{"querySettings", "timeframe", "segments"} {
				if value, ok := tile[field]; ok {
					collectTree("tiles."+id+"."+field, []any{"tiles", id, field}, value, "tile", id, -1)
				}
			}
		}
	}
	if variables, ok := root["variables"].([]any); ok {
		for index, value := range variables {
			variable, ok := value.(map[string]any)
			if !ok {
				continue
			}
			for _, field := range []string{"key", "type", "input", "multiple", "defaultValue"} {
				if _, ok := variable[field]; ok {
					add(fmt.Sprintf("variables[%d].%s", index, field), []any{"variables", index, field}, "variable", "", index)
				}
			}
		}
	}
	if settings, ok := root["settings"].(map[string]any); ok {
		for _, field := range []string{"defaultTimeframe", "defaultSegments"} {
			if value, ok := settings[field]; ok {
				collectTree("settings."+field, []any{"settings", field}, value, "document", "", -1)
			}
		}
	}
	for _, basePath := range [][]any{{"baseQueries"}, {"content", "baseQueries"}} {
		value := dashboardDispatchValueAt(root, basePath)
		if value == nil {
			continue
		}
		basePathName := "baseQueries"
		if basePath[0] == "content" {
			basePathName = "content.baseQueries"
		}
		add(basePathName, basePath, "document", "", -1)
		if entries, ok := value.([]any); ok {
			for index, entryValue := range entries {
				entry, ok := entryValue.(map[string]any)
				if !ok {
					continue
				}
				entryTokens := append(append([]any(nil), basePath...), index)
				entryPath := fmt.Sprintf("%s[%d]", basePathName, index)
				add(entryPath, entryTokens, "document", "", -1)
				for _, field := range []string{"key", "query"} {
					if _, ok := entry[field]; ok {
						add(entryPath+"."+field, append(append([]any(nil), entryTokens...), field), "document", "", -1)
					}
				}
			}
		}
	}
	sort.Slice(paths, func(i, j int) bool { return paths[i].path < paths[j].path })
	return paths
}

func dashboardDispatchTargetTiles(root map[string]any, path dashboardDispatchDriftPath) []string {
	tiles, _ := root["tiles"].(map[string]any)
	if path.scope == "tile" {
		return []string{path.tileID}
	}
	ids := sortedDashboardMapKeys(tiles)
	switch path.scope {
	case "variable":
		variables, _ := root["variables"].([]any)
		if path.variableIndex >= len(variables) {
			return nil
		}
		variable, _ := variables[path.variableIndex].(map[string]any)
		key, _ := variable["key"].(string)
		if key == "" {
			return nil
		}
		for _, id := range ids {
			tile, _ := tiles[id].(map[string]any)
			if dashboardTileReferencesVariable(tile, key) {
				return []string{id}
			}
		}
	case "document":
		for _, id := range ids {
			tile, _ := tiles[id].(map[string]any)
			if path.tokens[0] == "settings" && dashboardTileUsesGlobalScope(tile) {
				return []string{id}
			}
			if path.tokens[0] == "baseQueries" || path.tokens[0] == "content" {
				if _, ok := tile["baseQueryKey"]; ok {
					return []string{id}
				}
			}
		}
	}
	return nil
}

func dashboardTileReferencesVariable(tile map[string]any, key string) bool {
	for _, field := range []string{"query", "input"} {
		if value, ok := tile[field].(string); ok && strings.Contains(value, "$"+key) {
			return true
		}
	}
	return false
}

func dashboardTileUsesGlobalScope(tile map[string]any) bool {
	if tile["type"] != "data" {
		return false
	}
	if _, ok := tile["query"].(string); !ok {
		return false
	}
	if timeframe, ok := tile["timeframe"].(map[string]any); ok && timeframe["tileTimeframeEnabled"] == true {
		return false
	}
	if segments, ok := tile["segments"].(map[string]any); ok && segments["tileSegmentsEnabled"] == true {
		return false
	}
	return true
}

func compactDashboardDispatchDocument(root map[string]any, targetTiles []string) map[string]any {
	compact := map[string]any{
		"version": root["version"],
		"tiles":   map[string]any{},
	}
	if variables, ok := root["variables"]; ok {
		compact["variables"] = cloneDashboardDispatchValue(variables)
	}
	if settings, ok := root["settings"]; ok {
		compact["settings"] = cloneDashboardDispatchValue(settings)
	}
	if queries, ok := root["baseQueries"]; ok {
		compact["baseQueries"] = cloneDashboardDispatchValue(queries)
	}
	if content, ok := root["content"]; ok {
		compact["content"] = cloneDashboardDispatchValue(content)
	}
	tiles := root["tiles"].(map[string]any)
	selected := compact["tiles"].(map[string]any)
	layouts, _ := root["layouts"].(map[string]any)
	selectedLayouts := make(map[string]any, len(targetTiles))
	for _, id := range targetTiles {
		if tile, ok := tiles[id]; ok {
			selected[id] = cloneDashboardDispatchValue(tile)
		}
		if layout, ok := layouts[id]; ok {
			selectedLayouts[id] = cloneDashboardDispatchValue(layout)
		}
	}
	if len(selectedLayouts) > 0 {
		compact["layouts"] = selectedLayouts
	}
	return compact
}

func cloneDashboardDispatchValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		cloned := make(map[string]any, len(typed))
		for key, child := range typed {
			cloned[key] = cloneDashboardDispatchValue(child)
		}
		return cloned
	case []any:
		cloned := make([]any, len(typed))
		for index, child := range typed {
			cloned[index] = cloneDashboardDispatchValue(child)
		}
		return cloned
	default:
		return typed
	}
}

func setDashboardDispatchPath(root map[string]any, tokens []any, value any) {
	current := any(root)
	for _, token := range tokens[:len(tokens)-1] {
		switch typed := current.(type) {
		case map[string]any:
			current = typed[token.(string)]
		case []any:
			current = typed[token.(int)]
		}
	}
	switch typed := current.(type) {
	case map[string]any:
		typed[tokens[len(tokens)-1].(string)] = value
	case []any:
		typed[tokens[len(tokens)-1].(int)] = value
	}
}

func dashboardDispatchValueAt(root any, tokens []any) any {
	value := root
	for _, token := range tokens {
		switch typed := value.(type) {
		case map[string]any:
			key, ok := token.(string)
			if !ok {
				return nil
			}
			value = typed[key]
		case []any:
			index, ok := token.(int)
			if !ok || index < 0 || index >= len(typed) {
				return nil
			}
			value = typed[index]
		default:
			return nil
		}
	}
	return value
}

func dashboardDispatchValueKindValid(path dashboardDispatchDriftPath, value any) bool {
	tokens := path.tokens
	field := ""
	if len(tokens) > 0 {
		field, _ = tokens[len(tokens)-1].(string)
	}
	kind := func(value any) string {
		switch value.(type) {
		case nil:
			return "null"
		case string:
			return "string"
		case bool:
			return "boolean"
		case float64, float32, int, int64, json.Number:
			return "number"
		case []any:
			return "array"
		case map[string]any:
			return "object"
		default:
			return "unknown"
		}
	}
	if _, indexed := tokens[len(tokens)-1].(int); indexed {
		parent, _ := tokens[len(tokens)-2].(string)
		if parent == "values" {
			return kind(value) == "string"
		}
		if parent == "tileSegments" || parent == "variables" || parent == "baseQueries" {
			return kind(value) == "object"
		}
		return parent == "value" && len(tokens) >= 4 && tokens[len(tokens)-3] == "defaultSegments" &&
			kind(value) == "object"
	}
	if path.scope == "variable" && field == "defaultValue" {
		switch typed := value.(type) {
		case nil, string, bool, float64, int:
			return true
		case []any:
			for _, element := range typed {
				if element != nil {
					switch element.(type) {
					case string, bool, float64, int:
						continue
					default:
						return false
					}
				}
			}
			return true
		default:
			return false
		}
	}
	switch field {
	case "type", "query", "input", "baseQueryKey", "key", "id", "name", "from", "to":
		return kind(value) == "string"
	case "multiple", "enabled", "tileTimeframeEnabled", "tileSegmentsEnabled":
		return kind(value) == "boolean"
	case "maxResultRecords", "defaultScanLimitGbytes":
		return kind(value) == "number"
	case "querySettings", "timeframe", "tileTimeframe", "segments", "defaultTimeframe":
		return kind(value) == "object"
	case "defaultSegments":
		return kind(value) == "object"
	case "baseQueries", "tileSegments", "variables":
		return kind(value) == "array"
	case "value":
		if len(tokens) >= 2 && tokens[len(tokens)-2] == "defaultSegments" {
			return kind(value) == "array"
		}
		if len(tokens) >= 2 && tokens[len(tokens)-2] == "defaultTimeframe" {
			return kind(value) == "object"
		}
		return kind(value) == "string" || kind(value) == "array"
	case "values":
		if kind(value) == "string" {
			return true
		}
		if elements, ok := value.([]any); ok {
			for _, element := range elements {
				if _, ok := element.(string); !ok {
					return false
				}
			}
			return true
		}
		return false
	}
	if path.scope == "document" {
		if len(tokens) > 0 && tokens[len(tokens)-1] == "baseQueries" {
			return kind(value) == "array"
		}
		if len(tokens) > 0 && tokens[len(tokens)-1] == "value" {
			return kind(value) == "array" || kind(value) == "object"
		}
	}
	return false
}

func dashboardDispatchParseErrorAllowed(path dashboardDispatchDriftPath, err error) bool {
	message := err.Error()
	if !strings.HasPrefix(message, "parse dashboard JSON:") {
		return false
	}
	if path.scope == "document" {
		return strings.Contains(message, "settings.defaultTimeframe") ||
			strings.Contains(message, "settings.defaultSegments") ||
			strings.Contains(message, "baseQueries")
	}
	return path.scope == "variable" && len(path.tokens) > 2 && path.tokens[2] == "key" &&
		strings.Contains(message, fmt.Sprintf("variables[%d]", path.variableIndex))
}

func dashboardDispatchMutationDecoded(doc *catalog.DashboardDoc, raw map[string]any, path dashboardDispatchDriftPath) error {
	switch path.scope {
	case "tile":
		value := dashboardDispatchValueAt(raw, []any{"tiles", path.tileID})
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var expected catalog.DashboardTile
		if err := json.Unmarshal(encoded, &expected); err != nil {
			return err
		}
		actual, ok := doc.Tiles[path.tileID]
		if !ok || !reflect.DeepEqual(actual, expected) {
			return fmt.Errorf("tile query settings differ from the drifted JSON value")
		}
	case "variable":
		if path.variableIndex >= len(doc.Variables) {
			return fmt.Errorf("variable disappeared after a successful parse")
		}
		value := dashboardDispatchValueAt(raw, []any{"variables", path.variableIndex})
		encoded, err := json.Marshal(value)
		if err != nil {
			return err
		}
		var expected catalog.DashboardVariable
		if err := json.Unmarshal(encoded, &expected); err != nil {
			return err
		}
		if !reflect.DeepEqual(doc.Variables[path.variableIndex], expected) {
			return fmt.Errorf("variable query settings differ from the drifted JSON value")
		}
	case "document":
		switch path.tokens[0] {
		case "settings":
			value := dashboardDispatchValueAt(raw, []any{"settings"})
			encoded, err := json.Marshal(value)
			if err != nil {
				return err
			}
			var expected catalog.DashboardSettings
			if err := json.Unmarshal(encoded, &expected); err != nil {
				return err
			}
			if !reflect.DeepEqual(doc.Settings, expected) {
				return fmt.Errorf("document query settings differ from the drifted JSON value")
			}
		case "baseQueries", "content":
			basePath := []any{"baseQueries"}
			if path.tokens[0] == "content" {
				basePath = []any{"content", "baseQueries"}
			}
			value := dashboardDispatchValueAt(raw, basePath)
			encoded, err := json.Marshal(value)
			if err != nil {
				return err
			}
			var expected []catalog.DashboardBaseQuery
			if err := json.Unmarshal(encoded, &expected); err != nil {
				return err
			}
			actual := doc.BaseQueries
			if path.tokens[0] == "content" {
				actual = doc.Content.BaseQueries
			}
			if !reflect.DeepEqual(actual, expected) {
				return fmt.Errorf("base queries differ from the drifted JSON value")
			}
		}
	}
	return nil
}

func dashboardDispatchBlocked(view *dashboardView, path dashboardDispatchDriftPath) bool {
	switch path.scope {
	case "tile":
		tile, ok := view.doc.Tiles[path.tileID]
		if !ok {
			return true
		}
		if tile.DecodeErr != "" {
			return true
		}
		for _, state := range view.tiles {
			if state.entry.ID == path.tileID {
				return view.tileBlockedReason(state) != ""
			}
		}
	case "variable":
		variables := view.doc.Variables
		if path.variableIndex >= len(variables) {
			return true
		}
		return view.blockedVars[variables[path.variableIndex].Key] != ""
	}
	return false
}

func captureDashboardDispatch(t *testing.T, doc *catalog.DashboardDoc) (*dashboardView, []dashboardDispatchRequest, error) {
	return captureDashboardDispatchUsingSource(t, doc, nil)
}

func captureDashboardDocumentDispatch(t *testing.T, raw []byte) (*dashboardView, []dashboardDispatchRequest, error) {
	return captureDashboardDispatchUsingSource(t, nil, raw)
}

func captureDashboardDispatchUsingSource(
	t *testing.T,
	doc *catalog.DashboardDoc,
	documentJSON []byte,
) (*dashboardView, []dashboardDispatchRequest, error) {
	t.Helper()
	var requests []dashboardDispatchRequest
	var requestsMu sync.Mutex
	ds := &dataSource{
		sources: map[string]Source{},
		runOptionsFn: func(_ context.Context, dql string, options exec.DQLExecuteOptions) ([]map[string]any, error) {
			requestsMu.Lock()
			requests = append(requests, dashboardDispatchRequest{
				dql:            dql,
				timeframeStart: options.DefaultTimeframeStart,
				timeframeEnd:   options.DefaultTimeframeEnd,
				segments:       append([]exec.FilterSegmentRef(nil), options.Segments...),
				maxRecords:     options.MaxResultRecords,
				scanLimitGB:    options.DefaultScanLimitGbytes,
			})
			requestsMu.Unlock()
			return nil, nil
		},
	}
	if documentJSON != nil {
		ds.sources["dashboard-doc"] = func(_ context.Context, _ catalog.Scope, id string) ([]map[string]any, error) {
			return []map[string]any{{"id": id, "name": "Synthetic dispatch", "content": string(documentJSON)}}, nil
		}
	}
	view := newDashboardView(ds, "dashboard-synthetic-dispatch", "Synthetic dispatch", nil, catalog.DefaultTimeframe)
	view.Update(bodySizeMsg{width: 160, height: 1000})
	if documentJSON != nil {
		driveCmd(view, view.Init())
	} else {
		view.doc = doc
		view.buildTiles()
		view.initVariables()
		view.beginGeneration()
		driveCmd(view, view.dispatchPendingVarsOrTiles())
	}
	if view.doc == nil {
		requestsMu.Lock()
		recorded := append([]dashboardDispatchRequest(nil), requests...)
		requestsMu.Unlock()
		return view, recorded, view.docErr
	}
	for index := range view.tiles {
		view.zoomed = true
		view.focus = index
		driveCmd(view, view.scheduleVisibleTiles(nil))
		driveCmd(view, view.Update(spinnerTickMsg{}))
	}
	view.zoomed = false
	requestsMu.Lock()
	recorded := append([]dashboardDispatchRequest(nil), requests...)
	requestsMu.Unlock()
	if err := dashboardDispatchRequestsMatchView(view, recorded); err != nil {
		return view, recorded, err
	}
	return view, recorded, nil
}

func dashboardDispatchRequestsMatchView(view *dashboardView, actual []dashboardDispatchRequest) error {
	var expected []dashboardDispatchRequest
	start, end := catalog.TimeframeBounds(view.tf, view.generationTime())
	for _, variable := range view.vars {
		if variable.def.Type != "query" || variable.blocked() || variable.pinnedDefault() {
			continue
		}
		variables := catalog.WithTimeframeVars(view.resolvedVarMap(), start, end)
		expected = append(expected, dashboardDispatchRequest{
			dql:            catalog.SubstituteVariables(variable.def.Input, variables),
			timeframeStart: start,
			timeframeEnd:   end,
			segments:       append([]exec.FilterSegmentRef(nil), view.variableQuerySegments()...),
			maxRecords:     1000,
		})
	}
	for _, state := range view.tiles {
		if state.entry.Tile.Type != "data" || state.entry.Tile.DecodeErr != "" ||
			view.tileBlockedReason(state) != "" {
			continue
		}
		if !state.hasLoaded {
			return fmt.Errorf("tile %q did not settle", state.entry.ID)
		}
		maxRecords := state.entry.Tile.QuerySettings.MaxResultRecords
		if maxRecords <= 0 {
			maxRecords = 1000
		}
		scanLimit := state.entry.Tile.QuerySettings.DefaultScanLimitGbytes
		if scanLimit < 0 {
			scanLimit = 0
		}
		expected = append(expected, dashboardDispatchRequest{
			dql:            state.dql,
			timeframeStart: state.timeframeStart,
			timeframeEnd:   state.timeframeEnd,
			segments:       append([]exec.FilterSegmentRef(nil), state.segments...),
			maxRecords:     maxRecords,
			scanLimitGB:    scanLimit,
		})
	}
	if len(actual) != len(expected) {
		return fmt.Errorf("recorded %d dispatches, want %d from settled view state", len(actual), len(expected))
	}
	used := make([]bool, len(actual))
	for _, want := range expected {
		found := false
		for index, got := range actual {
			if !used[index] && reflect.DeepEqual(got, want) {
				used[index] = true
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("no request matched effective DQL/options %+v", want)
		}
	}
	for index, wasUsed := range used {
		if !wasUsed {
			return fmt.Errorf("unexpected request %+v", actual[index])
		}
	}
	return nil
}

func sameDashboardDispatchRequests(left, right []dashboardDispatchRequest) bool {
	if len(left) != len(right) {
		return false
	}
	used := make([]bool, len(right))
	for _, request := range left {
		found := false
		for index, candidate := range right {
			if !used[index] && reflect.DeepEqual(request, candidate) {
				used[index] = true
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func sortedDashboardMapKeys(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func dashboardDispatchValueLabel(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Sprintf("%T", value)
	}
	return string(raw)
}
