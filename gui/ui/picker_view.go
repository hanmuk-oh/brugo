package ui

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// pickerView draws a picker; it owns the theme because each window needs its own text shaper.
type pickerView struct {
	*UI // widget helpers only (label, button, input)
	p   *picker
}

func newPickerView(p *picker) pickerView {
	return pickerView{UI: &UI{th: NewTheme()}, p: p}
}

// PickerPreview returns the file browser's layout for headless snapshots ("open" or "new").
func PickerPreview(mode, start string) func(C) D {
	m := pickOpen
	if mode == "new" {
		m = pickNew
	}
	v := newPickerView(newPicker(m, start, nil))
	if m == pickNew {
		v.p.nameEd.SetText("My API")
	} else if len(v.p.entries) > 0 {
		v.p.selected = 0
	}
	return v.layout
}

func (v pickerView) title() string {
	switch v.p.mode {
	case pickFolder:
		return "Choose a Folder"
	case pickFile, pickAny:
		return "Choose a File"
	case pickNew:
		return "New Collection"
	}
	return "Open Collection"
}

func (v pickerView) layout(gtx C) D {
	p := v.p
	scaleText(&gtx)
	p.drain()
	v.handle(gtx)
	fill(gtx, colBg)
	f := &v.UI.frame
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			call, dims := record(gtx, v.header)
			if f.own {
				f.dragArea(gtx, dims.Size)
			}
			call.Add(gtx.Ops)
			return dims
		}),
		layout.Rigid(hline),
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{}.Layout(gtx,
				layout.Rigid(v.rail),
				layout.Rigid(vline),
				layout.Flexed(1, v.browser),
			)
		}),
		layout.Rigid(hline),
		layout.Rigid(v.footer),
	)
	if f.own { // no frame of the system's: an edge of our own, which can be grabbed to resize
		w, h := float32(dims.Size.X), float32(dims.Size.Y)
		box(gtx.Ops, 0, 0, w, 1, colBorder)
		box(gtx.Ops, 0, h-1, w, h, colBorder)
		box(gtx.Ops, 0, 0, 1, h, colBorder)
		box(gtx.Ops, w-1, 0, w, h, colBorder)
		f.resizeEdges(gtx)
	}
	return dims
}

// frameless takes the system's frame off this window on Wayland, as for the main window; the
// header then moves it and the edges size it. On X11 it keeps the window manager's frame: a
// window without one was left behind, black, after it closed.
func (v pickerView) frameless(w *app.Window, e event.Event) {
	if os.Getenv("BRUGO_NATIVE_FRAME") != "" {
		return
	}
	f := &v.UI.frame
	if h := FrameHooks.Wayland; h != nil && h(e) {
		w.Option(app.Decorated(false))
		f.own = true
	}
}

// handle processes keys, editor submits and buttons before drawing.
func (v pickerView) handle(gtx C) {
	p := v.p
	if !p.focused {
		p.focused = true
		if p.mode == pickNew {
			gtx.Execute(key.FocusCmd{Tag: &p.nameEd})
		}
	}
	filters := []event.Filter{
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameReturn},
		key.Filter{Name: key.NameUpArrow, Optional: key.ModAlt},
		key.Filter{Name: key.NameDownArrow},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == key.NameEscape:
			p.closed = true
		case e.Name == key.NameReturn:
			p.accept()
		case e.Name == key.NameUpArrow && e.Modifiers.Contain(key.ModAlt):
			p.up()
		case e.Name == key.NameUpArrow:
			p.move(-1)
			p.list.ScrollTo(max(p.selected-3, 0))
		case e.Name == key.NameDownArrow:
			p.move(1)
			p.list.ScrollTo(max(p.selected-3, 0))
		}
	}
	for {
		ev, ok := p.pathEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			p.cd(strings.TrimSpace(p.pathEd.Text()))
		}
	}
	for {
		ev, ok := p.nameEd.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			p.accept()
		}
	}
	if p.browseBtn.Clicked(gtx) {
		p.browseNative()
	}
	if p.upBtn.Clicked(gtx) {
		p.up()
	}
	for _, pl := range p.places {
		if pl.click.Clicked(gtx) {
			p.cd(pl.path)
		}
	}
	if p.okBtn.Clicked(gtx) {
		p.accept()
	}
	if p.cancel.Clicked(gtx) {
		p.closed = true
	}
}

