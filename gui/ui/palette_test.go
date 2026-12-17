package ui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"gioui.org/io/key"

	"github.com/hanmuk-oh/brugo/internal/config"
)

func TestCommandPalette(t *testing.T) {
	h := newHarness(t)
	u := h.u
	h.press("P", key.ModShortcut|key.ModShift)
	h.frame()
	if u.palette == nil || len(u.palette.shown) < 10 {
		t.Fatal("Ctrl+Shift+P did not open the palette")
	}
	u.palette.input.SetText(">toggle lay")
	h.frame()
	if len(u.palette.shown) == 0 || u.palette.shown[0].title != "Toggle Layout" {
		t.Fatalf("filter: %d", len(u.palette.shown))
	}
	h.shot(t, "palette")
	stacked := u.cfg.Stacked
	h.press(key.NameReturn, 0)
	if u.palette != nil || u.cfg.Stacked == stacked || u.Running() {
		t.Fatalf("Enter must run the command and close: %v %v", u.palette != nil, u.cfg.Stacked)
	}

	h.frame()
	h.press("K", key.ModShortcut)
	h.frame()
	u.palette.input.SetText("gtusr")
	h.frame()
	if len(u.palette.shown) == 0 || u.palette.shown[0].title != "Get user" {
		t.Fatalf("fuzzy request search: %+v", u.palette.shown)
	}
	h.press(key.NameReturn, 0)
	if u.selected != "users/get-user.yml" {
		t.Fatalf("selected %q", u.selected)
	}
	h.frame()
	h.press("P", key.ModShortcut)
	h.frame()
	if u.palette.input.Text() != ">" || u.palette.shown[0].title != "Open Collection…" {
		t.Fatalf("Ctrl+P starts with > and lists commands: %q %q", u.palette.input.Text(), u.palette.shown[0].title)
	}
	u.palette.input.SetText("")
	h.frame()
	if len(u.palette.shown) == 0 || u.palette.shown[0].title != "Login" {
		t.Fatalf("without the > it lists requests: %+v", u.palette.shown)
	}
	h.press(key.NameEscape, 0)
	if u.palette != nil {
		t.Fatal("Esc must close")
	}
}

func TestPromptVariables(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+r.Header.Get("X-Who")+" "+string(b))
	}))
	defer srv.Close()
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.method = "POST"
	d.url.SetText(srv.URL + "/{{?User id}}")
	d.headers = append(d.headers, newRow("X-Who", "{{?Your name}}", true, nil))
	d.setBodyMode("json")
	d.body.SetText(`{"id":"{{?User id}}"}`)
	h.frame()
	send := func() {
		h.press(key.NameReturn, key.ModShortcut)
		u.WaitRun()
		h.frame()
	}
	send()
	if u.modal == nil || len(got) != 0 {
		t.Fatalf("must ask before sending: modal=%v sent=%v %s", u.modal != nil, got, u.summary)
	}
	h.frame()
	h.shot(t, "prompt-vars")
	u.promptValues["User id"], u.promptValues["Your name"] = "42", "Ada"
	u.modal = nil
	h.frame()
	send()
	h.frame()
	if u.modal == nil {
		t.Fatal("asks every time")
	}
	u.submitModal() // the last answers are prefilled
	u.WaitRun()
	h.frame()
	if len(got) != 1 || got[0] != `/42 Ada {"id":"42"}` {
		t.Fatalf("sent %q (%s)", got, u.summary)
	}
	if strings.Contains(read(t, u.col.Root, "Ping.yml"), "Ada") {
		t.Fatal("answers must not be written to the file")
	}
}

func TestSessionKeepsUnsavedEdits(t *testing.T) {
	h, p := newLiveRequest(t)
	u := h.u
	u.cfg = config.Load(t.TempDir())
	p.draft.url.SetText("http://not-saved-yet")
	h.frame()
	u.SaveSession()

	again := &harness{u: New(NewTheme(), u.engine, u.col.Root, nil, u.cfg)}
	again.frame()
	again.u.waitOps()
	again.frame()
	q := again.u.pageFor("Ping.yml")
	if q == nil || q.draft == nil || q.draft.url.Text() != "http://not-saved-yet" || !q.draft.dirty {
		t.Fatalf("not restored: %+v %s", q, again.u.summary)
	}
	if b, _ := os.ReadFile(u.fileOf("Ping.yml")); strings.Contains(string(b), "not-saved-yet") {
		t.Fatal("restoring must not save")
	}
}

func TestSessionCoversEveryCollectionShown(t *testing.T) {
	h, p := newLiveRequest(t)
	u := h.u
	u.cfg = config.Load(t.TempDir())
	first := u.col.Root
	p.draft.url.SetText("http://first-unsaved")
	h.frame()

	out, err := u.engine.Call("newCollection", map[string]any{"parent": t.TempDir(), "name": "Second"})
	if err != nil {
		t.Fatal(err)
	}
	u.openGuarded(out["root"].(string))
	h.frame()
	if u.modal != nil || u.col.Root == first {
		t.Fatalf("switching keeps edits, so it must not ask: %+v", u.modal)
	}
	u.SaveSession()

	again := &harness{u: New(NewTheme(), u.engine, first, nil, u.cfg)}
	again.frame()
	again.u.waitOps()
	again.frame()
	q := again.u.pageFor("Ping.yml")
	if q == nil || q.draft == nil || q.draft.url.Text() != "http://first-unsaved" || !q.draft.dirty || len(again.u.pages) != 1 {
		t.Fatalf("not restored: %d tabs, %+v", len(again.u.pages), q)
	}
}

func TestRunnerAsksForPromptVariables(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.URL.Path)
	}))
	defer srv.Close()
	h, p := newLiveRequest(t)
	u := h.u
	p.draft.url.SetText(srv.URL + "/{{?id}}")
	h.frame()
	u.save(p)
	u.waitOps()
	u.RunAll()
	u.WaitRun()
	h.frame()
	if u.modal == nil || len(got) != 0 {
		t.Fatalf("the Runner must ask too: sent %v, %s", got, u.summary)
	}
	u.modal = nil
	u.promptValues["id"] = "7" // what the next dialog is prefilled with
	u.RunAll()
	u.WaitRun()
	h.frame()
	if u.modal == nil {
		t.Fatalf("asks again on the next run: %s", u.summary)
	}
	u.submitModal()
	u.WaitRun()
	h.frame()
	if len(got) == 0 || got[len(got)-1] != "/7" {
		t.Fatalf("sent %v (%s)", got, u.summary)
	}
}
