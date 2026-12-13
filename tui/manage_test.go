package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// chord presses the keys press has no name for.
func chord(m *Model, alt rune) {
	if alt == 0 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyF8})
		return
	}
	m.Update(tea.KeyPressMsg{Code: alt, Mod: tea.ModAlt})
}

func small(m *Model) { m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}) }

func TestWebSocketMessagesAndSettings(t *testing.T) {
	m, root := wsSetup(t)
	small(m)
	l := m.openStream()
	fits(t, m)
	wantOnScreen(t, m, "Add M-a", "Rename M-r", "Delete M-d", "Settings M-s")

	chord(m, 'a')
	if got := m.savedMessages("chat.yml"); len(got) != 2 || l.msg != 1 {
		t.Fatalf("add: %v at %d: %s", got, l.msg, m.status)
	}
	chord(m, 'r')
	m.modalInput.SetValue("")
	press(m, "greet", "enter")
	if got := messageName(m.savedMessages("chat.yml"), 1); got != "greet" {
		t.Fatalf("rename: %q %s", got, m.status)
	}
	chord(m, 't')
	pickItem(t, m, 1)
	if got := m.msgType(l); got != "xml" {
		t.Fatalf("type %q: %s", got, m.status)
	}
	if text := read(t, root, "chat.yml"); !strings.Contains(text, "greet") || !strings.Contains(text, "xml") || !strings.Contains(text, "hello there") {
		t.Fatal(text)
	}
	click(t, m, "wsdelete", 1, 0)
	wantOnScreen(t, m, "Delete message \"greet\"?")
	press(m, "y")
	if got := m.savedMessages("chat.yml"); len(got) != 1 {
		t.Fatalf("delete: %v %s", got, m.status)
	}

	chord(m, 's')
	fits(t, m)
	press(m, "1500", "tab", "abc", "ctrl+s")
	wantOnScreen(t, m, "whole number")
	press(m, "ctrl+u", "250", "ctrl+s")
	if _, ok := m.screen.(*wsScreen); !ok {
		t.Fatalf("%T %s", m.screen, m.status)
	}
	if text := read(t, root, "chat.yml"); !strings.Contains(text, "1500") || !strings.Contains(text, "250") {
		t.Fatal(text)
	}
}

func TestCollectionConfigPages(t *testing.T) {
	m, root := setup(t)
	small(m)
	m.openConfig()
	s, ok := m.screen.(*configScreen)
	if !ok {
		t.Fatalf("%T %s", m.screen, m.status)
	}
	fits(t, m)
	press(m, "down", "http://base/")
	chord(m, 0)
	s.set("mode", "this proxy")
	press(m, "down", "down", "proxy.example", "down", "8080")
	fits(t, m)
	chord(m, 0)
	press(m, "ctrl+n", "api.example.com", "down", "down", "certs/a.crt")
	fits(t, m)
	chord(m, 0)
	press(m, "ctrl+n", "proto/x.proto", "ctrl+o", "protos")
	fits(t, m)
	press(m, "ctrl+s")
	if s.dirty() {
		t.Fatal(m.status)
	}
	text := read(t, root, "opencollection.yml")
	for _, want := range []string{"http://base/", "proxy.example", "8080", "api.example.com", "certs/a.crt", "proto/x.proto", "protos", "name: T"} {
		if !strings.Contains(text, want) {
			t.Fatalf("%q missing:\n%s", want, text)
		}
	}
	// Removing the certificate, and leaving with it unsaved asks.
	s.setTab(partCerts)
	press(m, "ctrl+d", "esc")
	wantOnScreen(t, m, "Discard the unsaved changes?")
	press(m, "n")
	press(m, "ctrl+s")
	if strings.Contains(read(t, root, "opencollection.yml"), "api.example.com") {
		t.Fatal("certificate still there")
	}
}

// listed opens the collections list with the cursor on root.
func listed(t *testing.T, m *Model, root string) *listScreen {
	t.Helper()
	m.openCollections()
	s := m.screen.(*listScreen)
	for i, r := range s.rows {
		if r.path == root {
			s.p.at = i
			return s
		}
	}
	t.Fatalf("%q not listed: %v", root, s.rows)
	return nil
}

func TestCollectionRenameCloneDelete(t *testing.T) {
	m, first := setup(t)
	small(m)
	other := otherCollection(t, "Other")
	m.cfg.Collections = append(m.cfg.Collections, other)

	listed(t, m, other)
	fits(t, m)
	press(m, "r")
	m.modalInput.SetValue("Renamed")
	press(m, "enter")
	pump(t, m, "the rename", func() bool { return collectionName(other) == "Renamed" && m.status != "" })

	listed(t, m, other)
	press(m, "c")
	wantOnScreen(t, m, "Clone collection", "Renamed copy")
	dst := filepath.Join(filepath.Dir(other), "Renamed copy")
	press(m, "ctrl+s")
	pump(t, m, "the clone", func() bool { return m.col.Root == dst })
	if collectionName(dst) != "Renamed copy" {
		t.Fatalf("name %q", collectionName(dst))
	}

	// The open one: another is opened first.
	listed(t, m, dst)
	press(m, "D")
	wantOnScreen(t, m, "Delete \"Renamed copy\"", "undone")
	fits(t, m)
	press(m, "n")
	if _, err := os.Stat(dst); err != nil {
		t.Fatal("deleted without yes")
	}
	press(m, "D", "y")
	if _, err := os.Stat(dst); !os.IsNotExist(err) || m.col.Root == dst {
		t.Fatalf("still there (%v), open %q: %s", err, m.col.Root, m.status)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal(err)
	}
}

