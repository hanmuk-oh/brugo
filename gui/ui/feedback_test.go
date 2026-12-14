package ui

import (
	"slices"
	"strings"
	"testing"
	"weak"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
)

// Fails if a Gio upgrade moves the private fields the scrollbar reads.
func TestEditorScrollbar(t *testing.T) {
	h, p := newLiveRequest(t)
	d := p.draft
	d.method = "POST"
	d.setBodyMode("json")
	d.body.SetText("[\n" + strings.Repeat("  \"a long line of the body\",\n", 200) + "]")
	h.showSection(t, p, "body")
	h.frame()
	h.shot(t, "scroll-body")
	s, ok := scrollOf(&d.body)
	if !ok || s.total <= s.view || s.view <= 0 {
		t.Fatalf("scroll state: %v total %d view %d", ok, s.total, s.view)
	}
	s.off.SetInt(int64(s.total - s.view))
	h.frame()
	h.shot(t, "scroll-body-end")
	if now, _ := scrollOf(&d.body); int(now.off.Int()) != s.total-s.view {
		t.Fatalf("offset not kept: %d", now.off.Int())
	}
}

func TestCloseSeveralTabs(t *testing.T) {
	h := newHarness(t)
	u := h.u
	var files []string
	for _, n := range u.col.Nodes {
		if !n.IsDir && len(files) < 4 {
			files = append(files, n.Rel)
		}
	}
	for _, f := range files {
		u.selected = f
		h.frame()
	}
	keep := u.pages[1]
	u.tabMenu(keep)
	h.frame()
	h.shot(t, "tab-menu")
	labels := []string{}
	for _, it := range u.popup.items {
		labels = append(labels, it.label)
	}
	if want := []string{"Close", "Close others", "Close to the right", "Close saved", "Close all", revealLabel()}; !slices.Equal(labels, want) {
		t.Fatalf("menu: %v", labels)
	}
	u.popup.items[1].action()
	u.popup = nil
	if len(u.pages) != 1 || u.pages[0] != keep || u.selected != keep.key {
		t.Fatalf("close others: %d tabs, %q", len(u.pages), u.selected)
	}
}

func TestRunnerFolders(t *testing.T) {
	s := &runnerScreen{}
	for _, rel := range []string{"a/one", "a/b/two", "c/three", "four"} {
		p := &runPick{rel: rel}
		p.on.Value = true
		s.picks = append(s.picks, p)
	}
	names := func() []string {
		var out []string
		for _, r := range s.treeRows(s.picks) {
			if r.pick != nil {
				out = append(out, r.pick.rel)
			} else {
				out = append(out, r.folder+"/")
			}
		}
		return out
	}
	if got, want := names(), []string{"a/", "a/one", "a/b/", "a/b/two", "c/", "c/three", "four"}; !slices.Equal(got, want) {
		t.Fatalf("rows: %v", got)
	}
	if got := s.under(s.picks, "a"); len(got) != 2 {
		t.Fatalf("under a: %d", len(got))
	}
	s.folder("a").closed = true
	if got, want := names(), []string{"a/", "c/", "c/three", "four"}; !slices.Equal(got, want) {
		t.Fatalf("closed: %v", got)
	}
}

func TestTabsScrollSideways(t *testing.T) {
	h := newHarness(t)
	u := h.u
	u.cfg.Stacked = false
	for _, n := range u.col.Nodes {
		if !n.IsDir {
			u.selected = n.Rel
			h.frame()
		}
	}
	for range 2 {
		u.selected = u.pages[0].key
		h.frame()
	}
	if u.strip.off != 0 {
		t.Fatalf("first tab active, scrolled %d", u.strip.off)
	}
	h.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(600, 68), Scroll: f32.Pt(0, 120)})
	h.frame()
	h.frame()
	if u.strip.off == 0 {
		t.Fatal("the wheel didn't move the tabs")
	}
}

// The × sits under the area that listens for right-clicks, which must let clicks through.
func TestTabCloseClick(t *testing.T) {
	h := newHarness(t)
	u := h.u
	for _, rel := range []string{"auth/login.yml", "health.yml"} {
		u.selected = rel
		h.frame()
	}
	left := float32(333) // the strip starts right of the sidebar
	w := float32(u.pages[0].width)
	h.click(left+20, 68, pointer.ButtonPrimary)
	if u.selected != "auth/login.yml" {
		t.Fatalf("click on a tab selected %q", u.selected)
	}
	h.click(left+w-14, 68, pointer.ButtonPrimary)
	if len(u.pages) != 1 || u.pages[0].key != "health.yml" {
		t.Fatalf("× closed nothing: %d tabs", len(u.pages))
	}
}

