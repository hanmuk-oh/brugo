package engine

// yml files can hold keys the format package doesn't know about (authors, other tools'
// extensions, comments), so collection and environment files are patched rather than rewritten.

import (
	"bytes"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// ymlParse returns a document and its top mapping.
func ymlParse(text []byte) (doc, top *yaml.Node, err error) {
	doc = &yaml.Node{}
	if err = yaml.Unmarshal(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")), doc); err != nil {
		return nil, nil, err
	}
	if len(doc.Content) == 0 {
		doc.Kind, doc.Content = yaml.DocumentNode, []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if top = doc.Content[0]; top.Kind != yaml.MappingNode {
		return nil, nil, errors.New("not a YAML mapping")
	}
	return doc, top, nil
}

// ymlWrite renders doc with the line endings, blank lines and characters of old.
func ymlWrite(doc *yaml.Node, old []byte) ([]byte, error) {
	used := append([]byte(nil), old...)
	var walk func(*yaml.Node, func(*yaml.Node))
	walk = func(n *yaml.Node, f func(*yaml.Node)) {
		f(n)
		for _, c := range n.Content {
			walk(c, f)
		}
	}
	walk(doc, func(n *yaml.Node) { used = append(used, n.Value...) })
	hide, show := format.HideAstral(used)
	walk(doc, func(n *yaml.Node) { n.Value = hide(n.Value) })
	var b bytes.Buffer
	e := yaml.NewEncoder(&b)
	e.SetIndent(2)
	if err := e.Encode(doc); err != nil {
		return nil, err
	}
	if err := e.Close(); err != nil {
		return nil, err
	}
	back := show()
	walk(doc, func(n *yaml.Node) { n.Value = back.Replace(n.Value) })
	out := ymlSpaced([]byte(back.Replace(b.String())), old)
	if bytes.Contains(old, []byte("\r\n")) {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out, nil
}

// ymlSpaced puts back the blank lines between top-level blocks, which yaml.v3 drops: where old
// had one, and before a block old didn't have, as filestore spaces them.
func ymlSpaced(out, old []byte) []byte {
	had, spaced := map[string]bool{}, map[string]bool{}
	blank := false
	for _, l := range strings.Split(strings.ReplaceAll(string(old), "\r\n", "\n"), "\n") {
		if ymlTopLine(l) {
			had[l], spaced[l] = true, blank
		}
		blank = l == ""
	}
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		add := spaced[l] || !had[l] && ymlBlock.MatchString(l)
		if add && len(lines) > 0 && lines[len(lines)-1] != "" {
			lines = append(lines, "")
		}
		lines = append(lines, l)
	}
	return []byte(strings.Join(lines, "\n"))
}

var ymlBlock = regexp.MustCompile(`^(config|request|docs|extensions):`)

// ymlTopLine reports whether l starts something at the left margin.
func ymlTopLine(l string) bool { return l != "" && l[0] != ' ' && l[0] != '-' }

// ymlAt is the index of key's value in a mapping, -1 if absent.
func ymlAt(m *yaml.Node, key string) int {
	if m == nil || m.Kind != yaml.MappingNode {
		return -1
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i + 1
		}
	}
	return -1
}

func ymlGet(m *yaml.Node, path ...string) *yaml.Node {
	for _, k := range path {
		i := ymlAt(m, k)
		if i < 0 {
			return nil
		}
		m = m.Content[i]
	}
	return m
}

func ymlString(s string) *yaml.Node { return format.YAMLString(s) }

// ymlSet sets the value at path, making the mappings on the way.
func ymlSet(m *yaml.Node, v *yaml.Node, path ...string) {
	for n, k := range path {
		i := ymlAt(m, k)
		if i < 0 {
			m.Content = append(m.Content, ymlString(k), &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"})
			i = len(m.Content) - 1
		}
		if n == len(path)-1 {
			m.Content[i] = v
			return
		}
		if m.Content[i].Kind != yaml.MappingNode {
			m.Content[i] = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		m.Content[i].Style &^= yaml.FlowStyle
		m = m.Content[i]
	}
}

func ymlDelete(m *yaml.Node, path ...string) {
	parent := ymlGet(m, path[:len(path)-1]...)
	if i := ymlAt(parent, path[len(path)-1]); i >= 0 {
		parent.Content = slices.Delete(parent.Content, i-1, i+1)
	}
}

func ymlPlain(n *yaml.Node) any {
	var v any
	if n == nil || n.Decode(&v) != nil {
		return nil
	}
	return v
}

// The keys of opencollection.yml that the format package reads and writes.
var ymlCollectionKeys = func() (keys [][]string) {
	keys = [][]string{{"opencollection"}, {"info", "name"}, {"info", "version"}}
	for _, k := range []string{"protobuf", "proxy", "clientCertificates"} {
		keys = append(keys, []string{"config", k})
	}
	for _, k := range []string{"headers", "auth", "variables", "actions", "scripts"} {
		keys = append(keys, []string{"request", k})
	}
	keys = append(keys, []string{"docs"}, []string{"bundled"})
	for _, k := range []string{"ignore", "presets", "scripts", "openapi"} {
		keys = append(keys, []string{"extensions", "bruno", k})
	}
	return keys
}()

// filesPatchCollection carries the settings of fresh into old.
func filesPatchCollection(old, fresh []byte) ([]byte, error) {
	doc, top, err := ymlParse(old)
	if err != nil {
		return nil, err
	}
	_, next, err := ymlParse(fresh)
	if err != nil {
		return nil, err
	}
	for _, p := range ymlCollectionKeys {
		// An empty `config:` or the like can't take children.
		for i := 1; i < len(p); i++ {
			if n := ymlGet(top, p[:i]...); n != nil && n.Kind != yaml.MappingNode {
				ymlDelete(top, p[:i]...)
			}
		}
		have, want := ymlGet(top, p...), ymlGet(next, p...)
		switch {
		case want != nil:
			if have == nil || !reflect.DeepEqual(ymlPlain(have), ymlPlain(want)) {
				ymlSet(top, want, p...)
			}
		case have != nil:
			ymlDelete(top, p...)
			for i := len(p) - 1; i > 0; i-- {
				if n := ymlGet(top, p[:i]...); n != nil && n.Kind == yaml.MappingNode && len(n.Content) == 0 {
					ymlDelete(top, p[:i]...)
				}
			}
		}
	}
	return ymlWrite(doc, old)
}

func envSameValue(a, b model.KV) bool {
	if a.Secret && b.Secret { // never on disk, however it was spelt
		empty := func(v any) bool { return v == nil || v == "" }
		if empty(a.Value) && empty(b.Value) {
			return true
		}
	}
	return reflect.DeepEqual(a.Value, b.Value)
}

var ymlEnvManaged = []string{"name", "value", "secret", "disabled", "description", "type"}

// envPatch puts variables into the environment file old. fresh is the same rows written from
// scratch; before are the rows old holds, and from[i] is the one row i came from (-1 = new).
func envPatch(old, fresh []byte, variables, before []model.KV, from []int) ([]byte, error) {
	doc, top, err := ymlParse(old)
	if err != nil {
		return nil, err
	}
	_, next, err := ymlParse(fresh)
	if err != nil {
		return nil, err
	}
	var oldNodes, newNodes []*yaml.Node
	have := ymlGet(top, "variables")
	if have != nil && have.Kind == yaml.SequenceNode {
		oldNodes = have.Content
	}
	if n := ymlGet(next, "variables"); n != nil {
		newNodes = n.Content
	}
	if len(newNodes) != len(variables) {
		return nil, errors.New("the environment's variables could not be written")
	}
	items := make([]*yaml.Node, len(variables))
	for i, v := range variables {
		at := from[i]
		if at < 0 || at >= len(oldNodes) {
			items[i] = newNodes[i]
			continue
		}
		o := before[at]
		// An untouched entry keeps its node, with its comments and anything written by hand.
		if o.Name == v.Name && envSameValue(o, v) && o.Enabled == v.Enabled && o.Secret == v.Secret {
			items[i] = oldNodes[at]
			continue
		}
		node := newNodes[i]
		for j := 0; j+1 < len(oldNodes[at].Content); j += 2 {
			if k := oldNodes[at].Content[j]; !slices.Contains(ymlEnvManaged, strings.TrimSpace(k.Value)) {
				node.Content = append(node.Content, k, oldNodes[at].Content[j+1])
			}
		}
		items[i] = node
	}
	switch {
	case len(items) == 0:
		ymlDelete(top, "variables")
	case have != nil && have.Kind == yaml.SequenceNode:
		have.Content, have.Style = items, have.Style&^yaml.FlowStyle
	default:
		ymlSet(top, &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: items}, "variables")
	}
	return ymlWrite(doc, old)
}

// envRenamed is the file text with its name set.
func envRenamed(text []byte, name string) ([]byte, error) {
	doc, top, err := ymlParse(text)
	if err != nil {
		return nil, err
	}
	n := ymlString(name)
	if have := ymlGet(top, "name"); have != nil {
		n.HeadComment, n.LineComment, n.FootComment = have.HeadComment, have.LineComment, have.FootComment
	}
	ymlSet(top, n, "name")
	return ymlWrite(doc, text)
}
