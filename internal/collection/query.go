package collection

import (
	"slices"
	"strings"
)

// Query is what was typed to find requests. "#tag" words name tags; the rest is looked for
// in the name, URL, path and tags.
type Query struct {
	text  string
	tags  []string
	whole map[string]bool // those of tags that are a tag of the collection, not a start of one
}

// ParseQuery reads s. known are the collection's tags.
func ParseQuery(s string, known []string) Query {
	q := Query{whole: map[string]bool{}}
	all := map[string]bool{}
	for _, t := range known {
		all[strings.ToLower(t)] = true
	}
	s = strings.ToLower(strings.TrimSpace(s))
	if t, ok := strings.CutPrefix(s, "#"); ok && all[t] { // may hold spaces
		q.tags, q.whole[t] = []string{t}, true
		return q
	}
	var words []string
	for _, w := range strings.Fields(s) {
		if t, ok := strings.CutPrefix(w, "#"); ok {
			if t != "" {
				q.tags, q.whole[t] = append(q.tags, t), all[t]
			}
			continue
		}
		words = append(words, w)
	}
	q.text = strings.Join(words, " ")
	return q
}

// Match reports whether the request n, carrying tags, is one of those asked for.
func (q Query) Match(n Node, tags []string) bool {
	has := func(test func(string) bool) bool {
		return slices.ContainsFunc(tags, func(t string) bool { return test(strings.ToLower(t)) })
	}
	for _, want := range q.tags {
		if !has(func(t string) bool { return t == want || !q.whole[want] && strings.HasPrefix(t, want) }) {
			return false
		}
	}
	found := func(s string) bool { return strings.Contains(strings.ToLower(s), q.text) }
	return q.text == "" || found(n.Name) || found(n.URL) || found(n.Rel) || has(found)
}

// AllTags lists the tags that requests carry, each once, in order.
func AllTags(byRequest map[string][]string) []string {
	var out []string
	for _, tags := range byRequest {
		out = append(out, tags...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
