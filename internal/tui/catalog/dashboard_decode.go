package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"
)

type dashboardDropError struct {
	paths []string
}

func (dashboardDropError) Error() string {
	return "dashboard presentation settings contain unreadable values"
}

func dashboardDropErrorFor(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	return dashboardDropError{paths: paths}
}

func dashboardDropPathsForError(err error, path string) []string {
	var drop dashboardDropError
	if !errors.As(err, &drop) || len(drop.paths) == 0 {
		return []string{path}
	}
	paths := make([]string, 0, len(drop.paths))
	for _, relative := range drop.paths {
		paths = append(paths, joinDashboardPath(path, relative))
	}
	return paths
}

func dashboardRelativeDropPaths(paths []string, prefix string) []string {
	relative := make([]string, 0, len(paths))
	for _, path := range paths {
		switch {
		case path == prefix:
			relative = append(relative, "")
		case strings.HasPrefix(path, prefix+"."):
			relative = append(relative, strings.TrimPrefix(path, prefix+"."))
		case strings.HasPrefix(path, prefix+"["):
			relative = append(relative, strings.TrimPrefix(path, prefix))
		default:
			relative = append(relative, path)
		}
	}
	return relative
}

func dashboardJSONShape(data []byte, first byte) bool {
	trimmed := bytes.TrimSpace(data)
	return len(trimmed) > 0 && trimmed[0] == first
}

func dashboardJSONNull(data []byte) bool {
	return bytes.Equal(bytes.TrimSpace(data), []byte("null"))
}

func dashboardJSONKind(data []byte) string {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return "invalid"
	}
	switch trimmed[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	default:
		return "number"
	}
}

func dashboardWantError(path, want string, raw json.RawMessage) error {
	return fmt.Errorf("%s: want %s, got %s", path, want, dashboardJSONKind(raw))
}

func dashboardMissingError(path string) error {
	return fmt.Errorf("%s: missing", path)
}

func decodeDashboardString(raw json.RawMessage, path string, dst *string) error {
	if dashboardJSONKind(raw) != "string" {
		return dashboardWantError(path, "string", raw)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return dashboardWantError(path, "string", raw)
	}
	return nil
}

func decodeDashboardBool(raw json.RawMessage, path string, dst *bool) error {
	if dashboardJSONKind(raw) != "boolean" {
		return dashboardWantError(path, "boolean", raw)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return dashboardWantError(path, "boolean", raw)
	}
	return nil
}

func decodeDashboardFloat(raw json.RawMessage, path string, dst *float64) error {
	if dashboardJSONKind(raw) != "number" {
		return dashboardWantError(path, "number", raw)
	}
	if err := json.Unmarshal(raw, dst); err != nil || math.IsNaN(*dst) || math.IsInf(*dst, 0) {
		return dashboardWantError(path, "number", raw)
	}
	return nil
}

func decodeDashboardInt64(raw json.RawMessage, path string, dst *int64) error {
	var value float64
	if err := decodeDashboardFloat(raw, path, &value); err != nil {
		return fmt.Errorf("%s: want integer, got %s", path, dashboardJSONKind(raw))
	}
	if math.Trunc(value) != value || value < -math.Exp2(63) || value >= math.Exp2(63) {
		return fmt.Errorf("%s: want integer, got number", path)
	}
	*dst = int64(value)
	return nil
}

func decodeDashboardSettings(raw json.RawMessage) (DashboardSettings, error) {
	var settings DashboardSettings
	if dashboardJSONKind(raw) != "object" {
		return settings, dashboardWantError("settings", "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return settings, err
	}
	if value, ok := values["defaultTimeframe"]; ok {
		var timeframe DashboardDefaultTimeframe
		if err := decodeDashboardDefaultTimeframe(value, "settings.defaultTimeframe", &timeframe); err != nil {
			return settings, err
		}
		settings.DefaultTimeframe = &timeframe
	}
	if value, ok := values["defaultSegments"]; ok {
		if err := decodeDashboardSegmentsConfig(value, "settings.defaultSegments", &settings.DefaultSegments); err != nil {
			return settings, err
		}
	}
	return settings, nil
}

func decodeDashboardDefaultTimeframe(raw json.RawMessage, path string, dst *DashboardDefaultTimeframe) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	if enabledRaw, ok := values["enabled"]; ok {
		if err := decodeDashboardBool(enabledRaw, path+".enabled", &dst.Enabled); err != nil {
			return err
		}
	} else if _, hasFrom := values["from"]; hasFrom {
		dst.Enabled = true
		if err := decodeDashboardTimeframeSpec(raw, path, &dst.Value); err != nil {
			return err
		}
		return validateDashboardTimeframe(dst.Value, path)
	} else if _, hasTo := values["to"]; hasTo {
		dst.Enabled = true
		if err := decodeDashboardTimeframeSpec(raw, path, &dst.Value); err != nil {
			return err
		}
		return validateDashboardTimeframe(dst.Value, path)
	} else {
		return dashboardMissingError(path + ".enabled")
	}
	if !dst.Enabled {
		return nil
	}
	value, ok := values["value"]
	if !ok {
		return dashboardMissingError(path + ".value")
	}
	if err := decodeDashboardTimeframeSpec(value, path+".value", &dst.Value); err != nil {
		return err
	}
	return validateDashboardTimeframe(dst.Value, path+".value")
}

