package runner

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// writeCollection creates a two-request OpenCollection: login sets {{token}}, me requires it.
func writeCollection(t *testing.T, baseURL string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"opencollection.yml":     "opencollection: 1.0.0\n\ninfo:\n  name: T\n",
		"environments/local.yml": "name: local\nvariables:\n  - name: baseUrl\n    value: " + baseURL + "\n",
		"login.yml": `info:
  name: Login
  type: http
  seq: 1

http:
  method: POST
  url: "{{baseUrl}}/login"

runtime:
  scripts:
    - type: after-response
      code: bru.setVar("token", res.body.token);
`,
		"me.yml": `info:
  name: Me
  type: http
  seq: 2

http:
  method: GET
  url: "{{baseUrl}}/me"
  headers:
    - name: Authorization
      value: "Bearer {{token}}"

runtime:
  assertions:
    - expression: res.status
      operator: eq
      value: "200"
`,
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func testServer() *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"s3cret"}`))
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"kevin"}`))
	})
	return httptest.NewServer(mux)
}

func runSync(t *testing.T, e *Engine, target string, recursive bool) Done {
	t.Helper()
	ch := make(chan Done, 1)
	e.Run(target, recursive, func(string, *Result) {}, func(d Done) { ch <- d })
	select {
	case d := <-ch:
		return d
	case <-time.After(60 * time.Second):
		t.Fatal("run timed out")
		return Done{}
	}
}

func TestResidentEngineKeepsRuntimeVariables(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	srv := testServer()
	defer srv.Close()
	root := writeCollection(t, srv.URL)

	e := NewEngine(BruBin())
	defer e.Close()
	e.Open(root, "local")

	d := runSync(t, e, "me.yml", false)
	if !e.Resident() {
		t.Fatalf("expected resident engine, got %q", e.Status())
	}
	if r := d.Results["me.yml"]; r == nil || r.Status != 401 || r.Passed {
		t.Fatalf("before login: want 401/failed, got %+v (%s)", r, d.Summary)
	}

	runSync(t, e, "login.yml", false)
	d = runSync(t, e, "me.yml", false)
	if r := d.Results["me.yml"]; r == nil || r.Status != 200 || !r.Passed {
		t.Fatalf("after login: want 200/passed, got %+v (%s)\n%s", r, d.Summary, d.Log)
	}
	if d.Vars["token"] != "s3cret" {
		t.Errorf("vars = %v", d.Vars)
	}

	e.ResetVars()
	d = runSync(t, e, "me.yml", false)
	if r := d.Results["me.yml"]; r == nil || r.Status != 401 {
		t.Fatalf("after reset: want 401, got %+v", r)
	}
}

func TestFallbackEngineRunsBruCLI(t *testing.T) {
	if Native() {
		t.Skip("the Go engine has no bru CLI to fall back to")
	}
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	srv := testServer()
	defer srv.Close()
	root := writeCollection(t, srv.URL)

	t.Setenv("BRU_NODE", "/nonexistent/node") // force the sidecar to fail
	e := NewEngine(BruBin())
	defer e.Close()
	e.Open(root, "local")

	d := runSync(t, e, "", true)
	if e.Resident() {
		t.Fatal("expected fallback engine")
	}
	if len(d.Results) != 2 || !d.Results["login.yml"].Passed || !d.Results["me.yml"].Passed {
		t.Fatalf("collection run via bru CLI: %s %+v\n%s", d.Summary, d.Results, d.Log)
	}
}

// The UI keys results by slash-separated paths, on Windows too, from both engines.
func TestNestedResultsUseSlashPaths(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	srv := testServer()
	defer srv.Close()
	root := writeCollection(t, srv.URL)
	b, err := os.ReadFile(filepath.Join(root, "me.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "nested.yml"), b, 0o644); err != nil {
		t.Fatal(err)
	}

	for _, node := range []string{"", "/nonexistent/node"} { // resident, then fallback
		t.Setenv("BRU_NODE", node)
		e := NewEngine(BruBin())
		e.Open(root, "local")
		d := runSync(t, e, "", true)
		if d.Results["sub/nested.yml"] == nil {
			t.Errorf("resident=%v: keys %v", e.Resident(), slices.Collect(maps.Keys(d.Results)))
		}
		e.Close()
	}
}

// A variable that only the global (workspace) environment defines must reach the request.
func TestGlobalEnvironment(t *testing.T) {
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	srv := testServer()
	defer srv.Close()
	root := writeCollection(t, srv.URL)
	ws := t.TempDir()
	if err := os.Mkdir(filepath.Join(ws, "environments"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"workspace.yml":        "opencollection: 1.0.0\ninfo:\n  name: W\n  type: workspace\n",
		"environments/dev.yml": "name: dev\nvariables:\n  - name: baseUrl\n    value: " + srv.URL + "\n",
	} {
		if err := os.WriteFile(filepath.Join(ws, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, node := range []string{"", "/nonexistent/node"} { // resident, then fallback
		t.Setenv("BRU_NODE", node)
		e := NewEngine(BruBin())
		e.Open(root, "") // no collection environment
		e.SetGlobalEnv(ws, "dev")
		d := runSync(t, e, "login.yml", false)
		if r := d.Results["login.yml"]; r == nil || r.Status != 200 {
			t.Errorf("resident=%v with global env: %+v %s\n%s", e.Resident(), r, d.Summary, d.Log)
		}
		e.SetGlobalEnv(ws, "")
		d = runSync(t, e, "login.yml", false)
		if r := d.Results["login.yml"]; r != nil && r.Status == 200 {
			t.Errorf("resident=%v: global env still applied after clearing", e.Resident())
		}
		e.Close()
	}
}
