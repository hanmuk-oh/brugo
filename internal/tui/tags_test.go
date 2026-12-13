package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func tagged(name, tag string) string {
	return "info:\n  name: " + name + "\n  type: http\n  seq: 3\n  tags:\n    - " + tag + "\n\nhttp:\n  method: GET\n  url: \"{{base}}/t\"\n"
}

func TestFilterPanel(t *testing.T) {
	m, root := setup(t)
	write(t, root, "sub/a.yml", tagged("Alpha", "smoke"))
	write(t, root, "sub/b.yml", tagged("Beta", "nightly"))
	m.reload()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	wantOnScreen(t, m, "Filter", "#smoke", "#nightly", "Health")
	tree := func() string { return ansi.Strip(m.tree(m.layout())) }

	click(t, m, "filter", 1, 0)
	if m.filtering == nil {
		t.Fatal("the button opens nothing")
	}
	wantOnScreen(t, m, "METHOD", "TAGS", "[ ] GET", "[ ] smoke")
	press(m, "smo", " ") // typing finds the tag, space ticks it
	wantOnScreen(t, m, "[x] smoke")
	if s := tree(); strings.Contains(s, "Health") || strings.Contains(s, "Beta") || !strings.Contains(s, "Alpha") {
		t.Fatalf("filtered by smoke:\n%s", s)
	}
	press(m, "esc")
	if m.filtering != nil || !strings.Contains(tree(), "#smoke ✕") || !strings.Contains(tree(), "Filter 1") {
		t.Fatalf("closed:\n%s", tree())
	}
	press(m, "down")
	if m.sel != "sub/a.yml" {
		t.Errorf("selected %q", m.sel)
	}
	fits80(t, m)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	click(t, m, "unfilter", 1, 0)
	wantOnScreen(t, m, "Health", "Beta")

	press(m, "f", "enter") // the first option is a method
	if got := strings.Join(m.filter.Picked(), " "); got != "GET" {
		t.Fatalf("picked %q", got)
	}
	click(t, m, "flt:1", 1, 0) // nightly, the first tag
	if s := tree(); !strings.Contains(s, "Beta") || strings.Contains(s, "Alpha") {
		t.Fatalf("GET and nightly:\n%s", s)
	}
	press(m, "ctrl+x", "esc")
	wantOnScreen(t, m, "Health", "Alpha", "Beta")
}

func TestFilterPanelScrollsManyTags(t *testing.T) {
	m, root := setup(t)
	for i := range 30 {
		write(t, root, fmt.Sprintf("t%02d.yml", i), tagged(fmt.Sprintf("R%02d", i), fmt.Sprintf("tag%02d", i)))
	}
	m.reload()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	press(m, "f", "end")
	wantOnScreen(t, m, "[ ] tag29")
	fits80(t, m)
	press(m, " ")
	if got := strings.Join(m.filter.Picked(), " "); got != "#tag29" {
		t.Errorf("picked %q", got)
	}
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
