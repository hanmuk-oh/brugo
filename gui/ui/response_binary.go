package ui

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"runtime/debug"
	"strings"
	"time"

	"golang.org/x/image/draw"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"
	_ "golang.org/x/image/bmp"
	_ "golang.org/x/image/webp"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Image preview and hex view.

// maxPixels bounds the memory a preview may take (4 bytes per pixel).
const maxPixels = 40 << 20

// maxPreviewSide is the longest side of a preview in pixels, whatever the window.
const maxPreviewSide = 2560

type imageView struct {
	of   *runner.Result
	src  paint.ImageOp
	info string
	err  string
}

func (v *imageView) load(r *runner.Result, window image.Point) {
	if v.of == r {
		return
	}
	*v = imageView{of: r}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(r.Bytes))
	if err != nil {
		v.err = "Can't decode this image: " + err.Error()
		return
	}
	v.info = fmt.Sprintf("%s · %d × %d", strings.ToUpper(format), cfg.Width, cfg.Height)
	if int64(cfg.Width)*int64(cfg.Height) > maxPixels {
		v.err = "Too large to preview. Use Download."
		return
	}
	img, _, err := image.Decode(bytes.NewReader(r.Bytes))
	if err != nil {
		v.err = "Can't decode this image: " + err.Error()
		return
	}
	// The preview keeps no more pixels than the window can show: the graphics driver holds on
	// to several times what a texture takes.
	previewSide := min(max(window.X, window.Y, 1024), maxPreviewSide)
	if side := max(cfg.Width, cfg.Height); side > previewSide {
		small := image.NewRGBA(image.Rect(0, 0, max(cfg.Width*previewSide/side, 1), max(cfg.Height*previewSide/side, 1)))
		draw.ApproxBiLinear.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
		time.AfterFunc(releaseAfter, debug.FreeOSMemory)
	}
	v.src = paint.NewImageOp(img)
}

// boxed is the bordered area the body views are drawn in.
func boxed(gtx C, w layout.Widget) D {
	return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return area(gtx, func(gtx C) D {
			gtx.Constraints.Min = gtx.Constraints.Max
			return w(gtx)
		})
	})
}

func (u *UI) imagePreview(gtx C, r *runner.Result) D {
	v := &u.extra.image
	v.load(r, u.winSize)
	return boxed(gtx, func(gtx C) D {
		if v.err != "" {
			return u.para(fsBody, v.err, colMuted, font.Font{})(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.para(fsSmall, v.info, colMuted, font.Font{})),
			layout.Rigid(vgap(8)),
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return widget.Image{Src: v.src, Fit: widget.ScaleDown, Scale: 1 / gtx.Metric.PxPerDp}.Layout(gtx)
			}),
		)
	})
}

// hexLine formats the n bytes at off as offset, hex and printable ASCII.
func hexLine(b []byte, off, n int) string {
	var s strings.Builder
	fmt.Fprintf(&s, "%08x ", off)
	for i := range n {
		if i%8 == 0 {
			s.WriteByte(' ')
		}
		if off+i < len(b) {
			fmt.Fprintf(&s, "%02x ", b[off+i])
		} else {
			s.WriteString("   ")
		}
	}
	s.WriteByte(' ')
	for _, c := range b[off:min(off+n, len(b))] {
		if c < 0x20 || c > 0x7e {
			c = '.'
		}
		s.WriteByte(c)
	}
	return s.String()
}

// hexDump is the whole view as text, cut off after limit bytes.
func hexDump(b []byte, n, limit int) string {
	var s strings.Builder
	for off := 0; off < min(len(b), limit); off += n {
		s.WriteString(hexLine(b, off, n) + "\n")
	}
	if len(b) > limit {
		fmt.Fprintf(&s, "… %d more bytes\n", len(b)-limit)
	}
	return s.String()
}

func (u *UI) hexView(gtx C, r *runner.Result) D {
	list := &u.extra.hexList
	list.Axis = layout.Vertical
	return boxed(gtx, func(gtx C) D {
		// As many bytes per line as fit without wrapping.
		wide := gtx
		wide.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
		_, sample := record(wide, u.monoLabel(hexLine(make([]byte, 16), 0, 16), colFg))
		n := 16
		if sample.Size.X > gtx.Constraints.Max.X {
			n = 8
		}
		return material.List(u.th, list).Layout(gtx, (len(r.Bytes)+n-1)/n, func(gtx C, i int) D {
			return u.monoLabel(hexLine(r.Bytes, i*n, n), colFg)(gtx)
		})
	})
}
