package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func seqOf(t *testing.T, root, rel string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		p = filepath.Join(p, "folder.yml")
	}
	for _, l := range strings.Split(readFile(t, p), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "seq: "); ok {
			return v
		}
	}
	return ""
}

func TestCloneMoveAndReorder(t *testing.T) {
	e := residentEngine(t)
	root := mustCall(t, e, "newCollection", map[string]any{"parent": t.TempDir(), "name": "C"})["root"].(string)
	e.Open(root, "")
	a := mustCall(t, e, "newRequest", map[string]any{"dir": "", "name": "a"})["path"].(string)
	b := mustCall(t, e, "newRequest", map[string]any{"dir": "", "name": "b"})["path"].(string)
	f := mustCall(t, e, "newFolder", map[string]any{"dir": "", "name": "f"})["path"].(string)

	copyPath := mustCall(t, e, "clone", map[string]any{"path": a})["path"].(string)
	if copyPath != "a copy.yml" || !strings.Contains(readFile(t, filepath.Join(root, copyPath)), "name: a copy") {
		t.Fatalf("clone = %q", copyPath)
	}

	// b before a
	mustCall(t, e, "move", map[string]any{"path": b, "dir": "", "before": a})
	if seqOf(t, root, b) != "1" || seqOf(t, root, a) != "2" {
		t.Fatalf("reorder: a=%s b=%s", seqOf(t, root, a), seqOf(t, root, b))
	}
	// a into the folder
	moved := mustCall(t, e, "move", map[string]any{"path": a, "dir": f, "before": ""})["path"].(string)
	if moved != "f/a.yml" || seqOf(t, root, moved) != "1" {
		t.Fatalf("move = %q seq %s", moved, seqOf(t, root, moved))
	}
	if _, err := e.Call("move", map[string]any{"path": f, "dir": f}); err == nil {
		t.Fatal("moving a folder into itself must fail")
	}
	fc := mustCall(t, e, "clone", map[string]any{"path": f})["path"].(string)
	if fc != "f copy" || readFile(t, filepath.Join(root, fc, "a.yml")) == "" {
		t.Fatalf("folder clone = %q", fc)
	}
}

func TestPreparedRequestResolvesVariables(t *testing.T) {
	e := residentEngine(t)
	root := writeCollection(t, "http://example.test")
	e.Open(root, "local")
	out := mustCall(t, e, "prepare", map[string]any{"path": "me.yml"})
	req := out["request"].(map[string]any)
	if req["method"] != "GET" || req["url"] != "http://example.test/me" {
		t.Fatalf("request = %v", req)
	}
	h := req["headers"].(map[string]any)
	if h["Authorization"] != "Bearer {{token}}" {
		t.Fatalf("an unset variable must stay as written: %v", h)
	}
}
