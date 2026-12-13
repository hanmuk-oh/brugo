package format

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// parseYAML reads YAML 1.2 as the JavaScript library filestore uses does: yaml.v3 would
// otherwise turn dates into times and take YAML 1.1 forms.
func parseYAML(b []byte) (M, error) {
	var n yaml.Node
	if err := yaml.Unmarshal(b, &n); err != nil {
		return nil, err
	}
	budget := 1_000_000 // stops alias bombs
	v, err := fromNode(&n, &budget)
	if err != nil {
		return nil, err
	}
	m := obj(v)
	if m == nil {
		return nil, errors.New("format: not a YAML mapping")
	}
	return m, nil
}

var (
	yamlInt   = regexp.MustCompile(`^[-+]?[0-9]+$`)
	yamlFloat = regexp.MustCompile(`^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$`)
)

func fromNode(n *yaml.Node, budget *int) (any, error) {
	if *budget--; *budget < 0 {
		return nil, errors.New("format: YAML document too large")
	}
	switch n.Kind {
	case yaml.DocumentNode:
		return fromNode(n.Content[0], budget)
	case yaml.AliasNode:
		return fromNode(n.Alias, budget)
	case yaml.MappingNode:
		m := M{}
		for i := 0; i+1 < len(n.Content); i += 2 {
			v, err := fromNode(n.Content[i+1], budget)
			if err != nil {
				return nil, err
			}
			m[n.Content[i].Value] = v
		}
		return m, nil
	case yaml.SequenceNode:
		a := []any{}
		for _, c := range n.Content {
			v, err := fromNode(c, budget)
			if err != nil {
				return nil, err
			}
			a = append(a, v)
		}
		return a, nil
	case yaml.ScalarNode:
		if n.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
			return n.Value, nil
		}
		switch n.Value {
		case "", "~", "null", "Null", "NULL":
			return nil, nil
		case "true", "True", "TRUE":
			return true, nil
		case "false", "False", "FALSE":
			return false, nil
		}
		if yamlInt.MatchString(n.Value) || yamlFloat.MatchString(n.Value) {
			if f, err := strconv.ParseFloat(n.Value, 64); err == nil {
				return f, nil
			}
		}
		return n.Value, nil
	}
	return nil, nil
}

// om is a mapping that keeps the order it was built in.
type om []field

type field struct {
	k string
	v any
}

func (o *om) add(k string, v any) { *o = append(*o, field{k, v}) }

// str adds v if it is a non-empty string.
func (o *om) str(k string, v any) {
	if s, ok := v.(string); ok && s != "" {
		o.add(k, s)
	}
}

// list adds v if it has entries.
func (o *om) list(k string, v []any) {
	if len(v) > 0 {
		o.add(k, v)
	}
}

func (o *om) sub(k string, v om) {
	if len(v) > 0 {
		o.add(k, v)
	}
}

func toNode(v any, quoted bool) *yaml.Node {
	scalar := func(tag, val string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: val} }
	switch x := v.(type) {
	case om:
		n := &yaml.Node{Kind: yaml.MappingNode}
		for _, f := range x {
			n.Content = append(n.Content, toNode(f.k, quoted), toNode(f.v, quoted))
		}
		return n
	case M:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var o om
		for _, k := range keys {
			o.add(k, x[k])
		}
		return toNode(o, quoted)
	case []any:
		n := &yaml.Node{Kind: yaml.SequenceNode}
		for _, e := range x {
			n.Content = append(n.Content, toNode(e, quoted))
		}
		return n
	case nil:
		return scalar("!!null", "null")
	case bool:
		return scalar("!!bool", strconv.FormatBool(x))
	case int:
		return scalar("!!int", strconv.Itoa(x))
	case float64:
		return scalar("!!float", strconv.FormatFloat(x, 'f', -1, 64))
	case json.Number:
		if strings.ContainsAny(x.String(), ".eE") {
			return scalar("!!float", x.String())
		}
		return scalar("!!int", x.String())
	case string:
		n := &yaml.Node{}
		n.SetString(x)
		switch {
		case quoted:
			n.Style = yaml.DoubleQuotedStyle
		case strings.Contains(x, "\n"):
			n.Style = yaml.LiteralStyle
			if strings.ContainsAny(x, "\r\t") || strings.HasPrefix(x, " ") || strings.HasPrefix(x, "\n") || strings.HasSuffix(x, "\n\n") {
				n.Style = yaml.DoubleQuotedStyle
			}
		}
		return n
	}
	return scalar("!!str", str(v))
}

var blockKey = regexp.MustCompile(`^(info|http|graphql|grpc|websocket|runtime|settings|examples|docs|request):`)

// writeYAML encodes o, checking that it reads back the same and quoting every string if the
// plain forms would not.
func writeYAML(o om) ([]byte, error) {
	var out []byte
	for _, quoted := range []bool{false, true} {
		var b bytes.Buffer
		e := yaml.NewEncoder(&b)
		e.SetIndent(2)
		if err := e.Encode(toNode(o, quoted)); err != nil {
			return nil, err
		}
		if err := e.Close(); err != nil {
			return nil, err
		}
		out = b.Bytes()
		back, err := parseYAML(out)
		if err == nil && sameJSON(back, o.plain()) {
			break
		}
		if quoted {
			return nil, errors.New("format: cannot write this as YAML")
		}
	}
	lines := strings.Split(string(out), "\n")
	spaced := lines[:0:0]
	for i, l := range lines {
		if i > 0 && blockKey.MatchString(l) {
			spaced = append(spaced, "")
		}
		spaced = append(spaced, l)
	}
	spacedOut := []byte(strings.Join(spaced, "\n"))
	if a, err := parseYAML(spacedOut); err == nil && sameJSON(a, o.plain()) {
		return spacedOut, nil
	}
	return out, nil
}

func (o om) plain() any { return plain(o) }

func plain(v any) any {
	switch x := v.(type) {
	case om:
		m := M{}
		for _, f := range x {
			m[f.k] = plain(f.v)
		}
		return m
	case []any:
		a := []any{}
		for _, e := range x {
			a = append(a, plain(e))
		}
		return a
	}
	return v
}

func sameJSON(a, b any) bool {
	norm := func(v any) (out any) {
		j, err := json.Marshal(v)
		if err != nil || json.Unmarshal(j, &out) != nil {
			return nil
		}
		return out
	}
	return reflect.DeepEqual(norm(a), norm(b))
}
