package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// shot writes the current frame to $BRUGO_SHOT/name.png; a no-op without BRUGO_SHOT.
// $BRUGO_SCALES ("1,1.25,1.5") adds name@1.25.png and so on: the same window at Windows'
// display scaling, which is the same layout in dp on more pixels.
func (h *harness) shot(t *testing.T, name string) {
	t.Helper()
	dir := os.Getenv("BRUGO_SHOT")
	if dir == "" {
		return
	}
	h.frame()
	h.frame()
	h.snap(t, &h.ops, image.Pt(1200, 800), filepath.Join(dir, name+".png"))
	for _, v := range strings.Split(os.Getenv("BRUGO_SCALES"), ",") {
		s, err := strconv.ParseFloat(v, 32)
		if err != nil || s == 1 {
			continue
		}
		size := image.Pt(int(1200*s), int(800*s))
		var ops op.Ops
		for range 2 {
			ops.Reset()
			h.u.Layout(layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: float32(s), PxPerSp: float32(s)},
				Constraints: layout.Exact(size), Source: h.router.Source()})
		}
		h.snap(t, &ops, size, filepath.Join(dir, name+"@"+v+".png"))
		h.frame() // back to the size the clicks of the test are written for
		h.frame()
	}
	if os.Getenv("BRUGO_NARROW") == "" {
		return
	}
	// A 900x600 window at 150%, with the divider dragged to either end.
	split := h.u.cfg.Split
	for suffix, ratio := range map[string]float32{"~n": 0.99, "~m": 0.01} {
		h.u.cfg.Split = ratio
		size := image.Pt(900, 600)
		var ops op.Ops
		for range 2 {
			ops.Reset()
			h.u.Layout(layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1.5, PxPerSp: 1.5},
				Constraints: layout.Exact(size), Source: h.router.Source()})
		}
		h.snap(t, &ops, size, filepath.Join(dir, name+suffix+".png"))
	}
	h.u.cfg.Split = split
	h.frame()
	h.frame()
}

func (h *harness) snap(t *testing.T, ops *op.Ops, size image.Point, path string) {
	t.Helper()
	w, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Skip("no GPU for screenshots:", err)
	}
	defer w.Release()
	img := image.NewRGBA(image.Rectangle{Max: size})
	if err := w.Frame(ops); err != nil {
		t.Fatal(err)
	}
	if err := w.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestShotSidebar(t *testing.T) {
	h := newHarness(t)
	h.click(100, 200, pointer.ButtonSecondary)
	h.shot(t, "menu")
	h.u.popup = nil
	h.u.newRequest("users")
	h.shot(t, "prompt")
}
