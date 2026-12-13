package tui

// Undo and redo for the URL box and the editors.

import (
	"strconv"

	"charm.land/bubbles/v2/textarea"
)

type snap struct {
	text     string
	row, col int
}

type edits struct {
	now        snap
	undo, redo []snap
	typing     bool // the last change added one character of a word
}

const (
	undoSteps = 100
	undoBytes = 2 << 20
)

// note records that the text is now s.
func (h *edits) note(s snap) {
	if s.text == h.now.text {
		h.now = s
		return
	}
	a, b := []rune(h.now.text), []rune(s.text)
	one := false
	if len(b) == len(a)+1 {
		i := 0
		for i < len(a) && a[i] == b[i] {
			i++
		}
		one = b[i] != ' ' && b[i] != '\n' && string(a[i:]) == string(b[i+1:])
	}
	if !one || !h.typing {
		h.undo = append(h.undo, h.now)
		size := 0
		for i := len(h.undo) - 1; i >= 0; i-- {
			size += len(h.undo[i].text)
			if len(h.undo)-i > undoSteps || size > undoBytes {
				h.undo = h.undo[i+1:]
				break
			}
		}
	}
	h.typing, h.redo, h.now = one, nil, s
}

// undoable is one editor: how to read it and how to put something back.
type undoable struct {
	key  string
	snap func() snap
	put  func(snap)
}

// areaEdit is a text area as an undoable.
func areaEdit(key string, ta *textarea.Model, after func()) *undoable {
	return &undoable{key,
		func() snap { return snap{ta.Value(), ta.Line(), ta.Column()} },
		func(s snap) {
			ta.SetValue(s.text)
			moveTo(ta, s.row, s.col)
			after()
		}}
}

// undoables are the histories on screen: the URL box's and the current editor's.
func (m *Model) undoables() (url, text *undoable) {
	if m.screen != nil {
		return nil, nil
	}
	if s := m.pane; s != nil {
		return nil, s.undoable()
	}
	d := m.doc()
	if d == nil {
		return nil, nil
	}
	url = &undoable{m.cur + "|url",
		func() snap { return snap{text: m.url.Value(), col: m.url.Position()} },
		func(s snap) {
			m.url.SetValue(s.text)
			m.url.SetCursor(s.col)
			d.f.URL = s.text
			m.synced()
		}}
	p := m.tabText()
	if p == nil {
		return url, nil
	}
	key := m.cur + "|" + m.reqTab + "|" + d.f.BodyMode + "|" + strconv.FormatBool(m.ed.varsPost)
	if m.field() != nil {
		return url, areaEdit(key, &m.ta, m.commitTyped)
	}
	return url, &undoable{key,
		func() snap { return snap{text: clean(*p)} },
		func(s snap) { *p = s.text; m.synced() }}
}

func (m *Model) edits(u *undoable) *edits {
	if m.undos == nil {
		m.undos = map[string]*edits{}
	}
	h := m.undos[u.key]
	if h == nil {
		h = &edits{now: u.snap()}
		m.undos[u.key] = h
	}
	return h
}

// track notes what changed; Update calls it before and after every message.
func (m *Model) track() {
	url, text := m.undoables()
	for _, u := range []*undoable{url, text} {
		if u != nil {
			m.edits(u).note(u.snap())
		}
	}
}

// undo steps the focused editor back, or forward again.
func (m *Model) undo(redo bool) {
	url, text := m.undoables()
	u, other := text, url
	if m.focus == focusURL {
		u, other = url, text
	}
	if u == nil || m.focus != focusURL && m.focus != focusEditor {
		return
	}
	h := m.edits(u)
	from, to := &h.undo, &h.redo
	if redo {
		from, to = to, from
	}
	if len(*from) == 0 {
		return
	}
	s := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	*to = append(*to, h.now)
	h.now, h.typing = s, false
	u.put(s)
	// The other box may have followed; that is this step, not a new one.
	if other != nil {
		m.edits(other).now = other.snap()
	}
}

// moveTo puts a text area's cursor on a logical line and column.
func moveTo(ta *textarea.Model, row, col int) {
	ta.MoveToBegin()
	for i := 0; ta.Line() < row && i < 100000; i++ {
		ta.CursorDown()
	}
	ta.SetCursorColumn(col)
	*ta, _ = ta.Update(nil)
}
