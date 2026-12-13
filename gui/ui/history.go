package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The History tab: the responses each request has had, kept across restarts.

const defaultHistoryLimit = 20

var historyLimits = []string{"20", "50", "100", "200"}

type savedResponse struct {
	meta            savedMeta
	file            string         // "" when nothing is written
	res             *runner.Result // nil until read
	reading, broken bool
	click           widget.Clickable
}

// savedList is one request's responses.
type savedList struct {
	items           []*savedResponse // oldest first
	loaded, loading bool
	gen             int            // a listing started before the last change is dropped
	view            *savedResponse // an older one being looked at; nil = the latest
}

type historyState struct {
	lists               map[string]*savedList // collection root + request
	tail                chan struct{}         // last queued file operation
	seq                 int
	list                widget.List
	clearBtn, latestBtn widget.Clickable
}

func (u *UI) historyLimit() int {
	if n := u.cfg.Prefs.HistoryLimit; n > 0 {
		return min(n, 1000)
	}
	return defaultHistoryLimit
}

func (u *UI) savedDir(root, rel string) string {
	return historyDir(u.cfg.File("history"), root, rel)
}

// historyIO runs a file operation off the UI goroutine, after those queued before it.
func (u *UI) historyIO(work func()) {
	prev, done := u.extra.saved.tail, make(chan struct{})
	u.extra.saved.tail = done
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		work()
	}()
}

// flushHistory waits for what is queued, so that closing the window loses nothing.
func (u *UI) flushHistory() {
	if t := u.extra.saved.tail; t != nil {
		<-t
	}
}

func (u *UI) historyFailed(err error) {
	if err != nil {
		u.post(func() { u.summary = "Couldn't update the response history: " + err.Error() })
	}
}

func (u *UI) listFor(key string) *savedList {
	h := &u.extra.saved
	if h.lists == nil {
		h.lists = map[string]*savedList{}
	}
	l := h.lists[key]
	if l == nil {
		l = &savedList{}
		h.lists[key] = l
	}
	return l
}

// savedFor is the history of rel, read in the background the first time it is wanted.
func (u *UI) savedFor(rel string) *savedList {
	if u.col == nil {
		return &savedList{loaded: true}
	}
	l := u.listFor(u.historyKey(rel))
	if extra := len(l.items) - u.historyLimit(); extra > 0 {
		l.items = l.items[extra:]
	}
	if l.loaded || l.loading {
		return l
	}
	dir := u.savedDir(u.col.Root, rel)
	if dir == "" {
		l.loaded = true
		return l
	}
	l.loading = true
	gen, limit, received := l.gen, u.historyLimit(), u.results[rel] != nil
	u.historyIO(func() {
		var items []*savedResponse
		names := savedNames(dir)
		for _, name := range names[max(len(names)-limit, 0):] {
			file := filepath.Join(dir, name)
			if m, err := readSavedMeta(file); err == nil { // a damaged file is passed over
				items = append(items, &savedResponse{meta: m, file: file})
			}
		}
		// The latest is shown at once, so read it too, falling back past damaged ones.
		// This session's response is in memory already and is shown in its place.
		for !received && len(items) > 0 {
			last := items[len(items)-1]
			res, err := readSaved(last.file)
			if err == nil {
				last.res = res
				break
			}
			items = items[:len(items)-1]
		}
		u.post(func() {
			if l.gen == gen {
				l.items, l.loaded, l.loading = items, true, false
				if n := len(items); n > 0 {
					u.bodies.park(items[n-1].res) // until it is drawn
				}
			}
		})
	})
	return l
}

// fetch reads a listed response if it isn't in memory.
func (u *UI) fetch(e *savedResponse) {
	if e.res != nil || e.reading || e.broken || e.file == "" {
		return
	}
	e.reading = true
	file := e.file
	u.historyIO(func() {
		res, err := readSaved(file)
		u.post(func() {
			e.res, e.reading, e.broken = res, false, err != nil
			u.bodies.releaseSoon()
		})
	})
}

// keepResponse adds a response just received to the history of rel.
func (u *UI) keepResponse(rel string, r *runner.Result, at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	meta, data := packResult(r, at)
	l := u.listFor(u.historyKey(rel))
	l.view = nil // a new send shows its own response
	e := &savedResponse{meta: meta}
	limit := u.historyLimit()
	dir := u.savedDir(u.col.Root, rel)
	if dir == "" {
		e.res = meta.result(data) // there is no file to read it from
		u.bodies.park(e.res)
		l.loaded = true
		l.items = append(l.items, e)
		l.items = l.items[max(len(l.items)-limit, 0):]
		return
	}
	u.extra.saved.seq++
	name := fmt.Sprintf("%019d-%06d.json", time.Now().UnixNano(), u.extra.saved.seq%1000000)
	e.file = filepath.Join(dir, name)
	u.historyIO(func() {
		u.historyFailed(writeSaved(dir, name, meta, data))
		trimSaved(dir, limit)
	})
	if !l.loaded { // list it again, this time with the new one
		l.gen++
		l.loading = false
		return
	}
	for _, old := range l.items {
		old.res = nil // on disk; read again if looked at
	}
	l.items = append(l.items, e)
	l.items = l.items[max(len(l.items)-limit, 0):]
}

