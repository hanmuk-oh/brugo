package collection

import (
	"maps"
	"slices"
	"strings"
)

// Filter is what was ticked to narrow the tree: a request passes with one of the methods and
// one of the tags; a group with nothing ticked passes everything.
type Filter struct {
	methods map[string]bool
	tags    map[string]bool
}

// MethodCount is a method (or GQL, GRPC, WS) and how many requests use it.
type MethodCount struct {
	Method string
	N      int
}

var methodOrder = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "CONNECT", "TRACE"}

// Methods lists the methods the requests use: the usual ones first, then the rest by name.
func Methods(nodes []Node) []MethodCount {
	n := map[string]int{}
	for _, node := range nodes {
		if !node.IsDir && node.Method != "" {
			n[node.Method]++
		}
	}
	rank := func(m string) int {
		if i := slices.Index(methodOrder, m); i >= 0 {
			return i
		}
		return len(methodOrder)
	}
	names := slices.SortedFunc(maps.Keys(n), func(a, b string) int {
		if d := rank(a) - rank(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	out := make([]MethodCount, len(names))
	for i, m := range names {
		out[i] = MethodCount{m, n[m]}
	}
	return out
}

func toggle(set *map[string]bool, v string) {
	if (*set)[v] {
		delete(*set, v)
		return
	}
	if *set == nil {
		*set = map[string]bool{}
	}
	(*set)[v] = true
}

func (f *Filter) ToggleMethod(m string)  { toggle(&f.methods, m) }
func (f *Filter) ToggleTag(t string)     { toggle(&f.tags, t) }
func (f Filter) HasMethod(m string) bool { return f.methods[m] }
func (f Filter) HasTag(t string) bool    { return f.tags[t] }
func (f Filter) Active() bool            { return len(f.methods)+len(f.tags) > 0 }
func (f *Filter) Clear()                 { f.methods, f.tags = nil, nil }

// Picked names what is ticked, methods first, tags with their "#".
func (f Filter) Picked() []string {
	out := slices.SortedFunc(maps.Keys(f.methods), func(a, b string) int {
		i, j := slices.Index(methodOrder, a), slices.Index(methodOrder, b)
		if i < 0 || j < 0 {
			return strings.Compare(a, b)
		}
		return i - j
	})
	for _, t := range slices.Sorted(maps.Keys(f.tags)) {
		out = append(out, "#"+t)
	}
	return out
}

// Drop unticks one of Picked.
func (f *Filter) Drop(picked string) {
	if t, ok := strings.CutPrefix(picked, "#"); ok {
		delete(f.tags, t)
		return
	}
	delete(f.methods, picked)
}

// Keep unticks what the collection no longer has.
func (f *Filter) Keep(methods, tags []string) {
	maps.DeleteFunc(f.methods, func(m string, _ bool) bool { return !slices.Contains(methods, m) })
	maps.DeleteFunc(f.tags, func(t string, _ bool) bool { return !slices.Contains(tags, t) })
}

// Match reports whether the request n, carrying tags, passes.
func (f Filter) Match(n Node, tags []string) bool {
	if len(f.methods) > 0 && !f.methods[n.Method] {
		return false
	}
	return len(f.tags) == 0 || slices.ContainsFunc(tags, func(t string) bool {
		for want := range f.tags {
			if strings.EqualFold(t, want) {
				return true
			}
		}
		return false
	})
}
