package tui

import (
	"slices"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/jscomplete"
)

func TestUnsavedVariablesYieldToRuntimeOnes(t *testing.T) {
	s := func(name, source string) jscomplete.Suggestion {
		return jscomplete.Suggestion{Label: name, Source: source}
	}
	draft := []jscomplete.Suggestion{s("token", "request"), s("host", "request"), s("new", "request")}
	known := []jscomplete.Suggestion{s("token", "runtime"), s("host", "env"), s("other", "collection")}

	got := mergeVariables(draft, known)

	want := []jscomplete.Suggestion{s("host", "request"), s("new", "request"), s("token", "runtime"), s("other", "collection")}
	if !slices.Equal(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}
