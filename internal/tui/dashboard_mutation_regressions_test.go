package tui

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func TestDashboardSeriesHelpersAtBoundaries(t *testing.T) {
	if hasTimeseriesShape(nil) || hasTimeseriesShape([]map[string]any{{"tags": []any{"a", "b"}}}) {
		t.Fatal("non-numeric arrays should not be recognized as timeseries")
	}
	record := map[string]any{
		"alpha":    []any{"1", nil, 3},
		"beta":     []any{"tag"},
		"cpu":      []any{nil, nil},
		"interval": "1h",
		"timeframe": map[string]any{
			"start": "2026-12-14T00:00:00Z",
		},
	}
	if !hasTimeseriesShape([]map[string]any{record}) {
		t.Fatal("numeric string arrays with nulls should be timeseries")
	}
	if got := dashFloatSeries(record["alpha"]); len(got) != 3 ||
		got[0] != 1 || !math.IsNaN(got[1]) || got[2] != 3 {
		t.Errorf("dashFloatSeries with a null = %v", got)
	}
	if got := dashFloatSeries(record["beta"]); got != nil {
		t.Errorf("non-numeric series = %v, want nil", got)
	}
	if got := dashFloatSeries(record["cpu"]); got != nil {
		t.Errorf("all-null series = %v, want nil", got)
	}
	if got, want := numericArrayFields(record), []string{"alpha"}; !slices.Equal(got, want) {
		t.Errorf("numericArrayFields = %v, want %v", got, want)
	}
	if got := firstNumericArray(record); len(got) != 3 || got[0] != 1 || !math.IsNaN(got[1]) {
		t.Errorf("firstNumericArray = %v", got)
	}
	if got := firstNumericField(map[string]any{
		"timeframe": record["timeframe"], "interval": "5m", "value": "42",
	}); got != "value" {
		t.Errorf("firstNumericField = %q, want value", got)
	}
	if got := firstScalarField(record); got != "alpha" {
		t.Errorf("firstScalarField = %q, want first numeric array alpha", got)
	}
	if got := firstScalarField(map[string]any{
		"cpu": []any{"1", "2"}, "value": "5",
	}); got != "value" {
		t.Errorf("firstScalarField should prefer a scalar number, got %q", got)
	}
	if got := firstScalarField(map[string]any{
		"interval": "1h", "nested": map[string]any{"value": 2}, "name": "service",
	}); got != "name" {
		t.Errorf("firstScalarField fallback = %q, want name", got)
	}
	if got := dashboardSeriesField("fetch spans · cpu"); got != "cpu" {
		t.Errorf("dashboardSeriesField with prefix = %q, want cpu", got)
	}
	if got := dashboardSeriesField("cpu"); got != "cpu" {
		t.Errorf("dashboardSeriesField without prefix = %q, want cpu", got)
	}
	if got := recordDimensionLabel(map[string]any{
		"service": "checkout", "zone": "west", "series": []any{"x"},
		"object": map[string]any{"id": "synthetic"}, "timestamp": "2026-12-14T00:00:00Z",
	}, catalog.DashboardVizSettings{
		DataMapping: &catalog.DashboardDataMapping{
			DisplayedFields: []string{"series", "missing", "service", "zone", "object"},
		},
	}); got != "checkout / west" {
		t.Errorf("mapped record dimension label = %q", got)
	}
	if got := recordDimensionLabel(map[string]any{
		"interval": "1h", "timestamp": "2026-12-14T00:00:00Z", "service": "checkout",
	}, catalog.DashboardVizSettings{}); got != "checkout" {
		t.Errorf("fallback record dimension label = %q, want checkout", got)
	}
	if got := recordDimensionLabel(map[string]any{"timestamp": "2026-12-14T00:00:00Z"},
		catalog.DashboardVizSettings{}); got != "" {
		t.Errorf("empty record dimension label = %q", got)
	}
	sameDayStart := time.Date(2026, time.December, 14, 12, 0, 0, 0, time.Local)
	sameDayEnd := sameDayStart.Add(time.Hour)
	start, end := dashboardTimeframeAxisLabels(
		sameDayStart.UTC().Format(time.RFC3339), sameDayEnd.UTC().Format(time.RFC3339),
	)
	if start != sameDayStart.Format("15:04") || end != sameDayEnd.Format("15:04") {
		t.Errorf("same-day timeframe labels = %q → %q", start, end)
	}
	crossDayStart := time.Date(2026, time.December, 14, 23, 0, 0, 0, time.Local)
	crossDayEnd := crossDayStart.Add(2 * time.Hour)
	start, end = dashboardTimeframeAxisLabels(
		crossDayStart.UTC().Format(time.RFC3339), crossDayEnd.UTC().Format(time.RFC3339),
	)
	if start != crossDayStart.Format("Jan 2 15:04") || end != crossDayEnd.Format("Jan 2 15:04") {
		t.Errorf("cross-day timeframe labels = %q → %q", start, end)
	}
	start, end = dashboardTimeframeAxisLabels("bad-start", "bad-end")
	if start != "bad-start" || end != "bad-end" {
		t.Errorf("invalid timeframe labels = %q → %q", start, end)
	}
}

