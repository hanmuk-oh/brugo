package jscomplete

import (
	"strings"
	"testing"
)

// hints.json is edited by hand: every entry needs a description and a label of its own.
func TestHints(t *testing.T) {
	for _, group := range []string{"res", "req", "bru", "bru.runner", "console", "assert", "chai", "chaiShortcuts",
		"globals", "snippets", "expressions", "array", "pmHelpers", "pm"} {
		if len(hints[group]) == 0 {
			t.Errorf("no group %q", group)
		}
	}
	for group, list := range hints {
		seen := map[string]bool{}
		for _, h := range list {
			if h.Label == "" || seen[h.Label] {
				t.Errorf("%s: empty or repeated label %q", group, h.Label)
			}
			seen[h.Label] = true
			if strings.TrimSpace(h.Desc) == "" || strings.Contains(h.Desc, "\n") {
				t.Errorf("%s %q: needs a description of one line", group, h.Label)
			}
			// Elsewhere the label is what gets typed.
			if group != "snippets" && group != "pm" && group != "pmHelpers" && h.Label != "expect" &&
				strings.ReplaceAll(h.Insert, SelMark, "") != h.Label {
				t.Errorf("%s %q: inserts %q", group, h.Label, h.Insert)
			}
		}
	}
}

// What the popup describes: every code hint, but no key of a response and no variable.
func TestHintsAreDescribed(t *testing.T) {
	for _, mode := range []string{ModePre, ModeTests, ModeAssert} {
		c := testContext(mode)
		lists := [][]Suggestion{TopLevel(c), pmSuggest(c, "pm.", "", false, false),
			pmSuggest(c, "pm.test", "", true, false)}
		for _, chain := range []string{"req", "bru", "bru runner", "console", "assert", "res", "res body items", "expect ()"} {
			lists = append(lists, MembersOf(c, strings.Fields(chain)))
		}
		for _, list := range lists {
			for _, s := range list {
				if s.Doc == "" && s.Source != "response" {
					t.Errorf("%s: %q has no description", mode, s.Label)
				}
			}
		}
	}
}
