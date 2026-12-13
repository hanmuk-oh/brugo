package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func looks(m *Model) { m.Update(filesMsg{m.col.Root, filesSignature(m.col.Root)}) }

const health = "info:\n  name: Health\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \"{{base}}/changed\"\n"

func TestChangesOnDiskShowUp(t *testing.T) {
	m, root := setup(t)
	looks(m)
	write(t, root, "health.yml", health)
	write(t, root, "added.yml", request("Added", "{{base}}/x", "200"))
	looks(m)
	wantOnScreen(t, m, "/changed", "Added")
}

func TestSaveAsksBeforeOverwritingAnOutsideChange(t *testing.T) {
	m, root := setup(t)
	m.setFocus(focusURL)
	press(m, "?mine")
	write(t, root, "health.yml", health)
	press(m, "ctrl+s")
	if m.modal == nil {
		t.Fatalf("saved without asking: %q", m.status)
	}
	if b := read(t, root, "health.yml"); !strings.Contains(b, "/changed") {
		t.Fatalf("overwritten: %q", b)
	}
	press(m, "y")
	if b := read(t, root, "health.yml"); !strings.Contains(b, "?mine") {
		t.Fatalf("not saved: %q %q", m.status, b)
	}
	press(m, "?again", "ctrl+s")
	if m.modal != nil {
		t.Fatal("asks again after its own save")
	}
}

func TestEditsSurviveTheirFileGoing(t *testing.T) {
	m, root := setup(t)
	m.setFocus(focusURL)
	press(m, "?mine")
	b, err := os.ReadFile(filepath.Join(root, "health.yml"))
	if err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(root, "health.yml"))
	press(m, "ctrl+l")
	if m.dirtyCount() != 1 {
		t.Fatalf("edits dropped: %q", m.status)
	}
	write(t, root, "health.yml", string(b))
	press(m, "ctrl+l")
	m.open("health.yml")
	if !strings.HasSuffix(m.url.Value(), "?mine") {
		t.Fatalf("url %q", m.url.Value())
	}
}

func TestDevtoolsEnterOnNothing(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF12})
	m.render()
	press(m, "enter", "tab", "enter")
}

func TestSearchOverUnsavedScreen(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	press(m, "f6", "X=1")
	m.openSearch() // asks to discard instead of crashing
}

func TestPasteStaysOutOfTheURLWhileInTheDrawer(t *testing.T) {
	m, _ := setup(t)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.setFocus(focusURL)
	before := m.url.Value()
	m.Update(tea.KeyPressMsg{Code: tea.KeyF12})
	m.Update(tea.PasteMsg{Content: "pasted"})
	if m.url.Value() != before {
		t.Fatalf("url %q", m.url.Value())
	}
}

func TestRenameToSameNameKeepsResponse(t *testing.T) {
	m, _ := setup(t)
	press(m, "ctrl+r")
	wait(t, m)
	m.create("newRequest", "", "Same")
	press(m, "ctrl+r")
	wait(t, m)
	m.rename("Same.yml", "Same")
	if m.results["Same.yml"] == nil {
		t.Fatal("response gone")
	}
}

func TestRenameToReservedName(t *testing.T) {
	m, _ := setup(t)
	m.rename("health.yml", "folder")
	if m.node("folder.yml") != nil || len(m.col.Nodes) < 2 || !strings.HasPrefix(m.sel, "folder") {
		t.Fatalf("sel %q %q", m.sel, m.status)
	}
}