func decodeDashboardTimeframeSpec(raw json.RawMessage, path string, dst *DashboardTimeframeSpec) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	if value, ok := values["from"]; ok {
		if err := decodeDashboardString(value, path+".from", &dst.From); err != nil {
			return err
		}
	}
	if value, ok := values["to"]; ok {
		if err := decodeDashboardString(value, path+".to", &dst.To); err != nil {
			return err
		}
	}
	return nil
}

func validateDashboardTimeframe(spec DashboardTimeframeSpec, path string) error {
	if _, ok := ParseDashboardTimeframe(spec.From, spec.To, Now()); !ok {
		return fmt.Errorf("%s: invalid timeframe", path)
	}
	return nil
}

func decodeDashboardSegmentsConfig(raw json.RawMessage, path string, dst *DashboardSegmentsConfig) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	enabledRaw, ok := values["enabled"]
	if !ok {
		return dashboardMissingError(path + ".enabled")
	}
	if err := decodeDashboardBool(enabledRaw, path+".enabled", &dst.Enabled); err != nil {
		return err
	}
	if !dst.Enabled {
		return nil
	}
	value, ok := values["value"]
	if !ok {
		return nil
	}
	segments, err := decodeDashboardSegmentRefs(value, path+".value")
	if err != nil {
		return err
	}
	dst.Value = segments
	return nil
}

func decodeDashboardTileSegments(raw json.RawMessage, path string, dst *DashboardTileSegments) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	enabledRaw, hasEnabled := values["tileSegmentsEnabled"]
	if hasEnabled {
		if err := decodeDashboardBool(enabledRaw, path+".tileSegmentsEnabled", &dst.Enabled); err != nil {
			return err
		}
	} else {
		_, dst.Enabled = values["tileSegments"]
	}
	if !dst.Enabled {
		return nil
	}
	payload, ok := values["tileSegments"]
	if !ok {
		return nil
	}
	segments, err := decodeDashboardSegmentRefs(payload, path+".tileSegments")
	if err != nil {
		return err
	}
	dst.Value = segments
	return nil
}

func decodeDashboardSegmentRefs(raw json.RawMessage, path string) ([]DashboardSegmentRef, error) {
	if dashboardJSONKind(raw) != "array" {
		return nil, dashboardWantError(path, "array", raw)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	segments := make([]DashboardSegmentRef, 0, len(entries))
	for i, entry := range entries {
		segmentPath := fmt.Sprintf("%s[%d]", path, i)
		var segment DashboardSegmentRef
		if err := decodeDashboardSegmentRef(entry, segmentPath, &segment); err != nil {
			return nil, err
		}
		segments = append(segments, segment)
	}
	return segments, nil
}

func decodeDashboardSegmentRef(raw json.RawMessage, path string, dst *DashboardSegmentRef) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	id, ok := values["id"]
	if !ok {
		return dashboardMissingError(path + ".id")
	}
	if err := decodeDashboardString(id, path+".id", &dst.ID); err != nil {
		return err
	}
	if dst.ID == "" {
		return dashboardMissingError(path + ".id")
	}
	if variables, ok := values["variables"]; ok {
		if dashboardJSONKind(variables) != "array" {
			return dashboardWantError(path+".variables", "array", variables)
		}
		var entries []json.RawMessage
		if err := json.Unmarshal(variables, &entries); err != nil {
			return err
		}
		dst.Variables = make([]DashboardSegmentVariable, 0, len(entries))
		for i, entry := range entries {
			variablePath := fmt.Sprintf("%s.variables[%d]", path, i)
			variable, err := decodeDashboardSegmentVariable(entry, variablePath)
			if err != nil {
				return err
			}
			dst.Variables = append(dst.Variables, variable)
		}
	}
	return nil
}