// paneResult is the response to show for rel: the older one picked in History, else this
// session's, else the last one kept. nil if there is none or it is still being read.
func (u *UI) paneResult(rel string) *runner.Result {
	l := u.savedFor(rel)
	if v := l.view; v != nil {
		u.fetch(v)
		return v.res
	}
	if r := u.results[rel]; r != nil {
		return r
	}
	if n := len(l.items); n > 0 {
		u.fetch(l.items[n-1])
		return l.items[n-1].res
	}
	return nil
}

// dropLists forgets what is in memory about rel and everything under it.
func (u *UI) dropLists(root, rel string) {
	key := root + "\x00" + rel
	for k := range u.extra.saved.lists {
		if k == key || rel == "" && strings.HasPrefix(k, key) || strings.HasPrefix(k, key+"/") {
			delete(u.extra.saved.lists, k)
		}
	}
}

// moveSaved follows a renamed or moved request or folder.
func (u *UI) moveSaved(from, to string) {
	if u.col == nil || from == to || from == "" || to == "" {
		return
	}
	root := u.col.Root
	u.dropLists(root, to)
	u.extra.saved.lists = renamed(u.extra.saved.lists, u.historyKey(from), u.historyKey(to))
	a, b := u.savedDir(root, from), u.savedDir(root, to)
	if a == "" || b == "" {
		return
	}
	u.historyIO(func() { u.historyFailed(moveSavedDir(a, b)) })
}

// eraseHistory removes what is kept for rel (a request or folder; "" = the collection at root).
func (u *UI) eraseHistory(root, rel string) {
	u.dropLists(root, rel)
	if dir := u.savedDir(root, rel); dir != "" {
		u.historyIO(func() { u.historyFailed(os.RemoveAll(dir)) })
	}
}

// forgetItem drops every trace of a response for rel, which was deleted or is being created, so
// that a request never shows what another one of the same name received.
func (u *UI) forgetItem(rel string) {
	if u.col == nil || rel == "" {
		return
	}
	for k := range u.results {
		if k == rel || strings.HasPrefix(k, rel+"/") {
			delete(u.results, k)
		}
	}
	u.eraseHistory(u.col.Root, rel)
}

func sentAt(t time.Time) string {
	t = t.Local()
	now := time.Now()
	if t.YearDay() == now.YearDay() && t.Year() == now.Year() {
		return t.Format("15:04:05")
	}
	return t.Format("2006-01-02 15:04:05")
}

// oldBanner says that the pane isn't showing the latest response.
func (u *UI) oldBanner(e *savedResponse) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Bottom: 8}.Layout(gtx, func(gtx C) D {
			return borderIn(gtx, colWarn, func(gtx C) D {
				return layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 4}.Layout(gtx, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, u.label(fsBody, "Old response from "+sentAt(e.meta.At), colWarn, boldFont)),
						layout.Rigid(u.button(&u.extra.saved.latestBtn, "Back to latest", false, true)),
					)
				})
			})
		})
	}
}

func (u *UI) historyView(gtx C, rel string) D {
	l := u.savedFor(rel)
	n := len(l.items)
	for i, e := range l.items {
		if e.click.Clicked(gtx) {
			l.view = e
			if i == n-1 {
				l.view = nil
			}
			u.tab = TabBody
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	list := &u.extra.saved.list
	list.Axis = layout.Vertical
	return boxed(gtx, func(gtx C) D {
		switch {
		case n == 0 && !l.loaded:
			return u.para(fsBody, "Loading…", colMuted, font.Font{})(gtx)
		case n == 0:
			return u.para(fsBody, "No responses kept for this request", colMuted, font.Font{})(gtx)
		}
		shown := l.view
		if shown == nil {
			shown = l.items[n-1]
		}
		return material.List(u.th, list).Layout(gtx, n, func(gtx C, i int) D {
			return u.historyRow(gtx, l.items[n-1-i], l.items[n-1-i] == shown, i == 0)
		})
	})
}

func (u *UI) historyRow(gtx C, e *savedResponse, shown, latest bool) D {
	m := e.meta
	outcome, col := "No response", colFail
	if m.Status > 0 {
		outcome, col = strings.TrimSpace(fmt.Sprintf("%d %s", m.Status, m.StatusText)), statusColor(m.Status)
	}
	when := sentAt(m.At)
	if latest {
		when += " · latest"
	}
	return row(gtx, &e.click, shown, 5, func(gtx C) D {
		one := func(txt string, f font.Font) layout.Widget {
			return func(gtx C) D {
				l := material.Label(u.th, fsBody, txt)
				l.Color, l.Font, l.MaxLines = col, f, 1
				return l.Layout(gtx)
			}
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Flexed(1, one(outcome, boldFont)),
					layout.Rigid(u.label(fsSmall, fmt.Sprintf("%.0f ms", m.Ms), colFg, font.Font{})),
					layout.Rigid(gap(12)),
					layout.Rigid(u.label(fsSmall, humanBytes(m.Size), colFg, font.Font{})),
				)
			}),
			layout.Rigid(u.label(fsSmall, when, colMuted, font.Font{})),
		)
	})
}

// canClear reports whether there is history to remove.
func (u *UI) canClear(rel string) bool { return len(u.savedFor(rel).items) > 0 }

// clearHistory asks, then removes the kept responses of rel.
func (u *UI) clearHistory(rel string) {
	if u.col == nil {
		return
	}
	root := u.col.Root
	u.confirm("Clear history", "Remove the kept responses of \""+u.pageTitle(rel)+"\"?", "Clear", true, func() {
		u.eraseHistory(root, rel)
	})
}