func TestGitCloneFromCollections(t *testing.T) {
	isolateGit(t)
	m, _ := setup(t)
	small(m)
	src := otherCollection(t, "Remote")
	gitIn(t, src, "init", "-q", "-b", "main")
	identify(t, src)
	gitIn(t, src, "add", "-A")
	gitIn(t, src, "commit", "-q", "-m", "one")

	m.openCollections()
	press(m, "g")
	fits(t, m)
	into := t.TempDir()
	f := m.screen.(*colForm)
	f.fields[0].in.SetValue(src)
	f.fields[1].in.SetValue(into)
	f.fields[2].in.SetValue("copy")
	press(m, "ctrl+s")
	want := filepath.Join(into, "copy")
	pump(t, m, "the clone", func() bool { return m.col.Root == want })
}

func TestGitNamesFieldsAndPullRequest(t *testing.T) {
	m, root := gitRepoSetup(t)
	small(m)
	old := read(t, root, "health.yml")
	write(t, root, "health.yml", strings.Replace(old, "method: GET", "method: POST", 1))
	s := openedGit(t, m, gitChanges)
	wantOnScreen(t, m, "Health", "health.yml", "changed", "Method", "REQUEST")
	fits(t, m)
	keys(t, m, "t")
	wantOnScreen(t, m, "-   method: GET")
	keys(t, m, "t")
	wantOnScreen(t, m, "Method")

	gitIn(t, root, "commit", "-q", "-am", "post")
	gitIn(t, root, "remote", "add", "origin", "https://github.com/acme/api.git")
	gitIn(t, root, "update-ref", "refs/remotes/origin/main", "main")
	gitIn(t, root, "update-ref", "refs/remotes/origin/work", "work")
	gitIn(t, root, "branch", "-q", "--set-upstream-to=origin/work")
	opened := ""
	was := gitBrowse
	gitBrowse = func(link string) error { opened = link; return nil }
	defer func() { gitBrowse = was }()
	keys(t, m, "r", "w")
	want := "https://github.com/acme/api/compare/main...work?expand=1"
	if opened != want {
		t.Fatalf("opened %q: %s %s", opened, s.err, s.info)
	}
	wantOnScreen(t, m, "Copy link y", "Open in browser B")
	fits(t, m)
	if cmd := m.key(tea.KeyPressMsg{Code: 'y', Text: "y"}); cmd == nil {
		t.Fatal("no clipboard command")
	}
}

func TestOpenBodyAndReveal(t *testing.T) {
	m, root := setup(t)
	var opened, shownAt []string
	wasOpen, wasShow := openFile, showPath
	openFile = func(p string) error { opened = append(opened, p); return nil }
	showPath = func(p string, dir bool) error { shownAt = append(shownAt, p); return nil }
	defer func() { openFile, showPath = wasOpen, wasShow }()

	press(m, "ctrl+r")
	wait(t, m)
	m.openBody("health.yml", m.results["health.yml"])
	if len(opened) != 1 || filepath.Base(opened[0]) != "Health.json" {
		t.Fatalf("opened %v: %s", opened, m.status)
	}
	defer os.RemoveAll(filepath.Dir(opened[0]))
	if b, _ := os.ReadFile(opened[0]); !strings.Contains(string(b), "status") {
		t.Fatalf("%q", b)
	}
	m.revealItem("health.yml")
	m.revealItem("")
	if len(shownAt) != 2 || shownAt[0] != filepath.Join(root, "health.yml") || shownAt[1] != root {
		t.Fatalf("shown %v", shownAt)
	}
}

func TestUsageInStatusLine(t *testing.T) {
	m, _ := setup(t)
	small(m)
	var u usageMeter
	now := time.Now()
	if got := u.sample(40<<20, time.Second, now); got != "40 MB" {
		t.Fatalf("%q", got)
	}
	if got := u.sample(41<<20, time.Second+100*time.Millisecond, now.Add(5*time.Second)); got != "41 MB · CPU 2%" {
		t.Fatalf("%q", got)
	}
	if usageText(0, 0, 0) != "" {
		t.Fatal("unmeasured systems show nothing")
	}
	m.usage = "41 MB · CPU 2%"
	wantOnScreen(t, m, "41 MB", "^P palette")
	fits(t, m)
}
