package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/config"
)

func wantPages(t *testing.T, m *Model, want ...string) {
	t.Helper()
	if got := m.shownPages(); !slices.Equal(got, want) {
		t.Fatalf("tabs %v, want %v (cur %q)", got, want, m.cur)
	}
}

func fitsIn(t *testing.T, m *Model, w, h int) {
	t.Helper()
	lines := strings.Split(shown(m), "\n")
	if len(lines) != h {
		t.Fatalf("%d lines, want %d:\n%s", len(lines), h, shown(m))
	}
	for _, l := range lines {
		if lipgloss.Width(l) > w {
			t.Fatalf("line wider than %d:\n%s", w, shown(m))
		}
	}
}

func TestTabsOpenSwitchAndClose(t *testing.T) {
	m, _ := setup(t)
	wantPages(t, m, "health.yml")
	click(t, m, "row:1", 6, 0)
	wantPages(t, m, "evil.yml")
	click(t, m, "row:0", 6, 0)
	wantPages(t, m, "evil.yml", "health.yml")
	click(t, m, "page:0", 1, 0)
	if m.cur != "evil.yml" || m.sel != "evil.yml" {
		t.Fatalf("cur %q", m.cur)
	}
	key(m, 'n', tea.ModAlt)
	if m.cur != "health.yml" {
		t.Fatalf("cur %q", m.cur)
	}
	key(m, 'p', tea.ModAlt)
	if m.cur != "evil.yml" {
		t.Fatalf("cur %q", m.cur)
	}
	key(m, 'w', tea.ModAlt)
	wantPages(t, m, "health.yml")
	click(t, m, "pageclose:0", 0, 0)
	wantPages(t, m)
	if m.cur != "" {
		t.Fatalf("cur %q", m.cur)
	}
	wantOnScreen(t, m, "Select a request")
}

func TestBrowsingTheTreeDoesNotPileUpTabs(t *testing.T) {
	m, _ := setup(t)
	press(m, "down")
	wantPages(t, m, "evil.yml")
	press(m, "up")
	wantPages(t, m, "health.yml")
	m.setFocus(focusURL)
	press(m, "x")
	m.setFocus(focusTree)
	press(m, "down")
	wantPages(t, m, "health.yml", "evil.yml")
}

func TestClosingAnUnsavedTabAsks(t *testing.T) {
	m, _ := setup(t)
	m.setFocus(focusURL)
	press(m, "x")
	wantOnScreen(t, m, "●")
	key(m, 'w', tea.ModAlt)
	wantOnScreen(t, m, "without saving?")
	press(m, "n")
	wantPages(t, m, "health.yml")
	key(m, 'w', tea.ModAlt)
	press(m, "y")
	wantPages(t, m)
	if m.dirtyCount() != 0 {
		t.Fatal("edit kept")
	}
}

func TestTabsOverflowAt80Columns(t *testing.T) {
	m, root := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	var names []string
	for i := range 9 {
		name := "a-rather-long-request-" + strconv.Itoa(i)
		write(t, root, name+".yml", "info:\n  name: "+name+"\n  type: http\n  seq: "+strconv.Itoa(i+3)+"\n\nhttp:\n  method: GET\n  url: http://localhost\n")
		names = append(names, name+".yml")
	}
	m.reloadAll()
	m.pin("health.yml")
	for _, n := range names {
		m.open(n)
		m.pin(n)
		fitsIn(t, m, 80, 24)
	}
	// The current tab is always in sight, and what isn't is counted.
	wantOnScreen(t, m, "‹", "a-rather-long")
	x, y := zoneXY(t, m, "page:9")
	if x >= 80 || y != 1 {
		t.Fatalf("current tab at %d,%d", x, y)
	}
	click(t, m, "pageprev", 0, 0)
	if m.cur != names[7] {
		t.Fatalf("cur %q", m.cur)
	}
	click(t, m, "pagelist", 0, 0)
	if m.drop == nil || len(m.drop.items) != 10 {
		t.Fatalf("no list of tabs: %+v", m.drop)
	}
}

func restart(t *testing.T, root, dir string) *Model {
	t.Helper()
	m, _ := setup(t)
	n, err := New(m.eng, config.Load(dir), root)
	if err != nil {
		t.Fatal(err)
	}
	n.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	return n
}

func TestTabsAreRestoredAndSharedWithTheDesktopApp(t *testing.T) {
	_, root := setup(t)
	dir := t.TempDir()
	// What the desktop app leaves: two tabs, one with unsaved edits, and a settings tab.
	session := map[string]any{root: map[string]any{"selected": "evil.yml", "tabs": []any{
		map[string]any{"key": "health.yml"},
		map[string]any{"key": "evil.yml", "draft": map[string]any{"name": "Evil", "type": "http-request", "seq": 2,
			"request": map[string]any{"method": "GET", "url": "{{base}}/draft"}}, "hash": "abc"},
		map[string]any{"key": "\x00collection"},
		map[string]any{"key": "gone.yml"},
	}}}
	b, _ := json.Marshal(session)
	write(t, dir, "session.json", string(b))
	m := restart(t, root, dir)
	wantPages(t, m, "health.yml", "evil.yml")
	if m.cur != "evil.yml" || !m.doc().dirty() || m.doc().f.URL != "{{base}}/draft" {
		t.Fatalf("cur %q %+v (%s)", m.cur, m.doc(), m.status)
	}
	click(t, m, "page:0", 1, 0)
	got := func() string {
		b, err := os.ReadFile(filepath.Join(dir, "session.json"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, want := range []string{`"selected":"health.yml"`, `{{base}}/draft`, `"hash":"abc"`, `\u0000collection`} {
		if !strings.Contains(got(), want) {
			t.Fatalf("%s missing from %s", want, got())
		}
	}
	// Saving writes the draft to the file, so it no longer waits in the session.
	click(t, m, "page:1", 1, 0)
	key(m, 's', tea.ModCtrl)
	if strings.Contains(got(), "draft") {
		t.Fatalf("draft left (%s): %s", m.status, got())
	}
	key(m, 'w', tea.ModAlt)
	n := restart(t, root, dir)
	wantPages(t, n, "health.yml")
}

func TestTabsFollowRenameAndDelete(t *testing.T) {
	m, _ := setup(t)
	click(t, m, "row:1", 6, 0)
	click(t, m, "row:0", 6, 0)
	wantPages(t, m, "evil.yml", "health.yml")
	m.rename("evil.yml", "Nice")
	if len(m.shownPages()) != 2 || m.shownPages()[0] == "evil.yml" || m.node(m.shownPages()[0]) == nil {
		t.Fatalf("tabs %v", m.shownPages())
	}
	m.remove(m.shownPages()[0])
	wantPages(t, m, "health.yml")
}
