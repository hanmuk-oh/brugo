package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"

	"gioui.org/font"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// A page is one open tab: a request, a folder or the collection settings.
type page struct {
	key     string // Node.Rel, or collectionSel
	draft   *draft
	loading bool
	failed  string      // why the editor isn't available
	section int         // selected editor tab
	live    *liveStream // WebSocket and gRPC: the connection and its log

	tab, close widget.Clickable
	list       widget.List // editor scroll position

	drag  gesture.Drag // reordering the tab strip
	width int          // of the tab, as last drawn
}

func (u *UI) pageFor(key string) *page {
	for _, p := range u.pages {
		if p.key == key {
			return p
		}
	}
	return nil
}

// current is the page of the selection, opened and loaded as needed.
func (u *UI) current() *page {
	if u.selected == "" || (u.selected != collectionSel && u.node(u.selected) == nil) {
		return nil
	}
	p := u.pageFor(u.selected)
	if p == nil {
		p = &page{key: u.selected}
		p.list.Axis = layout.Vertical
		u.pages = append(u.pages, p)
		u.load(p)
	}
	return p
}

func (u *UI) kindOf(key string) draftKind {
	if key == collectionSel {
		return kindCollection
	}
	if n := u.node(key); n != nil && n.IsDir {
		return kindFolder
	}
	return kindRequest
}

// fileOf is the file that holds key's definition.
func (u *UI) fileOf(key string) string {
	switch u.kindOf(key) {
	case kindCollection:
		name := "opencollection.yml"
		if u.col.Format == collection.Bru {
			name = "collection.bru"
		}
		return filepath.Join(u.col.Root, name)
	case kindFolder:
		name := "folder.yml"
		if u.col.Format == collection.Bru {
			name = "folder.bru"
		}
		return filepath.Join(u.col.Root, filepath.FromSlash(key), name)
	}
	return filepath.Join(u.col.Root, filepath.FromSlash(key))
}

