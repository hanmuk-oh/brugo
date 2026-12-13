// Package collection discovers OpenCollection (opencollection.yml, YAML items) and legacy Bruno
// (bruno.json, .bru items) collections. Parsing is a cheap line scan: the UI only needs
// name / seq / method / url — bru does the real parsing when it runs.
package collection

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type Format int

const (
	OpenCollection Format = iota
	Bru
)

func (f Format) marker() string { return [...]string{"opencollection.yml", "bruno.json"}[f] }
func (f Format) ext() string    { return [...]string{".yml", ".bru"}[f] }
func (f Format) folderFile() string {
	return [...]string{"folder.yml", "folder.bru"}[f]
}

// Node is one row of the sidebar, in pre-order.
type Node struct {
	Depth  int
	Rel    string // slash-separated path relative to the root (what bru run expects and reports)
	Name   string
	IsDir  bool
	Method string
	URL    string
}

type Collection struct {
	Root   string
	Format Format
	Name   string
	Nodes  []Node
	Envs   []string
}

var skipRootDirs = map[string]bool{"environments": true, "mocks": true, "node_modules": true}

// FindRoot walks upward from start until a directory with opencollection.yml or bruno.json is found.
func FindRoot(start string) (string, Format, bool) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", 0, false
	}
	for {
		for _, f := range []Format{OpenCollection, Bru} {
			if st, err := os.Stat(filepath.Join(dir, f.marker())); err == nil && !st.IsDir() {
				return dir, f, true
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", 0, false
		}
		dir = parent
	}
}

func Load(root string, f Format) *Collection {
	c := &Collection{Root: root, Format: f}
	marker, _ := os.ReadFile(filepath.Join(root, f.marker()))
	switch f {
	case OpenCollection:
		c.Name = ymlMeta(string(marker)).name
	case Bru:
		var v struct{ Name string }
		_ = json.Unmarshal(marker, &v)
		c.Name = v.Name
	}
	if c.Name == "" {
		c.Name = filepath.Base(root)
	}
	walk(root, "", 0, f, &c.Nodes)

	entries, _ := os.ReadDir(filepath.Join(root, "environments"))
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == f.ext() {
			c.Envs = append(c.Envs, strings.TrimSuffix(e.Name(), f.ext()))
		}
	}
	sort.Strings(c.Envs)
	return c
}

type sortKey struct {
	noSeq bool
	seq   float64
	name  string
}

func less(a, b sortKey) bool {
	if a.noSeq != b.noSeq {
		return !a.noSeq
	}
	if a.seq != b.seq {
		return a.seq < b.seq
	}
	return a.name < b.name
}

func keyOf(m meta, name string) sortKey {
	return sortKey{noSeq: math.IsNaN(m.seq), seq: m.seq, name: strings.ToLower(name)}
}

