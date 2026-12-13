package ui

import (
	"image"
	"image/color"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// Narrowing the tree by method and tag: the funnel beside the filter box opens a panel, and
// what is ticked stays in a line under the box once the panel is closed.

type filterUI struct {
	picked      collection.Filter
	filterOpen  bool
	filterBtn   widget.Clickable
	filterClear widget.Clickable
	methodChips map[string]*widget.Clickable
	pickedChips map[string]*widget.Clickable
	pickedList  widget.List
	tagBoxes    map[string]*widget.Bool
	tagSearch   widget.Editor
	tagList     widget.List
}

// manyTags is from how many tags on the panel has its own search box.
const manyTags = 9

// filtering reports whether the tree shows a selection rather than the whole collection.
func (u *UI) filtering() bool {
	return strings.TrimSpace(u.filter.Text()) != "" || u.picked.Active()
}

func (u *UI) toggleMethod(m string) { u.picked.ToggleMethod(m) }
func (u *UI) toggleTag(tag string)  { u.picked.ToggleTag(tag) }

// keyed is the widget of m for key, made on first use.
func keyed[W any](m *map[string]*W, key string) *W {
	if *m == nil {
		*m = map[string]*W{}
	}
	w := (*m)[key]
	if w == nil {
		w = new(W)
		(*m)[key] = w
	}
	return w
}

// pill is a small clickable card, with an × where pressing it removes what it names.
func (u *UI) pill(b *widget.Clickable, txt string, fg, bg color.NRGBA, removes bool) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Right: 4, Bottom: 4}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			return b.Layout(gtx, func(gtx C) D {
				pointer.CursorPointer.Add(gtx.Ops)
				return card(gtx, bg, radCtl, func(gtx C) D {
					return layout.Inset{Top: 3, Bottom: 3, Left: 8, Right: 8}.Layout(gtx, func(gtx C) D {
						label := u.label(fsSmall, txt, fg, font.Font{})
						if !removes {
							return label(gtx)
						}
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(label), layout.Rigid(gap(6)), layout.Rigid(icon(8, closeIcon(fg))))
					})
				})
			})
		})
	}
}

// clearLink unticks everything.
func (u *UI) clearLink(gtx C) D {
	if u.filterClear.Clicked(gtx) {
		u.picked.Clear()
		gtx.Execute(op.InvalidateCmd{})
	}
	gtx.Constraints.Min = image.Point{}
	return u.filterClear.Layout(gtx, func(gtx C) D {
		pointer.CursorPointer.Add(gtx.Ops)
		return layout.Inset{Left: 4, Right: 4, Bottom: 4, Top: 3}.Layout(gtx, u.label(fsSmall, "Clear", colAccent, boldFont))
	})
}

// filterArea is what stands between the filter box and the tree.
func (u *UI) filterArea(gtx C) D {
	switch {
	case u.filterOpen:
		return layout.Inset{Left: 8, Right: 8, Bottom: 6}.Layout(gtx, u.filterPanel)
	case u.picked.Active():
		return layout.Inset{Left: 8, Right: 8, Bottom: 2}.Layout(gtx, u.pickedBar)
	}
	return D{}
}

// pickedBar is what is ticked, each to be removed with a press.
func (u *UI) pickedBar(gtx C) D {
	picked := u.picked.Picked()
	for _, name := range picked {
		if keyed(&u.pickedChips, name).Clicked(gtx) {
			u.picked.Drop(name)
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	gtx.Constraints.Min.Y = 0
	u.pickedList.Axis = layout.Horizontal
	return material.List(u.th, &u.pickedList).Layout(gtx, len(picked)+1, func(gtx C, i int) D {
		if i == len(picked) {
			return u.clearLink(gtx)
		}
		return u.pill(keyed(&u.pickedChips, picked[i]), picked[i], colFg, colRow, true)(gtx)
	})
}

// filterPanel is the methods and tags to tick.
func (u *UI) filterPanel(gtx C) D {
	var methods []layout.Widget
	if u.col != nil {
		for _, m := range collection.Methods(u.col.Nodes) {
			b := keyed(&u.methodChips, m.Method)
			if b.Clicked(gtx) {
				u.toggleMethod(m.Method)
				gtx.Execute(op.InvalidateCmd{})
			}
			fg, bg := methodColor(m.Method), colRow
			if u.picked.HasMethod(m.Method) {
				fg, bg = colOnAccent, colAccent
			}
			methods = append(methods, u.pill(b, m.Method+" "+strconv.Itoa(m.N), fg, bg, false))
		}
	}
	title := func(txt string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 3, Bottom: 5}.Layout(gtx, u.label(fsSmall, txt, colMuted, boldFont))
		}
	}
	items := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, title("METHOD")),
				layout.Rigid(func(gtx C) D {
					if !u.picked.Active() {
						return D{}
					}
					return u.clearLink(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx C) D { return u.tabRow(gtx, methods) }),
	}
	if len(u.tagNames) > 0 {
		shown := u.tagNames
		if len(u.tagNames) >= manyTags {
			u.tagSearch.SingleLine = true
			want := strings.ToLower(strings.TrimSpace(u.tagSearch.Text()))
			shown = nil
			for _, t := range u.tagNames {
				if strings.Contains(strings.ToLower(t), want) {
					shown = append(shown, t)
				}
			}
		}
		items = append(items, layout.Rigid(title("TAGS")))
		if len(u.tagNames) >= manyTags {
			items = append(items,
				layout.Rigid(func(gtx C) D { return u.searchInput(gtx, &u.tagSearch, "Find a tag…") }),
				layout.Rigid(vgap(4)))
		}
		items = append(items, layout.Rigid(func(gtx C) D { return u.tagChoices(gtx, shown) }))
	}
	gtx.Constraints.Min.Y = 0
	return card(gtx, colBg, radCtl, func(gtx C) D {
		return layout.UniformInset(8).Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
		})
	})
}

// tagChoices is the tags to tick, scrolling past what leaves the tree its room.
func (u *UI) tagChoices(gtx C, shown []string) D {
	gtx.Constraints.Min.Y = 0
	gtx.Constraints.Max.Y = max(min(gtx.Dp(200), gtx.Constraints.Max.Y*2/5), gtx.Dp(72))
	u.tagList.Axis = layout.Vertical
	return material.List(u.th, &u.tagList).Layout(gtx, len(shown), func(gtx C, i int) D {
		tag := shown[i]
		b := keyed(&u.tagBoxes, tag)
		if b.Update(gtx) {
			u.toggleTag(tag)
			gtx.Execute(op.InvalidateCmd{})
		}
		b.Value = u.picked.HasTag(tag)
		return layout.Inset{Top: 3, Bottom: 3, Right: 10}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D { // the count goes to the far side
					d := u.checkBox(b, tag)(gtx)
					d.Size.X = gtx.Constraints.Max.X
					return d
				}),
				layout.Rigid(u.label(fsSmall, strconv.Itoa(u.tagCounts[tag]), colMuted, font.Font{})),
			)
		})
	})
}
