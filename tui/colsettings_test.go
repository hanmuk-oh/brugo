package tui

import (
	"strconv"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

const folderFile = `info:
  name: api
  type: folder

request:
  headers:
    - name: x-old
      value: kept
      description: keep me
  scripts:
    - type: before-request
      code: var untouched = 1;

docs:
  content: folder docs
  type: text/markdown
`

func TestFolderSettings(t *testing.T) {
	m, root := setup(t)
	write(t, root, "api/folder.yml", folderFile)
	m.reloadAll()
	m.pick("api")
	press(m, "ctrl+p", ">folder settings", "enter")
	wantOnScreen(t, m, "x-old", "kept", "api")
	press(m, "ctrl+s")
	if read(t, root, "api/folder.yml") != folderFile {
		t.Fatal("saving without edits rewrote the file")
	}
	s := m.pane
	press(m, "down", "x-new", "enter", "added")
	if !s.dirty() {
		t.Fatal("not dirty")
	}
	press(m, "esc") // back to the tree; the edit is kept
	m.pick("health.yml")
	if m.pane != nil {
		t.Fatal("settings still shown")
	}
	press(m, "ctrl+q")
	wantOnScreen(t, m, "lose unsaved")
	press(m, "n")
	m.pick("api")
	if m.pane != s {
		t.Fatal("edit lost")
	}
	press(m, "ctrl+s")
	got := read(t, root, "api/folder.yml")
	for _, want := range []string{"x-old", "keep me", "x-new", "added", "untouched", "folder docs"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q lost: %q\n%s", want, m.status, got)
		}
	}
	if s.dirty() {
		t.Fatal("still unsaved")
	}
}

func TestCollectionSettings(t *testing.T) {
	m, root := setup(t)
	press(m, "ctrl+p", ">collection settings", "enter")
	s := m.pane
	s.setTab("Vars")
	press(m, "cvar", "enter", "hello")
	s.setTab("Docs")
	press(m, "the docs")
	s.setTab("Tests")
	press(m, "// coltest")
	s.setTab("Auth")
	click(t, m, "setmode", 1, 0)
	wantOnScreen(t, m, "bearer")
	pickItem(t, m, 2) // none, basic, bearer
	press(m, "tok")
	fits(t, m)
	press(m, "ctrl+s")
	got := read(t, root, "opencollection.yml")
	for _, want := range []string{"name: T", "cvar", "hello", "the docs", "coltest", "bearer", "tok"} {
		if !strings.Contains(got, want) {
			t.Fatalf("%q missing: %q\n%s", want, m.status, got)
		}
	}
	press(m, "esc")
	m.pick("health.yml")
	m.setFocus(focusURL)
	press(m, "?c={{cvar}}", "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "c=hello")
}

func TestSettingsKeepOtherProgramsChanges(t *testing.T) {
	m, root := setup(t)
	write(t, root, "api/folder.yml", folderFile)
	m.reloadAll()
	m.openSettings("api")
	s := m.pane
	s.setTab("Docs")
	press(m, "mine ")
	// Another program changes a part this screen did not edit, then one it did.
	write(t, root, "api/folder.yml", strings.Replace(folderFile, "value: kept", "value: theirs", 1))
	press(m, "ctrl+s")
	if got := read(t, root, "api/folder.yml"); !strings.Contains(got, "theirs") || !strings.Contains(got, "mine") {
		t.Fatalf("%q\n%s", m.status, got)
	}
	press(m, "more ")
	write(t, root, "api/folder.yml", strings.Replace(folderFile, "folder docs", "their docs", 1))
	press(m, "ctrl+s")
	wantOnScreen(t, m, "Overwrite")
}

func TestSettingsLines(t *testing.T) {
	old := []map[string]any{
		{"name": "n", "value": 3.0, "enabled": true, "dataType": "number"},
		{"name": "multi", "value": "a\nb", "enabled": false},
	}
	text := kvText(old)
	if text != "n: 3\n//multi: a⏎b" {
		t.Fatalf("%q", text)
	}
	got := kvRows(text+"\nz: 1", old)
	if len(got) != 3 || got[0].(map[string]any)["value"] != 3.0 || got[1].(map[string]any)["value"] != "a\nb" {
		t.Fatalf("%#v", got)
	}
}

func TestSettingsFromTreeMenu(t *testing.T) {
	m, _ := setup(t)
	m.menu("", 4, 3)
	wantOnScreen(t, m, "Collection settings", "Environments", "Runtime variables", "Cookies")
	fits(t, m)
}

func TestTreeShowsSettings(t *testing.T) {
	m, root := setup(t)
	write(t, root, "api/folder.yml", folderFile)
	write(t, root, "api/ping.yml", "info:\n  name: Ping\n  type: http\n\nhttp:\n  method: GET\n  url: x\n")
	m.reloadAll()
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	row := -1
	for i, n := range m.visible() {
		if n.Rel == "api" {
			row = i
		}
	}
	id := "row:" + strconv.Itoa(row)
	count := len(m.visible())
	click(t, m, id, 0, 0) // the arrow
	if m.pane != nil || len(m.visible()) == count {
		t.Fatalf("arrow: pane %v, %d rows", m.pane != nil, len(m.visible()))
	}
	click(t, m, id, 0, 0)
	click(t, m, id, 4, 0) // the name
	if m.pane == nil || m.pane.rel != "api" || len(m.visible()) != count {
		t.Fatal("no folder settings")
	}
	wantOnScreen(t, m, "Folder settings: api", "x-old", "kept", "Health") // the tree stays
	fits(t, m)
	click(t, m, "colname", 0, 0)
	wantOnScreen(t, m, "Collection settings: T", "Health")
	click(t, m, "settab:7", 0, 0)
	press(m, "typed")
	wantOnScreen(t, m, "typed", "T ●")
	click(t, m, "row:0", 4, 0)
	if m.pane != nil && m.pane.rel == "" {
		t.Fatal("still on the collection")
	}

	// The keyboard: up to the name, down to a folder, space folds, enter edits.
	m.setFocus(focusTree)
	for range count + 1 {
		press(m, "up")
	}
	if m.pane == nil || m.pane.rel != "" {
		t.Fatal("up does not reach the collection")
	}
	for range row + 1 {
		press(m, "down")
	}
	if m.pane == nil || m.pane.rel != "api" {
		t.Fatalf("sel %q", m.sel)
	}
	press(m, " ")
	if len(m.visible()) == count {
		t.Fatal("space did not fold")
	}
	press(m, "enter")
	if m.focus == focusTree {
		t.Fatal("enter did not move to the settings")
	}
	press(m, "esc")
	if m.focus != focusTree {
		t.Fatal("esc did not return")
	}
}
