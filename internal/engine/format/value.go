package format

// Parsed files are first built as the JSON filestore would give (maps and slices), then turned
// into model types; writing goes the other way. These are the JavaScript habits that needs.

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

type M = map[string]any

// get follows keys through nested maps.
func get(v any, path ...string) any {
	for _, k := range path {
		m, ok := v.(M)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func obj(v any) M     { m, _ := v.(M); return m }
func arr(v any) []any { a, _ := v.([]any); return a }

// str is String(v), with null and undefined giving "".
func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case json.Number:
		return x.String()
	}
	return jsonText(v, "")
}

func jsonText(v any, indent string) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", indent)
	if e.Encode(v) != nil {
		return ""
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0 && !math.IsNaN(x)
	case json.Number:
		f, _ := x.Float64()
		return f != 0
	}
	return true
}

// or is a || b.
func or(a, b any) any {
	if truthy(a) {
		return a
	}
	return b
}

// num is v as a number, false if it is not one.
func num(v any) (float64, bool) {
	switch x := v.(type) {
	case int:
		return float64(x), true
	case float64:
		return x, true
	case json.Number:
		f, err := x.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	return 0, false
}

func intOr(v any, fallback int) int {
	if f, ok := num(v); ok && math.Abs(f) < 1<<53 {
		return int(f)
	}
	return fallback
}

func nonBlank(v any) bool { s, ok := v.(string); return ok && strings.TrimSpace(s) != "" }

// text is a description, which may be a string or {content}.
func text(v any) string {
	if m := obj(v); m != nil {
		return str(m["content"])
	}
	return str(v)
}

// each calls f for every map in a list.
func each(v any, f func(M)) {
	for _, e := range arr(v) {
		if m := obj(e); m != nil {
			f(m)
		}
	}
}

// list maps every map in v.
func list(v any, f func(M) any) []any {
	out := []any{}
	each(v, func(m M) { out = append(out, f(m)) })
	return out
}

func parseByType(value any, dataType string) any {
	s, ok := value.(string)
	if !ok {
		return value
	}
	switch dataType {
	case "number":
		if f, ok := num(s); ok {
			return f
		}
	case "boolean":
		if s == "true" || s == "false" {
			return s == "true"
		}
	case "object":
		var v any
		if json.Unmarshal([]byte(strings.TrimSpace(s)), &v) == nil {
			switch v.(type) {
			case M, []any:
				return v
			}
		}
	}
	return value
}

func isDataType(s string) bool {
	return s == "string" || s == "number" || s == "boolean" || s == "object"
}

// valueString is a variable's or entry's value as written in a file.
func valueString(v any) string {
	switch v.(type) {
	case M, []any:
		return jsonText(v, "  ")
	}
	return str(v)
}

var environmentNameBad = "<>:\"/\\|?*"

func validEnvName(v any) (string, bool) {
	s, ok := v.(string)
	s = strings.TrimSpace(s)
	ok = ok && s != "" && len(s) <= 255 && !strings.ContainsAny(s, environmentNameBad) &&
		!strings.HasPrefix(s, "-") && !strings.HasSuffix(s, ".")
	return s, ok
}

// extendsOf is the parent names of an environment, nil unless all are valid.
func extendsOf(v any) []any {
	l := arr(v)
	if s, ok := v.(string); ok {
		l = []any{s}
	}
	var out []any
	for _, e := range l {
		s, ok := validEnvName(e)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

var secretFields = map[string]string{
	"aws-secrets-manager":    "secretName",
	"azure-key-vault":        "vaultName",
	"gcp-secrets-manager":    "projectId",
	"hashicorp-vault-cloud":  "path",
	"hashicorp-vault-server": "path",
	"one-password":           "secretReference",
}
