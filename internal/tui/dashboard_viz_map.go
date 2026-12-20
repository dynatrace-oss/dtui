package tui

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/dynatrace-oss/dtui/internal/tui/catalog"
	"github.com/dynatrace-oss/dtui/internal/tui/theme"
)

func renderMapTableTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	viz := st.entry.Tile.Visualization
	vs := st.entry.Tile.VisualizationSettings
	mapping := dashboardTileMapping(vs)
	if len(st.records) == 0 {
		return []string{" " + theme.Dim.Render("map → table · o opens map"), theme.Dim.Render("∅ no locations")}
	}
	_, detectedValueField := pickCategoryValueCols(st.records)
	var out []string
	switch viz {
	case "choropleth":
		valueField := mapping.Value
		if valueField == "" {
			valueField = detectedValueField
		}
		countryField := mapping.CountryCode
		if countryField == "" {
			countryField = mapping.Dimension
		}
		if countryField == "" {
			countryField, _ = pickCategoryValueCols(st.records)
		}
		labels, values := make([]string, 0, len(st.records)), make([]string, 0, len(st.records))
		maxValue := 0.0
		for _, rec := range st.records {
			label := catalog.SafeText(catalog.FormatValue(rec[countryField]))
			value, _ := catalog.FloatValue(rec[valueField])
			labels = append(labels, label)
			values = append(values, catalog.FormatDashboardNumber(value, findUnitOverride(vs.UnitsOverrides, valueField)))
			maxValue = math.Max(maxValue, value)
		}
		if maxValue == 0 {
			maxValue = 1
		}
		labelW := dashboardLabelWidth(labels, width)
		valueW := dashboardValueWidth(values, width)
		barW := max(1, width-labelW-valueW-3)
		for _, rec := range st.records {
			name := catalog.SafeText(catalog.FormatValue(rec[countryField]))
			value, _ := catalog.FloatValue(rec[valueField])
			bar := renderDashboardGradientBar(value, maxValue, barW)
			formatted := catalog.FormatDashboardNumber(value, findUnitOverride(vs.UnitsOverrides, valueField))
			out = append(out, " "+padRight(ansi.Truncate(name, labelW, "…"), labelW)+
				" "+bar+" "+padRight(ansi.Truncate(formatted, valueW, "…"), valueW))
		}
	case "connectionMap":
		routeField := mapping.Dimension
		if routeField == "" && len(mapping.DisplayedFields) > 0 {
			routeField = mapping.DisplayedFields[0]
		}
		valueField := mapping.Value
		for _, rec := range st.records {
			if routeField == "" {
				if _, ok := rec["route"]; ok {
					routeField = "route"
				}
			}
			route := catalog.SafeText(catalog.FormatValue(rec[routeField]))
			from, to := dashboardConnectionEndpoints(rec, mapping)
			if valueField == "" {
				valueField = dashboardMapNumericField(rec, mapping)
			}
			value := ""
			if valueField != "" {
				value = catalog.SafeText(catalog.FormatValue(rec[valueField]))
			}
			out = append(out, fmt.Sprintf(" %s  %s → %s  %s", route, from, to, value))
		}
	default:
		if viz == "dotMap" && mapping.Value == "" {
			fields := mapping.DisplayedFields
			if len(fields) == 0 && mapping.Dimension != "" {
				fields = []string{mapping.Dimension}
			}
			for _, rec := range st.records {
				var parts []string
				for _, field := range fields {
					if value, ok := rec[field]; ok && value != nil {
						parts = append(parts, catalog.SafeText(catalog.FormatValue(value)))
					}
				}
				out = append(out, " "+strings.Join(parts, "  "))
			}
			break
		}
		nameField := dashboardMapLabelField(st.records[0], mapping)
		valueField := mapping.Value
		if viz == "bubbleMap" && mapping.Radius != "" {
			valueField = mapping.Radius
		}
		latField, lonField := mapping.Latitude, mapping.Longitude
		if latField == "" {
			latField = "latitude"
		}
		if lonField == "" {
			lonField = "longitude"
		}
		for _, rec := range st.records {
			name := catalog.SafeText(catalog.FormatValue(rec[nameField]))
			lat := dashboardMapCoordinateValue(rec[latField])
			lon := dashboardMapCoordinateValue(rec[lonField])
			value := ""
			if valueField != "" {
				value = catalog.SafeText(catalog.FormatValue(rec[valueField]))
			}
			out = append(out, fmt.Sprintf(" %s  %s, %s  %s", name, lat, lon, value))
		}
	}
	out = append([]string{" " + theme.Badge.Render("map → table · o opens map")}, out...)
	for i, line := range out {
		out[i] = ansi.Truncate(line, width, "…")
	}
	return clampLines(out, maxLines)
}

func dashboardMapLabelField(record map[string]any, mapping catalog.DashboardDataMapping) string {
	candidates := append([]string{mapping.Dimension}, mapping.DisplayedFields...)
	excluded := map[string]bool{
		mapping.Latitude: true, mapping.Longitude: true, mapping.Radius: true,
		mapping.Value: true, mapping.CountryCode: true,
		mapping.Latitudes: true, mapping.Longitudes: true,
		mapping.FromLatitude: true, mapping.FromLongitude: true,
		mapping.ToLatitude: true, mapping.ToLongitude: true,
		"timeframe": true, "interval": true,
	}
	for _, field := range candidates {
		if field != "" && record[field] != nil {
			return field
		}
	}
	for _, field := range sortedKeys(record) {
		if excluded[field] || record[field] == nil {
			continue
		}
		if _, ok := catalog.FloatValue(record[field]); ok {
			continue
		}
		if _, ok := record[field].([]any); ok {
			continue
		}
		if _, ok := record[field].(map[string]any); ok {
			continue
		}
		return field
	}
	return ""
}

