package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func testPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 160, 100))
	for y := range 100 {
		for x := range 160 {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y * 2), 200, 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

var blob = []byte{0, 1, 2, 0xff, 0xfe, 'h', 'i', 0x80, 0, 10, 13, 9, 7, 8, 200, 201, 202, 203}

const exact = "{\n\t\"id\": 12345678901234567890,\n\t\"name\": \"Ada\",\n\t\"friend\": \"ada\"\n}\n"

func responseServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(testPNG())
		case "/blob":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(blob)
		case "/big":
			w.Header().Set("Content-Type", "text/plain")
			io.WriteString(w, strings.Repeat("filler line\n", 40000)+strings.Repeat("x", 3000)+" needle\nlast\n")
		default:
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, exact)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// send runs the open request against url.
func (h *harness) send(t *testing.T, p *page, url string) *runner.Result {
	t.Helper()
	p.draft.url.SetText(url)
	h.frame()
	h.u.Run(p.key, false)
	h.u.WaitRun()
	h.frame()
	return h.u.results[p.key]
}

func TestResponseBytesAndViews(t *testing.T) {
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u := h.u

	r := h.send(t, p, srv.URL+"/json")
	if r == nil || string(r.Bytes) != exact || r.Size != len(exact) || isBinary(r) {
		t.Fatalf("json: %+v %s", r, u.summary)
	}
	h.shot(t, "resp-json")

	r = h.send(t, p, srv.URL+"/png")
	if r == nil || !bytes.Equal(r.Bytes, testPNG()) || !isBinary(r) || u.hexShown(r) || extensionFor(r) != "png" {
		t.Fatalf("png: %+v", r)
	}
	h.shot(t, "resp-image")
	if u.extra.image.err != "" || u.extra.image.info != "PNG · 160 × 100" {
		t.Fatalf("preview: %q %q", u.extra.image.info, u.extra.image.err)
	}
	u.extra.hex = true
	h.shot(t, "resp-image-hex")

	u.extra.hex = false
	r = h.send(t, p, srv.URL+"/blob")
	if r == nil || !bytes.Equal(r.Bytes, blob) || u.hexShown(r) || extensionFor(r) != "bin" {
		t.Fatalf("blob: %+v", r)
	}
	h.shot(t, "resp-binary")
	var opened []byte
	var openedPath string
	was := openFile
	openFile = func(path string) error {
		openedPath = path
		opened, _ = os.ReadFile(path)
		return nil
	}
	defer func() { openFile = was }()
	u.extra.openCardBtn.Click()
	h.frame()
	if !bytes.Equal(opened, blob) || filepath.Ext(openedPath) != ".bin" {
		t.Fatalf("opened %q: %v", openedPath, opened)
	}
	os.RemoveAll(filepath.Dir(openedPath))
	u.extra.hex = true
	h.shot(t, "resp-hex")
	u.cfg.Stacked = true
	h.shot(t, "resp-hex-stacked")
}

func TestHexLine(t *testing.T) {
	got := hexLine([]byte("AB\x00"), 0, 8)
	if want := "00000000  41 42 00                 AB."; got != want {
		t.Errorf("%q", got)
	}
}

func TestSearch(t *testing.T) {
	got := findMatches(splitChunked("Ada ada\n한글 ADA\n"), "ada")
	want := []match{{0, 0, 3}, {0, 4, 7}, {1, 3, 6}}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("match %d: %v", i, got[i])
		}
	}

	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u := h.u
	h.send(t, p, srv.URL+"/json")
	h.press("F", key.ModShortcut|key.ModShift)
	h.frame()
	f := &u.extra.find
	if !f.open || !h.router.Source().Focused(&f.ed) {
		t.Fatal("Ctrl+Shift+F must open and focus the search box")
	}
	f.ed.SetText("ADA")
	h.frame()
	if f.count() != "1 of 2" {
		t.Fatalf("count = %q", f.count())
	}
	h.press(key.NameReturn, 0)
	if f.count() != "2 of 2" {
		t.Fatalf("Enter: %q", f.count())
	}
	h.press(key.NameReturn, 0)
	h.press(key.NameReturn, key.ModShift)
	if f.count() != "2 of 2" || f.ed.Text() != "ADA" {
		t.Fatalf("Shift+Enter: %q %q", f.count(), f.ed.Text())
	}
	h.shot(t, "search")

	r := h.send(t, p, srv.URL+"/big")
	if r == nil || len(r.Body) <= maxHighlight {
		t.Fatal("not a big body")
	}
	f.ed.SetText("needle")
	h.frame()
	h.frame()
	h.frame()
	if f.count() != "1 of 1" || u.content.Position.First < 39000 {
		t.Fatalf("big body: %q, scrolled to line %d", f.count(), u.content.Position.First)
	}
	h.shot(t, "search-big")
	f.ed.SetText("nothing here")
	h.frame()
	if f.count() != "No matches" {
		t.Fatalf("count = %q", f.count())
	}
	h.press(key.NameEscape, 0)
	if f.open {
		t.Fatal("Esc must close the search")
	}
}

