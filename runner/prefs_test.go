package runner

import (
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func liveEngine(t *testing.T) *Engine {
	t.Helper()
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	e := NewEngine(BruBin())
	t.Cleanup(e.Close)
	<-e.ready
	return e
}

// requests writes a collection of GET requests: file name -> URL and extra yml.
func requests(t *testing.T, reqs map[string][2]string) string {
	t.Helper()
	root := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: T\n")
	for name, r := range reqs {
		write(name+".yml", "info:\n  name: "+name+"\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \""+r[0]+"\"\n"+r[1])
	}
	return root
}

func send(t *testing.T, e *Engine, target string) *Result {
	t.Helper()
	done := make(chan Done, 1)
	e.Run(target, false, func(string, *Result) {}, func(d Done) { done <- d })
	select {
	case d := <-done:
		r := d.Results[target]
		if r == nil {
			t.Fatalf("%s: no result: %s\n%s", target, d.Summary, d.Log)
		}
		return r
	case <-time.After(30 * time.Second):
		t.Fatalf("%s: timed out", target)
		return nil
	}
}

func cookieServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "sid", Value: "abc", Path: "/"})
			http.SetCookie(w, &http.Cookie{Name: "old", Value: "x", Path: "/", MaxAge: 3600})
		}
		io.WriteString(w, "got["+r.Header.Get("Cookie")+"]")
	}))
}

func TestCookieJar(t *testing.T) {
	srv := cookieServer()
	defer srv.Close()
	root := requests(t, map[string][2]string{
		"login": {srv.URL + "/login", ""},
		"echo":  {srv.URL + "/echo", ""},
	})
	jar := filepath.Join(t.TempDir(), "brugo", "cookies.json")
	start := func() *Engine {
		e := liveEngine(t)
		e.SetPrefs(Prefs{CookieFile: jar})
		e.Open(root, "")
		return e
	}
	e := start()
	send(t, e, "login.yml")
	if got := send(t, e, "echo.yml").Body; !strings.Contains(got, "sid=abc") || !strings.Contains(got, "old=x") {
		t.Fatalf("cookies from the response are not sent back: %s", got)
	}
	list, err := e.Cookies()
	if err != nil || len(list) != 2 || list[1].Name != "sid" || list[1].Domain != "127.0.0.1" || !list[1].HostOnly || list[0].Expires == "" || list[1].Expires != "" {
		t.Fatalf("list: %+v %v", list, err)
	}
	st, err := os.Stat(jar)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("cookie file mode %v", st.Mode().Perm())
	}
	e.Close()

	e = start() // a restart
	if got := send(t, e, "echo.yml").Body; !strings.Contains(got, "sid=abc") || !strings.Contains(got, "old=x") {
		t.Fatalf("cookies did not survive a restart: %s", got)
	}
	list, _ = e.Cookies()
	old, sid := list[0], list[1]

	edited := sid
	edited.Value = "edited"
	if err := e.SaveCookie(edited, &sid); err != nil {
		t.Fatal(err)
	}
	if err := e.DeleteCookie(old); err != nil {
		t.Fatal(err)
	}
	if err := e.SaveCookie(Cookie{Name: "mine", Value: "1", Domain: "127.0.0.1", Path: "/", HostOnly: true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := send(t, e, "echo.yml").Body; !strings.Contains(got, "sid=edited") || !strings.Contains(got, "mine=1") || strings.Contains(got, "old=") {
		t.Fatalf("after edit/delete/add: %s", got)
	}
	for _, bad := range []Cookie{{Name: "a"}, {Domain: "x.test"}, {Name: "a", Domain: "x.test", Expires: "soon"}} {
		if e.SaveCookie(bad, nil) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := e.SaveCookie(Cookie{Name: "other", Value: "2", Domain: ".Example.test"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.ClearCookies("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if list, _ = e.Cookies(); len(list) != 1 || list[0].Domain != "example.test" || list[0].HostOnly {
		t.Fatalf("after clearing one domain: %+v", list)
	}
	if err := e.ClearCookies(""); err != nil {
		t.Fatal(err)
	}
	e.Close()
	e = start()
	if got := send(t, e, "echo.yml").Body; got != "got[]" {
		t.Fatalf("cleared cookies came back: %s", got)
	}
}

func TestTimeoutAndRedirectPrefs(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/slow":
			time.Sleep(700 * time.Millisecond)
		case "/moved":
			http.Redirect(w, r, "/there", http.StatusFound)
			return
		}
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	root := requests(t, map[string][2]string{
		"slow":    {srv.URL + "/slow", ""},
		"inherit": {srv.URL + "/slow", "settings:\n  timeout: inherit\n"},
		"patient": {srv.URL + "/slow", "settings:\n  timeout: 5000\n"},
		"forever": {srv.URL + "/slow", "settings:\n  timeout: 0\n"},
		"moved":   {srv.URL + "/moved", ""},
		"follows": {srv.URL + "/moved", "settings:\n  followRedirects: true\n"},
		"stays":   {srv.URL + "/moved", "settings:\n  followRedirects: false\n"},
	})
	e := liveEngine(t)
	e.Open(root, "")
	if r := send(t, e, "slow.yml"); r.Status != 200 {
		t.Fatalf("no preference: %+v", r)
	}
	if r := send(t, e, "moved.yml"); r.Status != 200 {
		t.Fatalf("redirect not followed by default: %+v", r)
	}

	e.SetPrefs(Prefs{TimeoutMs: 150, NoFollow: true})
	for _, name := range []string{"slow.yml", "inherit.yml"} {
		if r := send(t, e, name); r.Status != 0 || !strings.Contains(r.Error, "timeout") {
			t.Errorf("%s should have timed out: %d %q", name, r.Status, r.Error)
		}
	}
	for name, status := range map[string]int{"patient.yml": 200, "forever.yml": 200, "moved.yml": 302, "follows.yml": 200, "stays.yml": 302} {
		if r := send(t, e, name); r.Status != status {
			t.Errorf("%s: %d %q, want %d", name, r.Status, r.Error, status)
		}
	}

	// New requests say what they inherit, so the preference keeps applying to them.
	out, err := e.Call("newRequest", map[string]any{"dir": "", "name": "new", "method": "GET"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, out["path"].(string)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"timeout: inherit", "followRedirects: false"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("new request lacks %q:\n%s", want, b)
		}
	}
}

func tlsSetup(t *testing.T) (root, ca string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "secure") }))
	t.Cleanup(srv.Close)
	ca = filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	return requests(t, map[string][2]string{"tls": {srv.URL + "/", ""}}), ca
}