func TestDashboardSeriesResamplingAndStatistics(t *testing.T) {
	tests := []struct {
		name   string
		values []float64
		target int
		want   []float64
		nanAt  []int
		infAt  []int
	}{
		{name: "empty input", target: 3},
		{name: "zero target", values: []float64{1, 2}, target: 0},
		{name: "negative target", values: []float64{1, 2}, target: -1},
		{name: "single target keeps last", values: []float64{1, 2, 3}, target: 1, want: []float64{3}},
		{name: "single value expands", values: []float64{4}, target: 3, want: []float64{4, 4, 4}},
		{name: "linear interpolation", values: []float64{0, 10}, target: 3, want: []float64{0, 5, 10}},
		{name: "descending interpolation", values: []float64{10, 0}, target: 3, want: []float64{10, 5, 0}},
		{name: "non-finite neighbors", values: []float64{0, math.NaN(), 10}, target: 5,
			want: []float64{0, 0, 0, 0, 10}, nanAt: []int{1, 2, 3}},
		{name: "infinite neighbors", values: []float64{0, math.Inf(1), 10}, target: 5,
			want: []float64{0, 0, 0, 0, 10}, nanAt: []int{1, 3}, infAt: []int{2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resampleSeries(tt.values, tt.target)
			if tt.want == nil {
				if got != nil {
					t.Fatalf("resampleSeries = %v, want nil", got)
				}
				return
			}
			if len(got) != len(tt.want) {
				t.Fatalf("resampleSeries = %v, want length %d", got, len(tt.want))
			}
			nanAt := make(map[int]bool, len(tt.nanAt))
			for _, i := range tt.nanAt {
				nanAt[i] = true
			}
			infAt := make(map[int]bool, len(tt.infAt))
			for _, i := range tt.infAt {
				infAt[i] = true
			}
			for i := range tt.want {
				switch {
				case nanAt[i]:
					if !math.IsNaN(got[i]) {
						t.Errorf("resampleSeries[%d] = %v, want NaN", i, got[i])
					}
				case infAt[i]:
					if !math.IsInf(got[i], 1) {
						t.Errorf("resampleSeries[%d] = %v, want +Inf", i, got[i])
					}
				default:
					if got[i] != tt.want[i] {
						t.Errorf("resampleSeries[%d] = %v, want %v", i, got[i], tt.want[i])
					}
				}
			}
		})
	}

	last, avg := seriesLastAvg([]float64{math.NaN(), 5, math.Inf(1), 9})
	if last != 9 || avg != 7 {
		t.Errorf("seriesLastAvg = (%v, %v), want (9, 7)", last, avg)
	}
	if last, avg := seriesLastAvg(nil); last != 0 || avg != 0 {
		t.Errorf("seriesLastAvg(empty) = (%v, %v), want zeros", last, avg)
	}
	first, last, ok := dashboardSeriesFirstLast([]float64{math.NaN(), 5, math.Inf(1), 9})
	if !ok || first != 5 || last != 9 {
		t.Errorf("dashboardSeriesFirstLast = (%v, %v, %v), want (5, 9, true)", first, last, ok)
	}
	if first, last, ok := dashboardSeriesFirstLast([]float64{math.NaN(), math.Inf(-1)}); ok || first != 0 || last != 0 {
		t.Errorf("dashboardSeriesFirstLast(all invalid) = (%v, %v, %v)", first, last, ok)
	}
	series := []dashSeries{
		{values: []float64{3, -2, math.NaN()}},
		{values: []float64{4, 8, math.Inf(1)}},
	}
	if got := dashboardStackedAreaMax(series); got != 8 {
		t.Errorf("dashboardStackedAreaMax = %v, want 8", got)
	}
	if got := dashboardStackedAreaMax([]dashSeries{{values: []float64{-2, math.NaN()}}}); got != 0 {
		t.Errorf("dashboardStackedAreaMax(non-positive) = %v, want 0", got)
	}
	if got := renderDashboardStackedAreaGraph(nil, 4, 2); got != nil {
		t.Errorf("empty stacked area graph = %v, want nil", got)
	}
	if got := renderDashboardStackedAreaGraph(series, 0, 2); got != nil {
		t.Errorf("zero-width stacked area graph = %v, want nil", got)
	}
}

