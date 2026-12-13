package ui

import (
	"image/color"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/layout"

	"gioui.org/io/key"
)

// envHarness is a live collection with a temp workspace and a request that reports the variables
// it was sent with.
type envHarness struct {
	*harness
	t    *testing.T
	ws   string
	mu   sync.Mutex
	seen string
}

func newEnvHarness(t *testing.T) *envHarness {
	t.Helper()
	ws := t.TempDir()
	writeFile(t, filepath.Join(ws, "workspace.yml"), "opencollection: 1.0.0\ninfo:\n  name: ws\n  type: workspace\n")
	t.Setenv("BRUGO_WORKSPACE", ws)
	h := &envHarness{t: t, ws: ws}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		h.mu.Lock()
		h.seen = string(b)
		h.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	h.harness = liveHarness(t)
	writeFile(t, filepath.Join(h.u.col.Root, "echo.yml"), "info:\n  name: echo\n  type: http\n  seq: 1\n\n"+
		"http:\n  method: POST\n  url: "+srv.URL+"\n  body:\n    type: text\n"+
		"    data: \"{{a}}|{{token}}|{{g}}|{{process.env.DOT}}\"\n")
	h.u.reload()
	return h
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (h *envHarness) wait() {
	h.u.waitOps()
	h.frame()
}

func (h *envHarness) sent() string {
	h.u.Run("echo.yml", false)
	h.u.WaitRun()
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.seen
}

func (h *envHarness) envFile(name string) string {
	return filepath.Join(h.u.col.Root, "environments", name)
}

func (h *envHarness) add(name, value string, secret bool) {
	r := newEnvRow("", nil, true, secret)
	r.key.SetText(name)
	r.val.SetText(value)
	d := h.u.envs.draft
	d.rows = append(d.rows, r)
}

func (h *envHarness) save() {
	h.u.saveEnv()
	h.wait()
}

func TestEnvCreateEditRenameCloneDelete(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	u.openEnvs()
	u.newEnv()
	h.answer("local")
	h.wait()
	if !slices.Equal(u.col.Envs, []string{"local"}) || u.envs.name != "local" || u.envs.draft == nil {
		t.Fatalf("create: %v %q %s", u.col.Envs, u.envs.name, u.summary)
	}
	u.setEnv(0)
	h.add("a", "one", false)
	h.add("token", "s3cret", true)
	h.save()
	text := readFile(t, h.envFile("local.yml"))
	if !strings.Contains(text, "value: one") || !strings.Contains(text, "secret: true") || strings.Contains(text, "s3cret") {
		t.Fatalf("saved:\n%s\n%s", text, u.summary)
	}
	if u.envs.dirty() {
		t.Fatal("still dirty after save")
	}
	if got := h.sent(); !strings.HasPrefix(got, "one|s3cret|") {
		t.Fatalf("sent %q", got)
	}
	// The active environment's new value is used by the next run, and the secret stays.
	u.envs.draft.rows[0].val.SetText("two")
	h.save()
	if got := h.sent(); !strings.HasPrefix(got, "two|s3cret|") {
		t.Fatalf("after save sent %q", got)
	}
	u.envs.draft.rows[0].on.Value = false
	h.save()
	if got := h.sent(); !strings.HasPrefix(got, "{{a}}|") {
		t.Fatalf("disabled var sent %q", got)
	}
	u.envs.draft.rows[0].on.Value = true
	h.save()

	u.cloneEnv()
	h.answer("")
	h.wait()
	if u.envs.name != "local copy" || u.env() != "local" || !strings.Contains(readFile(t, h.envFile("local copy.yml")), "name: local copy") {
		t.Fatalf("clone: %q active %q %s", u.envs.name, u.env(), u.summary)
	}
	u.showEnvTab(envCollection, "local")
	h.wait()
	u.renameEnv()
	h.answer("prod")
	h.wait()
	if u.env() != "prod" || u.cfg.Envs[u.col.Root] != "prod" || !strings.Contains(readFile(t, h.envFile("prod.yml")), "name: prod") {
		t.Fatalf("rename: active %q %v %s", u.env(), u.col.Envs, u.summary)
	}
	if got := h.sent(); !strings.HasPrefix(got, "two|s3cret|") {
		t.Fatalf("after rename sent %q", got)
	}
	u.renameEnv()
	h.answer("local copy")
	h.wait()
	if u.env() != "prod" || !strings.Contains(u.summary, "already exists") {
		t.Fatalf("rename over another: %q %s", u.env(), u.summary)
	}
	u.newEnv()
	h.answer("../x")
	h.wait()
	if !strings.Contains(u.summary, "file name") {
		t.Fatalf("bad name: %s", u.summary)
	}

	u.deleteEnv()
	if u.modal == nil || !u.modal.danger {
		t.Fatal("delete must ask first")
	}
	h.answer("")
	h.wait()
	if u.env() != "" || !slices.Equal(u.col.Envs, []string{"local copy"}) {
		t.Fatalf("delete: active %q %v %s", u.env(), u.col.Envs, u.summary)
	}
	if got := h.sent(); !strings.HasPrefix(got, "{{a}}|") {
		t.Fatalf("after delete sent %q", got)
	}
}

func TestEnvKeepsWhatItDoesNotEdit(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	writeFile(t, h.envFile("x.yml"), `name: x
color: "#ff0000"
# about the file
custom: kept
variables:
  - name: n
    value:
      type: number
      data: "5"
    note: mine # why
  - name: hand
    secret: true
    value: typed-by-hand
  - name: a
    value: old
    other: 1
  - name: multi
    value: |-
      one
      two
`)
	u.reload()
	u.openEnvs()
	h.wait()
	d := u.envs.draft
	if d == nil || len(d.rows) != 4 {
		t.Fatalf("read: %s %s", u.envs.failed, u.summary)
	}
	if u.envs.dirty() {
		t.Fatal("dirty right after reading")
	}
	d.rows[2].val.SetText("new")
	h.save()
	text := readFile(t, h.envFile("x.yml"))
	for _, want := range []string{"# about the file", "custom: kept", "color: \"#ff0000\"", "note: mine # why",
		"data: \"5\"", "value: typed-by-hand", "value: new", "other: 1", "one\n      two"} {
		if !strings.Contains(text, want) {
			t.Errorf("lost %q:\n%s", want, text)
		}
	}

	// Another program changes the file under unsaved edits.
	u.envs.draft.rows[2].val.SetText("mine")
	writeFile(t, h.envFile("x.yml"), "name: x\nvariables:\n  - name: a\n    value: theirs\n")
	h.save()
	if u.modal == nil || u.modal.title != "File changed on disk" {
		t.Fatalf("no conflict: %s", u.summary)
	}
	h.press(key.NameEscape, 0)
	if !strings.Contains(readFile(t, h.envFile("x.yml")), "theirs") || !u.envs.dirty() {
		t.Fatal("cancel must keep both versions")
	}
	h.save()
	h.answer("")
	h.wait()
	if !strings.Contains(readFile(t, h.envFile("x.yml")), "value: mine") || u.envs.dirty() {
		t.Fatalf("overwrite: %s", u.summary)
	}
}

func TestEnvUnsavedEditsAreNotDroppedSilently(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	writeFile(t, h.envFile("a.yml"), "name: a\nvariables:\n  - name: k\n    value: v\n")
	writeFile(t, h.envFile("b.yml"), "name: b\n")
	u.reload()
	u.openEnvs()
	h.wait()
	u.envs.draft.rows[0].val.SetText("changed")
	for name, leave := range map[string]func(){
		"Esc":   func() { h.press(key.NameEscape, 0) },
		"open":  func() { u.openGuarded(u.col.Root) },
		"close": u.closeEnvs,
		"new":   u.newEnv,
	} {
		leave()
		if u.modal == nil || u.modal.title != "Unsaved changes" || u.envs == nil {
			t.Fatalf("%s did not ask", name)
		}
		h.press(key.NameEscape, 0)
		h.frame() // the shortcuts are declared again once the dialog is gone
		if !u.envs.dirty() {
			t.Fatalf("%s: cancel lost the edit", name)
		}
	}
	h.press("S", key.ModShortcut)
	h.wait()
	if !strings.Contains(readFile(t, h.envFile("a.yml")), "changed") {
		t.Fatalf("Ctrl+S: %s", u.summary)
	}
	u.envs.draft.rows[0].secret.Value = true
	h.save()
	if u.modal == nil || u.modal.title != "Make secret?" {
		t.Fatal("removing a value from disk must ask")
	}
	h.press(key.NameEscape, 0)
	h.press(key.NameEscape, 0) // close the screen
	h.answer("")
	if u.envs != nil {
		t.Fatal("discard did not close")
	}
}

func TestGlobalEnvEditor(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	u.openEnvs()
	u.showEnvTab(envGlobal, "")
	u.newEnv()
	h.answer("dev")
	h.wait()
	u.setGlobalEnv(0)
	h.add("g", "glob", false)
	h.add("token", "gs", true)
	h.save()
	if got := h.sent(); got != "{{a}}|gs|glob|{{process.env.DOT}}" {
		t.Fatalf("sent %q (%s)", got, u.summary)
	}
	u.renameEnv()
	h.answer("qa")
	h.wait()
	if u.globalEnv() != "qa" || u.cfg.GlobalEnv != "qa" {
		t.Fatalf("rename: %q %s", u.globalEnv(), u.summary)
	}
	u.cloneEnv()
	h.answer("")
	h.wait()
	u.deleteEnv()
	h.answer("")
	h.wait()
	if !slices.Equal(u.globalEnvs, []string{"qa"}) || u.globalEnv() != "qa" {
		t.Fatalf("delete: %v %q %s", u.globalEnvs, u.globalEnv(), u.summary)
	}
	if !strings.Contains(readFile(t, filepath.Join(h.ws, "environments", "qa.yml")), "value: glob") {
		t.Fatal("not in the workspace")
	}
}

func TestDotEnvEditor(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	path := filepath.Join(u.col.Root, ".env")
	u.openEnvs()
	u.showEnvTab(envDotEnv, "")
	if u.envs.dot == nil || u.envs.dot.exists {
		t.Fatal("expected no .env yet")
	}
	u.setRaw(true)
	u.envs.dot.text.SetText("DOT=first\n")
	u.saveEnv()
	h.wait()
	if got := h.sent(); !strings.HasSuffix(got, "|first") {
		t.Fatalf("after create sent %q (%s)", got, u.summary)
	}
	writeFile(t, path, "DOT=crlf\r\n# c\r\n")
	u.checkEnvDisk()
	u.envs.dot.text.SetText("DOT=second\n# c\n")
	u.saveEnv()
	h.wait()
	if got := readFile(t, path); got != "DOT=second\r\n# c\r\n" {
		t.Fatalf("file = %q", got)
	}
	if got := h.sent(); !strings.HasSuffix(got, "|second") {
		t.Fatalf("after save sent %q", got)
	}
}

func TestShotEnvs(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	writeFile(t, h.envFile("local.yml"), "name: local\nvariables:\n  - name: baseUrl\n    value: http://127.0.0.1:8799\n"+
		"  - name: token\n    secret: true\n  - name: off\n    value: \"42\"\n    disabled: true\n")
	writeFile(t, h.envFile("broken.yml"), "name: broken\n")
	u.reload()
	h.frame()
	h.shot(t, "topbar")
	u.openEnvs()
	u.showEnvTab(envCollection, "local")
	h.wait()
	h.shot(t, "env")
	u.envs.draft.rows[1].val.SetText("abcdef")
	h.shot(t, "env-dirty")
	u.closeEnvs()
	h.shot(t, "env-discard")
	h.answer("")
	u.openEnvs()
	u.showEnvTab(envGlobal, "")
	h.shot(t, "env-global-empty")
	u.showEnvTab(envDotEnv, "")
	h.shot(t, "dotenv")
	u.workspace = ""
	u.showEnvTab(envGlobal, "")
	h.shot(t, "env-noworkspace")
}

// The .env button ends the top bar whether or not there is a file: greyed without one.
func TestDotEnvButton(t *testing.T) {
	h := newEnvHarness(t)
	u := h.u
	path := filepath.Join(u.col.Root, ".env")
	tint := func() color.NRGBA {
		u.dotEnvSeen = time.Time{} // look at the disk again now
		return u.dotEnvTint(layout.Context{Now: time.Now()})
	}
	// The last thing in the bar: its right edge is the bar's padding.
	click := func() {
		u.envs = nil
		h.frame()
		h.click(1200-12-15, 24, pointer.ButtonPrimary)
		h.wait()
	}

	if tint() != colFaint {
		t.Fatal("no .env, but the button isn't greyed")
	}
	h.shot(t, "dotenv-button-none")
	click()
	if u.envs == nil || u.envs.tab != envDotEnv || u.envs.dot == nil || u.envs.dot.exists {
		t.Fatalf("didn't open an empty .env editor: %+v", u.envs)
	}
	if n := len(u.envs.dot.doc.rows()); n != 0 {
		t.Fatalf("%d rows without a file", n)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("opening the editor created the file:", err)
	}
	h.shot(t, "dotenv-empty")
	u.saveEnv()
	h.wait()
	if _, err := os.Stat(path); err != nil {
		t.Fatal("saving must create the file:", err)
	}
	if tint() != colAccent {
		t.Fatal(".env created here, but the button is still greyed")
	}

	// A file made or removed outside the app.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if tint() != colFaint {
		t.Fatal("removed .env, but the button is still lit")
	}
	writeFile(t, path, "A=1\n")
	if tint() != colAccent {
		t.Fatal(".env made elsewhere, but the button is greyed")
	}
	click()
	if u.envs == nil || u.envs.tab != envDotEnv || !u.envs.dot.exists || len(u.envs.dot.doc.rows()) != 1 {
		t.Fatalf("didn't open the file: %+v", u.envs)
	}
	h.shot(t, "dotenv-button-file")
}
