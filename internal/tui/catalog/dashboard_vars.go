package catalog

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// DashboardVariable defines one dashboard filter variable ($Key in DQL).
type DashboardVariable struct {
	Version      int            `json:"version"`
	Key          string         `json:"key"`
	DecodeErr    string         `json:"-"`
	Type         string         `json:"type"` // "query", "text", "csv", "code"
	Visible      *bool          `json:"visible,omitempty"`
	Editable     *bool          `json:"editable,omitempty"`
	Input        string         `json:"input"`
	Multiple     *bool          `json:"multiple,omitempty"`
	DefaultValue DashboardValue `json:"defaultValue,omitempty"`
}

func (v *DashboardVariable) UnmarshalJSON(data []byte) error {
	*v = DashboardVariable{}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(data, &values); err != nil {
		return err
	}
	if values == nil {
		return fmt.Errorf("want object, got %s", dashboardJSONKind(data))
	}
	key, ok := values["key"]
	if !ok {
		return dashboardMissingError("key")
	}
	if err := decodeDashboardString(key, "key", &v.Key); err != nil {
		return err
	}
	if v.Key == "" {
		return fmt.Errorf("key: want non-empty string")
	}
	for _, field := range []struct {
		name string
		dst  *string
	}{
		{name: "type", dst: &v.Type},
		{name: "input", dst: &v.Input},
	} {
		if raw, ok := values[field.name]; ok {
			if err := decodeDashboardString(raw, field.name, field.dst); err != nil {
				v.setDecodeErr(err)
			}
		}
	}
	if raw, ok := values["multiple"]; ok {
		var multiple bool
		if err := decodeDashboardBool(raw, "multiple", &multiple); err != nil {
			v.setDecodeErr(err)
		} else {
			v.Multiple = &multiple
		}
	}
	if raw, ok := values["defaultValue"]; ok {
		if err := json.Unmarshal(raw, &v.DefaultValue); err != nil {
			v.setDecodeErr(err)
		}
	}
	if raw, ok := values["version"]; ok {
		decodeLenientInto(raw, reflect.ValueOf(&v.Version).Elem(), "version", nil)
	}
	if raw, ok := values["visible"]; ok {
		decodeLenientInto(raw, reflect.ValueOf(&v.Visible).Elem(), "visible", nil)
	}
	if raw, ok := values["editable"]; ok {
		decodeLenientInto(raw, reflect.ValueOf(&v.Editable).Elem(), "editable", nil)
	}
	return nil
}

func (v *DashboardVariable) setDecodeErr(err error) {
	if v.DecodeErr == "" && err != nil {
		v.DecodeErr = err.Error()
	}
}

// IsVisible reports whether the variable should be shown in the variables bar.
func (v DashboardVariable) IsVisible() bool {
	return v.Visible == nil || *v.Visible
}

// IsEditable reports whether the user may edit the variable.
func (v DashboardVariable) IsEditable() bool {
	return v.Editable == nil || *v.Editable
}

// IsMultiple reports whether the variable allows selecting multiple values.
func (v DashboardVariable) IsMultiple() bool {
	return v.Multiple != nil && *v.Multiple
}

// DashboardValue unmarshals a variable defaultValue that Dynatrace encodes as
// a string, scalar, or array of strings and scalars.
type DashboardValue []string

// UnmarshalJSON accepts strings, scalar values, and arrays of scalars.
func (v *DashboardValue) UnmarshalJSON(data []byte) error {
	*v = nil
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return fmt.Errorf("defaultValue: want string or array of strings, got invalid")
	}
	if bytes.Equal(trimmed, []byte("null")) {
		*v = nil
		return nil
	}
	if dashboardJSONKind(trimmed) == "array" {
		var elements []json.RawMessage
		if err := json.Unmarshal(trimmed, &elements); err != nil {
			return fmt.Errorf("defaultValue: want a string array: %w", err)
		}
		values := make(DashboardValue, 0, len(elements))
		for index, element := range elements {
			switch dashboardJSONKind(element) {
			case "string":
				var value string
				if err := json.Unmarshal(element, &value); err != nil {
					return fmt.Errorf("defaultValue[%d]: invalid string: %w", index, err)
				}
				values = append(values, value)
			case "number", "boolean":
				value, err := dashboardScalarString(element)
				if err != nil {
					return fmt.Errorf("defaultValue[%d]: invalid scalar", index)
				}
				values = append(values, value)
			case "null":
			default:
				return fmt.Errorf("defaultValue[%d]: want string or scalar, got %s", index, dashboardJSONKind(element))
			}
		}
		*v = values
		return nil
	}
	switch dashboardJSONKind(trimmed) {
	case "string":
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return fmt.Errorf("defaultValue: invalid string: %w", err)
		}
		*v = DashboardValue{value}
		return nil
	case "number", "boolean":
		value, err := dashboardScalarString(trimmed)
		if err != nil {
			return fmt.Errorf("defaultValue: invalid scalar")
		}
		*v = DashboardValue{value}
		return nil
	default:
		return fmt.Errorf("defaultValue: want string or array of strings, got %s", dashboardJSONKind(trimmed))
	}
}

