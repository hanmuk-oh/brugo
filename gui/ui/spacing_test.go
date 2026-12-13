package ui

import (
	"image"
	"image/color"
	"slices"
	"testing"
	"time"

	"gioui.org/font"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Windows' usual display scalings.
var scales = []float32{1, 1.25, 1.5}

func render(t *testing.T, ops *op.Ops, size image.Point) *image.RGBA {
	t.Helper()
	w, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip("no GPU:", err)
	}
	defer w.Release()
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := w.Frame(ops); err != nil {
		t.Fatal(err)
	}
	if err := w.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	return img
}

func near(a color.RGBA, b color.NRGBA) bool {
	d := func(p, q uint8) int { return max(int(p)-int(q), int(q)-int(p)) }
	return d(a.R, b.R) <= 3 && d(a.G, b.G) <= 3 && d(a.B, b.B) <= 3
}

// A border is a hairline of full colour wholly inside its box: nothing for a clip to cut off.
func TestFrameBorderIsCrispAndInside(t *testing.T) {
	for _, s := range scales {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: s, PxPerSp: s}}
		paint.Fill(&ops, colBg)
		box := image.Rect(10, 10, 10+gtx.Dp(60), 10+gtx.Dp(ctlH))
		off := op.Offset(box.Min).Push(&ops)
		frame(gtx, box.Size(), radCtl, colCtl, colFg)
		off.Pop()
		img := render(t, &ops, image.Pt(140, 80))
		w := gtx.Dp(1)
		mid := box.Min.Add(box.Size().Div(2))
		for _, side := range []struct {
			name      string
			edge, out image.Point // the outermost pixel of a side, and the step outwards
		}{
			{"top", image.Pt(mid.X, box.Min.Y), image.Pt(0, -1)},
			{"bottom", image.Pt(mid.X, box.Max.Y-1), image.Pt(0, 1)},
			{"left", image.Pt(box.Min.X, mid.Y), image.Pt(-1, 0)},
			{"right", image.Pt(box.Max.X-1, mid.Y), image.Pt(1, 0)},
		} {
			px := func(n int) color.RGBA { p := side.edge.Add(side.out.Mul(n)); return img.RGBAAt(p.X, p.Y) }
			if !near(px(1), colBg) {
				t.Errorf("x%v %s: painted outside the box: %v", s, side.name, px(1))
			}
			for i := range w {
				if !near(px(-i), colFg) {
					t.Errorf("x%v %s: pixel %d of the border is %v, not %v", s, side.name, i, px(-i), colFg)
				}
			}
			if !near(px(-w), colCtl) {
				t.Errorf("x%v %s: inside the border is %v, not the fill", s, side.name, px(-w))
			}
		}
	}
}

// at lays the window out at a display scaling; h.frame goes back to 1.
func (h *harness) at(s float32) (*op.Ops, image.Point) {
	ops, size := new(op.Ops), image.Pt(int(1200*s), int(800*s))
	for range 2 {
		ops.Reset()
		h.u.Layout(layout.Context{Ops: ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
			Constraints: layout.Exact(size), Source: h.router.Source()})
		h.router.Frame(ops)
	}
	return ops, size
}

func ink(c color.RGBA, bg color.NRGBA) bool {
	d := func(p, q uint8) int { return max(int(p)-int(q), int(q)-int(p)) }
	return max(d(c.R, bg.R), d(c.G, bg.G), d(c.B, bg.B)) > 50
}

// baseline is the row on which most glyphs in r end.
func baseline(img *image.RGBA, r image.Rectangle, bg color.NRGBA) int {
	r = r.Intersect(img.Bounds()) // outside the image is no ink
	count := map[int]int{}
	for x := r.Min.X; x < r.Max.X; x++ {
		for y := r.Max.Y - 1; y >= r.Min.Y; y-- {
			// solid ink only: the faint pixels of antialiasing blur where a glyph ends
			if ink(img.RGBAAt(x, y), bg) {
				count[y]++
				break
			}
		}
	}
	best := 0
	for y, n := range count {
		if n > count[best] || n == count[best] && y > best {
			best = y
		}
	}
	return best
}

