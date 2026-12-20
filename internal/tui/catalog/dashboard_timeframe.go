package catalog

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// DashboardDefaultTimeframe is the dashboard's optional default time window.
type DashboardDefaultTimeframe struct {
	Enabled bool                   `json:"enabled"`
	Value   DashboardTimeframeSpec `json:"value"`
}

// DashboardTimeframeSpec holds raw from/to strings ("now()-7d", RFC3339, …).
type DashboardTimeframeSpec struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// DashboardTileTimeframe accepts both the wrapped current format and legacy
// flat from/to values. A wrapped override is active only when explicitly enabled.
type DashboardTileTimeframe struct {
	From    string
	To      string
	Enabled bool
}

// UnmarshalJSON accepts the wrapped and legacy flat timeframe shapes.
func (t *DashboardTileTimeframe) UnmarshalJSON(data []byte) error {
	*t = DashboardTileTimeframe{}
	return decodeDashboardTileTimeframe(data, "timeframe", t)
}

// --- Timeframe helpers -------------------------------------------------------

var dashRelTimeRe = regexp.MustCompile(`^(?:(?:now\(\)|now))?([+-]?[0-9]+\s*[smhdwMy])?(?:@([hdwMy]))?$`)

// ParseDashboardTimeframe parses dashboard time expressions such as now()-7d,
// -1d@d, @d, or RFC3339 timestamps. Snapping is always performed in UTC.
func ParseDashboardTimeframe(from, to string, now time.Time) (Timeframe, bool) {
	from = strings.TrimSpace(from)
	to = strings.TrimSpace(to)
	if from == "" {
		return Timeframe{}, false
	}
	now = now.UTC()
	start, ok := parseDashboardInstant(from, now)
	if !ok {
		return Timeframe{}, false
	}
	toNow := to == "" || strings.EqualFold(to, "now") || strings.EqualFold(to, "now()")
	var end time.Time
	if !toNow {
		end, ok = parseDashboardInstant(to, now)
		if !ok {
			return Timeframe{}, false
		}
	}
	if toNow {
		if m := dashRelTimeRe.FindStringSubmatch(from); m != nil && m[1] != "" && m[2] == "" {
			offset := strings.ReplaceAll(m[1], " ", "")
			if strings.HasPrefix(offset, "-") {
				n, _ := strconv.Atoi(offset[1 : len(offset)-1])
				unit := offset[len(offset)-1:]
				switch unit {
				case "s", "m", "h", "d", "w":
					label := strconv.Itoa(n) + unit
					dur := dashboardDuration(n, unit)
					return Timeframe{Label: label, Dur: dur}, true
				}
			}
		}
	}
	return AbsoluteTimeframe(start, end, now), true
}

func parseDashboardInstant(expr string, now time.Time) (time.Time, bool) {
	if parsed, err := time.Parse(time.RFC3339, expr); err == nil {
		return parsed.UTC(), true
	}
	m := dashRelTimeRe.FindStringSubmatch(expr)
	if m == nil {
		return time.Time{}, false
	}
	out := now.UTC()
	offset := strings.ReplaceAll(m[1], " ", "")
	if offset != "" {
		sign := 1
		if offset[0] == '-' {
			sign = -1
			offset = offset[1:]
		} else if offset[0] == '+' {
			offset = offset[1:]
		}
		n, err := strconv.Atoi(offset[:len(offset)-1])
		if err != nil {
			return time.Time{}, false
		}
		unit := offset[len(offset)-1:]
		switch unit {
		case "s":
			out = out.Add(time.Duration(sign*n) * time.Second)
		case "m":
			out = out.Add(time.Duration(sign*n) * time.Minute)
		case "h":
			out = out.Add(time.Duration(sign*n) * time.Hour)
		case "d":
			out = out.AddDate(0, 0, sign*n)
		case "w":
			out = out.AddDate(0, 0, sign*n*7)
		case "M":
			out = out.AddDate(0, sign*n, 0)
		case "y":
			out = out.AddDate(sign*n, 0, 0)
		default:
			return time.Time{}, false
		}
	}
	if m[2] != "" {
		switch m[2] {
		case "h":
			out = time.Date(out.Year(), out.Month(), out.Day(), out.Hour(), 0, 0, 0, time.UTC)
		case "d":
			out = time.Date(out.Year(), out.Month(), out.Day(), 0, 0, 0, 0, time.UTC)
		case "w":
			day := (int(out.Weekday()) + 6) % 7
			out = time.Date(out.Year(), out.Month(), out.Day()-day, 0, 0, 0, 0, time.UTC)
		case "M":
			out = time.Date(out.Year(), out.Month(), 1, 0, 0, 0, 0, time.UTC)
		case "y":
			out = time.Date(out.Year(), time.January, 1, 0, 0, 0, 0, time.UTC)
		}
	}
	return out, true
}

func dashboardDuration(n int, unit string) time.Duration {
	switch unit {
	case "s":
		return time.Duration(n) * time.Second
	case "m":
		return time.Duration(n) * time.Minute
	case "h":
		return time.Duration(n) * time.Hour
	case "d":
		return time.Duration(n) * 24 * time.Hour
	case "w":
		return time.Duration(n) * 7 * 24 * time.Hour
	default:
		return 0
	}
}

// TimeframeBounds returns RFC3339 start and end timestamps suitable for
// DQLExecuteOptions.DefaultTimeframeStart / DefaultTimeframeEnd.
func TimeframeBounds(tf Timeframe, now time.Time) (start, end string) {
	now = now.UTC()
	if tf.Absolute() {
		start = tf.From.UTC().Format(time.RFC3339)
		if tf.To.IsZero() {
			end = now.Format(time.RFC3339)
		} else {
			end = tf.To.UTC().Format(time.RFC3339)
		}
		return start, end
	}
	dur := tf.Dur
	if dur <= 0 {
		dur = DefaultTimeframe.Dur
	}
	return now.Add(-dur).Format(time.RFC3339), now.Format(time.RFC3339)
}
