package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/desktop"
)

func TestRevealArguments(t *testing.T) {
	file := `\\wsl.localhost\Ubuntu\home\한글 a,b\x.bru`
	if got, want := desktop.WindowsRevealLine(file, false), `explorer.exe /select,"`+file+`"`; got != want {
		t.Errorf("file: %s", got)
	}
	if got, want := desktop.WindowsRevealLine(`C:\a,b`, true), `explorer.exe "C:\a,b"`; got != want {
		t.Errorf("folder: %s", got)
	}
	for _, c := range []struct {
		path  string
		isDir bool
		want  []string
	}{
		{`C:\x.bru`, false, []string{"/select,", `C:\x.bru`}},
		{`C:\a b,c\x.bru`, false, []string{"/select,", `C:\a b,c\x.bru`}},
		{`C:\한,글.bru`, false, []string{"/select,", `C:\한,글.bru `}},
		{`C:\a,b`, true, []string{`C:\a,b `}},
	} {
		if got := desktop.WSLRevealArgs(c.path, c.isDir); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q", c.path, got)
		}
	}
}

func TestRevealMenus(t *testing.T) {
	type shown struct {
		path  string
		isDir bool
	}
	var got []shown
	was := showPath
	showPath = func(path string, isDir bool) error {
		got = append(got, shown{path, isDir})
		return nil
	}
	defer func() { showPath = was }()

	h, p := newLiveRequest(t)
	u := h.u
	root, err := filepath.Abs(u.col.Root)
	if err != nil {
		t.Fatal(err)
	}
	u.newFolder("")
	h.answer("Sub")
	h.frame()
	choose := func() {
		t.Helper()
		if u.popup == nil {
			t.Fatal("no menu")
		}
		for _, it := range u.popup.items {
			if it.label == revealLabel() {
				u.popup = nil
				it.action()
				return
			}
		}
		t.Fatal("the menu has no " + revealLabel())
	}
	u.itemMenu("Ping.yml")
	choose()
	u.itemMenu("Sub")
	choose()
	u.itemMenu("") // the tree's empty area
	choose()
	u.tabMenu(p)
	choose()
	for _, r := range u.listed() {
		if r.root == u.col.Root {
			u.collectionMenu(r)
			choose()
		}
	}
	file := shown{filepath.Join(root, "Ping.yml"), false}
	want := []shown{file, {filepath.Join(root, "Sub"), true}, {root, true}, file, {root, true}}
	if !slices.Equal(got, want) {
		t.Fatalf("shown %v, want %v", got, want)
	}

	if err := os.Remove(file.path); err != nil {
		t.Fatal(err)
	}
	u.tabMenu(p)
	choose()
	if len(got) != len(want) || u.summary == "" {
		t.Fatalf("a missing file: %v %q", got, u.summary)
	}
}