func TestDownload(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u := h.u
	h.send(t, p, srv.URL+"/json")
	u.download(p.key)
	want := filepath.Join(os.Getenv("HOME"), "Ping.json")
	if u.modal == nil || u.modal.field.Text() != want {
		t.Fatalf("default path: %+v", u.modal)
	}
	h.shot(t, "download")
	h.answer("")
	if got := read(t, want); got != exact {
		t.Fatalf("saved %q (%s)", got, u.summary)
	}
	u.download(p.key)
	if got := u.modal.field.Text(); !strings.HasSuffix(got, "Ping (2).json") {
		t.Fatalf("second default: %s", got)
	}
	h.answer(want) // existing file
	if u.modal == nil || !u.modal.danger {
		t.Fatal("overwriting must ask")
	}
}

func TestSaveExampleKeepsEditorInStep(t *testing.T) {
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.headers = append(d.headers, newRow("X-Keep", "me", true, nil))
	h.send(t, p, srv.URL+"/json")
	h.press("S", key.ModShortcut)
	u.waitOps()
	u.saveExample(p.key)
	if u.modal == nil || u.modal.field.Text() != "200 OK" {
		t.Fatalf("prompt: %+v", u.modal)
	}
	h.answer("First")
	if p.draft != d || d.dirty || d.diskChanged || !strings.Contains(u.summary, "1 in this request") {
		t.Fatalf("after saving: dirty=%v changed=%v %s", d.dirty, d.diskChanged, u.summary)
	}
	u.Focus()
	u.waitOps()
	if p.draft != d {
		t.Fatal("our own write must not reload the editor")
	}

	// A later save of the editor must not drop the example.
	d.docs.SetText("changed")
	h.frame()
	h.press("S", key.ModShortcut)
	u.waitOps()
	file := read(t, u.col.Root, "Ping.yml")
	for _, want := range []string{"examples:", "name: First", "status: 200", "12345678901234567890", "X-Keep", "changed", "type: json"} {
		if !strings.Contains(file, want) {
			t.Errorf("file is missing %q:\n%s", want, file)
		}
	}
	u.saveExample(p.key)
	h.answer("Second")
	if file = read(t, u.col.Root, "Ping.yml"); !strings.Contains(file, "name: First") || !strings.Contains(file, "name: Second") {
		t.Fatalf("two examples wanted (%s):\n%s", u.summary, file)
	}
}

func TestTimeline(t *testing.T) {
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.method = "POST"
	d.setBodyMode("json")
	d.body.SetText(`{"q":1}`)
	d.headers = append(d.headers, newRow("X-Trace", "abc", true, nil))
	h.send(t, p, srv.URL+"/json")
	r := h.send(t, p, "http://127.0.0.1:1/nothing")
	if r == nil || r.Status != 0 || r.Error == "" {
		t.Fatalf("a failed send must give a result: %+v %s", r, u.summary)
	}
	d.pre.SetText("bru.runner.skipRequest();")
	h.send(t, p, srv.URL+"/skipped")
	sends := u.sends(p.key)
	if len(sends) != 3 {
		t.Fatalf("%d sends", len(sends))
	}
	ok, failed, skipped := sends[0], sends[1], sends[2]
	if ok.status != 200 || ok.method != "POST" || ok.size != len(exact) || ok.body != `{"q":1}` || ok.at.IsZero() {
		t.Fatalf("first: %+v", ok)
	}
	if !strings.Contains(u.timelineText(p.key), "200 OK") {
		t.Fatal(u.timelineText(p.key))
	}
	ok.open = true
	text := u.timelineText(p.key)
	if !strings.Contains(text, "X-Trace: abc") || !strings.Contains(text, `"q": 1`) {
		t.Fatal(text)
	}
	if failed.outcome() != "No response" || failed.errMsg == "" || skipped.outcome() != "Not sent" {
		t.Fatalf("%q %q %q", failed.outcome(), failed.errMsg, skipped.outcome())
	}
	if u.results[p.key].Error == "" {
		t.Fatal("a skipped request must leave the last response up")
	}
	u.SetTab(TabTimeline)
	h.shot(t, "timeline")

	u.renameItem(p.key)
	h.answer("Pong")
	h.frame()
	u.waitOps()
	if len(u.sends("Pong.yml")) != 3 || len(u.sends("Ping.yml")) != 0 {
		t.Fatal("history must follow a rename")
	}
}

// The toolbar measures its buttons before laying them out; real clicks must still arrive.
func TestToolbarClicks(t *testing.T) {
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u := h.u
	h.send(t, p, srv.URL+"/json")
	h.click(851, 219, pointer.ButtonPrimary)
	if !u.resp.raw {
		t.Fatal("Raw")
	}
	h.click(1068, 219, pointer.ButtonPrimary)
	if u.modal == nil || u.modal.title != "Save as example" {
		t.Fatalf("Save example: %+v", u.modal)
	}
	u.modal = nil
	h.frame() // the dialog is gone from the screen
	h.click(1010, 192, pointer.ButtonPrimary)
	if u.tab != TabHistory {
		t.Fatal("History tab")
	}
	h.shot(t, "history-live")
}

func TestResponseXMLIsIndentedAndRawStaysAsSent(t *testing.T) {
	var v respView
	r := &runner.Result{Body: `<a><b>1</b></a>`, Raw: `<a><b>1</b></a>`}
	v.show(r)
	if v.lang != langXML || v.pretty != "<a>\n  <b>1</b>\n</a>" {
		t.Fatalf("lang %d, shown %q", v.lang, v.pretty)
	}
	if r.Raw != `<a><b>1</b></a>` {
		t.Fatalf("raw changed: %q", r.Raw)
	}
}