func TestDashboardRasterLinesCoverOctantsAndPixelBounds(t *testing.T) {
	linePixels := func(x0, y0, x1, y1 int) map[[2]int]bool {
		bits := make([][]uint8, 4)
		owners := make([][]int, 4)
		for y := range bits {
			bits[y] = make([]uint8, 4)
			owners[y] = make([]int, 4)
		}
		drawDashboardLine(bits, owners, x0, y0, x1, y1, 0)
		points := map[[2]int]bool{}
		for y := 0; y < len(bits)*4; y++ {
			for x := 0; x < len(bits[0])*2; x++ {
				if bits[y/4][x/2]&brailleDotBit(x%2, y%4) != 0 {
					points[[2]int{x, y}] = true
				}
			}
		}
		return points
	}
	tests := []struct {
		name  string
		from  [2]int
		to    [2]int
		known [][2]int
	}{
		{name: "horizontal", from: [2]int{0, 0}, to: [2]int{4, 0},
			known: [][2]int{{0, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 0}}},
		{name: "vertical", from: [2]int{0, 0}, to: [2]int{0, 4},
			known: [][2]int{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {0, 4}}},
		{name: "diagonal", from: [2]int{0, 0}, to: [2]int{4, 4},
			known: [][2]int{{0, 0}, {1, 1}, {2, 2}, {3, 3}, {4, 4}}},
		{name: "shallow", from: [2]int{0, 0}, to: [2]int{4, 2},
			known: [][2]int{{0, 0}, {1, 0}, {2, 1}, {3, 1}, {4, 2}}},
		{name: "steep", from: [2]int{0, 0}, to: [2]int{2, 4},
			known: [][2]int{{0, 0}, {0, 1}, {1, 2}, {1, 3}, {2, 4}}},
		{name: "reverse shallow", from: [2]int{4, 2}, to: [2]int{0, 0},
			known: [][2]int{{0, 0}, {1, 1}, {2, 1}, {3, 2}, {4, 2}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := linePixels(tt.from[0], tt.from[1], tt.to[0], tt.to[1])
			if len(got) != len(tt.known) {
				t.Fatalf("line has %d pixels, want %d: %v", len(got), len(tt.known), got)
			}
			for _, point := range tt.known {
				if !got[point] {
					t.Errorf("line is missing pixel %v: %v", point, got)
				}
			}
		})
	}

	pixels := make([][]uint8, 1)
	pixels[0] = make([]uint8, 1)
	owners := [][]int{{0}}
	setDashboardPixel(pixels, owners, 0, 0, 1)
	before := pixels[0][0]
	for _, point := range [][2]int{{-1, 0}, {0, -1}, {2, 0}, {0, 4}} {
		setDashboardPixel(pixels, owners, point[0], point[1], 2)
	}
	setDashboardPixel(nil, nil, 0, 0, 0)
	drawDashboardLine(nil, nil, 0, 0, 2, 2, 0)
	if pixels[0][0] != before || owners[0][0] != 1 {
		t.Errorf("out-of-range pixels changed the canvas: bits=%v owners=%v", pixels, owners)
	}
	if got := brailleDotBit(1, 3); got != 128 {
		t.Errorf("bottom-right braille bit = %d, want 128", got)
	}
}

