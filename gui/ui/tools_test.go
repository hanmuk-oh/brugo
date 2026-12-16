package ui

import (
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

func toolServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			time.Sleep(600 * time.Millisecond)
		}
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "8f3a9c", Path: "/", HttpOnly: true})
			http.SetCookie(w, &http.Cookie{Name: "theme", Value: "solar", Path: "/", MaxAge: 86400})
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"cookie":"`+r.Header.Get("Cookie")+`"}`)
	}))
}

// sendTo points the open request at url and sends it without saving.
func (h *harness) sendTo(t *testing.T, p *page, url string) *runner.Result {
	t.Helper()
	p.draft.url.SetText(url)
	h.frame()
	h.u.Run(p.key, false)
	h.u.WaitRun()
	h.frame()
	r := h.u.results[p.key]
	if r == nil {
		t.Fatalf("no result: %s %s", h.u.summary, h.u.log)
	}
	return r
}

// settle draws until the operations a frame started are done.
func (h *harness) settle() {
	h.frame()
	h.u.waitOps()
	h.frame()
}

func TestPreferencesApplyAndPersist(t *testing.T) {
	srv := toolServer()
	defer srv.Close()
	h, p := newLiveRequest(t)
	u := h.u
	dir := t.TempDir()
	u.cfg = config.Load(dir)
	u.applyPrefs()

	u.openPreferences()
	h.frame()
	v := &u.tools.prefs
	if v.timeout.Text() != "" || !v.verify.Value || !v.follow.Value {
		t.Fatalf("defaults: %q %v %v", v.timeout.Text(), v.verify.Value, v.follow.Value)
	}
	v.timeout.Insert("150")
	h.frame()
	h.frame()
	if u.cfg.Prefs.TimeoutMs != 150 {
		t.Fatalf("timeout not taken: %+v", u.cfg.Prefs)
	}
	u.setPrefs(func(p *config.Preferences) { p.Theme, p.UIFont, p.CodeFont, p.NoFollow = "light", 16, 18, true })
	if colBg != rgb(0xffffff) || u.th.Palette.Fg != colFg || textScale <= 1 || codeSp(13)*16/14 < 17.9 || codeSp(13)*16/14 > 18.1 {
		t.Fatalf("appearance: bg %v scale %v code %v", colBg, textScale, codeSp(13))
	}
	saved := config.Load(dir).Prefs
	if saved.Theme != "light" || saved.TimeoutMs != 150 || saved.UIFont != 16 || saved.CodeFont != 18 || !saved.NoFollow {
		t.Fatalf("saved: %+v", saved)
	}

	h.press(key.NameEscape, 0)
	if u.tools.screen != screenNone {
		t.Fatal("Esc must close the screen")
	}
	// The preference reaches the engine: the file has no timeout of its own.
	if r := h.sendTo(t, p, srv.URL+"/slow"); r.Status != 0 || !strings.Contains(r.Error, "timeout") {
		t.Fatalf("timeout preference ignored: %d %q", r.Status, r.Error)
	}

	// A request made now inherits, and says so in its editor.
	u.newRequest("")
	h.answer("Later")
	later := h.open(t, "Later.yml").draft
	if later.follow.Value || later.timeout.Text() != "" {
		t.Fatalf("new request: follow=%v timeout=%q", later.follow.Value, later.timeout.Text())
	}
	later.url.SetText("http://x")
	h.press("S", key.ModShortcut)
	u.waitOps()
	if file := read(t, u.col.Root, "Later.yml"); !strings.Contains(file, "timeout: inherit") || !strings.Contains(file, "followRedirects: false") {
		t.Fatalf("saved request lost what it inherits:\n%s", file)
	}

	// A fresh window starts in the stored theme; one without preferences is dark again.
	New(NewTheme(), u.engine, u.col.Root, nil, config.Load(dir))
	if colBg != rgb(0xffffff) {
		t.Fatal("stored theme not applied")
	}
	New(NewTheme(), u.engine, u.col.Root, nil, nil)
	if colBg != rgb(0x17152a) || textScale != 1 || codeScale != 1 || !followByDefault {
		t.Fatal("defaults not restored")
	}
}

func TestCookieScreen(t *testing.T) {
	srv := toolServer()
	defer srv.Close()
	h, p := newLiveRequest(t)
	u := h.u
	h.sendTo(t, p, srv.URL+"/login")

	u.openCookies()
	h.settle()
	v := &u.tools.cookies
	if len(v.cookies) != 2 || v.cookies[0].Name != "session" || v.failed != "" {
		t.Fatalf("list: %+v %s", v.cookies, v.failed)
	}
	if n := len(v.lines()); n != 3 {
		t.Fatalf("one heading and two cookies, got %d lines", n)
	}
	v.filter.SetText("THE")
	if l := v.lines(); len(l) != 2 || l[1].cookie.Name != "theme" {
		t.Fatalf("filtered: %+v", l)
	}
	v.filter.SetText("zzz")
	if len(v.lines()) != 0 {
		t.Fatal("a domain without matches has no heading")
	}
	v.filter.SetText("")

	old := v.cookies[0]
	u.editCookie(&old, old.Domain)
	h.frame()
	u.submitModal()
	u.waitOps()
	if u.modal != nil || len(v.cookies) != 2 || v.cookies[0] != old {
		t.Fatalf("saving unchanged must keep the cookie: %+v vs %+v", v.cookies, old)
	}

	u.editCookie(nil, "")
	h.frame()
	u.submitModal() // no domain, no name
	u.waitOps()
	h.frame()
	if u.modal == nil || u.modal.message == "" {
		t.Fatal("an invalid cookie must come back to the dialog with the reason")
	}
	u.modal = nil

	u.editCookie(nil, "127.0.0.1")
	h.frame() // the form draws
	u.modal = nil

	// Cookies set by a later run show up without pressing Refresh.
	if err := u.engine.ClearCookies(""); err != nil {
		t.Fatal(err)
	}
	u.Run(p.key, false)
	u.WaitRun()
	h.settle()
	if len(v.cookies) != 2 {
		t.Fatalf("after a run: %+v", v.cookies)
	}
}

func TestDevtools(t *testing.T) {
	srv := toolServer()
	defer srv.Close()
	h, p := newLiveRequest(t)
	u := h.u
	p.draft.pre.SetText("console.log(\"two\\nlines\");\nconsole.warn(\"watch out\");")
	h.sendTo(t, p, srv.URL+"/login")
	u.toggleDevtools()
	h.frame()

	lines := u.consoleView()
	var text []string
	for _, l := range lines {
		text = append(text, l.level+":"+l.text)
	}
	all := strings.Join(text, "|")
	if !strings.Contains(all, "log:two|log:lines|warn:watch out") {
		t.Fatalf("console: %s", all)
	}
	u.tools.dev.level = 3 // warn
	if l := u.consoleView(); len(l) != 1 || l[0].text != "watch out" {
		t.Fatalf("level filter: %+v", l)
	}
	u.tools.dev.level = 0
	u.tools.dev.filter.SetText("LINES")
	if l := u.consoleView(); len(l) != 2 {
		t.Fatalf("text filter keeps whole entries: %+v", l)
	}
	u.tools.dev.filter.SetText("")

	net := u.engine.Network()
	if len(net) != 1 || net[0].Status != 200 || !matchNetwork(net[0], "login") || matchNetwork(net[0], "nothing") {
		t.Fatalf("network: %+v", net)
	}

	u.tools.dev.tab = devPerformance
	h.frame()
	for i := 0; i < 500 && u.tools.dev.sampled.IsZero(); i++ {
		time.Sleep(10 * time.Millisecond)
		h.frame()
	}
	d := &u.tools.dev
	if d.own == 0 || d.goStats.HeapAlloc == 0 {
		t.Fatalf("performance: %d %+v", d.own, d.goStats.HeapAlloc)
	}
}

// shotOf draws a window other than the main one.
func shotOf(t *testing.T, name string, w func(C) D) {
	t.Helper()
	size := image.Pt(720, 540)
	var ops op.Ops
	w(layout.Context{
		Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size),
	})
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip("no GPU for screenshots:", err)
	}
	defer win.Release()
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := win.Frame(&ops); err != nil {
		t.Fatal(err)
	}
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(os.Getenv("BRUGO_SHOT"), name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// TestShotTools draws every screen in both themes.
func TestShotTools(t *testing.T) {
	if os.Getenv("BRUGO_SHOT") == "" {
		t.Skip("set BRUGO_SHOT to take screenshots")
	}
	srv := toolServer()
	defer srv.Close()
	h, p := newLiveRequest(t)
	u := h.u
	u.cfg = config.Load(t.TempDir())
	p.draft.method = "POST"
	p.draft.setBodyMode("json")
	p.draft.body.SetText("{\n  \"name\": \"Ada\",\n  \"admin\": true,\n  \"age\": 36, \"team\": \"{{team}}\"\n}")
	p.draft.pre.SetText("// sign in\nconst n = 1;\nconsole.log(\"starting\", { n });\nconsole.warn(\"token missing\");\nconsole.error(\"could not read cache\");")
	u.newFolder("")
	h.answer("Users")
	h.sendTo(t, p, srv.URL+"/login?page=1")
	h.sendTo(t, p, "http://brugo.invalid/nope")
	h.sendTo(t, p, srv.URL+"/login?page=1")

	for _, theme := range []string{"dark", "light"} {
		shot := func(name string) { h.shot(t, theme+"-"+name) }
		u.setPrefs(func(c *config.Preferences) { c.Theme = theme })
		u.tools.screen, u.tools.dev.open, u.envs = screenNone, false, nil
		u.selected, p.section = p.key, 1
		shot("main")
		p.section = 6
		shot("script")
		p.section = 1

		u.openPreferences()
		shot("prefs")
		u.setPrefs(func(c *config.Preferences) {
			c.ProxyMode, c.ProxyURL, c.CAFile = "manual", "socks5://x", "nowhere.pem"
		})
		u.loadPrefsView()
		u.tools.prefs.list.Position.First = 8
		u.tools.prefs.list.Position.BeforeEnd = true
		shot("prefs-proxy")
		u.tools.prefs.themeDD.open = true
		u.tools.prefs.list.Position.First = 0
		u.tools.prefs.list.Position.Offset = 0
		shot("prefs-menu")
		u.tools.prefs.themeDD.open = false
		u.setPrefs(func(c *config.Preferences) { c.ProxyMode, c.ProxyURL, c.CAFile = "", "", "" })

		u.openCookies()
		h.settle()
		shot("cookies")
		old := u.tools.cookies.cookies[0]
		u.editCookie(&old, old.Domain)
		shot("cookie-edit")
		u.modal = nil
		u.confirm("Clear cookies", "Delete all 2 cookies?", "Delete", true, func() {})
		shot("confirm")
		u.modal = nil
		u.closeToolScreen()

		u.toggleDevtools()
		u.tools.dev.tab = devConsole
		shot("console")
		u.tools.dev.tab = devNetwork
		if u.tools.dev.netOpen == nil {
			shot("network-closed")
		}
		n := u.engine.Network()
		u.tools.dev.netOpen[n[len(n)-1].ID] = true
		u.tools.dev.netList.Position.BeforeEnd = false
		shot("network")
		u.tools.dev.netOpen = nil
		u.tools.dev.tab = devPerformance
		h.frame()
		time.Sleep(500 * time.Millisecond)
		shot("performance")
		u.toggleDevtools()

		u.openEnvs()
		h.settle()
		shot("envs")
		u.envs = nil
		u.newRequest("")
		shot("new-request")
		u.modal = nil
		u.selected, p.section, u.tab = p.key, 1, TabTimeline
		if l := u.sends(p.key); len(l) > 0 {
			l[len(l)-1].open = true
		}
		shot("timeline")
		u.tab = TabBody
		u.openFind()
		u.extra.find.ed.SetText("cookie")
		shot("search")
		u.extra.find.open = false
		u.generateCode(p.key)
		u.waitOps()
		shot("code")
		u.modal = nil
		u.itemMenu(p.key)
		u.popup.at.X, u.popup.at.Y = 120, 200
		shot("menu")
		u.popup = nil
	}

	u.setPrefs(func(c *config.Preferences) { c.Theme = "light" })
	shotOf(t, "light-picker", PickerPreview("open", t.TempDir()))
	shotOf(t, "light-picker-new", PickerPreview("new", t.TempDir()))
	col := u.col
	u.col, u.openError = nil, "No collection here"
	h.shot(t, "light-welcome")
	u.col = col
	u.setPrefs(func(c *config.Preferences) { c.Theme, c.UIFont, c.CodeFont = "dark", 18, 20 })
	u.selected = p.key
	h.shot(t, "large-main")
	u.toggleDevtools()
	u.tools.dev.tab = devNetwork
	h.shot(t, "large-network")
	u.toggleDevtools()
	u.openPreferences()
	h.shot(t, "large-prefs")
	New(NewTheme(), u.engine, u.col.Root, nil, nil) // back to the default theme
}

func TestWindowsCertificatesPreferenceShowsOnWSLOnly(t *testing.T) {
	was := onWSL
	defer func() { onWSL = was }()
	count := map[bool]int{}
	for _, wsl := range []bool{false, true} {
		onWSL = func() bool { return wsl }
		h, _ := newLiveRequest(t)
		u := h.u
		dir := t.TempDir()
		u.cfg = config.Load(dir)
		u.applyPrefs()
		u.openPreferences()
		h.frame()
		if !u.tools.prefs.winCerts.Value {
			t.Fatal("trusting the Windows certificates is the default")
		}
		count[wsl] = u.tools.prefs.list.Position.Count
		if wsl && u.tools.prefs.list.Position.First != 0 {
			t.Skip("the list is scrolled")
		}
		if wsl {
			u.tools.prefs.winCerts.Value = false
			u.setPrefs(func(p *config.Preferences) { p.NoWindowsCerts = true })
			if !config.Load(dir).Prefs.NoWindowsCerts {
				t.Fatal("the choice is not kept")
			}
		}
	}
	if count[true] <= count[false] {
		t.Fatalf("rows drawn: %d off WSL, %d on WSL", count[false], count[true])
	}
}
