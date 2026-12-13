package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func footer(m *Model) string {
	lines := strings.Split(shown(m), "\n")
	return lines[len(lines)-1]
}

func TestFooterFollowsTheSelection(t *testing.T) {
	m, root := setup(t)
	write(t, root, "api/folder.yml", "info:\n  name: api\n  type: folder\n")
	write(t, root, "api/ping.yml", "info:\n  name: Ping\n  type: http\n\nhttp:\n  method: GET\n  url: \"{{base}}/p\"\n")
	m.reloadAll()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	want := func(parts ...string) {
		t.Helper()
		for _, p := range parts {
			if !strings.Contains(footer(m), p) {
				t.Fatalf("no %q in %q", p, footer(m))
			}
		}
	}
	press(m, "esc")
	m.pick("health.yml")
	want("s send", "r rename")
	m.setFocus(focusURL)
	want("^R send", "Alt+M method")
	m.setFocus(focusEditor)
	want("^O editor")
	m.setFocus(focusResp)
	want("/ find", "y copy")
	m.setFocus(focusTree)
	m.pick("api")
	want("s run folder", "N folder")
	press(m, "ctrl+r")
	if m.screen == nil {
		t.Fatal("^R on a folder didn't open the runner")
	}
	press(m, "esc")
	m.showSettings("")
	want("s run collection")
}