func dashboardScalarString(raw json.RawMessage) (string, error) {
	switch dashboardJSONKind(raw) {
	case "boolean":
		var value bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", err
		}
		return strconv.FormatBool(value), nil
	case "number":
		var value float64
		if err := json.Unmarshal(raw, &value); err != nil {
			return "", err
		}
		return strconv.FormatFloat(value, 'g', -1, 64), nil
	default:
		return "", fmt.Errorf("not a scalar")
	}
}

// IsWildcard reports whether the value slice holds Dynatrace's "all selected"
// wildcard sentinel.
func (v DashboardValue) IsWildcard() bool {
	return len(v) == 1 && v[0] == DashboardWildcardToken
}

// --- Variable dependency resolution & DQL substitution -----------------------

// DashboardVarValue is the current resolved value of one dashboard variable.
type DashboardVarValue struct {
	Values   []string
	Multiple bool
}

var varRefRe = regexp.MustCompile(`\$([A-Za-z_][A-Za-z0-9_]*)(?::(noquote|backtick|triplequote))?`)

// VariableDeps returns the distinct variable keys referenced by dql that exist
// in knownKeys.
func VariableDeps(dql string, knownKeys map[string]bool) []string {
	matches := varRefRe.FindAllStringSubmatch(dql, -1)
	seen := map[string]bool{}
	var deps []string
	for _, m := range matches {
		k := m[1]
		if knownKeys[k] && !seen[k] {
			seen[k] = true
			deps = append(deps, k)
		}
	}
	return deps
}

// DashboardVariableDeps returns input dependencies only for query variables.
func DashboardVariableDeps(variable DashboardVariable, knownKeys map[string]bool) []string {
	if variable.Type != "query" {
		return nil
	}
	return VariableDeps(variable.Input, knownKeys)
}

// BlockedDashboardVariables returns a root-cause message for each variable
// that cannot be resolved because it or one of its dependencies is unreadable.
func BlockedDashboardVariables(vars []DashboardVariable) map[string]string {
	type cause struct {
		key     string
		message string
	}

	blocked := make(map[string]string)
	causes := make(map[string]cause)
	known := make(map[string]bool, len(vars))
	for _, variable := range vars {
		known[variable.Key] = true
		if variable.DecodeErr != "" {
			blocked[variable.Key] = variable.DecodeErr
			causes[variable.Key] = cause{key: variable.Key, message: variable.DecodeErr}
		}
	}

	propagate := func() {
		for changed := true; changed; {
			changed = false
			for _, variable := range vars {
				if blocked[variable.Key] != "" {
					continue
				}
				for _, dependency := range DashboardVariableDeps(variable, known) {
					root, ok := causes[dependency]
					if !ok {
						continue
					}
					blocked[variable.Key] = fmt.Sprintf("depends on $%s, which can't be read: %s", root.key, root.message)
					causes[variable.Key] = root
					changed = true
					break
				}
			}
		}
	}
	propagate()
	return blocked
}

// SortVariablesByDeps orders variables so any variable referenced by another
// variable's input query is resolved first. Cycles fall back to document order.
func SortVariablesByDeps(vars []DashboardVariable) []DashboardVariable {
	if len(vars) <= 1 {
		return append([]DashboardVariable(nil), vars...)
	}
	known := make(map[string]bool, len(vars))
	byKey := make(map[string]DashboardVariable, len(vars))
	orderIdx := make(map[string]int, len(vars))
	for i, v := range vars {
		known[v.Key] = true
		byKey[v.Key] = v
		orderIdx[v.Key] = i
	}
	inDeg := make(map[string]int, len(vars))
	dependents := make(map[string][]string, len(vars))
	for _, v := range vars {
		for _, dep := range DashboardVariableDeps(v, known) {
			if dep == v.Key {
				continue
			}
			inDeg[v.Key]++
			dependents[dep] = append(dependents[dep], v.Key)
		}
	}
	var ready []string
	for _, v := range vars {
		if inDeg[v.Key] == 0 {
			ready = append(ready, v.Key)
		}
	}
	out := make([]DashboardVariable, 0, len(vars))
	placed := make(map[string]bool, len(vars))
	for len(ready) > 0 {
		sort.Slice(ready, func(i, j int) bool { return orderIdx[ready[i]] < orderIdx[ready[j]] })
		k := ready[0]
		ready = ready[1:]
		out = append(out, byKey[k])
		placed[k] = true
		for _, child := range dependents[k] {
			inDeg[child]--
			if inDeg[child] == 0 {
				ready = append(ready, child)
			}
		}
	}
	// Append any remaining cyclic variables in original order.
	for _, v := range vars {
		if !placed[v.Key] {
			out = append(out, v)
		}
	}
	return out
}

