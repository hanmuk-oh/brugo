package jscomplete

import "testing"

// A run looks a name up in this order; the list a screen offers must agree with it.
func TestOutranks(t *testing.T) {
	order := []string{"runtime", "request", "folder", "env", "collection", "global"}
	for i, a := range order {
		for j, b := range order {
			if got := Outranks(a, b); got != (i < j) {
				t.Errorf("Outranks(%s, %s) = %v", a, b, got)
			}
		}
	}
	if Outranks("something else", "request") || !Outranks("request", "something else") {
		t.Error("an unknown source ranks last")
	}
}
