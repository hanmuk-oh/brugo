package ui

// Runtime variables: the count in the status bar, and the popup listing them.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

const (
	varFilterFrom = 7        // this many variables bring up the filter box
	varShownChars = 64 << 10 // of an expanded value; Copy takes all of it
)

type varsView struct {
	open                           bool
	btn, scrim, closeBtn, clearBtn widget.Clickable
	filter                         widget.Editor
	list                           widget.List
	panel, focus                   bool
	entries                        []runner.RuntimeVar // sorted by name
	rows                           map[string]*varRow
	loaded                         bool // entries are the engine's answer for this collection
	err                            string
	gen                            int
	stamp                          string
	busy                           int           // calls to the engine in flight
	tail                           chan struct{} // closed when the last of them is done
}

type varRow struct {
	showBtn, copyBtn, delBtn, moreBtn widget.Clickable
	reveal, expanded                  bool
	secret                            bool
	value, text                       string // as the engine has it, and as shown (JSON indented)
	sel                               widget.Selectable
	ed                                widget.Editor // the expanded value
}

// syncVars asks the engine again when the answer may be stale. It runs on every frame.
func (u *UI) syncVars() {
	v := &u.runtimeVars
	if v.gen != u.gen { // another collection
		v.gen, v.open, v.entries, v.rows, v.loaded, v.err, v.stamp = u.gen, false, nil, nil, false, "", ""
		v.filter.SetText("")
	}
	if u.col == nil || v.busy > 0 || !u.engine.Resident() {
		return
	}
	stamp := fmt.Sprintf("%t|%p|%s", u.run != nil, u.runDone, u.engine.VarsStamp())
	// A reset from the menu or an engine restart drops u.vars.
	if stamp != v.stamp || (v.loaded && u.vars == nil) {
		v.stamp = stamp
		u.callVars(u.engine.RuntimeVars)
	}
}

// callVars runs one engine call in the background, in the order they were made.
func (u *UI) callVars(call func() ([]runner.RuntimeVar, error)) {
	v := &u.runtimeVars
	prev, done := v.tail, make(chan struct{})
	v.tail = done
	v.busy++
	gen, had := u.gen, u.vars != nil
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		vars, err := call()
		u.post(func() {
			v.busy--
			if gen != u.gen {
				return
			}
			if err != nil {
				v.err = err.Error()
				return
			}
			if had && u.vars == nil { // reset while this was on its way
				v.stamp = ""
				return
			}
			u.gotVars(vars)
		})
	}()
}

func (u *UI) gotVars(vars []runner.RuntimeVar) {
	v := &u.runtimeVars
	slices.SortFunc(vars, func(a, b runner.RuntimeVar) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Name, b.Name))
	})
	v.entries, v.loaded, v.err = vars, true, ""
	// The response's Variables tab and completion follow.
	m := make(map[string]any, len(vars))
	for _, e := range vars {
		if e.Kind != "string" && json.Valid([]byte(e.Value)) {
			m[e.Name] = json.RawMessage(e.Value)
		} else {
			m[e.Name] = e.Value
		}
	}
	u.vars = m
	u.complete.key = ""
}

