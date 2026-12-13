package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGitClone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	src, dst := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(src, "bruno.json"), []byte(`{"name":"Cloned"}`), 0o644)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = src
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	var lines []string
	target := filepath.Join(dst, "repo")
	if err := GitClone(context.Background(), src, target, func(l string) { lines = append(lines, l) }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "bruno.json")); err != nil || len(lines) == 0 {
		t.Fatal(err, lines)
	}
	if err := GitClone(context.Background(), src, target, nil); err == nil {
		t.Fatal("cloned over an existing folder")
	}

	bad := filepath.Join(dst, "bad")
	err := GitClone(context.Background(), filepath.Join(src, "nope"), bad, nil)
	if err == nil || !strings.Contains(err.Error(), "fatal:") {
		t.Fatalf("err = %v", err)
	}
	marker := filepath.Join(dst, "pwned")
	for _, url := range []string{"", "--upload-pack=touch " + marker, "-u", "ext::sh -c touch% " + marker} {
		if err := GitClone(context.Background(), url, bad, nil); err == nil {
			t.Errorf("%q accepted", url)
		}
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a URL ran a command")
	}
	if _, err := os.Stat(bad); err == nil {
		t.Fatal("failed clone left its folder")
	}
}