func dashboardMapNumericField(record map[string]any, mapping catalog.DashboardDataMapping) string {
	excluded := map[string]bool{
		mapping.Latitude: true, mapping.Longitude: true, mapping.Latitudes: true, mapping.Longitudes: true,
		mapping.FromLatitude: true, mapping.FromLongitude: true, mapping.ToLatitude: true, mapping.ToLongitude: true,
	}
	for _, field := range sortedKeys(record) {
		if excluded[field] {
			continue
		}
		if _, ok := catalog.FloatValue(record[field]); ok {
			return field
		}
	}
	return ""
}

func dashboardConnectionEndpoints(record map[string]any, mapping catalog.DashboardDataMapping) (string, string) {
	from := dashboardCoordinatePair(record, mapping.FromLatitude, mapping.FromLongitude)
	to := dashboardCoordinatePair(record, mapping.ToLatitude, mapping.ToLongitude)
	if mapping.Latitudes != "" && mapping.Longitudes != "" {
		latitudes := dashboardMapArray(record[mapping.Latitudes])
		longitudes := dashboardMapArray(record[mapping.Longitudes])
		if len(latitudes) >= 2 && len(longitudes) >= 2 {
			return latitudes[0] + "," + longitudes[0], latitudes[1] + "," + longitudes[1]
		}
	}
	if from == "" {
		from = dashboardCoordinatePair(record, "fromLatitude", "fromLongitude")
		if from == "" {
			from = dashboardCoordinatePair(record, "fromLat", "fromLon")
		}
	}
	if to == "" {
		to = dashboardCoordinatePair(record, "toLatitude", "toLongitude")
		if to == "" {
			to = dashboardCoordinatePair(record, "toLat", "toLon")
		}
	}
	return from, to
}

func dashboardCoordinatePair(record map[string]any, latitude, longitude string) string {
	if latitude == "" || longitude == "" {
		return ""
	}
	lat, latOK := record[latitude]
	lon, lonOK := record[longitude]
	if !latOK || !lonOK {
		return ""
	}
	return dashboardMapCoordinateValue(lat) + "," + dashboardMapCoordinateValue(lon)
}

func dashboardMapCoordinateValue(value any) string {
	if number, ok := catalog.FloatValue(value); ok {
		return fmt.Sprintf("%.2f", number)
	}
	return catalog.SafeText(catalog.FormatValue(value))
}

func dashboardMapArray(value any) []string {
	values, ok := value.([]any)
	if !ok {
		return nil
	}
	out := make([]string, len(values))
	for i, item := range values {
		out[i] = dashboardMapCoordinateValue(item)
	}
	return out
}

func dashboardTileMapping(vs catalog.DashboardVizSettings) catalog.DashboardDataMapping {
	var mapping catalog.DashboardDataMapping
	if vs.DataMapping != nil {
		mapping = *vs.DataMapping
	}
	if vs.MapView != nil {
		raw := vs.MapView
		if nested, ok := raw["dataMapping"].(map[string]any); ok {
			raw = nested
		}
		if encoded, err := json.Marshal(raw); err == nil {
			var parsed catalog.DashboardDataMapping
			if json.Unmarshal(encoded, &parsed) == nil {
				mapping = parsed
			}
		}
	}
	return mapping
}

func renderRawTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	raw, err := json.MarshalIndent(st.records, "", "  ")
	if err != nil {
		return renderTableTile(st, width, maxLines, zoomed)
	}
	lines := strings.Split(catalog.SafeText(string(raw)), "\n")
	var out []string
	for _, line := range lines {
		if ansi.StringWidth(line) <= width-2 {
			out = append(out, " "+line)
		} else {
			for _, wrapped := range strings.Split(wrap(line, width-2), "\n") {
				out = append(out, " "+wrapped)
			}
		}
	}
	return clampLinesWithMore(out, maxLines)
}

func renderRecordCardsTile(st *tileRenderState, width, maxLines int, zoomed bool) []string {
	if len(st.records) == 0 {
		return []string{theme.Dim.Render("∅ no records")}
	}
	limit := len(st.records)
	if !zoomed {
		limit = min(limit, max(1, maxLines/3))
	}
	var out []string
	for i, rec := range st.records[:limit] {
		out = append(out, " "+theme.Badge.Render(fmt.Sprintf("record %d/%d", i+1, len(st.records))))
		keys := sortedKeys(rec)
		for _, key := range keys {
			if key == "timeframe" {
				continue
			}
			value := dashboardRecordValue(key, rec[key])
			line := " " + theme.FactLabel.Render(catalog.SafeText(key)) + "  " + value
			if ansi.StringWidth(line) > width-1 {
				line = ansi.Truncate(line, width-1, "…")
			}
			out = append(out, line)
		}
		if i < limit-1 {
			out = append(out, " "+theme.Track.Render(strings.Repeat("─", max(1, width-3))))
		}
	}
	if limit < len(st.records) && !zoomed {
		out = append(out, theme.Dim.Render(fmt.Sprintf(" … +%d more records (enter to zoom)", len(st.records)-limit)))
	}
	return fitDashboardBodyLines(out, width, maxLines, zoomed)
}
