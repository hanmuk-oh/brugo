package tui

import (
	"strings"
	"testing"
)

func TestRuntimeVarsViewer(t *testing.T) {
	m, root := setup(t)
	write(t, root, "set.yml", "info:\n  name: Set\n  type: http\n  seq: 3\n\nhttp:\n  method: GET\n  url: \"{{base}}/health\"\n\nruntime:\n  scripts:\n    - type: before-request\n      code: |-\n        bru.setVar(\"color\", \"red\");\n        bru.setVar(\"token\", \"abc123\");\n        bru.setVar(\"zed\", \"last\\u001b[2Jx\");\n")
	m.reloadAll()
	m.open("set.yml")
	press(m, "ctrl+r")
	wait(t, m)
	openCommand(t, m, "runtime variables")
	wantOnScreen(t, m, "color", "red", "token")
	if strings.Contains(shown(m), "abc123") {
		t.Fatalf("token shown:\n%s", shown(m))
	}
	if strings.Contains(m.render(), "\x1b[2J") {
		t.Fatal("escape passed through")
	}
	press(m, "down", "v")
	wantOnScreen(t, m, "abc123")
	fits(t, m)
	press(m, "delete")
	if strings.Contains(shown(m), "token") {
		t.Fatalf("not deleted:\n%s", shown(m))
	}
	press(m, "C", "y")
	wantOnScreen(t, m, "None yet")
	click(t, m, "varbtn:close", 1, 0)
	if m.screen != nil {
		t.Fatal("still open")
	}
}