func (v pickerView) header(gtx C) D {
	p := v.p
	fill(gtx, colPanel)
	sub := "Choose a folder that contains a collection"
	switch p.mode {
	case pickNew:
		sub = "Name it, then choose where to create it"
	case pickFolder:
		sub = "Select a folder, or open the one you want and press Choose folder"
	case pickFile:
		sub = "Postman, Insomnia, OpenAPI, WSDL or Bruno export"
	case pickAny:
		sub = "Double-click a file to use it"
	}
	return layout.Inset{Top: 16, Bottom: 14, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(v.label(fsTitle, v.title(), colFg, boldFont)),
			layout.Rigid(vgap(3)),
			layout.Rigid(v.label(fsBody, sub, colMuted, font.Font{})),
			layout.Rigid(func(gtx C) D {
				if p.mode != pickNew {
					return D{}
				}
				return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
					return v.input(gtx, &p.nameEd, "Collection name")
				})
			}),
			layout.Rigid(vgap(12)),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(v.buttonWith(&p.upBtn, arrowUp, "Up", false, filepath.Dir(p.dir) != p.dir)),
					layout.Rigid(gap(8)),
					layout.Flexed(1, func(gtx C) D { return v.input(gtx, &p.pathEd, "Folder path") }),
					layout.Rigid(func(gtx C) D {
						if !hasNativePicker {
							return D{}
						}
						return layout.Inset{Left: 8}.Layout(gtx, v.button(&p.browseBtn, "Browse…", false, !p.browsing))
					}),
				)
			}),
		)
	})
}

func (v pickerView) rail(gtx C) D {
	w := gtx.Dp(168)
	gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
	fill(gtx, colPanel)
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		items := []layout.FlexChild{
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 8, Top: 4, Bottom: 6}.Layout(gtx, v.label(fsCaption, "PLACES", colMuted, boldFont))
			}),
		}
		for _, pl := range v.p.places {
			items = append(items, layout.Rigid(func(gtx C) D {
				return row(gtx, &pl.click, pl.path == v.p.dir, 7, func(gtx C) D {
					l := material.Label(v.th, fsBody, pl.name)
					l.Color, l.MaxLines = colFg, 1
					return l.Layout(gtx)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	})
}

func (v pickerView) browser(gtx C) D {
	p := v.p
	if p.scrollToStart {
		p.scrollToStart = false
		p.list.Position = layout.Position{}
	}
	return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
		if len(p.entries) == 0 {
			return layout.Center.Layout(gtx, v.label(fsBody, "Nothing to show here", colMuted, font.Font{}))
		}
		return material.List(v.th, &p.list).Layout(gtx, len(p.entries), func(gtx C, i int) D {
			if i >= len(p.entries) { // a double-click changed folder mid-frame
				return D{}
			}
			e := p.entries[i]
			for {
				c, ok := e.click.Update(gtx)
				if !ok {
					break
				}
				p.selected, p.err = i, ""
				if c.NumClicks >= 2 {
					p.doubleClick(e)
					gtx.Execute(op.InvalidateCmd{})
				}
			}
			return row(gtx, &e.click, p.selected == i, 8, func(gtx C) D {
				col := colMuted
				if e.collection {
					col = colAccent
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if e.file {
							return icon(20, fileIcon(col))(gtx)
						}
						return icon(20, folderIcon(col))(gtx)
					}),
					layout.Rigid(gap(12)),
					layout.Flexed(1, func(gtx C) D {
						l := material.Label(v.th, fsBody, e.name)
						l.Color, l.MaxLines = colFg, 1
						if e.collection {
							l.Font = boldFont
						}
						return l.Layout(gtx)
					}),
					layout.Rigid(func(gtx C) D {
						if !e.collection {
							return D{}
						}
						return badge(gtx, v.th, "COLLECTION")
					}),
				)
			})
		})
	})
}