// The texts of the status bar, links and labels alike, stand on one line.
func TestStatusBarBaseline(t *testing.T) {
	h, _ := newLiveRequest(t)
	for _, s := range scales {
		ops, size := h.at(s)
		img := render(t, ops, size)
		bar := int(float32(800-26) * s)
		items := h.bounds(func(c semantic.ClassOp, _ string) bool { return true })
		var lines []int
		var seen []image.Rectangle
		for _, r := range items {
			if r.Min.Y < bar || r.Dx() < int(20*s) || r.Dx() > int(400*s) || slices.Contains(seen, r) {
				continue
			}
			seen = append(seen, r)
			// the engine item starts with its dot, which is no glyph
			if r.Max.X > size.X-int(60*s) {
				r.Min.X += int(14 * s)
			}
			lines = append(lines, baseline(img, r, colPanel))
		}
		if len(lines) < 5 { // runtime vars, cookies, preferences, devtools, engine
			t.Fatalf("x%v: items %v", s, seen)
		}
		if slices.Min(lines) != slices.Max(lines) {
			t.Errorf("x%v: baselines %v of %v", s, lines, seen)
		}
	}
	h.frame()
}

// The Add button under a list stands apart from its last row, at every scaling.
func TestAddButtonGap(t *testing.T) {
	h := newHarness(t)
	rows := []*kvRow{newRow("res.status", "eq 200", true, nil)}
	var add widget.Clickable
	for _, s := range scales {
		var ops op.Ops
		var router input.Router
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
			Constraints: layout.Constraints{Max: image.Pt(int(400*s), int(300*s))}, Source: router.Source()}
		// Laid out alone: inside a scrolling list the router would not tell where things are.
		h.u.rowsTable(&rows, &add, 0.35, "", h.u.assertValue())(gtx)
		router.Frame(&ops)
		var field, button image.Rectangle
		for _, n := range router.AppendSemantics(nil) {
			switch b := n.Desc.Bounds; {
			case n.Desc.Class == semantic.Editor && field.Empty():
				field = b
			case n.Desc.Class == semantic.Button && b.Min.X < int(10*s):
				button = b
			}
		}
		if field.Empty() || button.Empty() {
			t.Fatalf("x%v: field %v, button %v", s, field, button)
		}
		// The text of the row's field is centred in a box ctlH high.
		rowBottom := (field.Min.Y+field.Max.Y)/2 + gtx.Dp(ctlH)/2
		if gap := button.Min.Y - rowBottom; gap < gtx.Dp(addGap)-1 || gap > gtx.Dp(addGap)+1 {
			t.Errorf("x%v: Add is %d px under the row, want %d", s, gap, gtx.Dp(addGap))
		}
	}
}

// Inline code and the words around it stand on one line.
func TestMarkdownBaseline(t *testing.T) {
	h := newHarness(t)
	for _, s := range scales {
		var ops op.Ops
		gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
			Constraints: layout.Constraints{Max: image.Pt(int(400*s), int(100*s))}}
		paint.Fill(&ops, colBg)
		h.u.flow(gtx, 14, parseInline("E `E` E", mdSpan{}))
		img := render(t, &ops, gtx.Constraints.Max)
		// the words are the runs of inked columns, more than 3dp apart
		var words []image.Rectangle
		last := -100
		for x := range gtx.Constraints.Max.X {
			for y := range gtx.Constraints.Max.Y {
				if ink(img.RGBAAt(x, y), colBg) {
					if x-last > int(3*s) {
						words = append(words, image.Rect(x, 0, x+1, gtx.Constraints.Max.Y))
					}
					words[len(words)-1].Max.X, last = x+1, x
					break
				}
			}
		}
		if len(words) != 3 {
			t.Fatalf("x%v: words at %v", s, words)
		}
		var lines []int
		for _, w := range words {
			lines = append(lines, baseline(img, w, colBg))
		}
		if slices.Min(lines) != slices.Max(lines) {
			t.Errorf("x%v: baselines %v", s, lines)
		}
	}
}

