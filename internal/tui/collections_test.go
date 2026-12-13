package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

func otherCollection(t *testing.T, name string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), name)
	write(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: "+name+"\n")
	write(t, root, "ping.yml", "info:\n  name: Ping\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \"http://localhost/ping\"\n")
	return root
}

func TestSwitchCollectionAndBack(t *testing.T) {
	m, first := setup(t)
	other := otherCollection(t, "Other")
	m.switchTo(other)
	if m.col.Root != other || m.cur != "ping.yml" || m.dirtyCount() != 0 || m.cfg.Last != other {
		t.Fatalf("root %q cur %q: %s", m.col.Root, m.cur, m.status)
	}
	// Both are in the recent list, and the list switches back.
	m.openCollections()
	wantOnScreen(t, m, "T", "Other")
	press(m, "up", "enter")
	if m.col.Root != first || m.screen != nil {
		t.Fatalf("root %q: %s", m.col.Root, m.status)
	}
}

func TestBrowseAndOpenByMouse(t *testing.T) {
	m, _ := setup(t)
	other := otherCollection(t, "Browsed")
	click(t, m, "colswitch", 0, 0)
	click(t, m, "colopen", 1, 0)
	b, ok := m.screen.(*dirBrowser)
	if !ok {
		t.Fatalf("%T", m.screen)
	}
	b.enter(filepath.Dir(other))
	wantOnScreen(t, m, "● Browsed")
	click(t, m, "dirrow1", 1, 0)
	if m.col.Root != other {
		t.Fatalf("root %q: %s", m.col.Root, m.status)
	}
}

func TestNewCollectionAndWorkspace(t *testing.T) {
	old := defaultWorkspaces
	defaultWorkspaces = func() []string { return nil }
	t.Cleanup(func() { defaultWorkspaces = old })
	m, _ := setup(t)
	parent := t.TempDir()

	m.newCollection()
	press(m, "My API", "tab")
	f := m.screen.(*colForm)
	f.fields[1].in.SetValue(parent)
	press(m, "enter")
	if m.col.Name != "My API" || filepath.Dir(m.col.Root) != parent {
		t.Fatalf("root %q: %s\n%s", m.col.Root, m.status, shown(m))
	}
	made := m.col.Root

	m.newWorkspace()
	press(m, "Team", "tab")
	m.screen.(*colForm).fields[1].in.SetValue(parent)
	press(m, "enter")
	ws := m.activeWorkspace()
	if ws == "" || m.workspace != ws {
		t.Fatalf("workspace %q %q: %s\n%s", ws, m.workspace, m.status, shown(m))
	}
	wantOnScreen(t, m, "Collections · Team")
	other := otherCollection(t, "Member")
	m.switchTo(other)
	members, err := collection.Members(ws)
	if err != nil || len(members) != 1 || members[0].Dir != other {
		t.Fatalf("%v %+v", err, members)
	}
	m.openCollections()
	wantOnScreen(t, m, "Member")
	if strings.Contains(shown(m), made) {
		t.Fatal("not a member, yet listed")
	}
	m.openWorkspaces()
	wantOnScreen(t, m, "My Collections", "Team")
	press(m, "up", "enter")
	if m.activeWorkspace() != "" {
		t.Fatal("still in the workspace")
	}
	wantOnScreen(t, m, "My API")
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	for _, open := range []func(){m.openCollections, m.openWorkspaces, m.newCollection, m.openBrowser, m.openPrefs, m.importCollection, m.exportCollection} {
		m.screen = nil
		open()
		if n := len(strings.Split(m.render(), "\n")); n > 24 {
			t.Fatalf("%d lines:\n%s", n, shown(m))
		}
	}
}

func TestImportAndExport(t *testing.T) {
	m, _ := setup(t)
	dir := t.TempDir()
	m.exportCollection()
	f := m.screen.(*colForm)
	f.fields[0].in.SetValue(dir)
	press(m, "ctrl+s")
	pump(t, m, "the export", func() bool { return !f.busy })
	out := filepath.Join(dir, "T.json")
	if b, err := os.ReadFile(out); err != nil || !strings.Contains(string(b), "Health") {
		t.Fatalf("%v %s %s", err, f.err, m.status)
	}

	m.screen = nil
	m.importCollection()
	f = m.screen.(*colForm)
	f.fields[0].in.SetValue(out)
	f.fields[1].in.SetValue(dir)
	f.fields[2].in.SetValue("Back again")
	press(m, "ctrl+s")
	pump(t, m, "the import", func() bool { return !f.busy })
	if m.col.Name != "Back again" || m.node(m.cur) == nil {
		t.Fatalf("%q %q %s", m.col.Name, f.err, m.status)
	}
}