func TestDashboardHeatmapHelpersAtBoundaries(t *testing.T) {
	pinSnapshotClock(t)
	keys := []string{"a", "b", "c", "d", "e"}
	labels := []string{"A", "B", "C", "D", "E"}
	for _, target := range []int{-1, 0, 5, 6} {
		gotKeys, gotLabels := dashboardSampleHeatmapColumns(keys, labels, target)
		if !slices.Equal(gotKeys, keys) || !slices.Equal(gotLabels, labels) {
			t.Errorf("target %d should preserve inputs: keys=%v labels=%v", target, gotKeys, gotLabels)
		}
	}
	gotKeys, gotLabels := dashboardSampleHeatmapColumns(keys, labels, 1)
	if !slices.Equal(gotKeys, []string{"e"}) || !slices.Equal(gotLabels, []string{"E"}) {
		t.Errorf("single-column sample = %v / %v, want final column", gotKeys, gotLabels)
	}
	gotKeys, gotLabels = dashboardSampleHeatmapColumns(keys, labels, 3)
	if !slices.Equal(gotKeys, []string{"a", "c", "e"}) || !slices.Equal(gotLabels, []string{"A", "C", "E"}) {
		t.Errorf("three-column sample = %v / %v", gotKeys, gotLabels)
	}
	if got := dashboardHeatmapLabels([]string{"not-a-time"}); !slices.Equal(got, []string{"not-a-time"}) {
		t.Errorf("unparseable heatmap label = %v", got)
	}
	multiDay := dashboardHeatmapLabels([]string{
		"2026-12-14T12:00:00Z", "2026-12-15T13:00:00Z", "not-a-time",
	})
	if !slices.Equal(multiDay, []string{"Dec 14 12h", "Dec 15 13h", "not-a-time"}) {
		t.Errorf("multi-day heatmap labels = %v", multiDay)
	}
	sameDay := dashboardHeatmapLabels([]string{
		"2026-12-14T12:00:00Z", "2026-12-14T13:00:00Z",
	})
	if !slices.Equal(sameDay, []string{"12:00", "13:00"}) {
		t.Errorf("same-day heatmap labels = %v", sameDay)
	}
	if got := dashboardHeatmapLabelRow(nil, 4); got != "" {
		t.Errorf("empty heatmap label row = %q", got)
	}
	if got := dashboardHeatmapLabelRow([]string{"00:00"}, 0); got != "" {
		t.Errorf("zero-width heatmap label row = %q", got)
	}
	row := dashboardHeatmapLabelRow([]string{"00:00", "01:00", "02:00", "03:00"}, 5)
	if ansi.StringWidth(row) != 20 || !strings.Contains(row, "00:00") || !strings.Contains(row, "03:00") {
		t.Errorf("heatmap label row did not fit complete labels: %q", row)
	}

	for _, tt := range []struct {
		name string
		got  string
		want string
	}{
		{name: "zero duration range", got: dashboardRangeLabel(map[string]any{"start": "0", "end": "1000000"}), want: "0–1ms"},
		{name: "numeric range", got: dashboardRangeLabel(map[string]any{"start": "1", "end": "2"}), want: "1–2"},
		{name: "missing range bounds", got: dashboardRangeLabel(map[string]any{}), want: "?–?"},
		{name: "compact unit", got: dashboardCompactRange("0", "100ms"), want: "0–100ms"},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %q, want %q", tt.name, tt.got, tt.want)
		}
	}
	if got := dashboardRangeUnit("0–1ms"); got != "ms" {
		t.Errorf("dashboardRangeUnit = %q, want ms", got)
	}
	if got := dashboardRangeUnit("1ms–2s"); got != "" {
		t.Errorf("mixed-unit dashboardRangeUnit = %q, want empty", got)
	}
	if got := dashboardDurationRangeBound("0", 0); got != "0" {
		t.Errorf("zero duration bound = %q, want 0", got)
	}
	if got := dashboardAxisMin(nil, 5); got != 5 {
		t.Errorf("nil custom minimum = %v, want fallback 5", got)
	}
	if got := dashboardAxisMin(&catalog.DashboardAxis{
		Min: &catalog.DashboardBound{Mode: "auto", Value: "1"},
	}, 5); got != 5 {
		t.Errorf("auto custom minimum = %v, want fallback 5", got)
	}
	if got := dashboardAxisMin(&catalog.DashboardAxis{
		Min: &catalog.DashboardBound{Mode: "custom", Value: "2.5"},
	}, 5); got != 2.5 {
		t.Errorf("custom minimum = %v, want 2.5", got)
	}
	if got := dashboardAxisMax(&catalog.DashboardAxis{
		Max: &catalog.DashboardBound{Mode: "custom", Value: "not-numeric"},
	}, 8); got != 8 {
		t.Errorf("invalid custom maximum = %v, want fallback 8", got)
	}
	if got := dashboardAxisMax(&catalog.DashboardAxis{
		Max: &catalog.DashboardBound{Mode: "CUSTOM", Value: "12"},
	}, 8); got != 12 {
		t.Errorf("case-insensitive custom maximum = %v, want 12", got)
	}
}

func TestDashboardMarkdownCacheReformatsAtNewWidth(t *testing.T) {
	st := &tileRenderState{
		entry: catalog.DashboardTileEntry{
			Tile: catalog.DashboardTile{
				Type:    "markdown",
				Content: "Synthetic markdown content that should be reformatted when the viewport width changes.",
			},
		},
	}

	completeMarkdownTileForTest(t, st, 20, 10, false)
	if !st.mdCaches[0].valid || st.mdCaches[0].key.width != 20 || st.mdCaches[0].key.zoomed {
		t.Fatalf("initial markdown cache = %+v, want width 20", st.mdCaches[0])
	}

	completeMarkdownTileForTest(t, st, 80, 10, false)
	if !st.mdCaches[0].valid || st.mdCaches[0].key.width != 80 || st.mdCaches[0].key.zoomed {
		t.Fatalf("markdown cache after resize = %+v, want width 80", st.mdCaches[0])
	}
}