func walk(root, rel string, depth int, f Format, out *[]Node) {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		return
	}
	type entry struct {
		key  sortKey
		node Node
	}
	var dirs, reqs []entry
	for _, e := range entries {
		name := e.Name()
		child := name
		if rel != "" {
			child = rel + "/" + name
		}
		abs := filepath.Join(root, filepath.FromSlash(child))
		if e.IsDir() {
			if strings.HasPrefix(name, ".") || (depth == 0 && skipRootDirs[name]) {
				continue
			}
			m := readMeta(filepath.Join(abs, f.folderFile()), f)
			display := name
			if m.name != "" {
				display = m.name
			}
			dirs = append(dirs, entry{keyOf(m, display), Node{Depth: depth, Rel: child, Name: display, IsDir: true}})
			continue
		}
		if filepath.Ext(name) != f.ext() || name == f.folderFile() || name == "collection.bru" ||
			(depth == 0 && name == f.marker()) {
			continue
		}
		m := readMeta(abs, f)
		if m.kind == "folder" {
			continue
		}
		display := m.name
		if display == "" {
			display = strings.TrimSuffix(name, f.ext())
		}
		// GraphQL, gRPC and WebSocket entries are labelled by type (a gRPC "method" is a path).
		method := m.method
		if kind := shortKind(m.kind); kind != "" {
			method = kind
		}
		reqs = append(reqs, entry{keyOf(m, display), Node{Depth: depth, Rel: child, Name: display, Method: method, URL: m.url}})
	}
	sort.SliceStable(dirs, func(i, j int) bool { return less(dirs[i].key, dirs[j].key) })
	sort.SliceStable(reqs, func(i, j int) bool { return less(reqs[i].key, reqs[j].key) })

	for _, d := range dirs {
		start := len(*out)
		*out = append(*out, d.node)
		walk(root, d.node.Rel, depth+1, f, out)
		// A folder without requests is shown only if it was made as one (it has a folder file).
		if len(*out) == start+1 && !exists(filepath.Join(root, filepath.FromSlash(d.node.Rel), f.folderFile())) {
			*out = (*out)[:start]
		}
	}
	for _, r := range reqs {
		*out = append(*out, r.node)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func shortKind(kind string) string {
	switch kind {
	case "graphql":
		return "GQL"
	case "grpc":
		return "GRPC"
	case "websocket", "ws":
		return "WS"
	}
	return ""
}

// ParseMeta is the name in the text of an item's file, and what the sidebar labels a request
// with: its method, or GQL, GRPC or WS.
func ParseMeta(text string, f Format) (name, method string) {
	m := parseMeta(text, f)
	if kind := shortKind(m.kind); kind != "" {
		m.method = kind
	}
	return m.name, m.method
}

type meta struct {
	name, kind, method, url string
	seq                     float64 // NaN when absent
}

func readMeta(path string, f Format) meta {
	b, err := os.ReadFile(path)
	if err != nil {
		return meta{seq: math.NaN()}
	}
	return parseMeta(string(b), f)
}

func parseMeta(text string, f Format) meta {
	if f == OpenCollection {
		return ymlMeta(text)
	}
	return bruMeta(text)
}

func parseSeq(v string) float64 {
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return math.NaN()
	}
	return n
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 {
		if v[0] == '"' && v[len(v)-1] == '"' {
			return strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(v[1 : len(v)-1])
		}
		if v[0] == '\'' && v[len(v)-1] == '\'' {
			return strings.ReplaceAll(v[1:len(v)-1], "''", "'")
		}
	}
	return v
}

// ymlMeta reads info.{name,type,seq} and <http|graphql|grpc|websocket>.{method,url}.
// Only direct children of top-level keys are considered.
func ymlMeta(text string) meta {
	m := meta{seq: math.NaN()}
	section := ""
	childIndent := -1
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimRight(line, " \t\r")
		trimmed := strings.TrimLeft(t, " ")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indent := len(t) - len(trimmed)
		if indent == 0 {
			section, _, _ = strings.Cut(t, ":")
			section = strings.TrimSpace(section)
			childIndent = -1
			continue
		}
		if childIndent < 0 {
			childIndent = indent
		}
		if indent != childIndent {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		v = unquote(v)
		if v == "" || v == "|-" || v == "|" || v == ">" {
			continue
		}
		k = strings.TrimSpace(k)
		switch section {
		case "info":
			switch k {
			case "name":
				m.name = v
			case "type":
				m.kind = v
			case "seq":
				m.seq = parseSeq(v)
			}
		case "http", "graphql", "grpc", "websocket":
			switch k {
			case "method":
				m.method = strings.ToUpper(v)
			case "url":
				m.url = v
			}
		}
	}
	return m
}

var bruMethods = map[string]bool{
	"get": true, "post": true, "put": true, "delete": true, "patch": true,
	"options": true, "head": true, "connect": true, "trace": true,
}

func bruMeta(text string) meta {
	m := meta{seq: math.NaN()}
	block := ""
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		top := !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t")
		if top && strings.HasSuffix(t, "{") {
			head := strings.TrimSpace(strings.TrimSuffix(t, "{"))
			switch {
			case head == "meta":
				block = "meta"
			case bruMethods[head]:
				m.method = strings.ToUpper(head)
				block = "method"
			case head == "grpc" || head == "ws":
				block = "method" // for its url
			default:
				block = ""
			}
			continue
		}
		if top && t == "}" {
			block = ""
			continue
		}
		k, v, ok := strings.Cut(t, ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case block == "meta" && k == "name":
			m.name = v
		case block == "meta" && k == "type":
			m.kind = v
		case block == "meta" && k == "seq":
			m.seq = parseSeq(v)
		case block == "method" && k == "url":
			m.url = v
		}
	}
	return m
}