func checkTLS(t *testing.T, e *Engine, ca string) {
	t.Helper()
	for _, c := range []struct {
		name string
		p    Prefs
		ok   bool
	}{
		{"default", Prefs{}, false},
		{"no verification", Prefs{Insecure: true}, true},
		{"verification back on", Prefs{}, false},
		{"custom CA", Prefs{CAFile: ca}, true},
		{"only the custom CA", Prefs{CAFile: ca, CAOnly: true}, true},
		{"missing CA file", Prefs{CAFile: ca + ".nope"}, false},
	} {
		e.SetPrefs(c.p)
		done := make(chan Done, 1)
		e.Run("tls.yml", false, func(string, *Result) {}, func(d Done) { done <- d })
		d := <-done
		r := d.Results["tls.yml"]
		if got := r != nil && r.Status == 200; got != c.ok {
			t.Errorf("%s: ok=%v want %v: %+v\n%s", c.name, got, c.ok, r, d.Log)
		}
	}
}

func TestTLSPrefs(t *testing.T) {
	root, ca := tlsSetup(t)
	e := liveEngine(t)
	e.Open(root, "")
	checkTLS(t, e, ca)
}

func TestTLSPrefsWithoutResidentEngine(t *testing.T) {
	if Native() {
		t.Skip("the Go engine has no bru CLI to fall back to")
	}
	if _, err := LocateCLI(BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	root, ca := tlsSetup(t)
	t.Setenv("BRU_NODE", "/nonexistent/node")
	e := NewEngine(BruBin())
	t.Cleanup(e.Close)
	e.Open(root, "")
	checkTLS(t, e, ca)
	if e.Resident() {
		t.Fatal("expected the fallback engine")
	}
}

func TestProxyPrefs(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "via proxy "+r.URL.String())
	}))
	defer proxy.Close()
	for _, k := range []string{"https_proxy", "HTTPS_PROXY", "no_proxy", "NO_PROXY", "HTTP_PROXY"} {
		t.Setenv(k, "")
	}
	t.Setenv("http_proxy", proxy.URL) // the system proxy the engine detects
	root := requests(t, map[string][2]string{"far": {"http://brugo.invalid/x", ""}})
	e := liveEngine(t)
	e.Open(root, "")
	check := func(name string, p Prefs, proxied bool) {
		t.Helper()
		e.SetPrefs(p)
		r := send(t, e, "far.yml")
		if got := strings.HasPrefix(r.Body, "via proxy http://brugo.invalid/x"); got != proxied {
			t.Errorf("%s: proxied=%v want %v: %d %q %q", name, got, proxied, r.Status, r.Body, r.Error)
		}
	}
	check("system", Prefs{}, true)
	check("off", Prefs{ProxyMode: "off"}, false)
	check("manual", Prefs{ProxyMode: "manual", ProxyURL: proxy.URL}, true)
	check("manual, host bypassed", Prefs{ProxyMode: "manual", ProxyURL: proxy.URL, ProxyBypass: "brugo.invalid"}, false)
	check("back to system", Prefs{}, true)
}

