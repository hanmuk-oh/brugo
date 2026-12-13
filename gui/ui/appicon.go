package ui

import (
	"bytes"
	_ "embed"
	"image"
	"image/png"

	"gioui.org/layout"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// The app's icon, for the top bar: on Windows brugo draws its own title bar.
//
//go:embed appicon.png
var appIconPNG []byte

var appIcon = func() paint.ImageOp {
	img, err := png.Decode(bytes.NewReader(appIconPNG))
	if err != nil {
		panic(err) // built in
	}
	op := paint.NewImageOp(img)
	op.Filter = paint.FilterLinear
	return op
}()

const appIconSize = unit.Dp(24)

func appIconMark(gtx C) D {
	size := gtx.Dp(appIconSize)
	gtx.Constraints = layout.Exact(image.Pt(size, size))
	return widget.Image{Src: appIcon, Fit: widget.Contain}.Layout(gtx)
}
