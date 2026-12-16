package tui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

func TestDevtools(t *testing.T) {
	m, root := setup(t)
	write(t, root, "noisy.yml", `info:
  name: Noisy
  type: http
  seq: 4

http:
  method: GET
  url: "{{base}}/noisy"

runtime:
  scripts:
    - type: before-request
      code: console.log("hello from the script")
`)
	m.reload()
	m.open("noisy.yml")
	press(m, "ctrl+r")
	wait(t, m)
	m.openDevtools(false)
	pump(t, m, "the console line", func() bool {
		logs, _ := m.eng.Console()
		return len(logs) > 0
	})
	wantOnScreen(t, m, "hello from the script")
	click(t, m, "devnetwork", 1, 0)
	wantOnScreen(t, m, "GET", "200", "/noisy")
	press(m, "enter")
	wantOnScreen(t, m, "Request headers")
	press(m, "esc")
	press(m, "c")
	if len(m.eng.Network()) != 0 {
		t.Fatal("not cleared")
	}
	wantOnScreen(t, m, "Nothing yet")
}

func TestPreferencesApplyAtStartAndWhenChanged(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/from" {
			http.Redirect(w, r, "/to", http.StatusFound)
		}
	}))
	t.Cleanup(srv.Close)
	root := t.TempDir()
	write(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: P\n")
	write(t, root, "go.yml", "info:\n  name: Go\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \""+srv.URL+"/from\"\n")
	eng := runner.NewEngine()
	t.Cleanup(eng.Close)
	cfg := config.Load("")
	cfg.Prefs.NoFollow = true
	m, err := New(eng, cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	press(m, "ctrl+r")
	wait(t, m)
	if r := m.results[m.cur]; r == nil || r.Status != 302 {
		t.Fatalf("saved preference not applied: %+v", r)
	}
	m.openPrefs()
	press(m, "down", "enter")
	if cfg.Prefs.NoFollow {
		t.Fatal("not switched")
	}
	press(m, "esc", "ctrl+r")
	wait(t, m)
	if r := m.results[m.cur]; r.Status != 200 {
		t.Fatalf("status %d", r.Status)
	}
	m.openPrefs()
	press(m, "enter", "1500", "enter")
	if cfg.Prefs.TimeoutMs != 1500 {
		t.Fatalf("timeout %d", cfg.Prefs.TimeoutMs)
	}
	press(m, "delete")
	if cfg.Prefs.TimeoutMs != 0 {
		t.Fatal("not cleared")
	}
	wantOnScreen(t, m, "Preferences", "Follow redirects", "System proxy")
	if s := shown(m); strings.Contains(s, "Proxy URL: enter") {
		t.Fatal("complains about a proxy that is off")
	}
}

func TestWindowsCertificatesCanBeSwitchedOff(t *testing.T) {
	was := onWSL
	defer func() { onWSL = was }()
	onWSL = func() bool { return true }
	root := t.TempDir()
	write(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: P\n")
	write(t, root, "a.yml", "info:\n  name: A\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: http://x\n")
	eng := runner.NewEngine()
	t.Cleanup(eng.Close)
	dir := t.TempDir()
	cfg := config.Load(dir)
	m, err := New(eng, cfg, root)
	if err != nil {
		t.Fatal(err)
	}
	m.openPrefs()
	wantOnScreen(t, m, "Windows certificates (WSL)")
	press(m, "down", "down", "down", "down", "down", "enter")
	if !cfg.Prefs.NoWindowsCerts {
		t.Fatalf("not switched off: %+v", cfg.Prefs)
	}
	if !config.Load(dir).Prefs.NoWindowsCerts {
		t.Fatal("not kept")
	}
}

func TestWindowsCertificatesRowIsOnlyOnWSL(t *testing.T) {
	was := onWSL
	defer func() { onWSL = was }()
	onWSL = func() bool { return false }
	off := len(prefList())
	onWSL = func() bool { return true }
	if len(prefList()) != off+1 {
		t.Fatalf("rows: %d off WSL, %d on WSL", off, len(prefList()))
	}
}
