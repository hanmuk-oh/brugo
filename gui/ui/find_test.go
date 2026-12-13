package ui

import (
	"image"
	"slices"
	"strings"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
)

// bounds are where the areas picked by want were drawn, in window coordinates.
func (h *harness) bounds(want func(class semantic.ClassOp, description string) bool) []image.Rectangle {
	var out []image.Rectangle
	for _, n := range h.router.AppendSemantics(nil) {
		if want(n.Desc.Class, n.Desc.Description) {
			out = append(out, n.Desc.Bounds)
		}
	}
	return out
}

func (h *harness) editors() []image.Rectangle {
	return h.bounds(func(c semantic.ClassOp, _ string) bool { return c == semantic.Editor })
}

func (h *harness) findPanels() []image.Rectangle {
	return h.bounds(func(_ semantic.ClassOp, d string) bool { return d == findPanelName })
}

// pixels renders the current frame; nil without a GPU.
func (h *harness) pixels(t *testing.T) *image.RGBA {
	t.Helper()
	w, err := headless.NewWindow(1200, 800)
	if err != nil {
		return nil
	}
	defer w.Release()
	img := image.NewRGBA(image.Rect(0, 0, 1200, 800))
	if err := w.Frame(&h.ops); err != nil {
		t.Fatal(err)
	}
	if err := w.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	return img
}

func (h *harness) settleFind() {
	for range 4 {
		h.frame()
	}
}

func TestFindPanelFloatsOverText(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.method = "POST"
	d.setBodyMode("text")
	long := func(word string) string { return strings.Repeat(word+" ", 30) }
	body := func(word string) string {
		return long(word) + "\n" + long(word) + "\nalpha\n" + strings.Repeat("filler\n", 80) + "alpha"
	}
	d.body.SetText(body("{{v}}"))
	h.showSection(t, p, "body")
	h.click(500, 300, pointer.ButtonPrimary)
	h.settleFind()
	// The body editor is the tallest one.
	editor := func() image.Rectangle {
		all := h.editors()
		return slices.MaxFunc(all, func(a, b image.Rectangle) int { return a.Dy() - b.Dy() })
	}
	before := editor()

	h.press("F", key.ModShortcut)
	h.settleFind()
	panels := h.findPanels()
	if len(panels) != 1 {
		t.Fatalf("panels: %v", panels)
	}
	panel := panels[0]
	if got := editor(); got != before {
		t.Fatalf("opening the panel moved the text: %v -> %v", before, got)
	}
	if panel.Dx() > 300 || panel.Dy() > 36 || !panel.Overlaps(before) || before.Max.X-panel.Max.X > 20 {
		t.Fatalf("panel %v over editor %v", panel, before)
	}

	// Variables under the panel are not painted over it: it looks as it does over plain text.
	h.shot(t, "find-over-variables")
	over := h.pixels(t)
	d.body.SetText(body("zzzzz"))
	h.settleFind()
	plain := h.pixels(t)
	if over != nil {
		inner := panel.Inset(2)
		for y := inner.Min.Y; y < inner.Max.Y; y++ {
			for x := inner.Min.X; x < inner.Max.X; x++ {
				// Antialiasing may differ by a step between frames; a highlight differs by far more.
				a, b := over.RGBAAt(x, y), plain.RGBAAt(x, y)
				if near := func(p, q uint8) bool { return max(p, q)-min(p, q) <= 4 }; !near(a.R, b.R) || !near(a.G, b.G) || !near(a.B, b.B) {
					h.shot(t, "find-painted-over")
					t.Fatalf("the text shows through the panel at %d,%d", x, y)
				}
			}
		}
	}

	// A click on the panel doesn't reach the text under it.
	start, end := d.body.Selection()
	h.click(float32(panel.Min.X+1), float32(panel.Min.Y+1), pointer.ButtonPrimary)
	h.settleFind()
	if s, e := d.body.Selection(); s != start || e != end || h.router.Source().Focused(&d.body) {
		t.Fatalf("the click went through: %d,%d focused=%v", s, e, h.router.Source().Focused(&d.body))
	}

	// The current match is never under the panel, wherever in the text it is.
	d.body.SetText("x" + strings.Repeat(" ", 1) + long("abcde") + "alpha\n" + strings.Repeat("filler\n", 80) + long("abcde") + "alpha")
	u.find.query.SetText("alpha")
	clear := func(when string) {
		t.Helper()
		h.settleFind()
		panels := h.findPanels()
		hit := matchBounds(&d.body, u.find.matches[u.find.cur]).Add(editor().Min)
		if len(panels) != 1 || hit.Empty() || hit.Overlaps(panels[0]) {
			t.Fatalf("%s: match %v, panel %v", when, hit, panels)
		}
	}
	clear("first")
	u.find.step(1)
	clear("last")
	u.find.step(-1)
	clear("back to the first")

	// The first line, right under the panel: nothing to scroll, so the panel gives way.
	d.body.SetText(strings.Repeat(" ", 40) + strings.Repeat("abcdefghi ", 4) + "needle")
	u.find.query.SetText("needle")
	clear("first line")

	// A match that a jump back would put at the very top is scrolled down instead.
	d.body.SetText(strings.Repeat("filler\n", 40) + long("abcde") + "gamma\n" + strings.Repeat("filler\n", 80) + "gamma")
	u.find.query.SetText("gamma")
	clear("jump down")
	u.find.step(1)
	clear("further down")
	u.find.step(-1)
	clear("jump back")
	if got := h.findPanels()[0]; got.Min.Y != panel.Min.Y {
		t.Fatalf("the panel moved although the text could: %v, was %v", got, panel)
	}

	h.press(key.NameEscape, 0)
	h.settleFind()
	if len(h.findPanels()) != 0 || editor() != before {
		t.Fatalf("closing: %v %v", h.findPanels(), editor())
	}
}

func TestFindPanelFloatsOverResponse(t *testing.T) {
	srv := responseServer(t)
	h, p := newLiveRequest(t)
	u := h.u
	for _, path := range []string{"/json", "/big"} {
		h.send(t, p, srv.URL+path)
		h.settleFind()
		before := h.editors()
		h.press("F", key.ModShortcut|key.ModShift)
		h.settleFind()
		panels := h.findPanels()
		if len(panels) != 1 || panels[0].Dx() > 300 || panels[0].Dy() > 36 {
			t.Fatalf("%s: panels %v", path, panels)
		}
		if path == "/json" {
			after := h.editors()
			for _, r := range before {
				if !slices.Contains(after, r) {
					t.Fatalf("%s: opening the panel moved the text: %v -> %v", path, before, after)
				}
			}
			u.extra.find.ed.SetText("ada")
			h.settleFind()
			h.shot(t, "find-response")
		}
		h.press(key.NameEscape, 0)
		h.settleFind()
		if len(h.findPanels()) != 0 {
			t.Fatalf("%s: Esc didn't close it", path)
		}
	}
}
