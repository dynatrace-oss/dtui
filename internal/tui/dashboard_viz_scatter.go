package tui

import (
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderScatterplotTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	if len(st.records) == 0 {
		return []string{theme.Dim.Render("∅ no points")}
	}
	if maxLines < 1 {
		return nil
	}
	vs := st.entry.Tile.VisualizationSettings
	xField, yField := dashboardScatterplotFields(st)
	if xField == "" || yField == "" {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	type point struct{ x, y float64 }
	var points []point
	minX, maxX, minY, maxY := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, rec := range st.records {
		x, xok := catalog.FloatValue(rec[xField])
		y, yok := catalog.FloatValue(rec[yField])
		if !xok || !yok || math.IsNaN(x) || math.IsNaN(y) {
			continue
		}
		points = append(points, point{x: x, y: y})
		minX, maxX = math.Min(minX, x), math.Max(maxX, x)
		minY, maxY = math.Min(minY, y), math.Max(maxY, y)
	}
	if len(points) == 0 {
		return []string{theme.Dim.Render("∅ no numeric points")}
	}
	if vs.Axes != nil {
		minY = dashboardAxisMin(vs.Axes.YAxis, minY)
		maxY = dashboardAxisMax(vs.Axes.YAxis, maxY)
		minX = dashboardAxisMin(vs.Axes.XAxis, minX)
		maxX = dashboardAxisMax(vs.Axes.XAxis, maxX)
	}
	if maxX == minX {
		maxX = minX + 1
	}
	if maxY == minY {
		maxY = minY + 1
	}
	xLabel, yLabel := xField, yField
	if vs.Axes != nil {
		if vs.Axes.XAxis != nil && vs.Axes.XAxis.Label != "" {
			xLabel = vs.Axes.XAxis.Label
		}
		if vs.Axes.YAxis != nil && vs.Axes.YAxis.Label != "" {
			yLabel = vs.Axes.YAxis.Label
		}
	}
	canvasH := dashboardChartCanvasHeight(maxLines-2, zoomed)
	middleRow := canvasH / 2
	middleValue := math.FMA(-float64(middleRow)/float64(max(1, canvasH-1)), maxY-minY, maxY)
	maxAxisW := min(9, max(1, width-2))
	yUnit := findUnitOverride(vs.UnitsOverrides, yField)
	yAxisLabels := []string{
		dashboardCompactAxisLabel(maxY, yUnit, maxAxisW),
		dashboardCompactAxisLabel(middleValue, yUnit, maxAxisW),
		dashboardCompactAxisLabel(minY, yUnit, maxAxisW),
	}
	yAxisW := max(3, max(ansi.StringWidth(yAxisLabels[0]),
		max(ansi.StringWidth(yAxisLabels[1]), ansi.StringWidth(yAxisLabels[2]))))
	yAxisW = min(yAxisW, max(1, width-2))
	canvasW := max(1, width-yAxisW-1)
	canvas := make([][]string, canvasH)
	for y := range canvas {
		canvas[y] = make([]string, canvasW)
	}
	for _, point := range points {
		cellX := int(math.Round((point.x - minX) / (maxX - minX) * float64(canvasW-1)))
		cellY := int(math.Round((maxY - point.y) / (maxY - minY) * float64(canvasH-1)))
		if cellX < 0 || cellX >= canvasW || cellY < 0 || cellY >= canvasH {
			continue
		}
		marker := theme.SeriesAt(0).Render("•")
		if class, ok := evalFieldThreshold(yField, point.y, vs.Thresholds); ok {
			marker = dashboardClass(class, "•")
		} else if class, ok := evalDashboardColoring(vs.Coloring, yField, point.y); ok {
			marker = dashboardClass(class, "•")
		}
		canvas[cellY][cellX] = marker
	}
	var out []string
	out = append(out, theme.Dim.Render(ansi.Truncate(" "+catalog.SafeText(yLabel), width, "…")))
	for rowIndex, row := range canvas {
		var line strings.Builder
		label := strings.Repeat(" ", yAxisW)
		tick := "│"
		switch {
		case rowIndex == 0:
			label, tick = yAxisLabels[0], "┤"
		case canvasH >= 3 && rowIndex == canvasH/2:
			label, tick = yAxisLabels[1], "┤"
		case rowIndex == canvasH-1:
			label, tick = yAxisLabels[2], "┤"
		}
		line.WriteString(theme.Dim.Render(dashboardPadAxisLabel(label, yAxisW) + tick))
		for _, marker := range row {
			if marker == "" {
				line.WriteByte(' ')
			} else {
				line.WriteString(marker)
			}
		}
		out = append(out, line.String())
	}
	xAxis := fmt.Sprintf(" %s %s → %s", catalog.SafeText(xLabel),
		catalog.FormatDashboardAxisNumber(minX, nil), catalog.FormatDashboardAxisNumber(maxX, nil))
	out = append(out, theme.Dim.Render(ansi.Truncate(xAxis, width, "…")))
	return clampLines(out, maxLines)
}

func dashboardScatterplotFields(st *tileRenderState) (string, string) {
	if st == nil || len(st.records) == 0 {
		return "", ""
	}
	vs := st.entry.Tile.VisualizationSettings
	xField, yField := "", ""
	if vs.DataMapping != nil {
		xField, yField = vs.DataMapping.X, vs.DataMapping.Y
	}
	if xField == "" || yField == "" {
		var fields []string
		for _, key := range sortedKeys(st.records[0]) {
			if _, ok := catalog.FloatValue(st.records[0][key]); ok {
				fields = append(fields, key)
			}
		}
		if len(fields) >= 2 {
			xField, yField = fields[0], fields[1]
		}
	}
	return xField, yField
}

func brailleDotBit(x, y int) uint8 {
	bits := [4][2]uint8{{1, 8}, {2, 16}, {4, 32}, {64, 128}}
	return bits[y][x]
}

func dashboardAxisMin(axis *catalog.DashboardAxis, fallback float64) float64 {
	if axis != nil && axis.Min != nil && strings.EqualFold(axis.Min.Mode, "custom") {
		if value, ok := catalog.FloatValue(axis.Min.Value); ok {
			return value
		}
	}
	return fallback
}

func dashboardAxisMax(axis *catalog.DashboardAxis, fallback float64) float64 {
	if axis != nil && axis.Max != nil && strings.EqualFold(axis.Max.Mode, "custom") {
		if value, ok := catalog.FloatValue(axis.Max.Value); ok {
			return value
		}
	}
	return fallback
}
