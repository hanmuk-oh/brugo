package collection

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindWorkspace(t *testing.T) {
	ws, other := t.TempDir(), t.TempDir()
	write(t, filepath.Join(ws, "workspace.yml"))
	write(t, filepath.Join(other, "workspace.yml"))
	col := filepath.Join(ws, "collections", "api")
	if got := FindWorkspace(col, []string{other}); got != ws {
		t.Errorf("enclosing workspace: got %q, want %q", got, ws)
	}
	outside := t.TempDir()
	if got := FindWorkspace(outside, []string{filepath.Join(outside, "nope"), other}); got != other {
		t.Errorf("fallback: got %q, want %q", got, other)
	}
	if got := FindWorkspace(outside, nil); got != "" {
		t.Errorf("none: got %q", got)
	}
}

func TestGlobalEnvs(t *testing.T) {
	ws := t.TempDir()
	for _, f := range []string{"prod.yml", "dev.yml", "notes.txt"} {
		write(t, filepath.Join(ws, "environments", f))
	}
	if got := GlobalEnvs(ws); !slices.Equal(got, []string{"dev", "prod"}) {
		t.Errorf("envs = %v", got)
	}
	if got := GlobalEnvs(""); got != nil {
		t.Errorf("no workspace: %v", got)
	}
}