func TestDashboardTableAndMapHelpersAtBoundaries(t *testing.T) {
	records := []map[string]any{
		{"service": "alpha", "count": "2", "secret": "hidden"},
		{"service": "beta", "count": "10", "other": "extra"},
	}
	cfg := &catalog.DashboardTableCfg{
		HiddenColumns: catalog.DashboardColumnPaths{{"secret"}},
		ColumnOrder:   []string{`["count"]`, `["missing"]`, `["service"]`},
	}
	columns := tableColumnsForTile(records, catalog.DashboardVizSettings{Table: cfg})
	if !slices.Equal(columns, []string{"count", "service", "other"}) {
		t.Errorf("configured table columns = %v", columns)
	}
	if dashboardTableNumericField(records, "count") != true ||
		dashboardTableNumericField(records, "service") {
		t.Error("table numeric-field detection did not distinguish numeric and dimension columns")
	}
	if got := markdownColumns(catalog.DashboardVizSettings{
		Table: &catalog.DashboardTableCfg{ColumnTypeOverrides: []catalog.DashboardColTypeOverride{
			{Fields: []string{"content"}, Value: "Markdown"},
		}},
	}); !got["content"] || len(got) != 1 {
		t.Errorf("markdown columns = %v", got)
	}
	for field, want := range map[string]bool{
		"duration": true, "request.duration": true, "queue_time_duration": true,
		"durations": false, "duration_ms": false, "time": false,
	} {
		if got := dashboardDurationField(field); got != want {
			t.Errorf("dashboardDurationField(%q) = %v, want %v", field, got, want)
		}
	}
	if got := dashboardRecordValue("duration", "2306000"); got != catalog.FormatNs("2306000") {
		t.Errorf("dashboardRecordValue duration = %q", got)
	}
	if got := formatTableCell(nil, "name", catalog.DashboardVizSettings{}, false); got != "—" {
		t.Errorf("nil table cell = %q", got)
	}
	if got := formatTableCell(`[service](https://example.invalid)`, "description", catalog.DashboardVizSettings{}, true); got != "service" {
		t.Errorf("markdown table cell = %q", got)
	}
	if got := formatTableCell("line one\nline two", "description", catalog.DashboardVizSettings{}, false); got != "line one line two" {
		t.Errorf("multiline table cell = %q", got)
	}

	ascending := sortTableRecords(records, &catalog.DashboardTableCfg{SortBy: catalog.DashboardSortSpec{
		Field: "count", Direction: "asc",
	}})
	if ascending[0]["count"] != "2" || ascending[1]["count"] != "10" {
		t.Errorf("numeric ascending table sort = %v", ascending)
	}
	descending := sortTableRecords(records, &catalog.DashboardTableCfg{SortBy: catalog.DashboardSortSpec{
		Field: "service", Direction: "descending",
	}})
	if descending[0]["service"] != "beta" || descending[1]["service"] != "alpha" {
		t.Errorf("text descending table sort = %v", descending)
	}
	if got := sortTableRecords(records, nil); &got[0] == &records[0] {
		t.Error("sortTableRecords should return a copy even without sort settings")
	}

	widths := []int{10, 4}
	fitColumnWidths(widths, 12)
	if !slices.Equal(widths, []int{8, 4}) {
		t.Errorf("fitColumnWidths = %v, want [8 4]", widths)
	}
	zoomWidths := []int{8, 10, 4}
	fitTableZoomColumnWidths(zoomWidths, 40)
	if zoomWidths[2] != 22 || zoomWidths[0]+zoomWidths[1]+zoomWidths[2] != 40 {
		t.Errorf("zoom column widths = %v, want final column to fill remaining width", zoomWidths)
	}
	singleWidth := []int{1}
	fitTableZoomColumnWidths(singleWidth, 12)
	if !slices.Equal(singleWidth, []int{12}) {
		t.Errorf("single zoom column width = %v, want [12]", singleWidth)
	}
	fitTableZoomColumnWidths(nil, 12)

	record := map[string]any{
		"city": "synthetic-city", "latitude": "52.52", "longitude": "13.40",
		"count": "12", "samples": []any{"x", "y"}, "nested": map[string]any{"value": 1},
	}
	if got := dashboardMapLabelField(record, catalog.DashboardDataMapping{
		Dimension: "missing", DisplayedFields: []string{"city"},
	}); got != "city" {
		t.Errorf("mapped map label field = %q, want city", got)
	}
	if got := dashboardMapLabelField(record, catalog.DashboardDataMapping{}); got != "city" {
		t.Errorf("fallback map label field = %q, want city", got)
	}
	if got := dashboardMapNumericField(record, catalog.DashboardDataMapping{
		Latitude: "latitude", Longitude: "longitude",
	}); got != "count" {
		t.Errorf("fallback map numeric field = %q, want count", got)
	}
	if got := dashboardCoordinatePair(record, "latitude", "longitude"); got != "52.52,13.40" {
		t.Errorf("coordinate pair = %q", got)
	}
	if got := dashboardCoordinatePair(record, "missing", "longitude"); got != "" {
		t.Errorf("incomplete coordinate pair = %q, want empty", got)
	}
	if got := dashboardMapArray([]any{"1.2", 3.4}); !slices.Equal(got, []string{"1.20", "3.40"}) {
		t.Errorf("map coordinate array = %v", got)
	}
	if got := dashboardMapArray("not-an-array"); got != nil {
		t.Errorf("non-array map coordinates = %v, want nil", got)
	}
	from, to := dashboardConnectionEndpoints(map[string]any{
		"lats": []any{"1", "2"}, "lons": []any{"3", "4"},
		"fromLat": "5", "fromLon": "6", "toLat": "7", "toLon": "8",
	}, catalog.DashboardDataMapping{
		Latitudes: "lats", Longitudes: "lons", FromLatitude: "missing", FromLongitude: "missing",
	})
	if from != "1.00,3.00" || to != "2.00,4.00" {
		t.Errorf("array connection endpoints = %q → %q", from, to)
	}
	from, to = dashboardConnectionEndpoints(map[string]any{
		"fromLat": "5", "fromLon": "6", "toLat": "7", "toLon": "8",
	}, catalog.DashboardDataMapping{})
	if from != "5.00,6.00" || to != "7.00,8.00" {
		t.Errorf("fallback connection endpoints = %q → %q", from, to)
	}

	mapping := dashboardTileMapping(catalog.DashboardVizSettings{
		DataMapping: &catalog.DashboardDataMapping{Value: "base"},
		MapView:     map[string]any{"dataMapping": map[string]any{"value": "nested", "dimension": "city"}},
	})
	if mapping.Value != "nested" || mapping.Dimension != "city" {
		t.Errorf("nested map data mapping = %+v", mapping)
	}
}

