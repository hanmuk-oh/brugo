package ui

import (
	"image"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/widget"
)

// popup returns where the completion list and the caret's line are.
func (h *harness) popup(t *testing.T) (list, caret image.Rectangle) {
	t.Helper()
	named := func(name string) image.Rectangle {
		all := h.bounds(func(_ semantic.ClassOp, d string) bool { return d == name })
		if len(all) != 1 {
			t.Fatalf("%s: %v (open=%v)", name, all, h.u.complete.open)
		}
		return all[0]
	}
	return named(completionPanelName), named(caretName)
}

func TestCompletionSize(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	window := image.Rect(0, 0, 1200, 800)
	typeInto := func(ed *widget.Editor, before, typed string) {
		t.Helper()
		u.complete.close()
		ed.SetText(before)
		ed.SetCaret(ed.Len(), ed.Len())
		h.router.Source().Execute(key.FocusCmd{Tag: ed})
		h.frame()
		h.frame()
		ed.Insert(typed)
		h.frame()
		u.waitOps()
		h.frame()
		h.frame()
	}

	// As wide as the rows, not as the editor, and steady while moving through them.
	h.showSection(t, p, "script")
	typeInto(&d.pre, "", "bru.get")
	list, caret := h.popup(t)
	if list.Dx() < 180 || list.Dx() > 420 {
		t.Fatalf("width %d for %v", list.Dx(), labels(u.complete.items))
	}
	if list.Min.Y != caret.Max.Y || len(u.complete.items) < 3 {
		t.Fatalf("list %v under caret %v, %d items", list, caret, len(u.complete.items))
	}
	h.shot(t, "complete-size")
	for range len(u.complete.items) {
		h.press(key.NameDownArrow, 0)
		h.frame()
		if now, _ := h.popup(t); now != list {
			t.Fatalf("item %d: the list moved or resized: %v -> %v", u.complete.sel, list, now)
		}
	}

	// Fewer rows, lower list; at most eight and then it scrolls.
	short := list.Dy()
	d.pre.Insert("EnvN")
	h.frame()
	h.frame()
	if now, _ := h.popup(t); len(u.complete.items) != 1 || now.Dy() >= short {
		t.Fatalf("%d items: %v, was %d high", len(u.complete.items), now, short)
	}

	h.showSection(t, p, "body")
	d.setBodyMode("text")
	h.frame()
	for i := range 40 {
		d.preVars = append(d.preVars, newRow("v"+strings.Repeat("x", i%3), "1", true, nil))
		d.preVars[len(d.preVars)-1].key.SetText("var" + strings.Repeat("x", i))
	}

	// Near the bottom of the window it opens above the caret.
	typeInto(&d.body, strings.Repeat("\n", 200), "{{")
	list, caret = h.popup(t)
	if list.Max.Y != caret.Min.Y || !list.In(window) {
		t.Fatalf("bottom: list %v, caret %v", list, caret)
	}
	if list.Dy() > 8*30+60 {
		t.Fatalf("more than eight rows: %v", list)
	}
	h.shot(t, "complete-up")

	// A caret at the right edge of the window pushes the list to the left.
	d.url.SetText("")
	h.showSection(t, p, "params")
	typeInto(&d.url, "http://x/"+strings.Repeat("a", 400), "{{")
	list, caret = h.popup(t)
	if !list.In(window) || list.Max.X > window.Max.X-8 {
		t.Fatalf("right: list %v, caret %v", list, caret)
	}
	h.shot(t, "complete-right")
}

// A field inside a scrolling list gets the popup too, under it.
func TestCompletionInScrollingRows(t *testing.T) {
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.preVars = append(d.preVars, newRow("myVar", "hello", true, nil))
	d.headers = append(d.headers, newRow("X-Who", "", true, nil))
	h.showSection(t, p, "headers")
	value := &d.headers[len(d.headers)-1].val
	h.router.Source().Execute(key.FocusCmd{Tag: value})
	h.frame()
	h.frame()
	value.Insert("{{myV")
	h.frame()
	u.waitOps()
	h.frame()
	h.frame()
	list, caret := h.popup(t)
	if caret.Min.Y < 150 || list.Min.Y != caret.Max.Y || caret.Min.X < 320 {
		t.Fatalf("list %v, caret %v", list, caret)
	}
	h.shot(t, "complete-row")
}
