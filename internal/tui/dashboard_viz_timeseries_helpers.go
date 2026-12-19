package tui

import (
	"math"
	"strings"
	"time"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
)

func recordDimensionLabel(rec map[string]any, vs catalog.DashboardVizSettings) string {
	if vs.DataMapping != nil && len(vs.DataMapping.DisplayedFields) > 0 {
		var parts []string
		for _, f := range vs.DataMapping.DisplayedFields {
			if v, ok := rec[f]; ok && v != nil {
				if _, isArr := v.([]any); !isArr {
					if _, isMap := v.(map[string]any); !isMap {
						if s := catalog.FormatValue(v); s != "" {
							parts = append(parts, s)
						}
					}
				}
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " / ")
		}
	}
	keys := sortedKeys(rec)
	for _, k := range keys {
		if k == "timeframe" || k == "interval" || k == "timestamp" {
			continue
		}
		if s, ok := rec[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

func extractTimeframeLabels(rec map[string]any) (string, string) {
	tf, ok := rec["timeframe"].(map[string]any)
	if !ok {
		return "", ""
	}
	return dashboardTimeframeAxisLabels(catalog.Str(tf, "start"), catalog.Str(tf, "end"))
}

func dashboardTimeframeDuration(rec map[string]any) (time.Duration, bool) {
	tf, ok := rec["timeframe"].(map[string]any)
	if !ok {
		return 0, false
	}
	start, startErr := time.Parse(time.RFC3339Nano, catalog.Str(tf, "start"))
	end, endErr := time.Parse(time.RFC3339Nano, catalog.Str(tf, "end"))
	if startErr != nil || endErr != nil || end.Before(start) {
		return 0, false
	}
	return end.Sub(start), true
}

func dashboardTimeframeAxisLabels(start, end string) (string, string) {
	startTime, startErr := time.Parse(time.RFC3339Nano, start)
	endTime, endErr := time.Parse(time.RFC3339Nano, end)
	if startErr != nil || endErr != nil {
		return start, end
	}
	startTime, endTime = startTime.Local(), endTime.Local()
	showDate := endTime.Sub(startTime) > 24*time.Hour ||
		startTime.Year() != endTime.Year() || startTime.YearDay() != endTime.YearDay()
	if showDate {
		return startTime.Format("Jan 02 15:04"), endTime.Format("Jan 02 15:04")
	}
	return startTime.Format("15:04"), endTime.Format("15:04")
}

func resampleSeries(vals []float64, target int) []float64 {
	if len(vals) == 0 || target <= 0 {
		return nil
	}
	if target == 1 {
		return []float64{vals[len(vals)-1]}
	}
	if len(vals) == 1 {
		out := make([]float64, target)
		for i := range out {
			out[i] = vals[0]
		}
		return out
	}
	out := make([]float64, target)
	step := float64(len(vals)-1) / float64(target-1)
	for i := range target {
		position := math.Min(float64(i)*step, float64(len(vals)-1))
		lower := int(math.Floor(position))
		upper := min(int(math.Ceil(position)), len(vals)-1)
		if lower == upper {
			out[i] = vals[lower]
			continue
		}
		if math.IsNaN(vals[lower]) || math.IsNaN(vals[upper]) ||
			math.IsInf(vals[lower], 0) || math.IsInf(vals[upper], 0) {
			out[i] = math.NaN()
			continue
		}
		fraction := position - float64(lower)
		out[i] = math.FMA(fraction, vals[upper]-vals[lower], vals[lower])
	}
	return out
}

func resampleSeriesNearestNeighbor(vals []float64, target int) []float64 {
	if len(vals) == 0 || target <= 0 {
		return nil
	}
	if target == 1 {
		return []float64{vals[len(vals)-1]}
	}
	if len(vals) == 1 {
		out := make([]float64, target)
		for i := range out {
			out[i] = vals[0]
		}
		return out
	}
	out := make([]float64, target)
	step := float64(len(vals)-1) / float64(target-1)
	for i := range target {
		index := int(math.Round(float64(i) * step))
		out[i] = vals[index]
	}
	return out
}

func seriesLastAvg(vals []float64) (lastV, avgV float64) {
	var sum float64
	var count int
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			continue
		}
		lastV = v
		sum += v
		count++
	}
	if count > 0 {
		avgV = sum / float64(count)
	}
	return lastV, avgV
}

func dashboardSeriesFirstLast(vals []float64) (first, last float64, ok bool) {
	for _, value := range vals {
		if !math.IsNaN(value) && !math.IsInf(value, 0) {
			first, ok = value, true
			break
		}
	}
	if !ok {
		return 0, 0, false
	}
	for offset := range len(vals) {
		i := len(vals) - 1 - offset
		if !math.IsNaN(vals[i]) && !math.IsInf(vals[i], 0) {
			return first, vals[i], true
		}
	}
	return 0, 0, false
}