func (v pickerView) footer(gtx C) D {
	p := v.p
	fill(gtx, colPanel)
	return layout.Inset{Top: 12, Bottom: 12, Left: 20, Right: 20}.Layout(gtx, func(gtx C) D {
		msg, col := "", colMuted
		switch {
		case p.err != "":
			msg, col = p.err, colFail
		case p.mode == pickNew && strings.TrimSpace(p.nameEd.Text()) != "":
			msg = "Creates " + filepath.Join(p.dir, strings.TrimSpace(p.nameEd.Text()))
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				l := material.Label(v.th, fsBody, msg)
				l.Color, l.MaxLines = col, 2
				return l.Layout(gtx)
			}),
			layout.Rigid(gap(12)),
			layout.Rigid(v.button(&p.cancel, "Cancel", false, true)),
			layout.Rigid(gap(8)),
			layout.Rigid(v.button(&p.okBtn, p.okLabel(), true, !p.creating)),
		)
	})
}

// ---- drawing helpers

// row is a rounded, hoverable, selectable list line.
func row(gtx C, c *widget.Clickable, selected bool, pad unit.Dp, w layout.Widget) D {
	return c.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		m := op.Record(gtx.Ops)
		dims := layout.Inset{Top: pad, Bottom: pad, Left: 10, Right: 10}.Layout(gtx, w)
		call := m.Stop()
		bg := color.NRGBA{}
		switch {
		case selected:
			bg = colRow
		case c.Hovered():
			bg = colHover
		}
		rounded(gtx, dims.Size, radCtl, bg)
		if selected {
			bar := image.Rect(0, gtx.Dp(6), gtx.Dp(3), dims.Size.Y-gtx.Dp(6))
			paint.FillShape(gtx.Ops, colAccent, clip.UniformRRect(bar, gtx.Dp(1)).Op(gtx.Ops))
		}
		call.Add(gtx.Ops)
		return dims
	})
}

func rounded(gtx C, size image.Point, r unit.Dp, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(r)).Op(gtx.Ops))
}

// card draws w on a rounded background.
func card(gtx C, bg color.NRGBA, r unit.Dp, w layout.Widget) D {
	m := op.Record(gtx.Ops)
	dims := w(gtx)
	call := m.Stop()
	rounded(gtx, dims.Size, r, bg)
	call.Add(gtx.Ops)
	return dims
}

func badge(gtx C, th *material.Theme, txt string) D {
	bg := colAccent
	bg.A = 0x30
	return card(gtx, bg, radSm, func(gtx C) D {
		return layout.Inset{Top: 3, Bottom: 3, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
			l := material.Label(th, fsCaption, txt)
			l.Color, l.Font = colAccent, boldFont
			return l.Layout(gtx)
		})
	})
}

func icon(size unit.Dp, draw func(gtx C, px int)) layout.Widget {
	return func(gtx C) D {
		px := gtx.Dp(size)
		draw(gtx, px)
		return D{Size: image.Pt(px, px)}
	}
}

// fileIcon draws a page of text.
func fileIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		page := image.Rect(px/5, px/10, px-px/5, px-px/10)
		paint.FillShape(gtx.Ops, c, clip.UniformRRect(page, max(px/10, 1)).Op(gtx.Ops))
		for _, y := range []int{3, 5, 7} {
			line := image.Rect(px/3, px*y/10, px-px/3, px*y/10+max(px/16, 1))
			paint.FillShape(gtx.Ops, colBg, clip.Rect(line).Op())
		}
	}
}

// folderIcon draws a folder: a tabbed back and a slightly lighter front.
func folderIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		back := c
		back.A = 0x90
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(f32.Pt(s*0.05, s*0.18))
		path.LineTo(f32.Pt(s*0.40, s*0.18))
		path.LineTo(f32.Pt(s*0.52, s*0.30))
		path.LineTo(f32.Pt(s*0.95, s*0.30))
		path.LineTo(f32.Pt(s*0.95, s*0.84))
		path.LineTo(f32.Pt(s*0.05, s*0.84))
		path.Close()
		paint.FillShape(gtx.Ops, back, clip.Outline{Path: path.End()}.Op())
		front := image.Rect(int(s*0.05), int(s*0.40), int(s*0.95), int(s*0.84))
		paint.FillShape(gtx.Ops, c, clip.UniformRRect(front, max(px/14, 1)).Op(gtx.Ops))
	}
}
