package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func residentEngine(t *testing.T) *Engine {
	t.Helper()
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	e := NewEngine(BruBin())
	t.Cleanup(e.Close)
	if _, err := e.Call("ping", nil); err != nil {
		t.Fatalf("resident engine: %v (%s)", err, e.Status())
	}
	return e
}

func mustCall(t *testing.T, e *Engine, op string, args map[string]any) map[string]any {
	t.Helper()
	out, err := e.Call(op, args)
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	return out
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFileOperations(t *testing.T) {
	e := residentEngine(t)
	parent := t.TempDir()

	root := mustCall(t, e, "newCollection", map[string]any{"parent": parent, "name": "My API"})["root"].(string)
	if root != filepath.Join(parent, "My API") {
		t.Fatalf("root = %q", root)
	}
	if !strings.Contains(readFile(t, filepath.Join(root, "opencollection.yml")), "name: My API") {
		t.Fatal("opencollection.yml lacks the name")
	}
	e.Open(root, "")

	folder := mustCall(t, e, "newFolder", map[string]any{"dir": "", "name": "Users"})["path"].(string)
	if folder != "Users" {
		t.Fatalf("folder = %q", folder)
	}
	req := mustCall(t, e, "newRequest", map[string]any{"dir": folder, "name": "Get user", "method": "GET"})["path"].(string)
	if req != "Users/Get user.yml" {
		t.Fatalf("request = %q", req)
	}
	second := mustCall(t, e, "newRequest", map[string]any{"dir": folder, "name": "Get user", "method": "POST"})["path"].(string)
	if second != "Users/Get user 2.yml" {
		t.Fatalf("duplicate name should get a suffix, got %q", second)
	}

	// Edit and save a request through the Bruno serialiser.
	item := mustCall(t, e, "readItem", map[string]any{"path": req})["item"].(map[string]any)
	r := item["request"].(map[string]any)
	r["url"] = "https://example.com/users/:id?verbose=true"
	r["headers"] = []any{map[string]any{"name": "X-Trace", "value": "1", "enabled": true}}
	r["script"] = map[string]any{"req": "req.setHeader('a','b');", "res": nil}
	r["docs"] = "# Get user"
	mustCall(t, e, "writeItem", map[string]any{"path": req, "item": item})
	text := readFile(t, filepath.Join(root, req))
	for _, want := range []string{"url: https://example.com/users/:id?verbose=true", "name: X-Trace", "before-request", "# Get user", "seq: 1"} {
		if !strings.Contains(text, want) {
			t.Errorf("saved file lacks %q:\n%s", want, text)
		}
	}

	// Folder and collection settings.
	f := mustCall(t, e, "readFolder", map[string]any{"path": folder})["folder"].(map[string]any)
	f["docs"] = "folder docs"
	mustCall(t, e, "writeFolder", map[string]any{"path": folder, "folder": f})
	if !strings.Contains(readFile(t, filepath.Join(root, folder, "folder.yml")), "folder docs") {
		t.Error("folder docs not saved")
	}
	c := mustCall(t, e, "readCollection", nil)
	croot := c["root"].(map[string]any)
	creq, _ := croot["request"].(map[string]any)
	if creq == nil { // a fresh collection has no request section yet
		creq = map[string]any{}
		croot["request"] = creq
	}
	creq["headers"] = []any{map[string]any{"name": "X-Coll", "value": "c", "enabled": true}}
	mustCall(t, e, "writeCollection", map[string]any{"root": croot, "config": c["config"]})
	ctext := readFile(t, filepath.Join(root, "opencollection.yml"))
	if !strings.Contains(ctext, "X-Coll") || !strings.Contains(ctext, "name: My API") {
		t.Errorf("collection not saved properly:\n%s", ctext)
	}

	// Rename moves the file and updates the name inside it.
	renamed := mustCall(t, e, "rename", map[string]any{"path": req, "name": "Fetch user"})["path"].(string)
	if renamed != "Users/Fetch user.yml" || !strings.Contains(readFile(t, filepath.Join(root, renamed)), "name: Fetch user") {
		t.Fatalf("rename -> %q", renamed)
	}
	if _, err := os.Stat(filepath.Join(root, req)); !os.IsNotExist(err) {
		t.Error("old file still exists after rename")
	}
	renamedDir := mustCall(t, e, "rename", map[string]any{"path": folder, "name": "People"})["path"].(string)
	if renamedDir != "People" || !strings.Contains(readFile(t, filepath.Join(root, "People", "folder.yml")), "name: People") {
		t.Fatalf("folder rename -> %q", renamedDir)
	}

	mustCall(t, e, "delete", map[string]any{"path": "People/Get user 2.yml"})
	if _, err := os.Stat(filepath.Join(root, "People", "Get user 2.yml")); !os.IsNotExist(err) {
		t.Error("delete did not remove the file")
	}
	if _, err := e.Call("delete", map[string]any{"path": "../outside"}); err == nil {
		t.Error("paths outside the collection must be rejected")
	}
	if _, err := e.Call("delete", map[string]any{"path": ""}); err == nil {
		t.Error("deleting the root must be rejected")
	}
}

func TestRunDraftUsesUnsavedRequest(t *testing.T) {
	e := residentEngine(t)
	srv := testServer()
	defer srv.Close()
	root := writeCollection(t, srv.URL)
	e.Open(root, "local")

	// On disk me.yml has no token -> 401. The draft points at /login instead -> 200.
	item := mustCall(t, e, "readItem", map[string]any{"path": "me.yml"})["item"].(map[string]any)
	req := item["request"].(map[string]any)
	req["url"] = "{{baseUrl}}/login"
	req["method"] = "POST"

	ch := make(chan Done, 1)
	e.RunDraft("me.yml", false, item, func(string, *Result) {}, func(d Done) { ch <- d })
	d := <-ch
	r := d.Results["me.yml"]
	if r == nil || r.Status != 200 || r.Method != "POST" {
		t.Fatalf("draft run: %+v (%s)\n%s", r, d.Summary, d.Log)
	}
	if strings.Contains(readFile(t, filepath.Join(root, "me.yml")), "/login") {
		t.Error("running a draft must not save it")
	}
}
