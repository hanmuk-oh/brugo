package ui

// The vector icons, so that none depends on what a font happens to hold.

import (
	"image"
	"image/color"
	"math"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
)

func stroked(gtx C, c color.NRGBA, width float32, build func(p *clip.Path)) {
	var p clip.Path
	p.Begin(gtx.Ops)
	build(&p)
	paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: max(width, 1)}.Op())
}

func plusIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		stroked(gtx, c, s*0.13, func(p *clip.Path) {
			p.MoveTo(f32.Pt(s*0.15, s*0.5))
			p.LineTo(f32.Pt(s*0.85, s*0.5))
			p.MoveTo(f32.Pt(s*0.5, s*0.15))
			p.LineTo(f32.Pt(s*0.5, s*0.85))
		})
	}
}

// filterIcon draws a funnel.
func filterIcon(c color.NRGBA) func(C, int) {
	return shape(c, pts(0.06, 0.12, 0.94, 0.12, 0.62, 0.52, 0.62, 0.92, 0.38, 0.77, 0.38, 0.52))
}

// searchIcon draws a magnifier: a lens and its handle.
func searchIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		lens := image.Rect(int(s*0.1), int(s*0.1), int(s*0.7+0.5), int(s*0.7+0.5))
		paint.FillShape(gtx.Ops, c, clip.Stroke{Path: clip.Ellipse(lens).Path(gtx.Ops), Width: max(s*0.11, 1)}.Op())
		stroked(gtx, c, s*0.13, func(p *clip.Path) {
			p.MoveTo(f32.Pt(s*0.62, s*0.62))
			p.LineTo(f32.Pt(s*0.9, s*0.9))
		})
	}
}

// lines draws an icon made of open strokes. Each polyline is in units of the icon's size.
func strokeIcon(c color.NRGBA, width float32, polys ...[]f32.Point) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		stroked(gtx, c, s*width, func(p *clip.Path) {
			for _, pts := range polys {
				p.MoveTo(pts[0].Mul(s))
				for _, pt := range pts[1:] {
					p.LineTo(pt.Mul(s))
				}
			}
		})
	}
}

func pts(v ...float32) []f32.Point {
	out := make([]f32.Point, len(v)/2)
	for i := range out {
		out[i] = f32.Pt(v[2*i], v[2*i+1])
	}
	return out
}

// shape fills a closed polygon given in units of the icon's size.
func shape(c color.NRGBA, poly []f32.Point) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		var p clip.Path
		p.Begin(gtx.Ops)
		p.MoveTo(poly[0].Mul(s))
		for _, pt := range poly[1:] {
			p.LineTo(pt.Mul(s))
		}
		p.Close()
		paint.FillShape(gtx.Ops, c, clip.Outline{Path: p.End()}.Op())
	}
}

const chevronWidth = 0.14

func chevronDown(c color.NRGBA) func(C, int) {
	return strokeIcon(c, chevronWidth, pts(0.18, 0.34, 0.5, 0.66, 0.82, 0.34))
}

func chevronRight(c color.NRGBA) func(C, int) {
	return strokeIcon(c, chevronWidth, pts(0.34, 0.18, 0.66, 0.5, 0.34, 0.82))
}

func chevronLeft(c color.NRGBA) func(C, int) {
	return strokeIcon(c, chevronWidth, pts(0.66, 0.18, 0.34, 0.5, 0.66, 0.82))
}

func closeIcon(c color.NRGBA) func(C, int) {
	return strokeIcon(c, 0.13, pts(0.2, 0.2, 0.8, 0.8), pts(0.8, 0.2, 0.2, 0.8))
}

func checkIcon(c color.NRGBA) func(C, int) {
	return strokeIcon(c, 0.15, pts(0.14, 0.53, 0.4, 0.77, 0.87, 0.27))
}

func minusIcon(c color.NRGBA) func(C, int) {
	return strokeIcon(c, 0.18, pts(0.12, 0.5, 0.88, 0.5))
}

func arrowUp(c color.NRGBA) func(C, int) {
	return strokeIcon(c, 0.13, pts(0.5, 0.86, 0.5, 0.16), pts(0.2, 0.45, 0.5, 0.15, 0.8, 0.45))
}

func arrowDown(c color.NRGBA) func(C, int) {
	return strokeIcon(c, 0.13, pts(0.5, 0.14, 0.5, 0.84), pts(0.2, 0.55, 0.5, 0.85, 0.8, 0.55))
}

func arrowLeft(c color.NRGBA) func(C, int) {
	return strokeIcon(c, 0.13, pts(0.86, 0.5, 0.16, 0.5), pts(0.45, 0.2, 0.15, 0.5, 0.45, 0.8))
}

func playIcon(c color.NRGBA) func(C, int) { return shape(c, pts(0.22, 0.1, 0.9, 0.5, 0.22, 0.9)) }

// moreIcon is three dots in a row.
func moreIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		r := max(int(s*0.1+0.5), 1)
		for _, x := range []float32{0.16, 0.5, 0.84} {
			mid := image.Pt(int(s*x+0.5), px/2)
			paint.FillShape(gtx.Ops, c, clip.Ellipse(image.Rectangle{Min: mid.Sub(image.Pt(r, r)), Max: mid.Add(image.Pt(r, r))}).Op(gtx.Ops))
		}
	}
}

// dotEnvIcon is a page with a folded corner and a NAME=value line on it.
func dotEnvIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		strokeIcon(c, 0.09,
			pts(0.6, 0.07, 0.18, 0.07, 0.18, 0.93, 0.82, 0.93, 0.82, 0.29, 0.6, 0.07, 0.6, 0.29, 0.82, 0.29),
			pts(0.32, 0.55, 0.68, 0.55),
			pts(0.32, 0.73, 0.68, 0.73),
		)(gtx, px)
	}
}

// dotIcon is a filled circle: something unsaved, running or connected.
func dotIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		paint.FillShape(gtx.Ops, c, clip.Ellipse(image.Rect(0, 0, px, px)).Op(gtx.Ops))
	}
}

// dot is a small round marker.
func (u *UI) dot(c color.NRGBA) layout.Widget { return icon(7, dotIcon(c)) }

// spinnerIcon is a turning arc; the frame it shows follows the clock.
func spinnerIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		turn := float64(gtx.Now.UnixMilli()%900) / 900 * 2 * math.Pi
		at := func(a float64) f32.Point {
			return f32.Pt(s/2+s*0.38*float32(math.Cos(a)), s/2+s*0.38*float32(math.Sin(a)))
		}
		stroked(gtx, c, s*0.16, func(p *clip.Path) {
			p.MoveTo(at(turn))
			for i := 1; i <= 16; i++ {
				p.LineTo(at(turn + float64(i)/16*1.5*math.Pi))
			}
		})
	}
}

// iconButton is a square button showing only an icon.
func (u *UI) iconButton(b *widget.Clickable, draw glyphFn) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Min = image.Point{}
		return u.push(b, "", btnStyle{lead: draw}, true)(gtx)
	}
}
