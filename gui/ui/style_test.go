package ui

import (
	"image"
	"image/color"
	"math"
	"testing"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// contrast is the WCAG ratio of two opaque colours, 1 to 21.
func contrast(a, b color.NRGBA) float64 {
	lum := func(c color.NRGBA) float64 {
		linear := func(v uint8) float64 {
			x := float64(v) / 255
			if x <= 0.04045 {
				return x / 12.92
			}
			return math.Pow((x+0.055)/1.055, 2.4)
		}
		return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// Both themes take the app icon's violet as their accent, and stay readable with it.
func TestThemesMatchTheIcon(t *testing.T) {
	t.Cleanup(func() { setColors(false) })
	for name, light := range map[string]bool{"dark": false, "light": true} {
		setColors(light)
		if c := colAccent; !(c.B > c.R && c.R > c.G) {
			t.Errorf("%s: accent %v is not violet", name, c)
		}
		for what, pair := range map[string][2]color.NRGBA{
			"text": {colFg, colBg}, "muted text": {colMuted, colPanel}, "accent": {colAccent, colBg},
			"on accent": {colOnAccent, colAccent}, "warning": {colWarn, colBg}, "pass": {colPass, colBg},
		} {
			if r := contrast(pair[0], pair[1]); r < 4.5 {
				t.Errorf("%s: %s has contrast %.2f", name, what, r)
			}
		}
	}
}

// The window draws its own title bar on Windows, so the icon has to be in it.
func TestTopBarShowsTheAppIcon(t *testing.T) {
	h := newHarness(t)
	var ops op.Ops
	var router input.Router
	h.u.Layout(layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(1200, 800)), Source: router.Source()})
	img := render(t, &ops, image.Pt(1200, 800))
	bright := 0 // the icon's white window; nothing else at the far left of the bar is white
	for y := 10; y < 40; y++ {
		for x := 12; x < 40; x++ {
			if r, g, b, _ := img.At(x, y).RGBA(); r > 0xf000 && g > 0xf000 && b > 0xf000 {
				bright++
			}
		}
	}
	if bright < 8 {
		t.Errorf("no icon at the left of the top bar (%d white pixels)", bright)
	}
}
