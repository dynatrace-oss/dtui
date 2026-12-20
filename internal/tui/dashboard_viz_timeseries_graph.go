package tui

import (
	"math"
	"math/bits"
	"strings"

	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderDashboardSeriesGraph(series []dashSeries, width, height int, minV, maxV float64, filled bool) []string {
	bits := make([][]uint8, height)
	owners := make([][]int, height)
	for y := range height {
		bits[y] = make([]uint8, width)
		owners[y] = make([]int, width)
	}
	pixelW, pixelH := width*2, height*4
	valueRange := maxV - minV
	if valueRange <= 0 {
		valueRange = 1
	}
	for i, item := range series {
		points := resampleSeries(item.values, pixelW)
		prevX, prevY := -1, -1
		for x, value := range points {
			if math.IsNaN(value) || math.IsInf(value, 0) {
				prevX, prevY = -1, -1
				continue
			}
			normalized := (value - minV) / valueRange
			y := pixelH - 1 - int(normalized*float64(pixelH-1))
			y = max(0, min(pixelH-1, y))
			if filled {
				for offset := range pixelH - y {
					fillY := y + offset
					setDashboardPixel(bits, owners, x, fillY, i)
				}
			} else {
				if prevX >= 0 {
					drawDashboardLine(bits, owners, prevX, prevY, x, y, i)
				} else {
					setDashboardPixel(bits, owners, x, y, i)
				}
			}
			prevX, prevY = x, y
		}
	}
	out := make([]string, height)
	for y := range height {
		var line strings.Builder
		for x, pixel := range bits[y] {
			glyph := string(rune(0x2800 + int(pixel)))
			if pixel == 0 {
				line.WriteString(glyph)
			} else {
				line.WriteString(theme.SeriesAt(owners[y][x]).Render(glyph))
			}
		}
		out[y] = line.String()
	}
	return out
}

func dashboardStackedAreaMax(series []dashSeries) float64 {
	count := 0
	for _, item := range series {
		count = max(count, len(item.values))
	}
	maxValue := 0.0
	for i := range count {
		total := 0.0
		for _, item := range series {
			if i < len(item.values) && !math.IsNaN(item.values[i]) && !math.IsInf(item.values[i], 0) {
				total += math.Max(0, item.values[i])
			}
		}
		maxValue = math.Max(maxValue, total)
	}
	return maxValue
}

func renderDashboardStackedAreaGraph(series []dashSeries, width, height int) []string {
	if width <= 0 || height <= 0 || len(series) == 0 {
		return nil
	}
	pixelW, pixelH := width*2, height*4
	values := make([][]float64, len(series))
	for i, item := range series {
		values[i] = resampleSeries(item.values, pixelW)
	}
	maxValue := dashboardStackedAreaMax(func() []dashSeries {
		stacked := make([]dashSeries, len(values))
		for i := range values {
			stacked[i].values = values[i]
		}
		return stacked
	}())
	if maxValue <= 0 {
		maxValue = 1
	}
	seriesBits := make([][][]uint8, len(series))
	for i := range series {
		seriesBits[i] = make([][]uint8, height)
		for y := range height {
			seriesBits[i][y] = make([]uint8, width)
		}
	}
	for x := 0; x < pixelW; x++ {
		cumulative := 0.0
		for i, item := range values {
			if x >= len(item) || math.IsNaN(item[x]) || math.IsInf(item[x], 0) {
				continue
			}
			value := math.Max(0, item[x])
			if value > 0 {
				top := pixelH - 1 - int(math.Round((cumulative+value)/maxValue*float64(pixelH-1)))
				bottom := pixelH - 1 - int(math.Round(cumulative/maxValue*float64(pixelH-1)))
				for y := top; y <= bottom; y++ {
					cellX, subX := x/2, x%2
					cellY, subY := y/4, y%4
					seriesBits[i][cellY][cellX] |= brailleDotBit(subX, subY)
				}
			}
			cumulative += value
		}
	}
	out := make([]string, height)
	for y := range height {
		var line strings.Builder
		for x := range seriesBits[0][y] {
			var pixel uint8
			owner, ownerPixels := 0, 0
			for i := range seriesBits {
				seriesPixel := seriesBits[i][y][x]
				pixel |= seriesPixel
				if count := bits.OnesCount8(seriesPixel); count > ownerPixels {
					owner, ownerPixels = i, count
				}
			}
			glyph := string(rune(0x2800 + int(pixel)))
			if pixel == 0 {
				line.WriteString(glyph)
			} else {
				line.WriteString(theme.SeriesAt(owner).Render(glyph))
			}
		}
		out[y] = line.String()
	}
	return out
}

func setDashboardPixel(bits [][]uint8, owners [][]int, x, y, owner int) {
	if len(bits) == 0 || x < 0 || y < 0 || y >= len(bits)*4 || x >= len(bits[0])*2 {
		return
	}
	cellX, subX := x/2, x%2
	cellY, subY := y/4, y%4
	bits[cellY][cellX] |= brailleDotBit(subX, subY)
	owners[cellY][cellX] = owner
}

func drawDashboardLine(bits [][]uint8, owners [][]int, x0, y0, x1, y1, owner int) {
	dx, dy := x1-x0, y1-y0
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	sx, sy := -1, -1
	if x0 < x1 {
		sx = 1
	}
	if y0 < y1 {
		sy = 1
	}
	err := dx - dy
	steps := max(dx, dy) + 1
	for range steps {
		setDashboardPixel(bits, owners, x0, y0, owner)
		if x0 == x1 && y0 == y1 {
			return
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}