func decodeDashboardSegmentVariable(raw json.RawMessage, path string) (DashboardSegmentVariable, error) {
	var variable DashboardSegmentVariable
	if dashboardJSONKind(raw) != "object" {
		return variable, dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return variable, err
	}
	name, ok := values["name"]
	if !ok {
		return variable, dashboardMissingError(path + ".name")
	}
	if err := decodeDashboardString(name, path+".name", &variable.Name); err != nil {
		return variable, err
	}
	if variable.Name == "" {
		return variable, dashboardMissingError(path + ".name")
	}
	valuesRaw, ok := values["values"]
	if !ok {
		return variable, dashboardMissingError(path + ".values")
	}
	switch dashboardJSONKind(valuesRaw) {
	case "string":
		var value string
		if err := decodeDashboardString(valuesRaw, path+".values", &value); err != nil {
			return variable, err
		}
		if value != "" {
			variable.Values = []string{value}
		}
	case "array":
		var entries []json.RawMessage
		if err := json.Unmarshal(valuesRaw, &entries); err != nil {
			return variable, err
		}
		variable.Values = make([]string, 0, len(entries))
		for i, entry := range entries {
			var value string
			if err := decodeDashboardString(entry, fmt.Sprintf("%s.values[%d]", path, i), &value); err != nil {
				return variable, err
			}
			variable.Values = append(variable.Values, value)
		}
	default:
		return variable, dashboardWantError(path+".values", "string or array", valuesRaw)
	}
	return variable, nil
}

func decodeDashboardQuerySettings(raw json.RawMessage, dst *DashboardQuerySettings) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError("querySettings", "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	if value, ok := values["maxResultRecords"]; ok {
		if err := decodeDashboardInt64(value, "querySettings.maxResultRecords", &dst.MaxResultRecords); err != nil {
			return err
		}
	}
	if value, ok := values["defaultScanLimitGbytes"]; ok {
		if err := decodeDashboardFloat(value, "querySettings.defaultScanLimitGbytes", &dst.DefaultScanLimitGbytes); err != nil {
			return err
		}
	}
	return nil
}

