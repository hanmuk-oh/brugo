package ui

import "testing"

// The top bar is the window's title bar on Windows: it names the app. The collection is
// named in the sidebar.
func TestTopBarNamesTheApp(t *testing.T) {
	h := newHarness(t)
	h.frame()
	inBar := func(text string) bool {
		for _, n := range h.router.AppendSemantics(nil) {
			if n.Desc.Label == text && n.Desc.Bounds.Min.Y < 40 {
				return true
			}
		}
		return false
	}
	if !inBar("brugo") || inBar(h.u.col.Name) {
		t.Errorf("top bar: app name %v, collection name %v", inBar("brugo"), inBar(h.u.col.Name))
	}
}
