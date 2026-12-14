package ui

import (
	"slices"
	"testing"
)

// The request's unsaved variable is offered, unless a runtime variable of that name would be
// used in its place when the request runs.
func TestUnsavedVariablesYieldToRuntimeOnes(t *testing.T) {
	draft := []variable{{"token", "typed", "request"}, {"host", "typed-host", "request"}, {"new", "n", "request"}}
	known := []variable{{"token", "from-script", "runtime"}, {"host", "saved-host", "env"}, {"other", "o", "collection"}}

	got := mergeVariables(draft, known)

	want := []variable{{"host", "typed-host", "request"}, {"new", "n", "request"}, {"token", "from-script", "runtime"}, {"other", "o", "collection"}}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}