func TestZoom(t *testing.T) {
	h := newHarness(t)
	u := h.u
	h.press("=", key.ModShortcut)
	h.press("=", key.ModShortcut)
	if u.zoom() != 1.2 {
		t.Fatalf("zoom in: %v (%s)", u.zoom(), u.summary)
	}
	h.shot(t, "zoom-120")
	h.press("-", key.ModShortcut)
	h.press("-", key.ModShortcut)
	h.press("-", key.ModShortcut)
	if u.zoom() != 0.9 {
		t.Fatalf("zoom out: %v", u.zoom())
	}
	h.press("0", key.ModShortcut)
	if u.zoom() != 1 || u.cfg.Zoom != 0 {
		t.Fatalf("reset: %v", u.zoom())
	}
	h.router.Queue(key.Event{Name: key.NameCtrl, State: key.Press})
	h.frame()
	h.frame()
	h.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(600, 400), Scroll: f32.Pt(0, -120), Modifiers: key.ModCtrl})
	h.frame()
	if u.zoom() != 1.1 {
		t.Fatalf("ctrl+wheel: %v", u.zoom())
	}
}

// With its own frame the window moves by the empty part of the top bar, not by its controls.
func TestOwnWindowFrame(t *testing.T) {
	h := newHarness(t)
	u := h.u
	u.UseOwnFrame()
	h.frame()
	h.shot(t, "frame")
	moves := func(x, y float32) bool {
		a, ok := h.router.ActionAt(f32.Pt(x, y))
		return ok && a == system.ActionMove
	}
	if !moves(600, 20) || !moves(600, 3) {
		t.Fatal("the empty part of the bar doesn't drag the window")
	}
	if moves(132, 24) { // the Open button
		t.Fatal("a button drags the window")
	}
	if moves(600, 400) {
		t.Fatal("the content drags the window")
	}
	h.click(1200-23, 20, pointer.ButtonPrimary) // close
	if a := u.TakeWindowAction(); a != system.ActionClose {
		t.Fatalf("close button: %v", a)
	}
	h.click(1200-69, 20, pointer.ButtonPrimary)
	if a := u.TakeWindowAction(); a != system.ActionMaximize {
		t.Fatalf("maximize button: %v", a)
	}
}

func TestFindInTextAreas(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.method = "POST"
	d.setBodyMode("json")
	d.body.SetText("{\n  \"alpha\": 1,\n" + strings.Repeat("  \"x\": 0,\n", 80) + "  \"alpha\": 2\n}")
	h.showSection(t, p, "body")
	h.click(500, 300, pointer.ButtonPrimary) // into the body editor
	h.press("F", key.ModShortcut)
	h.frame()
	if u.find.on != &d.body {
		t.Fatalf("Ctrl+F opened %p, the body is %p", u.find.on, &d.body)
	}
	u.find.query.SetText("alpha")
	h.frame()
	h.frame()
	if len(u.find.matches) != 2 {
		t.Fatalf("matches: %v", u.find.matches)
	}
	h.press(key.NameReturn, 0)
	h.frame()
	h.frame()
	h.shot(t, "find-body")
	if got := d.body.SelectedText(); got != "alpha" || u.find.cur != 1 {
		t.Fatalf("second match not selected: %q %d", got, u.find.cur)
	}
	h.press(key.NameEscape, 0)
	if u.find.on != nil {
		t.Fatal("Esc didn't close it")
	}
}

func TestTextViewsKeepColoursAndSelect(t *testing.T) {
	h := newHarness(t)
	u := h.u
	var tv textView
	build := func() [][]seg { return plainLines([]string{"name: Ada", "tab\there"}, true) }
	u.setText(&tv, "1", false, build)
	if got := tv.ed.Text(); got != "name: Ada\ntab    here" {
		t.Fatalf("%q", got)
	}
	spans := u.spans[weak.Make(&tv.ed)].spans
	if len(spans) != 1 || spans[0].start != 0 || spans[0].end != 6 {
		t.Fatalf("spans: %+v", spans)
	}
	tv.ed.SetCaret(0, 9)
	if tv.ed.SelectedText() != "name: Ada" || !tv.ed.ReadOnly {
		t.Fatal("not selectable")
	}
}
