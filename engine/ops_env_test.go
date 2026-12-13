package engine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnvPatchKeepsWhatItDoesNotKnow(t *testing.T) {
	old := "name: local\nfuture: kept\nvariables:\n  # about a\n  - name: a\n    value: \"1\"\n    custom: x\n  - name: b\n    value: \"2\"\n    custom: y\n"
	s := opSession()
	s.Root = t.TempDir()
	os.WriteFile(filepath.Join(s.Root, "opencollection.yml"), []byte("opencollection: 1.0.0\n"), 0o644)
	os.Mkdir(filepath.Join(s.Root, "environments"), 0o755)
	file := filepath.Join(s.Root, "environments", "local.yml")
	os.WriteFile(file, []byte(old), 0o644)
	read := opMust(t, s, "envRead", map[string]any{"name": "local"})
	rows := []map[string]any{
		{"was": "a", "name": "a", "value": "1", "enabled": true},
		{"was": "b", "name": "b", "value": "3", "enabled": true},
		{"name": "token", "value": "s3cret", "enabled": true, "secret": true},
	}
	if out := opMust(t, s, "envWrite", map[string]any{"name": "local", "variables": rows, "hash": "stale"}); out["conflict"] != true {
		t.Fatal("no conflict", out)
	}
	opMust(t, s, "envWrite", map[string]any{"name": "local", "variables": rows, "hash": read["hash"]})
	text := opRead(t, file)
	for _, want := range []string{"future: kept", "# about a", "custom: x", "custom: y", "token"} {
		if !strings.Contains(text, want) {
			t.Errorf("lacks %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "s3cret") {
		t.Error("secret written to disk")
	}
	opMust(t, s, "env", map[string]any{"env": "local"})
	vars, secret, err := envActive(s)
	if err != nil || vars["token"] != "s3cret" || !secret["token"] || envText(vars["b"]) != "3" {
		t.Fatal(vars, secret, err)
	}
	opMust(t, s, "envRename", map[string]any{"name": "local", "to": "dev"})
	if !strings.Contains(opRead(t, s.Root, "environments", "dev.yml"), "name: dev") {
		t.Error("not renamed inside")
	}
	if _, err := opCall(t, s, "envRead", map[string]any{"name": "../x"}); err == nil {
		t.Error("escaping name accepted")
	}
}

func TestEnvPatch(t *testing.T) {
	out, err := envRenamed([]byte("name: a # c\nx: 1\n"), "b")
	if err != nil || !strings.Contains(string(out), "name: b # c") || !strings.Contains(string(out), "x: 1") {
		t.Fatal(string(out), err)
	}
}

type fakeJar struct{ put map[string]any }

func (j *fakeJar) All() []map[string]any                 { return []map[string]any{j.put} }
func (j *fakeJar) Put(c map[string]any) error            { j.put = c; return nil }
func (j *fakeJar) Remove(domain, path, key string) error { return nil }
func (j *fakeJar) ClearDomain(string) error              { return nil }

func TestCookiesAndStats(t *testing.T) {
	s, jar := opSession(), &fakeJar{}
	s.State["jar"] = jar
	opMust(t, s, "cookieSave", map[string]any{"cookie": map[string]any{"key": "k", "domain": ".Example.com"}})
	if jar.put["domain"] != "example.com" || jar.put["path"] != "/" {
		t.Fatal(jar.put)
	}
	if _, err := opCall(t, s, "cookieSave", map[string]any{"cookie": map[string]any{"key": "k"}}); err == nil {
		t.Error("cookie without a domain accepted")
	}
	if st := opMust(t, s, "stats", nil); st["pid"] != os.Getpid() {
		t.Fatal(st)
	}
}
