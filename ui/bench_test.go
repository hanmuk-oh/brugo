package ui

import (
	"image"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// BenchmarkRenderFrame measures layout + GPU render of a full 1280x800 frame.
func BenchmarkRenderFrame(b *testing.B) {
	h := newHarness(b)
	win, err := headless.NewWindow(1280, 800)
	if err != nil {
		b.Skip("no headless GPU:", err)
	}
	defer win.Release()
	var ops op.Ops
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
			Constraints: layout.Exact(image.Pt(1280, 800)), Source: h.router.Source()}
		h.u.Layout(gtx)
		if err := win.Frame(gtx.Ops); err != nil {
			b.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		_ = win.Screenshot(img) // forces the frame to actually finish
	}
}