func TestConsoleAndNetworkLog(t *testing.T) {
	srv := cookieServer()
	defer srv.Close()
	root := requests(t, map[string][2]string{
		"noisy": {srv.URL + "/echo", "runtime:\n  scripts:\n    - type: before-request\n      code: |-\n        console.log(\"hello\", { n: 1 });\n        console.warn(\"careful\");\n        console.error(\"broken\");\n"},
	})
	e := liveEngine(t)
	e.Open(root, "")
	send(t, e, "noisy.yml")
	logs, rev := e.Console()
	found := map[string]string{}
	for _, l := range logs {
		found[l.Level] += l.Text + "\n"
	}
	for level, want := range map[string]string{"log": "hello", "warn": "careful", "error": "broken", "engine": "noisy"} {
		if !strings.Contains(found[level], want) {
			t.Errorf("console %s: %q, want %q (all: %v)", level, found[level], want, found)
		}
	}
	net := e.Network()
	if len(net) != 1 || net[0].Status != 200 || net[0].URL != srv.URL+"/echo" || net[0].Method != "GET" || net[0].Body != "got[]" || len(net[0].Headers) == 0 {
		t.Fatalf("network: %+v", net)
	}
	e.ClearConsole()
	e.ClearNetwork()
	if logs, after := e.Console(); len(logs) != 0 || after == rev || len(e.Network()) != 0 {
		t.Fatal("clear")
	}
	m, err := e.EngineMemory()
	if err != nil || m.RSS == 0 || m.HeapUsed == 0 || m.PID == 0 {
		t.Fatalf("memory: %+v %v", m, err)
	}
	if runtime.GOOS == "linux" && ResidentMemory() == 0 {
		t.Error("own memory unknown")
	}
	if m.CPU == 0 {
		t.Error("engine CPU time unknown")
	}
	for start := time.Now(); time.Since(start) < 100*time.Millisecond; {
	}
	if (runtime.GOOS == "linux" || runtime.GOOS == "windows") && CPUTime() < 30*time.Millisecond {
		t.Errorf("own CPU time %v", CPUTime())
	}
}

func TestRunPlanIsInNetworkLog(t *testing.T) {
	srv := cookieServer()
	defer srv.Close()
	root := requests(t, map[string][2]string{"one": {srv.URL + "/echo", ""}})
	e := liveEngine(t)
	e.Open(root, "")
	done := make(chan PlanDone, 1)
	e.RunPlan(Plan{Paths: []string{"one.yml"}}, func(Step) {}, func(d PlanDone) { done <- d })
	d := <-done
	if d.Error != "" {
		t.Fatal(d.Error)
	}
	if net := e.Network(); len(net) != 1 || net[0].Status != 200 {
		t.Fatalf("network after a plan run: %+v", net)
	}
}

// A .env edited by another program counts for the next request.
func TestDotEnvIsReadForEveryRequest(t *testing.T) {
	srv := cookieServer()
	defer srv.Close()
	root := requests(t, map[string][2]string{"one": {srv.URL + "/echo?v={{process.env.WHO}}", ""}})
	dotEnv := filepath.Join(root, ".env")
	os.WriteFile(dotEnv, []byte("WHO=first\n"), 0o600)
	e := liveEngine(t)
	e.Open(root, "")
	if r := send(t, e, "one.yml"); !strings.HasSuffix(r.URL, "v=first") {
		t.Fatal(r.URL)
	}
	os.WriteFile(dotEnv, []byte("WHO=second\n"), 0o600)
	if r := send(t, e, "one.yml"); !strings.HasSuffix(r.URL, "v=second") {
		t.Fatal(r.URL)
	}
}
