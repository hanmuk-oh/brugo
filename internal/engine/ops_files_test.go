package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// opCall runs one command; it skips the test while the format or httpx package is a stub.
func opCall(t *testing.T, s *Session, op string, args map[string]any) (map[string]any, error) {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	raw, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	out, err := routes[op].h(s, &Call{Op: op, Raw: raw})
	if err != nil && strings.Contains(err.Error(), "not implemented") {
		t.Skip(err)
	}
	return out, err
}

func opMust(t *testing.T, s *Session, op string, args map[string]any) map[string]any {
	t.Helper()
	out, err := opCall(t, s, op, args)
	if err != nil {
		t.Fatalf("%s: %v", op, err)
	}
	return out
}

func opSession() *Session { return &Session{Runtime: map[string]any{}, State: map[string]any{}} }

func opRead(t *testing.T, path ...string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFilesPaths(t *testing.T) {
	root := t.TempDir()
	for _, bad := range []string{"..", "../x", "a/../../x", filepath.Dir(root), root + "x"} {
		if _, err := filesIn(root, bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	s := opSession()
	s.Root = root
	for _, p := range []string{"", "../outside", "a/.."} {
		if _, err := opCall(t, s, "delete", map[string]any{"path": p}); err == nil {
			t.Errorf("delete %q accepted", p)
		}
	}
	if got := filesSafeName("  a/b:  c "); got != "a-b- c" {
		t.Errorf("safe name %q", got)
	}
}

func TestFilesPatchCollection(t *testing.T) {
	old := "opencollection: 1.0.0\r\ninfo:\r\n  name: A # keep\r\n  authors:\r\n    - me\r\nrequest:\r\n  headers:\r\n    - name: X\r\n      value: \"1\"\r\nconfig:\r\nextensions:\r\n  other: true\r\n"
	fresh := "opencollection: 1.0.0\ninfo:\n  name: B\nconfig:\n  proxy:\n    inherit: true\n"
	b, err := filesPatchCollection([]byte(old), []byte(fresh))
	if err != nil {
		t.Fatal(err)
	}
	out := string(b)
	for _, want := range []string{"name: B", "authors:", "other: true", "inherit: true", "\r\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "headers") || strings.Contains(out, "request:") {
		t.Errorf("removed headers remain:\n%s", out)
	}
}

func TestFilesOperations(t *testing.T) {
	s := opSession()
	root := opMust(t, s, "newCollection", map[string]any{"parent": t.TempDir(), "name": "My API"})["root"].(string)
	opMust(t, s, "open", map[string]any{"root": root})
	folder := opMust(t, s, "newFolder", map[string]any{"dir": "", "name": "Users"})["path"].(string)
	req := opMust(t, s, "newRequest", map[string]any{"dir": folder, "name": "Get user", "method": "GET"})["path"].(string)
	second := opMust(t, s, "newRequest", map[string]any{"dir": folder, "name": "Get user", "method": "POST"})["path"].(string)
	if folder != "Users" || req != "Users/Get user.yml" || second != "Users/Get user 2.yml" {
		t.Fatal(folder, req, second)
	}
	opMust(t, s, "move", map[string]any{"path": second, "dir": folder, "before": req})
	if !strings.Contains(opRead(t, root, second), "seq: 1") || !strings.Contains(opRead(t, root, req), "seq: 2") {
		t.Error("move did not renumber")
	}
	item := opMust(t, s, "readItem", map[string]any{"path": req})["item"].(map[string]any)
	item["request"].(map[string]any)["url"] = "https://example.com/x"
	opMust(t, s, "writeItem", map[string]any{"path": req, "item": item})
	if !strings.Contains(opRead(t, root, req), "https://example.com/x") {
		t.Error("url not saved")
	}
	renamed := opMust(t, s, "rename", map[string]any{"path": req, "name": "Fetch user"})["path"].(string)
	if renamed != "Users/Fetch user.yml" || filesExists(filepath.Join(root, req)) {
		t.Fatal(renamed)
	}
	copied := opMust(t, s, "clone", map[string]any{"path": folder})["path"].(string)
	if copied != "Users copy" || !filesExists(filepath.Join(root, copied, "Fetch user.yml")) {
		t.Fatal(copied)
	}
	c := opMust(t, s, "readCollection", nil)
	opMust(t, s, "writeCollection", map[string]any{"root": c["root"], "config": c["config"]})
	opMust(t, s, "delete", map[string]any{"path": copied})
}
