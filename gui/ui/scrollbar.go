package ui

import (
	"image"
	"reflect"
	"unsafe"
	"weak"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// widget.Editor scrolls its text itself but neither shows nor exposes where it is, so the
// scrollbar reads the offset and the text height from the editor's private fields. Gio is
// pinned in go.mod; TestEditorScrollbar fails if an upgrade renames them.

type editorScroll struct {
	off         reflect.Value // settable int: pixels scrolled
	total, view int           // heights of the text and of the visible area
}

func scrollOf(ed *widget.Editor) (editorScroll, bool) {
	text := reflect.ValueOf(ed).Elem().FieldByName("text")
	if !text.IsValid() {
		return editorScroll{}, false
	}
	field := func(path ...string) reflect.Value {
		v := text
		for _, name := range path {
			if v = v.FieldByName(name); !v.IsValid() {
				return v
			}
		}
		return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
	}
	off, total, view := field("scrollOff", "Y"), field("dims", "Size", "Y"), field("viewSize", "Y")
	if !off.IsValid() || !total.IsValid() || !view.IsValid() {
		return editorScroll{}, false
	}
	return editorScroll{off: off, total: int(total.Int()), view: int(view.Int())}, true
}

// editorBar draws a scrollbar over the right edge of an editor just laid out as size. It takes
// no room of its own, so the text never moves when it appears.
func (u *UI) editorBar(gtx C, ed *widget.Editor, size image.Point) {
	s, ok := scrollOf(ed)
	if !ok || s.total <= s.view || s.view <= 0 {
		return
	}
	bar := u.bars[weak.Make(ed)]
	if bar == nil {
		bar = &widget.Scrollbar{}
		u.bars[weak.Make(ed)] = bar
	}
	off := int(s.off.Int())
	start := float32(off) / float32(s.total)
	end := float32(off+s.view) / float32(s.total)

	style := material.Scrollbar(u.th, bar)
	width := gtx.Dp(style.Width())
	g := gtx
	g.Constraints = layout.Exact(image.Pt(width, size.Y))
	defer op.Offset(image.Pt(size.X-width+gtx.Dp(6), 0)).Push(gtx.Ops).Pop()
	style.Layout(g, layout.Vertical, start, min(end, 1))
	if d := bar.ScrollDistance(); d != 0 {
		s.off.SetInt(int64(max(min(off+int(d*float32(s.total)), s.total-s.view), 0)))
		gtx.Execute(op.InvalidateCmd{})
	}
}
