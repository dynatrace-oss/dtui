package catalog

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// --- Visualization formatting helpers ----------------------------------------

// ParseTableColumnOrder extracts plain column names from Dynatrace's
// JSON-array-string columnOrder entries (e.g. `["Time"]` -> `Time`).
func ParseTableColumnOrder(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, entry := range raw {
		var arr []string
		if err := json.Unmarshal([]byte(entry), &arr); err == nil && len(arr) > 0 {
			out = append(out, strings.Join(arr, "."))
			continue
		}
		if entry != "" {
			out = append(out, entry)
		}
	}
	return out
}

// FormatDashboardNumber formats a numeric value using an optional Dynatrace
// unitsOverride entry.
func FormatDashboardNumber(val float64, uo *DashboardUnitOverride) string {
	if math.IsNaN(val) || math.IsInf(val, 0) {
		return "—"
	}
	if uo != nil {
		switch strings.ToLower(uo.BaseUnit) {
		case "nanosecond":
			return FormatNs(val)
		case "microsecond":
			return FormatNs(val * 1e3)
		case "millisecond":
			return FormatNs(val * 1e6)
		case "second":
			return FormatNs(val * 1e9)
		case "byte":
			return FormatBytes(int64(math.Round(val)))
		case "kibibyte", "kilobyte":
			return FormatBytes(int64(math.Round(val * 1024)))
		case "mebibyte", "megabyte":
			return FormatBytes(int64(math.Round(val * 1024 * 1024)))
		case "gibibyte", "gigabyte":
			return FormatBytes(int64(math.Round(val * 1024 * 1024 * 1024)))
		case "percent":
			dec := 1
			if uo.Decimals != nil && *uo.Decimals >= 0 {
				dec = *uo.Decimals
			}
			return strconv.FormatFloat(val, 'f', dec, 64) + "%"
		}
		if uo.Decimals != nil && *uo.Decimals >= 0 {
			s := strconv.FormatFloat(val, 'f', *uo.Decimals, 64)
			if uo.Suffix != "" {
				return s + " " + uo.Suffix
			}
			return s
		}
		if uo.Suffix != "" {
			return FormatValue(val) + " " + uo.Suffix
		}
	}
	if val == math.Trunc(val) && math.Abs(val) < 1e15 {
		return strconv.FormatInt(int64(val), 10)
	}
	return FormatValue(val)
}

// FormatDashboardAxisNumber formats unitless chart-axis values compactly while
// preserving explicit dashboard units and decimal settings.
func FormatDashboardAxisNumber(val float64, uo *DashboardUnitOverride) string {
	if uo != nil && (uo.BaseUnit != "" || uo.Suffix != "" || uo.Decimals != nil) {
		return FormatDashboardNumber(val, uo)
	}
	if math.IsNaN(val) || math.IsInf(val, 0) || math.Abs(val) < 10_000 {
		return FormatDashboardNumber(val, nil)
	}
	for _, unit := range []struct {
		threshold float64
		suffix    string
	}{
		{threshold: 1e12, suffix: "T"},
		{threshold: 1e9, suffix: "B"},
		{threshold: 1e6, suffix: "M"},
		{threshold: 1e3, suffix: "k"},
	} {
		if math.Abs(val) >= unit.threshold {
			scaled := strconv.FormatFloat(val/unit.threshold, 'f', 1, 64)
			if strings.Contains(scaled, ".") {
				scaled = strings.TrimRight(strings.TrimRight(scaled, "0"), ".")
			}
			return scaled + unit.suffix
		}
	}
	return FormatDashboardNumber(val, nil)
}

// EvalThreshold evaluates a list of Dynatrace threshold rules against val and
// returns a theme class ("crit", "err", "warn", "ok", "accent") when a rule
// matches.
func EvalThreshold(val any, rules []DashboardThresholdRule) (string, bool) {
	if val == nil || len(rules) == 0 {
		return "", false
	}
	numVal, isNum := toFloat(val)
	strVal := strings.TrimSpace(FormatValue(val))
	for _, r := range rules {
		if matchThresholdRule(numVal, isNum, strVal, r) {
			color, _ := r.Color.PreferredValue()
			return thresholdClass(ResolveDashboardColor(color)), true
		}
	}
	return "", false
}

func matchThresholdRule(numVal float64, isNum bool, strVal string, r DashboardThresholdRule) bool {
	rNum, rIsNum := toFloat(r.Value)
	if isNum && rIsNum {
		switch r.Comparator {
		case "=", "==":
			return numVal == rNum
		case "!=":
			return numVal != rNum
		case ">":
			return numVal > rNum
		case ">=", "≥":
			return numVal >= rNum
		case "<":
			return numVal < rNum
		case "<=", "≤":
			return numVal <= rNum
		}
		return false
	}
	rStr := strings.TrimSpace(FormatValue(r.Value))
	switch r.Comparator {
	case "=", "==":
		return strings.EqualFold(strVal, rStr)
	case "!=":
		return !strings.EqualFold(strVal, rStr)
	}
	return false
}

