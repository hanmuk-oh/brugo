package ui

import (
	"regexp"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// Request tags (`bru run --tags`).

type tagChip struct {
	name string
	del  widget.Clickable
}

// The Bruno app's rules: .bru tags can't hold spaces.
var (
	bruTag = regexp.MustCompile(`^[\p{L}\p{N}_-]+$`)
	ymlTag = regexp.MustCompile(`^[\p{L}\p{N}_-](?:[\p{L}\p{N}_\s-]*[\p{L}\p{N}_-])?$`)
)

func (d *draft) loadTags() {
	d.tags, d.tagError = nil, ""
	d.tagInput.SingleLine, d.tagInput.Submit = true, true
	list, _ := d.raw["tags"].([]any)
	for _, t := range list {
		d.tags = append(d.tags, &tagChip{name: str(t)})
	}
}

func (d *draft) applyTags() {
	if len(d.tags) == 0 && d.raw["tags"] == nil {
		return
	}
	out := []any{}
	for _, t := range d.tags {
		out = append(out, t.name)
	}
	d.raw["tags"] = out
}

func (d *draft) addTag(name string, format collection.Format) {
	name = strings.TrimSpace(name)
	re := ymlTag
	if format == collection.Bru {
		re = bruTag
	}
	switch {
	case name == "":
		return
	case !re.MatchString(name):
		d.tagError = "Tags use letters, numbers, - and _"
		if format != collection.Bru {
			d.tagError += " (and spaces inside)"
		}
		return
	}
	d.tagError = ""
	d.tagInput.SetText("")
	if !slices.ContainsFunc(d.tags, func(t *tagChip) bool { return t.name == name }) {
		d.tags = append(d.tags, &tagChip{name: name})
	}
}

func (u *UI) tagsEditor(d *draft) layout.Widget {
	return func(gtx C) D {
		for {
			ev, ok := d.tagInput.Update(gtx)
			if !ok {
				break
			}
			if e, ok := ev.(widget.SubmitEvent); ok {
				d.addTag(e.Text, u.col.Format)
			}
		}
		var chips []layout.Widget
		for _, t := range d.tags {
			if t.del.Clicked(gtx) {
				d.tags = without(d.tags, t)
			}
			chips = append(chips, func(gtx C) D {
				return layout.Inset{Right: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					return card(gtx, colRow, radCtl, func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx C) D {
								return layout.Inset{Top: 4, Bottom: 4, Left: 8}.Layout(gtx, u.label(fsBody, t.name, colFg, font.Font{}))
							}),
							layout.Rigid(u.smallIcon(&t.del, closeIcon, &colFail, true)),
						)
					})
				})
			})
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if len(chips) == 0 {
					return D{}
				}
				return u.tabRow(gtx, chips)
			}),
			layout.Rigid(func(gtx C) D { return u.input(gtx, &d.tagInput, "Type a tag and press Enter") }),
			layout.Rigid(func(gtx C) D {
				if d.tagError == "" {
					return D{}
				}
				return u.para(fsSmall, d.tagError, colFail, font.Font{})(gtx)
			}),
		)
	}
}
