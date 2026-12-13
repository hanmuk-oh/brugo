package ui

import (
	"fmt"
	"image"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Finding requests by tag: the tags beside each request, the chips above the tree, and "#tag"
// in the filter and the palette.

type tagIndex struct {
	tags      map[string][]string // by request, folders' tags included
	tagNames  []string            // every tag of the collection
	tagsKey   string              // what tags were read for
	tagChips  map[string]*widget.Clickable
	tagScroll widget.List
}

// syncTags reads the tags again when the tree was. The engine answers between commands, so a
// run is waited out.
func (u *UI) syncTags() {
	if u.col == nil || u.run != nil || !u.engine.Resident() {
		return
	}
	key := fmt.Sprintf("%d|%p", u.gen, u.col)
	if key == u.tagsKey {
		return
	}
	u.tagsKey = key
	u.call("tags", nil, func(out map[string]any) {
		u.tags = runner.ParseTags(out)
		u.tagNames = collection.AllTags(u.tags)
	})
}

// toggleTag shows only the requests with this tag, or all of them again.
func (u *UI) toggleTag(tag string) {
	if strings.EqualFold(u.filter.Text(), "#"+tag) {
		u.filter.SetText("")
		return
	}
	u.filter.SetText("#" + tag)
}

// tagBar is the collection's tags as chips to filter by.
func (u *UI) tagBar(gtx C) D {
	if len(u.tagNames) == 0 {
		return D{}
	}
	if u.tagChips == nil {
		u.tagChips = map[string]*widget.Clickable{}
	}
	u.tagScroll.Axis = layout.Horizontal
	return layout.Inset{Left: 8, Right: 8, Bottom: 6}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.Y = 0
		return material.List(u.th, &u.tagScroll).Layout(gtx, len(u.tagNames), func(gtx C, i int) D {
			tag := u.tagNames[i]
			b := u.tagChips[tag]
			if b == nil {
				b = new(widget.Clickable)
				u.tagChips[tag] = b
			}
			if b.Clicked(gtx) {
				u.toggleTag(tag)
				gtx.Execute(op.InvalidateCmd{})
			}
			bg, fg := colRow, colFg
			if strings.EqualFold(u.filter.Text(), "#"+tag) {
				bg, fg = colAccent, colOnAccent
			}
			return layout.Inset{Right: 4}.Layout(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Point{}
				return b.Layout(gtx, func(gtx C) D {
					pointer.CursorPointer.Add(gtx.Ops)
					return card(gtx, bg, radCtl, func(gtx C) D {
						return layout.Inset{Top: 3, Bottom: 3, Left: 8, Right: 8}.Layout(gtx, u.label(fsSmall, "#"+tag, fg, font.Font{}))
					})
				})
			})
		})
	})
}

// tagNote is the tags of a request as the tree and the palette show them.
func (u *UI) tagNote(rel string) string {
	if len(u.tags[rel]) == 0 {
		return ""
	}
	return "#" + strings.Join(u.tags[rel], " #")
}
