package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func tagged(name, tag string) string {
	return "info:\n  name: " + name + "\n  type: http\n  seq: 3\n  tags:\n    - " + tag + "\n\nhttp:\n  method: GET\n  url: \"{{base}}/t\"\n"
}

func TestTagsAreShownAndFilterTheTree(t *testing.T) {
	m, root := setup(t)
	write(t, root, "sub/a.yml", tagged("Alpha", "smoke"))
	write(t, root, "sub/b.yml", tagged("Beta", "nightly"))
	m.reload()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	wantOnScreen(t, m, "Alpha", "#smoke", "#nightly", "Health")

	tree := func() string { return m.tree(m.layout()) }
	click(t, m, "tag:1", 1, 0) // nightly, smoke: in order
	if s := tree(); strings.Contains(s, "Health") || strings.Contains(s, "Beta") || !strings.Contains(s, "Alpha") {
		t.Fatalf("filtered by smoke:\n%s", s)
	}
	press(m, "down")
	if m.sel != "sub/a.yml" {
		t.Errorf("selected %q", m.sel)
	}
	click(t, m, "tag:1", 1, 0)
	wantOnScreen(t, m, "Health", "Beta")

	press(m, "f") // the first tag, the next, then all again
	if s := tree(); !strings.Contains(s, "Beta") || strings.Contains(s, "Alpha") {
		t.Fatalf("f once:\n%s", s)
	}
	press(m, "f", "f")
	wantOnScreen(t, m, "Health", "Alpha", "Beta")
	fits80(t, m)
}

func TestPaletteFindsByTag(t *testing.T) {
	m, root := setup(t)
	write(t, root, "a.yml", tagged("Alpha", "smoke"))
	write(t, root, "b.yml", tagged("Beta", "smoke-slow"))
	m.reload()
	m.openPalette("#smoke")
	var found []string
	for _, c := range m.pal.shown {
		found = append(found, c.title)
	}
	if strings.Join(found, ",") != "Alpha" {
		t.Errorf("found %v", found)
	}
}