func (v *varsView) row(e runner.RuntimeVar) *varRow {
	if v.rows == nil {
		v.rows = map[string]*varRow{}
	}
	r := v.rows[e.Name]
	if r == nil {
		r = &varRow{}
		v.rows[e.Name] = r
	} else if r.value == e.Value {
		return r
	}
	r.value, r.text, r.secret = e.Value, e.Value, varSecret(e.Name, e.Value)
	var out bytes.Buffer
	if t := strings.TrimSpace(e.Value); (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && json.Indent(&out, []byte(t), "", "  ") == nil {
		r.text = out.String()
	}
	if len(r.text) > varShownChars {
		r.text = strings.ToValidUTF8(r.text[:varShownChars], "") + "\n… (Copy takes the whole value)"
	}
	r.ed.ReadOnly = true
	r.ed.SetText(r.text)
	return r
}

// varSecret is dotSecret, also looking inside JSON: a whole login response holds its tokens.
func varSecret(name, value string) bool {
	if dotSecret(name, value) {
		return true
	}
	var doc any
	if json.Unmarshal([]byte(value), &doc) != nil {
		return false
	}
	var has func(string, any) bool
	has = func(name string, x any) bool {
		switch x := x.(type) {
		case map[string]any:
			for k, y := range x {
				if has(k, y) {
					return true
				}
			}
		case []any:
			return slices.ContainsFunc(x, func(y any) bool { return has(name, y) })
		case string:
			return x != "" && dotSecret(name, x)
		}
		return false
	}
	return has("", doc)
}

// filteredVars are the entries the filter box leaves. A masked value isn't searched.
func (v *varsView) filteredVars() []runner.RuntimeVar {
	f := strings.ToLower(strings.TrimSpace(v.filter.Text()))
	if f == "" {
		return v.entries
	}
	var out []runner.RuntimeVar
	for _, e := range v.entries {
		r := v.row(e)
		if strings.Contains(strings.ToLower(e.Name), f) || (!r.secret || r.reveal) && strings.Contains(strings.ToLower(e.Value), f) {
			out = append(out, e)
		}
	}
	return out
}

// varsLabel is the status bar's text.
func (u *UI) varsLabel() string {
	v := &u.runtimeVars
	switch {
	case u.engine.Status() == "starting engine…":
		return "Runtime vars (…)"
	case !u.engine.Resident():
		return "Runtime vars (n/a)"
	case !v.loaded:
		return "Runtime vars (…)"
	}
	return fmt.Sprintf("Runtime vars (%d)", len(v.entries))
}

// varsStatus is the status bar item; clicking it opens the popup.
func (u *UI) varsStatus(gtx C) D {
	u.syncVars()
	if u.col == nil {
		return D{}
	}
	v := &u.runtimeVars
	if v.btn.Clicked(gtx) {
		u.openVars()
		gtx.Execute(op.InvalidateCmd{})
	}
	gtx.Constraints.Min.X = 0
	return v.btn.Layout(gtx, func(gtx C) D {
		col := colMuted
		if v.open || v.btn.Hovered() {
			col = colAccent
		}
		l := material.Label(u.th, fsSmall, u.varsLabel())
		l.Color, l.MaxLines = col, 1
		return l.Layout(gtx)
	})
}

func (u *UI) openVars() {
	v := &u.runtimeVars
	v.open, v.focus, v.stamp = true, true, "" // ask again
	v.rows = nil                              // everything masked and folded again
	v.filter.SingleLine = true
	v.filter.SetText("")
	v.list.Position = layout.Position{}
	u.engineInfo.open = false
}

func (u *UI) closeVars() {
	u.runtimeVars.open, u.runtimeVars.rows = false, nil
	u.treeFocused = false // give the keyboard back
}

// varsKeys closes the popup with Esc.
func (u *UI) varsKeys(gtx C) {
	if !u.runtimeVars.open || u.modal != nil || u.palette != nil {
		return
	}
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			u.closeVars()
			gtx.Execute(op.InvalidateCmd{})
		}
	}
}

func (u *UI) layoutVars(gtx C) {
	v := &u.runtimeVars
	if !v.open {
		return
	}
	if v.scrim.Clicked(gtx) || v.closeBtn.Clicked(gtx) {
		u.closeVars()
		gtx.Execute(op.InvalidateCmd{})
		return
	}
	if v.clearBtn.Clicked(gtx) {
		u.confirm("Clear runtime variables", "Every runtime variable set by scripts will be removed.", "Clear all", true, func() {
			u.callVars(u.engine.ClearRuntimeVars)
			u.summary = "Runtime variables cleared"
		})
		gtx.Execute(op.InvalidateCmd{})
	}
	window := gtx.Constraints.Max
	v.scrim.Layout(gtx, func(gtx C) D { return D{Size: gtx.Constraints.Max} })

	width := min(gtx.Dp(560), window.X-gtx.Dp(16))
	bottom := gtx.Dp(34) // clear of the status bar
	m := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(window.Y-bottom-gtx.Dp(48), 0))}
	dims := swallow(g, &v.panel, func(gtx C) D {
		return surface(gtx, radCard, func(gtx C) D {
			return layout.UniformInset(sp4).Layout(gtx, u.varsBody)
		})
	})
	call := m.Stop()
	off := op.Offset(image.Pt(window.X-dims.Size.X-gtx.Dp(8), window.Y-dims.Size.Y-bottom)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	off.Pop()
}