func hashFile(path string) string {
	b, err := os.ReadFile(path)
	if filepath.Base(path) == "collection.bru" { // optional, and the settings live next door
		var cfg []byte
		cfg, err = os.ReadFile(filepath.Join(filepath.Dir(path), "bruno.json"))
		b = append(b, cfg...)
	}
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

func (u *UI) load(p *page) {
	p.loading, p.failed = true, ""
	kind, key := u.kindOf(p.key), p.key
	op, args := "readItem", map[string]any{"path": key}
	switch kind {
	case kindFolder:
		op = "readFolder"
	case kindCollection:
		op, args = "readCollection", nil
	}
	file := u.fileOf(key)
	gen := u.gen
	u.pending++
	u.inOrder(func() {
		out, err := u.engine.Call(op, args)
		u.post(func() {
			u.pending--
			if gen != u.gen {
				return
			}
			p.loading = false
			if err != nil {
				p.failed = err.Error()
				return
			}
			var raw, config map[string]any
			switch kind {
			case kindRequest:
				raw = mapOf(out, "item")
			case kindFolder:
				raw = mapOf(out, "folder")
			default:
				raw, config = mapOf(out, "root"), mapOf(out, "config")
			}
			if raw == nil {
				raw = map[string]any{}
			}
			p.draft = newDraft(kind, key, raw, config)
			p.draft.diskHash = hashFile(file)
			u.restoreDraft(p, config)
		})
	})
}

// save writes the page's edits to disk.
func (u *UI) save(p *page) {
	if p == nil || p.draft == nil {
		return
	}
	d := p.draft
	d.refreshDirty()
	if !d.dirty {
		return
	}
	// Remember what was written, so typing during the write stays unsaved.
	snapshot := d.snapshot()
	obj := d.applyCopy()
	var config map[string]any // collection only
	op, args := "writeItem", map[string]any{"path": p.key, "item": obj}
	switch d.kind {
	case kindFolder:
		op, args = "writeFolder", map[string]any{"path": p.key, "folder": obj}
	case kindCollection:
		config = d.configCopy()
		op, args = "writeCollection", map[string]any{"root": obj, "config": config}
	}
	u.call(op, args, func(map[string]any) {
		d.raw = obj
		if config != nil {
			d.setConfig(config)
		}
		d.saved, d.diskChanged = snapshot, false
		d.diskHash = hashFile(u.fileOf(p.key))
		d.refreshDirty()
		u.refresh("")
		u.summary = "Saved"
	})
}

// checkDisk reloads unedited pages whose file changed, and flags edited ones.
func (u *UI) checkDisk() {
	for _, p := range u.pages {
		d := p.draft
		if d == nil || hashFile(u.fileOf(p.key)) == d.diskHash {
			continue
		}
		d.refreshDirty()
		if d.dirty {
			d.diskChanged = true
		} else {
			p.draft = nil
			u.load(p)
		}
	}
}

// prunePages drops tabs whose item no longer exists.
func (u *UI) prunePages() {
	u.pruneHistory()
	u.pages = slices.DeleteFunc(u.pages, func(p *page) bool { return p.key != collectionSel && u.node(p.key) == nil })
}

// renamePages follows a renamed or moved item.
func (u *UI) renamePages(from, to string) {
	u.moveHistory(from, to)
	for _, p := range u.pages {
		moved := renamed(map[string]bool{p.key: true}, from, to)
		for k := range moved {
			if k != p.key {
				p.key, p.draft = k, nil // reload: name and path changed on disk
				defer u.load(p)
			}
		}
	}
	for k := range renamed(map[string]bool{u.selected: true}, from, to) {
		u.selected = k
	}
}

func (u *UI) closePage(p *page) {
	do := func() {
		i := slices.Index(u.pages, p)
		if i < 0 {
			return
		}
		u.pages = slices.Delete(u.pages, i, i+1)
		if u.selected != p.key {
			return
		}
		u.selected = ""
		if len(u.pages) > 0 {
			u.selected = u.pages[min(i, len(u.pages)-1)].key
		}
	}
	if p.draft != nil {
		p.draft.refreshDirty()
		if p.draft.dirty {
			u.confirm("Unsaved changes", "Close \""+u.pageTitle(p.key)+"\" without saving?", "Discard", true, do)
			return
		}
	}
	do()
}

func (u *UI) unsaved() int {
	n := 0
	for _, p := range u.pages {
		if p.draft != nil {
			p.draft.refreshDirty()
			if p.draft.dirty {
				n++
			}
		}
	}
	return n
}

func (u *UI) pageTitle(key string) string {
	if key == collectionSel {
		return u.col.Name + " settings"
	}
	if n := u.node(key); n != nil {
		return n.Name
	}
	return key
}

// pageStrip is the row of open tabs.
func (u *UI) pageStrip(gtx C) D {
	if m := u.tabMove; m != nil {
		u.tabMove = nil
		if m[0] < len(u.pages) {
			u.pages = moveTab(u.pages, m[0], m[1])
		}
	}
	for _, p := range u.pages {
		u.tabPresses(gtx, p)
		if p.tab.Clicked(gtx) {
			u.selected = p.key
		}
		if p.close.Clicked(gtx) {
			u.closePage(p)
			break
		}
	}
	if len(u.pages) == 0 {
		return D{}
	}
	items := make([]layout.Widget, len(u.pages))
	current := -1
	for i, p := range u.pages {
		active := p.key == u.selected
		if active {
			current = i
		}
		tab := func(gtx C) D { return u.pageTab(gtx, p, active) }
		items[i] = func(gtx C) D {
			return u.dragArea(gtx, i, func(gtx C) D { return layout.Inset{Right: 2}.Layout(gtx, tab) })
		}
	}
	return u.strip.layout(u, gtx, items, current)
}

func (u *UI) pageTab(gtx C, p *page, active bool) D {
	bg := color.NRGBA{}
	switch {
	case active:
		bg = colRow
	case p.tab.Hovered() || p.close.Hovered():
		bg = colHover
	}
	height := gtx.Dp(ctlH)
	content, dims := record(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return p.tab.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min = image.Point{}
					label, inner := record(gtx, func(gtx C) D {
						items := []layout.FlexChild{}
						if n := u.node(p.key); n != nil && !n.IsDir {
							items = append(items,
								layout.Rigid(u.label(fsCaption, n.Method, methodColor(n.Method), font.Font{Typeface: codeFaces, Weight: font.Bold})),
								layout.Rigid(gap(6)))
						}
						items = append(items, layout.Rigid(func(gtx C) D {
							gtx.Constraints.Max.X = gtx.Dp(180)
							l := material.Label(u.th, fsBody, u.pageTitle(p.key))
							l.MaxLines = 1
							if !active {
								l.Color = colMuted
							}
							return l.Layout(gtx)
						}))
						if p.draft != nil && p.draft.dirty {
							items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.dot(colAccent)))
						}
						return textRow(gtx, items...)
					})
					size := image.Pt(inner.Size.X+gtx.Dp(14), height)
					at(gtx, image.Pt(gtx.Dp(10), (height-inner.Size.Y)/2), label)
					return D{Size: size}
				})
			}),
			layout.Rigid(func(gtx C) D {
				return p.close.Layout(gtx, func(gtx C) D {
					box := image.Pt(gtx.Dp(20), gtx.Dp(20))
					top := (height - box.Y) / 2
					col := colMuted
					off := op.Offset(image.Pt(0, top)).Push(gtx.Ops)
					if p.close.Hovered() {
						col = colFail
						frame(gtx, box, radSm, colCtlBorder, color.NRGBA{})
					}
					iconAt(gtx, box, 9, closeIcon(col))
					off.Pop()
					return D{Size: image.Pt(box.X+gtx.Dp(sp1), height)}
				})
			}),
		)
	})
	frame(gtx, dims.Size, radCtl, bg, color.NRGBA{})
	content.Add(gtx.Ops)
	// Right-clicks: transparent, or it would swallow the clicks on the tab and its ×.
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	event.Op(gtx.Ops, p)
	area.Pop()
	pass.Pop()
	return dims
}