// CyclicVariables returns query variable keys that belong to a dependency cycle.
func CyclicVariables(vars []DashboardVariable) map[string]bool {
	known := make(map[string]bool, len(vars))
	deps := make(map[string][]string, len(vars))
	for _, v := range vars {
		known[v.Key] = true
	}
	for _, v := range vars {
		deps[v.Key] = DashboardVariableDeps(v, known)
	}

	state := make(map[string]uint8, len(vars))
	stack := make([]string, 0, len(vars))
	stackIndex := make(map[string]int, len(vars))
	cyclic := make(map[string]bool)
	var visit func(string)
	visit = func(key string) {
		state[key] = 1
		stackIndex[key] = len(stack)
		stack = append(stack, key)
		for _, dep := range deps[key] {
			switch state[dep] {
			case 0:
				visit(dep)
			case 1:
				for _, cycleKey := range stack[stackIndex[dep]:] {
					cyclic[cycleKey] = true
				}
			}
		}
		stack = stack[:len(stack)-1]
		delete(stackIndex, key)
		state[key] = 2
	}
	for _, v := range vars {
		if state[v.Key] == 0 {
			visit(v.Key)
		}
	}
	return cyclic
}

// ParseCSVOptions splits a CSV variable's input into trimmed non-empty options.
func ParseCSVOptions(input string) []string {
	parts := strings.Split(input, ",")
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		s := strings.TrimSpace(p)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// ExtractVariableOptions extracts distinct option strings from a query
// variable's DQL result records. Handles both standard single-column rows and
// rows containing an array column (e.g. summarize + fieldsAdd values = ...).
func ExtractVariableOptions(records []map[string]any) []string {
	if len(records) == 0 {
		return nil
	}
	col := pickVariableColumn(records[0])
	if col == "" {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		out = append(out, s)
	}
	for _, rec := range records {
		v, ok := rec[col]
		if !ok || v == nil {
			continue
		}
		switch typed := v.(type) {
		case []any:
			for _, elem := range typed {
				if elem != nil {
					add(FormatValue(elem))
				}
			}
		case []string:
			for _, elem := range typed {
				add(elem)
			}
		default:
			add(FormatValue(v))
		}
	}
	return out
}

func pickVariableColumn(rec map[string]any) string {
	if len(rec) == 0 {
		return ""
	}
	if len(rec) == 1 {
		for k := range rec {
			return k
		}
	}
	for _, pref := range []string{"values", "value", "v", "name"} {
		if _, ok := rec[pref]; ok {
			return pref
		}
	}
	keys := make([]string, 0, len(rec))
	for k := range rec {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys[0]
}

// WithTimeframeVars returns a shallow copy of vars augmented with Dynatrace's
// built-in $dt_timeframe_from and $dt_timeframe_to variables (RFC3339 UTC).
func WithTimeframeVars(vars map[string]DashboardVarValue, start, end string) map[string]DashboardVarValue {
	out := make(map[string]DashboardVarValue, len(vars)+2)
	for k, v := range vars {
		out[k] = v
	}
	if start != "" {
		out["dt_timeframe_from"] = DashboardVarValue{Values: []string{start}}
	}
	if end != "" {
		out["dt_timeframe_to"] = DashboardVarValue{Values: []string{end}}
	}
	return out
}

// SubstituteVariables replaces $Key and $Key:modifier references in dql with
// their resolved DQL literals. Unknown $names are left untouched.
func SubstituteVariables(dql string, vars map[string]DashboardVarValue) string {
	if len(vars) == 0 || !strings.Contains(dql, "$") {
		return dql
	}
	return varRefRe.ReplaceAllStringFunc(dql, func(match string) string {
		sub := varRefRe.FindStringSubmatch(match)
		if len(sub) < 2 {
			return match
		}
		val, ok := vars[sub[1]]
		if !ok {
			return match
		}
		mod := ""
		if len(sub) >= 3 {
			mod = sub[2]
		}
		return formatVarLiteral(val, mod)
	})
}

func formatVarLiteral(v DashboardVarValue, mod string) string {
	if len(v.Values) == 0 {
		if v.Multiple {
			return "null"
		}
		return formatSingleVar("", mod)
	}
	if !v.Multiple {
		return formatSingleVar(v.Values[0], mod)
	}
	parts := make([]string, len(v.Values))
	for i, s := range v.Values {
		parts[i] = formatSingleVar(s, mod)
	}
	return strings.Join(parts, ", ")
}

func formatSingleVar(s, mod string) string {
	switch mod {
	case "noquote":
		return s
	case "backtick":
		return "`" + strings.ReplaceAll(s, "`", "\\`") + "`"
	case "triplequote":
		return `"""` + strings.ReplaceAll(s, `"""`, `\"\"\"`) + `"""`
	default:
		return strconv.Quote(s)
	}
}