func (u *UI) varsBody(gtx C) D {
	v := &u.runtimeVars
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
	note, title := "", "Runtime variables"
	var shown []runner.RuntimeVar
	switch {
	case u.engine.Status() == "starting engine…":
		note = "The engine is starting…"
	case !u.engine.Resident():
		note = "Not available: brugo is running requests with `bru run`, which doesn't keep runtime variables between sends."
	case !v.loaded:
		note = cmp.Or(v.err, "Reading…")
	case len(v.entries) == 0:
		title += " (0)"
		note = "None yet. Scripts set them, e.g. bru.setVar(\"token\", res.body.token)."
	default:
		title += fmt.Sprintf(" (%d)", len(v.entries))
		if shown = v.filteredVars(); len(shown) == 0 {
			note = "Nothing matches the filter."
		}
	}
	filtering := len(v.entries) >= varFilterFrom || v.filter.Len() > 0
	if v.focus && v.loaded {
		v.focus = false
		if filtering {
			gtx.Execute(key.FocusCmd{Tag: &v.filter})
		}
	}
	v.list.Axis = layout.Vertical
	children := []layout.FlexChild{
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.label(fsTitle, title, colFg, semiBold)),
				layout.Rigid(u.button(&v.clearBtn, "Clear all", false, v.loaded && len(v.entries) > 0)),
				layout.Rigid(gap(sp2)),
				layout.Rigid(u.button(&v.closeBtn, "Close", false, true)),
			)
		}),
		layout.Rigid(vgap(8)),
	}
	if filtering {
		children = append(children,
			layout.Rigid(func(gtx C) D { return u.input(gtx, &v.filter, "Filter by name or value") }),
			layout.Rigid(vgap(8)))
	}
	if v.err != "" && v.loaded {
		children = append(children, layout.Rigid(u.para(12, v.err, colFail, font.Font{})))
	}
	if note != "" {
		children = append(children, layout.Rigid(u.para(13, note, colMuted, font.Font{})))
	} else {
		children = append(children, layout.Flexed(1, func(gtx C) D {
			gtx.Constraints.Min.Y = 0
			return material.List(u.th, &v.list).Layout(gtx, len(shown), func(gtx C, i int) D {
				return u.runtimeVarRow(gtx, shown[i])
			})
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (u *UI) runtimeVarRow(gtx C, e runner.RuntimeVar) D {
	v := &u.runtimeVars
	r := v.row(e)
	if r.showBtn.Clicked(gtx) {
		r.reveal = !r.reveal
		gtx.Execute(op.InvalidateCmd{})
	}
	if r.moreBtn.Clicked(gtx) {
		r.expanded = !r.expanded
		gtx.Execute(op.InvalidateCmd{})
	}
	if r.copyBtn.Clicked(gtx) {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(e.Value))})
		u.summary = "Copied the value of " + e.Name
		gtx.Execute(op.InvalidateCmd{})
	}
	if r.delBtn.Clicked(gtx) {
		name := e.Name
		u.callVars(func() ([]runner.RuntimeVar, error) { return u.engine.DeleteRuntimeVar(name) })
		u.summary = "Deleted runtime variable " + name
		gtx.Execute(op.InvalidateCmd{})
	}
	hidden := r.secret && !r.reveal
	long := len(r.text) > 200 || strings.Count(r.text, "\n") >= 3

	small := func(b *widget.Clickable, txt string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: sp1}.Layout(gtx, u.push(b, txt, btnStyle{small: true}, true))
		}
	}
	value := func(gtx C) D {
		switch {
		case hidden:
			return u.label(13, masked, colMuted, monoFont)(gtx)
		case r.text == "":
			return u.label(12, "(empty)", colMuted, font.Font{})(gtx)
		case long && r.expanded:
			gtx.Constraints.Min.Y = 0
			gtx.Constraints.Max.Y = gtx.Dp(220)
			ed := material.Editor(u.th, &r.ed, "")
			ed.TextSize, ed.Color, ed.Font = codeSp(13), colFg, monoFont
			dims := ed.Layout(gtx)
			u.editorBar(gtx, &r.ed, dims.Size)
			return dims
		}
		text := r.text
		if long {
			if x := []rune(text); len(x) > 200 {
				text = string(x[:200]) + "…"
			}
		}
		l := material.Label(u.th, codeSp(13), text)
		l.Color, l.Font, l.State = colFg, monoFont, &r.sel
		if long {
			l.MaxLines = 3
		}
		return l.Layout(gtx)
	}
	return layout.Inset{Top: 6, Bottom: 6, Right: 10}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				children := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
					f := monoFont
					f.Weight = font.Bold
					l := material.Label(u.th, codeSp(13), e.Name)
					l.Color, l.Font, l.MaxLines = colCyan, f, 1
					return l.Layout(gtx)
				})}
				if long && !hidden {
					txt := "Expand"
					if r.expanded {
						txt = "Collapse"
					}
					children = append(children, layout.Rigid(small(&r.moreBtn, txt)))
				}
				if r.secret {
					txt := "Show"
					if r.reveal {
						txt = "Hide"
					}
					children = append(children, layout.Rigid(small(&r.showBtn, txt)))
				}
				children = append(children, layout.Rigid(small(&r.copyBtn, "Copy")), layout.Rigid(small(&r.delBtn, "Delete")))
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
			}),
			layout.Rigid(vgap(3)),
			layout.Rigid(value),
			layout.Rigid(vgap(6)),
			layout.Rigid(hline),
		)
	})
}
