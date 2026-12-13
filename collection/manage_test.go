package collection

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func mkFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCheckDeleteRefuses(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "users", "me")
	mkFiles(t, base, map[string]string{
		"users/me/opencollection.yml": "info:\n  name: Home\n",
		"users/opencollection.yml":    "info:\n  name: Above home\n",
		"plain/readme.md":             "x",
		"ws/opencollection.yml":       "x",
		"ws/workspace.yml":            "x",
		"users/me/api/bruno.json":     `{"name":"API"}`,
	})
	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(home, "api"), link); err != nil {
		t.Log("no symlinks:", err)
		link = ""
	}
	for _, bad := range []string{"", "relative", string(filepath.Separator), home, filepath.Join(base, "users"), base,
		filepath.Join(base, "plain"), filepath.Join(base, "ws"), filepath.Join(base, "missing"), link} {
		if err := CheckDelete(bad, home); err == nil {
			t.Errorf("CheckDelete(%q) allowed", bad)
		}
	}
	if err := CheckDelete(filepath.Join(home, "api"), home); err != nil {
		t.Errorf("a collection in the home directory: %v", err)
	}
}

func TestUsersFolders(t *testing.T) {
	for dir, want := range map[string]bool{"/home": true, "/mnt/c/Users": true, "/Users": true, "/home/k": false, "/srv/home": false} {
		if isUsersFolder(filepath.FromSlash(dir)) != want {
			t.Errorf("%s: want %v", dir, want)
		}
	}
}

func TestCopyCollection(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "a")
	mkFiles(t, src, map[string]string{"bruno.json": `{"name":"A"}`, "sub/r.bru": "x", ".git/HEAD": "x", ".env": "K=1"})
	if err := Copy(src, filepath.Join(src, "inner")); err == nil {
		t.Fatal("copied into itself")
	}
	dst := filepath.Join(base, "b")
	if err := Copy(src, dst); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(dst, "sub", "r.bru")) || !exists(filepath.Join(dst, ".env")) || exists(filepath.Join(dst, ".git")) {
		t.Fatal("wrong copy")
	}
	if err := Copy(src, dst); err == nil {
		t.Fatal("overwrote an existing folder")
	}
	if got := FindCollections(base, 2); len(got) != 2 {
		t.Fatalf("found %v", got)
	}
}

const brunoWorkspace = `opencollection: 1.0.0
info:
  name: "My Workspace"
  type: workspace

collections:
  - name: "Keep"
    path: "keep"
  - name: "Remote"
    path: "/elsewhere/remote"
    remote: git@example.com:x.git

specs:

docs: ''
`

func TestWorkspaceMembers(t *testing.T) {
	ws := t.TempDir()
	mkFiles(t, ws, map[string]string{"workspace.yml": brunoWorkspace})
	read := func() string {
		b, err := os.ReadFile(filepath.Join(ws, "workspace.yml"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if WorkspaceName(ws) != "My Workspace" {
		t.Error(WorkspaceName(ws))
	}
	members, err := Members(ws)
	if err != nil || len(members) != 2 || members[0].Dir != filepath.Join(ws, "keep") || members[1].Name != "Remote" {
		t.Fatalf("%v %+v", err, members)
	}

	other := filepath.Join(t.TempDir(), "other")
	for range 2 { // adding twice lists it once
		if err := AddMember(ws, other, `Other "one"`); err != nil {
			t.Fatal(err)
		}
	}
	if members, _ = Members(ws); len(members) != 3 || members[2].Name != `Other "one"` || members[2].Dir != other {
		t.Fatalf("%+v\n%s", members, read())
	}
	if err := RenameMember(ws, other, "Renamed"); err != nil {
		t.Fatal(err)
	}
	if members, _ = Members(ws); members[2].Name != "Renamed" || members[0].Name != "Keep" {
		t.Fatalf("%+v", members)
	}
	if err := RemoveMember(ws, other); err != nil {
		t.Fatal(err)
	}
	if got := read(); got != brunoWorkspace {
		t.Fatalf("add + remove changed the file:\n%s", got)
	}
}

func TestCreateWorkspace(t *testing.T) {
	ws, err := CreateWorkspace(t.TempDir(), "Team: A")
	if err != nil {
		t.Fatal(err)
	}
	if WorkspaceName(ws) != "Team: A" || !IsWorkspace(ws) {
		t.Fatal(WorkspaceName(ws))
	}
	inside := filepath.Join(ws, "collections", "api")
	if err := AddMember(ws, inside, "API"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(ws, "workspace.yml"))
	if !strings.Contains(string(b), `path: "collections/api"`) {
		t.Fatalf("inside the workspace should be relative:\n%s", b)
	}
	if err := RemoveMember(ws, inside); err != nil {
		t.Fatal(err)
	}
	if m, err := Members(ws); err != nil || len(m) != 0 {
		t.Fatal(m, err)
	}
	for _, empty := range []string{"info:\n  name: x\n", "collections: []\nspecs: []\n"} {
		os.WriteFile(filepath.Join(ws, "workspace.yml"), []byte(empty), 0o644)
		if err := AddMember(ws, inside, "API"); err != nil {
			t.Fatal(err)
		}
		if m, err := Members(ws); err != nil || len(m) != 1 || m[0].Dir != inside {
			t.Fatal(empty, m, err)
		}
	}
}

func TestResolveWindowsMemberPaths(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("WSL only")
	}
	for in, want := range map[string]string{
		"//wsl.localhost/Ubuntu/home/k/api": "/home/k/api",
		`C:\Users\k\api`:                    "/mnt/c/Users/k/api",
		"api":                               "/w/api",
	} {
		if got := resolveMember("/w", in); got != want {
			t.Errorf("%s → %s, want %s", in, got, want)
		}
	}
}
