package tui

import (
	"strings"
	"testing"
)

func TestCollectionKeepsItsTabsAndEdits(t *testing.T) {
	m, first := setup(t)
	other := otherCollection(t, "Other")
	click(t, m, "row:1", 6, 0)
	click(t, m, "row:0", 6, 0)
	m.send(nil)
	wait(t, m)
	m.setFocus(focusURL)
	press(m, "x")
	m.setFocus(focusTree)

	m.switchTo(other)
	if m.modal != nil || m.col.Root != other || m.cur != "ping.yml" {
		t.Fatalf("root %q cur %q: %s\n%s", m.col.Root, m.cur, m.status, shown(m))
	}
	wantPages(t, m, "ping.yml")
	if m.dirtyCount() != 1 {
		t.Fatalf("the other collection's edits don't count: %d", m.dirtyCount())
	}
	m.quit()
	wantOnScreen(t, m, "Quit and lose unsaved changes in 1 file(s)")
	press(m, "n")

	m.switchTo(first)
	wantPages(t, m, "evil.yml", "health.yml")
	if m.cur != "health.yml" || !m.doc().dirty() || m.results["health.yml"] == nil {
		t.Fatalf("cur %q: %s", m.cur, m.status)
	}
	if !strings.Contains(m.doc().f.URL, "x") {
		t.Fatal(m.doc().f.URL)
	}
	wantOnScreen(t, m, "200 OK")
}