func thresholdClass(colorSpec string) string {
	colorSpec = ResolveDashboardColor(colorSpec)
	low := strings.ToLower(colorSpec)
	switch {
	case strings.Contains(low, "emergency"), strings.Contains(low, "critical"), strings.Contains(low, "#9033a3"):
		return "crit"
	case strings.Contains(low, "high"), strings.Contains(low, "error"), strings.Contains(low, "red"),
		strings.Contains(low, "#cd3741"), strings.Contains(low, "#ae132d"), strings.Contains(low, "#c62238"):
		return "err"
	case strings.Contains(low, "medium"), strings.Contains(low, "warn"), strings.Contains(low, "orange"),
		strings.Contains(low, "yellow"), strings.Contains(low, "#d56b1a"), strings.Contains(low, "#fd8232"):
		return "warn"
	case strings.Contains(low, "green"), strings.Contains(low, "ok"), strings.Contains(low, "good"),
		strings.Contains(low, "#2a7453"), strings.Contains(low, "#4ea32a"):
		return "ok"
	}
	r, g, b, ok := thresholdHexRGB(colorSpec)
	if !ok {
		return "accent"
	}
	return thresholdHSLClass(r, g, b)
}

// ResolveDashboardColor uses the fallback in a CSS var() color expression.
func ResolveDashboardColor(color string) string {
	if len(color) > 256 {
		return ""
	}
	color = strings.TrimSpace(color)
	if !dashboardVarFunctionAt(color, 0) {
		return color
	}

	type frame struct {
		openDepth      int
		fallbackStart  int
		hasNestedVar   bool
		nestedFallback string
	}
	frames := make([]frame, 0, 8)
	parenthesisDepth := 0
	for index := 0; index < len(color); {
		if dashboardVarFunctionAt(color, index) {
			if len(frames) == 8 {
				return ""
			}
			if len(frames) > 0 {
				parent := &frames[len(frames)-1]
				if parent.fallbackStart >= 0 {
					parent.hasNestedVar = true
				}
			}
			frames = append(frames, frame{
				openDepth:     parenthesisDepth + 1,
				fallbackStart: -1,
			})
			parenthesisDepth++
			index += 4
			continue
		}

		switch color[index] {
		case '(':
			parenthesisDepth++
		case ',':
			if len(frames) > 0 {
				current := &frames[len(frames)-1]
				if parenthesisDepth == current.openDepth && current.fallbackStart < 0 {
					current.fallbackStart = index + 1
				}
			}
		case ')':
			if parenthesisDepth == 0 {
				return ""
			}
			if len(frames) > 0 && parenthesisDepth == frames[len(frames)-1].openDepth {
				current := frames[len(frames)-1]
				if current.fallbackStart < 0 {
					return ""
				}
				fallback := strings.TrimSpace(color[current.fallbackStart:index])
				if current.hasNestedVar {
					fallback = current.nestedFallback
				}
				frames = frames[:len(frames)-1]
				if len(frames) == 0 {
					if strings.TrimSpace(color[index+1:]) != "" {
						return ""
					}
					return strings.TrimSpace(fallback)
				}
				frames[len(frames)-1].nestedFallback = fallback
			}
			parenthesisDepth--
		}
		index++
	}
	return ""
}

func dashboardVarFunctionAt(value string, index int) bool {
	return index+4 <= len(value) &&
		(value[index] == 'v' || value[index] == 'V') &&
		(value[index+1] == 'a' || value[index+1] == 'A') &&
		(value[index+2] == 'r' || value[index+2] == 'R') &&
		value[index+3] == '('
}

func thresholdHexRGB(colorSpec string) (uint8, uint8, uint8, bool) {
	color := strings.TrimSpace(colorSpec)
	hash := strings.LastIndex(color, "#")
	if hash < 0 {
		return 0, 0, 0, false
	}
	digits := strings.TrimRight(color[hash+1:], ")")
	if len(digits) == 3 {
		red, errRed := strconv.ParseUint(digits[:1], 16, 8)
		green, errGreen := strconv.ParseUint(digits[1:2], 16, 8)
		blue, errBlue := strconv.ParseUint(digits[2:], 16, 8)
		if errRed != nil || errGreen != nil || errBlue != nil {
			return 0, 0, 0, false
		}
		return uint8(red * 17), uint8(green * 17), uint8(blue * 17), true
	}
	if len(digits) != 6 {
		return 0, 0, 0, false
	}
	rgb, err := strconv.ParseUint(digits, 16, 24)
	if err != nil {
		return 0, 0, 0, false
	}
	return uint8(rgb >> 16), uint8(rgb >> 8), uint8(rgb), true
}

func thresholdHSLClass(r, g, b uint8) string {
	red, green, blue := float64(r)/255, float64(g)/255, float64(b)/255
	maxComponent := math.Max(red, math.Max(green, blue))
	minComponent := math.Min(red, math.Min(green, blue))
	delta := maxComponent - minComponent
	lightness := (maxComponent + minComponent) / 2
	saturation, hue := 0.0, 0.0
	if delta > 0 {
		saturation = delta / (1 - math.Abs(2*lightness-1))
		switch maxComponent {
		case red:
			hue = math.Mod((green-blue)/delta, 6)
		case green:
			hue = (blue-red)/delta + 2
		default:
			hue = (red-green)/delta + 4
		}
		hue *= 60
		if hue < 0 {
			hue += 360
		}
	}
	if saturation < 0.25 || lightness > 0.9 {
		return "accent"
	}
	switch {
	case hue < 15 || hue >= 345:
		return "err"
	case hue < 65:
		return "warn"
	case hue < 185:
		return "ok"
	case hue >= 270 && hue < 345:
		return "crit"
	default:
		return "accent"
	}
}

func toFloat(v any) (float64, bool) {
	return FloatValue(v)
}