// A form's label stands on the line of the text beside it: input, check box, drop-down.
func TestFieldBaseline(t *testing.T) {
	h := newHarness(t)
	var ed widget.Editor
	ed.SetText("EEEE")
	var box widget.Bool
	var dd dropdown
	for _, s := range scales {
		for _, c := range []struct {
			name  string
			w     layout.Widget
			after float32 // where the value's text starts, after the label column
		}{
			{"input", h.u.line(&ed, ""), 4},
			{"check box", h.u.check(&box, "EEEE"), 20},
			{"drop-down", h.u.choice(&dd, "", []string{"EEEE"}, nil, "EEEE", func(string) {}), 4},
		} {
			var ops op.Ops
			gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
				Constraints: layout.Constraints{Max: image.Pt(int(400*s), int(100*s))}}
			paint.Fill(&ops, colBg)
			layout.Flex{Axis: layout.Vertical}.Layout(gtx, h.u.field("EEEE", c.w))
			img := render(t, &ops, gtx.Constraints.Max)
			col, from := gtx.Dp(140), gtx.Dp(140)+gtx.Dp(unit.Dp(c.after))
			label := baseline(img, image.Rect(0, 0, col, gtx.Constraints.Max.Y), colBg)
			value := baseline(img, image.Rect(from, 0, from+gtx.Dp(36), gtx.Constraints.Max.Y), colBg)
			if label != value {
				t.Errorf("x%v %s: label on %d, value on %d", s, c.name, label, value)
			}
		}
	}
}

// However narrow the response pane, its summary stays one line: facts are dropped, not wrapped.
func TestResponseSummaryIsOneLine(t *testing.T) {
	h := newHarness(t)
	r := &runner.Result{
		Status: 401, StatusText: "Unauthorized", DurationMs: 82, Size: 44,
		URL:    "http://127.0.0.1:8080/a/rather/long/path?with=a&query=string",
		Checks: []runner.Check{{Msg: "status is 200"}},
	}
	for _, s := range scales {
		height := func(width int) int {
			var ops op.Ops
			gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
				Constraints: layout.Constraints{Max: image.Pt(int(float32(width)*s), int(300*s))}}
			d := h.u.responseSummary(gtx, r, "sent 20:43:52")
			if d.Size.X > gtx.Constraints.Max.X {
				t.Errorf("x%v at %d dp: %d px wide", s, width, d.Size.X)
			}
			return d.Size.Y
		}
		line := height(1000)
		if line > int(30*s) {
			t.Fatalf("x%v: a wide summary is %d px high", s, line)
		}
		for width := 600; width >= 20; width -= 20 {
			if got := height(width); got > line {
				t.Errorf("x%v at %d dp: %d px high, one line is %d", s, width, got, line)
			}
		}
	}
}

// Interface text never wraps: a label, a button or a tab is as high in no room as in plenty.
func TestControlsKeepOneLine(t *testing.T) {
	h := newHarness(t)
	var b widget.Clickable
	const text = "a rather long name of several words"
	for _, s := range scales {
		for name, w := range map[string]layout.Widget{
			"label":     h.u.label(fsBody, text, colFg, font.Font{}),
			"button":    h.u.button(&b, text, false, true),
			"tab":       h.u.tabButton(&b, text, true),
			"check box": h.u.checkBox(new(widget.Bool), text),
		} {
			height := func(width int) int {
				var ops op.Ops
				gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
					Constraints: layout.Constraints{Max: image.Pt(int(float32(width)*s), int(300*s))}}
				return w(gtx).Size.Y
			}
			if wide, narrow := height(600), height(60); narrow > wide {
				t.Errorf("x%v %s: %d px high where narrow, %d where wide", s, name, narrow, wide)
			}
		}
	}
}

// The address, in the code font, stands on the line of the words in the controls beside it.
func TestAddressBaseline(t *testing.T) {
	h := newHarness(t)
	var ed widget.Editor
	ed.SetText("EEEE")
	for _, s := range scales {
		var lines []int
		for _, w := range []layout.Widget{
			func(gtx C) D { return h.u.label(fsBody, "EEEE", colFg, font.Font{})(gtx) },
			func(gtx C) D {
				e := material.Editor(h.u.th, &ed, "")
				e.TextSize, e.Font, e.Color = codeSp(13), monoFont, colFg
				return e.Layout(gtx)
			},
		} {
			var ops op.Ops
			gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: s, PxPerSp: s},
				Constraints: layout.Constraints{Max: image.Pt(int(300*s), int(100*s))}}
			paint.Fill(&ops, colBg)
			h.u.box(gtx, nil, w)
			img := render(t, &ops, gtx.Constraints.Max)
			in := gtx.Dp(6)
			lines = append(lines, baseline(img, image.Rect(in, in, gtx.Dp(60), gtx.Dp(ctlH)-in), colBg))
		}
		if lines[0] != lines[1] {
			t.Errorf("x%v: label on %d, address on %d", s, lines[0], lines[1])
		}
	}
}