func TestDashboardCategoryHelperBoundaries(t *testing.T) {
	for _, tt := range []struct {
		value, max  float64
		width, want int
	}{
		{value: 1, max: 10, width: 5, want: 1},
		{value: 3, max: 10, width: 5, want: 2},
		{value: 10, max: 10, width: 5, want: 5},
		{value: 20, max: 10, width: 5, want: 5},
		{value: 1, max: 10, width: 0, want: 0},
		{value: 0, max: 10, width: 5, want: 0},
		{value: 1, max: 0, width: 5, want: 0},
	} {
		if got := dashboardScaledCells(tt.value, tt.max, tt.width); got != tt.want {
			t.Errorf("dashboardScaledCells(%v,%v,%d) = %d, want %d",
				tt.value, tt.max, tt.width, got, tt.want)
		}
	}
	if got := renderDashboardGradientBar(1, 1, 0); got != "" {
		t.Errorf("zero-width gradient bar = %q", got)
	}
	if got := dashboardLabelWidth(nil, 40); got != 1 {
		t.Errorf("empty label width = %d, want 1", got)
	}
	if got := dashboardLabelWidth([]string{strings.Repeat("x", 100)}, 100); got != 40 {
		t.Errorf("capped label width = %d, want 40", got)
	}
	if got := dashboardValueWidth(nil, 40); got != 1 {
		t.Errorf("empty value width = %d, want 1", got)
	}
	if got := dashboardValueWidth([]string{strings.Repeat("9", 100)}, 100); got != 10 {
		t.Errorf("capped value width = %d, want 10", got)
	}

	if got, fields := dashboardCategories(&tileRenderState{}); len(got) != 0 || len(fields) != 0 {
		t.Errorf("empty dashboard categories = %v, fields = %v", got, fields)
	}
	categoryState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{DisplayedFields: []string{"service"}},
				ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						ValueAxis: []string{"count"},
					},
				},
			},
		}},
		records: []map[string]any{
			{"service": "alpha", "count": "0"},
			{"service": nil, "count": "2"},
		},
	}
	categories, fields := dashboardCategories(categoryState)
	if !slices.Equal(fields, []string{"count"}) || len(categories) != 2 ||
		categories[0].label != "alpha" || categories[1].label != "—" ||
		categories[0].values[0] != 0 || categories[1].values[0] != 2 {
		t.Errorf("mapped categories = %+v, fields = %v", categories, fields)
	}

	for _, label := range []string{"lower", "low", "lo", "minimum", "latency.p95_min"} {
		if !dashboardBandBoundName(label, true) {
			t.Errorf("lower-bound name %q was not recognized", label)
		}
	}
	for _, label := range []string{"upper", "high", "hi", "maximum", "latency.p95_max"} {
		if !dashboardBandBoundName(label, false) {
			t.Errorf("upper-bound name %q was not recognized", label)
		}
	}
	for _, label := range []string{"avg", "average", "mean", "value"} {
		if !dashboardAverageSeriesName(label) {
			t.Errorf("average-series name %q was not recognized", label)
		}
	}
	if dashboardBandBoundName("maximum", true) || dashboardBandBoundName("minimum", false) ||
		dashboardAverageSeriesName("minimum") {
		t.Error("bound and average heuristics accepted an unrelated field")
	}
}

