package jscomplete

import "slices"

// ranks are where a variable can come from, in the order a run looks a name up.
var ranks = []string{"runtime", "request", "folder", "env", "collection", "global"}

// Outranks reports whether a variable from source is used rather than one of the same name
// from other.
func Outranks(source, other string) bool {
	rank := func(s string) int {
		if i := slices.Index(ranks, s); i >= 0 {
			return i
		}
		return len(ranks)
	}
	return rank(source) < rank(other)
}
