package ui

import (
	"mime"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The File / Binary body: a list of files of which one is sent as the whole body.

type fileRow struct {
	id          string
	path, ctype widget.Editor
	pick, del   widget.Clickable
	orig        map[string]any
}

func (d *draft) newFileRow(path, ctype string, orig map[string]any) *fileRow {
	d.fileSeq++
	f := &fileRow{id: strconv.Itoa(d.fileSeq), orig: orig}
	f.path.SingleLine, f.ctype.SingleLine = true, true
	f.path.SetText(path)
	f.ctype.SetText(ctype)
	return f
}

func (d *draft) loadFiles() {
	body := mapOf(mapOf(d.raw, "request"), "body")
	d.files, d.fileSel.Value = nil, ""
	for _, m := range listOf(body["file"]) {
		f := d.newFileRow(str(m["filePath"]), str(m["contentType"]), m)
		if sel, _ := m["selected"].(bool); sel {
			d.fileSel.Value = f.id
		}
		d.files = append(d.files, f)
	}
}

func (d *draft) applyFiles(body map[string]any) {
	if len(d.files) == 0 && body["file"] == nil {
		return
	}
	out := []any{}
	for _, f := range d.files {
		m := map[string]any{}
		for k, v := range f.orig {
			m[k] = v
		}
		m["filePath"], m["contentType"] = f.path.Text(), f.ctype.Text()
		m["selected"] = f.id == d.fileSel.Value
		out = append(out, m)
	}
	body["file"] = out
}

func contentTypeFor(path string) string {
	t, _, err := mime.ParseMediaType(mime.TypeByExtension(strings.ToLower(filepath.Ext(path))))
	if err != nil {
		return "application/octet-stream"
	}
	return t
}

// setFilePath points the row at a chosen file and guesses its content type.
func (d *draft) setFilePath(f *fileRow, path string) {
	f.path.SetText(path)
	f.path.SetCaret(f.path.Len(), f.path.Len())
	f.ctype.SetText(contentTypeFor(path))
	d.fileSel.Value = f.id
}

func (u *UI) fileBody(d *draft, list *widget.List) layout.Widget {
	return func(gtx C) D {
		if d.addFile.Clicked(gtx) {
			f := d.newFileRow("", "", nil)
			d.files = append(d.files, f)
			if len(d.files) == 1 {
				d.fileSel.Value = f.id
			}
			u.choosePath(false, func(p string) { d.setFilePath(f, p) })
		}
		for i, f := range d.files {
			if f.pick.Clicked(gtx) {
				u.choosePath(false, func(p string) { d.setFilePath(f, p) })
			}
			if f.del.Clicked(gtx) {
				d.files = slices.Delete(slices.Clone(d.files), i, i+1)
				if d.fileSel.Value == f.id && len(d.files) > 0 {
					d.fileSel.Value = d.files[0].id
				}
				break
			}
		}
		items := []layout.Widget{u.label(fsSmall, "The selected file is sent as the request body.", colMuted, font.Font{})}
		for _, f := range d.files {
			items = append(items, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(fixedWidth(30, func(gtx C) D {
								return u.radio(&d.fileSel, f.id)(gtx)
							})),
							layout.Flexed(1, func(gtx C) D { return u.input(gtx, &f.path, "file path") }),
							layout.Rigid(gap(4)),
							layout.Rigid(u.compact(&f.pick, "Choose…")),
							layout.Rigid(u.smallIcon(&f.del, closeIcon, &colFail, true)),
						)
					}),
					layout.Rigid(vgap(4)),
					layout.Rigid(func(gtx C) D {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(gap(30)),
							layout.Rigid(fixedWidth(100, u.label(fsSmall, "Content type", colMuted, font.Font{}))),
							layout.Flexed(1, func(gtx C) D { return u.input(gtx, &f.ctype, "application/octet-stream") }),
						)
					}),
				)
			})
		}
		items = append(items, func(gtx C) D {
			gtx.Constraints.Min.X = 0
			return u.addBelow(&d.addFile, "Add file")(gtx)
		})
		return material.List(u.th, list).Layout(gtx, len(items), func(gtx C, i int) D {
			return layout.Inset{Bottom: sp1}.Layout(gtx, items[i])
		})
	}
}