func TestDashboardCategoryRenderersHandleEmptyAndNegativeRows(t *testing.T) {
	state := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "categoricalBarChart",
			VisualizationSettings: catalog.DashboardVizSettings{
				ChartSettings: &catalog.DashboardChartCfg{
					CategoricalBarChartSettings: &catalog.DashboardCategoricalChartCfg{
						CategoryAxis: []string{"service"},
						ValueAxis:    []string{"count"},
					},
				},
			},
		}},
		records: []map[string]any{
			{"service": "negative", "count": "-5"},
			{"service": "zero", "count": "0"},
		},
	}
	barLines := renderCategoricalBarTile(state, 60, 8, true)
	for _, line := range barLines {
		if strings.Contains(ansi.Strip(line), "█") {
			t.Errorf("non-positive categorical values rendered filled bars:\n%s",
				ansi.Strip(strings.Join(barLines, "\n")))
			break
		}
	}
	pieState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{Visualization: "pieChart"}},
		records: []map[string]any{
			{"service": "negative", "count": "-1"},
			{"service": "invalid", "count": "not-a-number"},
		},
	}
	pie := strings.Join(renderPieTile(pieState, 40, 8, true, false), "\n")
	if !strings.Contains(ansi.Strip(pie), "no numeric values") {
		t.Errorf("pie with no non-negative numbers = %s", ansi.Strip(pie))
	}
	treeState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "treemap",
			VisualizationSettings: catalog.DashboardVizSettings{
				DataMapping: &catalog.DashboardDataMapping{Nodes: "service"},
			},
		}},
		records: []map[string]any{{"service": "negative", "count": "-1"}},
	}
	tree := strings.Join(renderTreemapTile(treeState, 40, 8, true), "\n")
	if !strings.Contains(ansi.Strip(tree), "no treemap nodes") {
		t.Errorf("negative treemap values = %s", ansi.Strip(tree))
	}
	honeycombState := &tileRenderState{
		entry: catalog.DashboardTileEntry{Tile: catalog.DashboardTile{
			Visualization: "honeycomb",
			VisualizationSettings: catalog.DashboardVizSettings{
				Honeycomb: &catalog.DashboardHoneycomb{
					DataMappings:    catalog.DashboardDataMapping{Value: "missing"},
					DisplayedFields: []string{"service"},
				},
			},
		}},
		records: []map[string]any{{"service": "synthetic"}},
	}
	honeycomb := strings.Join(renderHoneycombTile(honeycombState, 50, 4, true), "\n")
	if !strings.Contains(ansi.Strip(honeycomb), "synthetic") || !strings.Contains(ansi.Strip(honeycomb), "0") {
		t.Errorf("honeycomb with missing value mapping = %s", ansi.Strip(honeycomb))
	}
	if got := renderHoneycombTile(&tileRenderState{}, 50, 4, true); len(got) != 1 ||
		!strings.Contains(ansi.Strip(got[0]), "no cells") {
		t.Errorf("empty honeycomb = %v", got)
	}
}

