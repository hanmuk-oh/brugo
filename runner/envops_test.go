package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBruEnvironmentFiles(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	root := t.TempDir()
	write := func(rel, text string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("bruno.json", `{"version":"1","name":"b","type":"collection"}`)
	original := "vars {\r\n  host: http://x\r\n  ~off: v\r\n}\r\nvars:secret [\r\n  token\r\n]\r\ncolor: #ff0000\r\n"
	write("environments/dev.bru", original)

	e := NewEngine(BruBin())
	t.Cleanup(e.Close)
	e.Open(root, "")
	call := func(op string, args map[string]any) map[string]any {
		t.Helper()
		out, err := e.Call(op, args)
		if err != nil {
			t.Fatal(op, err)
		}
		return out
	}
	env := func(name string, more ...any) map[string]any {
		m := map[string]any{"scope": "collection", "name": name}
		for i := 0; i < len(more); i += 2 {
			m[more[i].(string)] = more[i+1]
		}
		return m
	}
	text := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, "environments", name+".bru"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	read := call("envRead", env("dev"))
	vars := read["variables"].([]any)
	if len(vars) != 3 {
		t.Fatalf("read %v", vars)
	}
	row := func(was, name string, value any, enabled, secret bool) any {
		return map[string]any{"was": was, "name": name, "value": value, "enabled": enabled, "secret": secret}
	}
	call("envWrite", env("dev", "hash", read["hash"], "variables", []any{
		row("host", "host", "http://y", true, false),
		row("off", "off", "v", false, false),
		row("token", "token", "hush", true, true),
	}))
	got := text("dev")
	for _, want := range []string{"host: http://y\r\n", "~off: v", "vars:secret [", "token", "color: #ff0000"} {
		if !strings.Contains(got, want) {
			t.Errorf("lost %q:\n%q", want, got)
		}
	}
	if strings.Contains(got, "hush") || strings.Contains(strings.ReplaceAll(got, "\r\n", ""), "\n") {
		t.Errorf("secret written or line ends mixed: %q", got)
	}
	if out := call("envWrite", env("dev", "hash", read["hash"], "variables", []any{})); out["conflict"] != true {
		t.Errorf("stale write: %v", out)
	}

	call("envCreate", env("new"))
	if vars := call("envRead", env("new"))["variables"].([]any); len(vars) != 0 {
		t.Errorf("new env has %v", vars)
	}
	call("envClone", env("dev", "to", "copy"))
	call("envRename", env("copy", "to", "qa"))
	if text("qa") != got {
		t.Errorf("clone differs: %q", text("qa"))
	}
	value := call("envRead", env("qa"))["variables"].([]any)
	if last := value[len(value)-1].(map[string]any); last["value"] != "hush" {
		t.Errorf("session secret didn't follow: %v", value)
	}
	call("envDelete", env("qa"))
	if _, err := os.Stat(filepath.Join(root, "environments", "qa.bru")); !os.IsNotExist(err) {
		t.Error("not deleted")
	}
	if _, err := e.Call("envRead", env("../bruno")); err == nil {
		t.Error("a name with a path was accepted")
	}
}
