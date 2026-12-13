package ui

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func tree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"beta", "Alpha", ".git", "$Recycle.Bin", "api"} {
		if err := os.Mkdir(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"notes.txt", filepath.Join("api", "opencollection.yml")} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func names(p *picker) (out []string) {
	for _, e := range p.entries {
		out = append(out, e.name)
	}
	return
}

func TestPickerListsFoldersAndFlagsCollections(t *testing.T) {
	p := newPicker(pickOpen, tree(t), nil)
	got := names(p)
	if len(got) != 3 || got[0] != "Alpha" || got[1] != "api" || got[2] != "beta" {
		t.Fatalf("entries = %v", got)
	}
	if !p.entries[1].collection || p.entries[0].collection {
		t.Fatalf("collection flags wrong: %+v", p.entries)
	}
}

func TestPickerAccept(t *testing.T) {
	root := tree(t)
	p := newPicker(pickOpen, root, nil)
	p.accept() // nothing selected, not a collection
	if p.result != "" || p.err == "" {
		t.Fatalf("result=%q err=%q", p.result, p.err)
	}
	p.selected = 2
	p.accept() // plain folder: go into it
	if p.result != "" || p.dir != filepath.Join(root, "beta") {
		t.Fatalf("dir=%q result=%q", p.dir, p.result)
	}
	p.up()
	p.selected = 1
	p.accept()
	if p.result != filepath.Join(root, "api") {
		t.Fatalf("result = %q", p.result)
	}
}

func TestPickerUnreadableFolderKeepsPlace(t *testing.T) {
	root := tree(t)
	p := newPicker(pickOpen, root, nil)
	p.cd(filepath.Join(root, "missing"))
	if p.dir != root || p.err == "" || len(p.entries) != 3 {
		t.Fatalf("dir=%q err=%q", p.dir, p.err)
	}
}

func TestPickerNewCollection(t *testing.T) {
	root := tree(t)
	var parent, name string
	p := newPicker(pickNew, root, func(a, b string) (string, error) {
		parent, name = a, b
		if b == "boom" {
			return "", errors.New("disk full")
		}
		return filepath.Join(a, b), nil
	})
	p.nameEd.SetText("   ")
	p.accept()
	if p.err == "" || p.creating {
		t.Fatal("blank name must be rejected")
	}
	p.nameEd.SetText("boom")
	p.accept()
	p.wait()
	if p.err != "disk full" || p.result != "" || p.creating {
		t.Fatalf("err=%q result=%q", p.err, p.result)
	}
	p.nameEd.SetText(" My API ")
	p.accept()
	p.wait()
	if parent != root || name != "My API" || p.result != filepath.Join(root, "My API") {
		t.Fatalf("parent=%q name=%q result=%q", parent, name, p.result)
	}
}