func TestDashboardColorAndLineFittingBoundaries(t *testing.T) {
	rules := &catalog.DashboardColoring{ColorRules: []catalog.DashboardColorRule{
		{Field: "cpu", Comparator: ">=", Value: "0", Color: catalog.DashboardColorSpec{"Default": "green"}},
		{Field: "CPU", Comparator: "gte", Value: "5", CustomColor: catalog.DashboardColorSpec{"Default": "#ff0000"}},
		{Field: "memory", Comparator: ">", Value: 0, Color: catalog.DashboardColorSpec{"Default": "blue"}},
	}}
	if class, matched := evalDashboardColoring(rules, "cpu", "6"); !matched || class != "crit" {
		t.Errorf("ordered dashboard coloring = (%q, %v), want last matching red rule", class, matched)
	}
	if class, matched := evalDashboardColoring(rules, "cpu", "-1"); matched || class != "" {
		t.Errorf("non-matching dashboard coloring = (%q, %v)", class, matched)
	}
	if class, matched := evalDashboardColoring(nil, "cpu", 1); matched || class != "" {
		t.Errorf("nil dashboard coloring = (%q, %v)", class, matched)
	}
	for color, want := range map[string]string{
		"red": "crit", "orange": "warn", "yellow": "warn", "green": "ok",
		"blue": "info", "#ff0000": "crit", "#00ff00": "ok",
		"#0000ff": "info", "#f0a050": "warn",
	} {
		if got := dashboardColorClass(color); got != want {
			t.Errorf("dashboardColorClass(%q) = %q, want %q", color, got, want)
		}
	}
	if got := dashboardColorClass("unknown"); got != "info" {
		t.Errorf("unknown dashboard color class = %q, want info", got)
	}
	for _, tt := range []struct {
		value, target any
		operator      string
		want          bool
	}{
		{value: "5", target: 5, operator: "eq", want: true},
		{value: 5, target: "5", operator: "gte", want: true},
		{value: 4, target: 5, operator: "lt", want: true},
		{value: 5, target: 5, operator: "lte", want: true},
		{value: 5, target: 4, operator: "neq", want: true},
		{value: "ready", target: "ready", operator: "==", want: true},
		{value: "ready", target: "failed", operator: "!=", want: true},
		{value: nil, target: nil, operator: "", want: true},
		{value: 1, target: 2, operator: "unsupported", want: false},
	} {
		if got := dashboardColorRuleMatches(tt.value, tt.operator, tt.target); got != tt.want {
			t.Errorf("dashboardColorRuleMatches(%v %s %v) = %v, want %v",
				tt.value, tt.operator, tt.target, got, tt.want)
		}
	}
	if class, matched := evalFieldThreshold("cpu", "6", []catalog.DashboardThreshold{
		{Field: "memory", Rules: []catalog.DashboardThresholdRule{{Comparator: ">", Value: 0}}},
	}); matched || class != "" {
		t.Errorf("field-mismatched threshold = (%q, %v)", class, matched)
	}
	disabled := false
	if class, matched := evalFieldThreshold("cpu", 6, []catalog.DashboardThreshold{
		{IsEnabled: &disabled, Rules: []catalog.DashboardThresholdRule{{Comparator: ">", Value: 0}}},
	}); matched || class != "" {
		t.Errorf("disabled threshold = (%q, %v)", class, matched)
	}

	lines := fitDashboardLines([]string{"123456", "second", "third"}, 4, 2)
	if len(lines) != 2 || ansi.StringWidth(lines[0]) > 4 || ansi.StringWidth(lines[1]) > 4 ||
		!strings.Contains(ansi.Strip(lines[1]), "…") {
		t.Errorf("fitted lines = %q", lines)
	}
	if got := fitDashboardLines([]string{"line"}, 0, 1); len(got) != 1 || ansi.StringWidth(got[0]) > 1 {
		t.Errorf("zero-width fitted line = %q", got)
	}
	if got := clampLines([]string{"one", "two"}, 0); len(got) != 0 {
		t.Errorf("zero-line clamp = %v", got)
	}
	if got := clampLinesWithMore([]string{"one", "two"}, 1); len(got) != 1 || got[0] != "one" {
		t.Errorf("one-line overflow clamp = %v", got)
	}
	if got := clampLinesWithMore([]string{"one", "two", "three"}, 2); len(got) != 2 ||
		got[0] != "one" || !strings.Contains(ansi.Strip(got[1]), "+2 more lines") {
		t.Errorf("multi-line overflow clamp = %v", got)
	}
	for _, tt := range []struct {
		spec *catalog.DashboardTileTimeframe
		tf   catalog.Timeframe
		want string
	}{
		{want: ""},
		{spec: &catalog.DashboardTileTimeframe{}, want: ""},
		{spec: &catalog.DashboardTileTimeframe{From: "now()"}, want: "now"},
		{spec: &catalog.DashboardTileTimeframe{From: "NOW()-1d@d"}, want: "-1d@d"},
		{spec: &catalog.DashboardTileTimeframe{From: "now-30m"}, want: "-30m"},
		{spec: &catalog.DashboardTileTimeframe{From: "2026-12-14T00:00:00Z"},
			tf: catalog.Timeframe{Dur: 24 * time.Hour}, want: "24h"},
		{spec: &catalog.DashboardTileTimeframe{From: "2026-12-14T00:00:00Z"},
			tf: catalog.Timeframe{Dur: 90 * time.Minute}, want: "1h30m"},
		{spec: &catalog.DashboardTileTimeframe{From: "2026-12-14T00:00:00Z"},
			tf: catalog.Timeframe{Dur: 90 * time.Second}, want: "1m30s"},
		{spec: &catalog.DashboardTileTimeframe{From: "2026-12-14T00:00:00Z"}, want: "custom"},
	} {
		if got := dashboardCompactTimeframeBadge(tt.spec, tt.tf); got != tt.want {
			t.Errorf("dashboardCompactTimeframeBadge(%+v,%+v) = %q, want %q",
				tt.spec, tt.tf, got, tt.want)
		}
	}
}