func decodeDashboardTileTimeframe(raw json.RawMessage, path string, dst *DashboardTileTimeframe) error {
	if dashboardJSONKind(raw) != "object" {
		return dashboardWantError(path, "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return err
	}
	enabled := false
	hasEnabled := false
	if enabledRaw, ok := values["tileTimeframeEnabled"]; ok {
		hasEnabled = true
		if err := decodeDashboardBool(enabledRaw, path+".tileTimeframeEnabled", &enabled); err != nil {
			return err
		}
	}
	if !enabled && hasEnabled {
		return nil
	}
	if payload, ok := values["tileTimeframe"]; ok {
		if !hasEnabled {
			return nil
		}
		var spec DashboardTimeframeSpec
		if err := decodeDashboardTimeframeSpec(payload, path+".tileTimeframe", &spec); err != nil {
			return err
		}
		if err := validateDashboardTimeframe(spec, path+".tileTimeframe"); err != nil {
			return err
		}
		dst.From = spec.From
		dst.To = spec.To
		dst.Enabled = true
		return nil
	}
	if _, hasFrom := values["from"]; hasFrom {
		if err := decodeDashboardString(values["from"], path+".from", &dst.From); err != nil {
			return err
		}
	}
	if _, hasTo := values["to"]; hasTo {
		if err := decodeDashboardString(values["to"], path+".to", &dst.To); err != nil {
			return err
		}
	}
	dst.Enabled = dst.From != "" || dst.To != ""
	if enabled && !dst.Enabled {
		return dashboardMissingError(path + ".tileTimeframe")
	}
	if dst.Enabled {
		if err := validateDashboardTimeframe(DashboardTimeframeSpec{From: dst.From, To: dst.To}, path); err != nil {
			return err
		}
	}
	return nil
}

var dashboardJSONUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

func decodeLenientInto(raw json.RawMessage, dst reflect.Value, path string, drops *[]string) {
	if !dst.IsValid() || !dst.CanSet() {
		return
	}
	decoded := reflect.New(dst.Type())
	err := json.Unmarshal(raw, decoded.Interface())
	if err == nil {
		dst.Set(decoded.Elem())
		return
	}

	if dashboardHasJSONUnmarshaler(dst.Type()) {
		dst.Set(decoded.Elem())
		for _, dropPath := range dashboardDropPathsForError(err, path) {
			recordDashboardSettingDrop(drops, dropPath)
		}
		return
	}

	dst.Set(reflect.Zero(dst.Type()))
	targetType := dst.Type()
	structType := targetType
	pointer := false
	if targetType.Kind() == reflect.Pointer {
		structType = targetType.Elem()
		pointer = true
	}
	if structType.Kind() == reflect.Struct && !dashboardHasJSONUnmarshaler(targetType) {
		var fields map[string]json.RawMessage
		if dashboardJSONKind(raw) != "object" || json.Unmarshal(raw, &fields) != nil || fields == nil {
			recordDashboardSettingDrop(drops, path)
			return
		}
		value := reflect.New(structType).Elem()
		for index := 0; index < structType.NumField(); index++ {
			field := structType.Field(index)
			if field.PkgPath != "" {
				continue
			}
			tag, ok := field.Tag.Lookup("json")
			if !ok {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = field.Name
			}
			fieldRaw, ok := fields[name]
			if !ok {
				continue
			}
			decodeLenientInto(fieldRaw, value.Field(index), joinDashboardPath(path, name), drops)
		}
		if pointer {
			dst.Set(value.Addr())
		} else {
			dst.Set(value)
		}
		return
	}
	if targetType.Kind() == reflect.Slice && !dashboardHasJSONUnmarshaler(targetType) {
		elementType := targetType.Elem()
		elementStruct := elementType
		if elementStruct.Kind() == reflect.Pointer {
			elementStruct = elementStruct.Elem()
		}
		if elementStruct.Kind() == reflect.Struct {
			var elements []json.RawMessage
			if dashboardJSONKind(raw) != "array" || json.Unmarshal(raw, &elements) != nil {
				recordDashboardSettingDrop(drops, path)
				return
			}
			result := reflect.MakeSlice(targetType, 0, len(elements))
			for index, element := range elements {
				elementPath := fmt.Sprintf("%s[%d]", path, index)
				if dashboardJSONKind(element) != "object" {
					recordDashboardSettingDrop(drops, elementPath)
					continue
				}
				value := reflect.New(elementType).Elem()
				decodeLenientInto(element, value, elementPath, drops)
				result = reflect.Append(result, value)
			}
			dst.Set(result)
			return
		}
	}
	recordDashboardSettingDrop(drops, path)
}

func dashboardHasJSONUnmarshaler(t reflect.Type) bool {
	if t.Implements(dashboardJSONUnmarshalerType) {
		return true
	}
	return t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(dashboardJSONUnmarshalerType)
}

func joinDashboardPath(parent, child string) string {
	if parent == "" {
		return child
	}
	if strings.HasPrefix(child, "[") {
		return parent + child
	}
	if child == "" {
		return parent
	}
	return parent + "." + child
}

func recordDashboardSettingDrop(drops *[]string, path string) {
	if drops != nil && path != "" {
		*drops = append(*drops, path)
	}
}

func decodeDashboardBaseQueries(raw json.RawMessage, path string) ([]DashboardBaseQuery, error) {
	if dashboardJSONKind(raw) != "array" {
		return nil, dashboardWantError(path, "array", raw)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, err
	}
	queries := make([]DashboardBaseQuery, 0, len(entries))
	for i, entry := range entries {
		entryPath := fmt.Sprintf("%s[%d]", path, i)
		if dashboardJSONKind(entry) != "object" {
			return nil, dashboardWantError(entryPath, "object", entry)
		}
		var values map[string]json.RawMessage
		if err := json.Unmarshal(entry, &values); err != nil {
			return nil, err
		}
		var query DashboardBaseQuery
		for _, field := range []struct {
			name string
			dst  *string
		}{
			{name: "key", dst: &query.Key},
			{name: "query", dst: &query.Query},
		} {
			value, ok := values[field.name]
			if !ok {
				return nil, dashboardMissingError(entryPath + "." + field.name)
			}
			if err := decodeDashboardString(value, entryPath+"."+field.name, field.dst); err != nil {
				return nil, err
			}
		}
		queries = append(queries, query)
	}
	return queries, nil
}

func decodeDashboardDocContent(raw json.RawMessage) (DashboardDocContent, error) {
	var content DashboardDocContent
	if dashboardJSONNull(raw) {
		return content, nil
	}
	if dashboardJSONKind(raw) != "object" {
		return content, dashboardWantError("content", "object", raw)
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return content, err
	}
	if baseQueries, ok := values["baseQueries"]; ok {
		queries, err := decodeDashboardBaseQueries(baseQueries, "content.baseQueries")
		if err != nil {
			return content, err
		}
		content.BaseQueries = queries
	}
	return content, nil
}

func dashboardJSONAuto(data []byte) bool {
	var value string
	return json.Unmarshal(data, &value) == nil && strings.EqualFold(value, "auto")
}
