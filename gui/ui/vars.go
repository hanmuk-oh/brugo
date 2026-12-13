package ui

import (
	"fmt"
	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"image"
	"image/color"
	"os"
	"regexp"
	"slices"
	"strings"
	"weak"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// {{variables}} in editors are painted in their own colour (another one when nothing defines
// them), and hovering one shows what it resolves to and where that comes from.

var varRefRE = regexp.MustCompile(`\{\{[^{}\n]+\}\}`)

type varRef struct {
	start, end int // runes, braces included
	name       string
}

// findVarRefs lists the {{name}} occurrences of text.
func findVarRefs(text string) []varRef {
	var out []varRef
	runes, done := 0, 0
	for _, m := range varRefRE.FindAllStringIndex(text, -1) {
		runes += len([]rune(text[done:m[0]]))
		n := len([]rune(text[m[0]:m[1]]))
		out = append(out, varRef{runes, runes + n, strings.TrimSpace(text[m[0]+2 : m[1]-2])})
		runes, done = runes+n, m[1]
	}
	return out
}

// varInfo is what is known about one name.
type varInfo struct {
	value, source   string
	defined, secret bool
}

var secretName = gitdiff.SecretName

// secretValue spots values that are credentials whatever they are called.
func secretValue(v string) bool {
	return (strings.HasPrefix(v, "eyJ") && strings.Count(v, ".") == 2) || strings.HasPrefix(v, "Bearer ")
}

const masked = gitdiff.Masked

// lookupVar finds name the way a run would: runtime variables first, then the request's own,
// then what the engine listed (strongest first).
func (u *UI) lookupVar(name string) varInfo { return u.resolveVar(name, 0) }

func (u *UI) resolveVar(name string, depth int) varInfo {
	switch {
	case strings.HasPrefix(name, "?"):
		return varInfo{value: "asked for when you send", source: "Prompt variable", defined: true}
	case strings.HasPrefix(name, "$") && !strings.HasPrefix(name, "$oauth2."):
		if slices.Contains(u.complete.funcs, name[1:]) {
			return varInfo{value: "a new value on every send", source: "Built-in function", defined: true}
		}
		return varInfo{}
	}
	vars := u.allVariables()
	find := func(n string) (variable, bool) {
		for _, v := range vars {
			if v.name == n && v.source == "runtime" {
				return v, true
			}
		}
		for _, v := range vars {
			if v.name == n {
				return v, true
			}
		}
		return variable{}, false
	}
	v, ok := find(name)
	if !ok {
		if env, is := strings.CutPrefix(name, "process.env."); is {
			if val, set := os.LookupEnv(env); set {
				v, ok = variable{name, val, "process"}, true
			}
		}
	}
	if !ok {
		// {{user.id}} reads a property of an object variable.
		if head, _, dotted := strings.Cut(name, "."); dotted {
			if base, found := find(head); found && strings.HasPrefix(strings.TrimSpace(base.value), "{") {
				return varInfo{value: "a property of " + head, source: u.sourceLabel(base.source), defined: true}
			}
		}
		return varInfo{}
	}
	info := varInfo{value: v.value, source: u.sourceLabel(v.source), defined: true}
	info.secret = secretName(v.name) || secretValue(v.value) || u.complete.secrets[v.source+"\x00"+v.name]
	if depth < 4 {
		info.value = varRefRE.ReplaceAllStringFunc(info.value, func(m string) string {
			inner := u.resolveVar(strings.TrimSpace(m[2:len(m)-2]), depth+1)
			if !inner.defined {
				return m
			}
			info.secret = info.secret || inner.secret
			return inner.value
		})
	}
	return info
}

func (u *UI) sourceLabel(source string) string {
	switch source {
	case "runtime":
		return "Runtime variable (set by a script)"
	case "request":
		return "Request variable"
	case "folder":
		return "Folder variable"
	case "collection":
		return "Collection variable"
	case "env":
		return "Environment · " + u.env()
	case "global":
		return "Global environment · " + u.globalEnv()
	case ".env":
		return ".env file"
	case "process":
		return "Process environment"
	case "oauth2":
		return "OAuth 2.0 token"
	}
	return source
}

// varsKey changes whenever the variables of the selection may have.
func (u *UI) varsKey() string {
	return fmt.Sprintf("%d|%s|%s|%s|%p|%p|%t|%d|%d", u.gen, u.selected, u.env(), u.globalEnv(),
		u.col, u.runDone, u.envs == nil, len(u.vars), u.tokens.rev)
}

// syncVariables asks the engine again when the answer may be stale.
func (u *UI) syncVariables() {
	if u.col == nil || u.run != nil || !u.engine.Resident() {
		return
	}
	if key := u.varsKey(); key != u.complete.key {
		u.complete.key = key
		u.fetchVariables()
	}
}

// varHover is the pointer over one editor, and what was found in its text.
type varHover struct {
	text   string
	refs   []varRef
	pos    f32.Point
	inside bool
}

// varOverlay is called after an editor is laid out, in its coordinates. size and f must be
// what the editor was drawn with.
func (u *UI) varOverlay(gtx C, ed *widget.Editor, size unit.Sp, f font.Font, dims D) {
	if ed.Mask != 0 || ed.Len() < 5 || ed.Len() > maxHighlight {
		return
	}
	text := ed.Text()
	h := u.hovers[weak.Make(ed)]
	if h == nil {
		if !strings.Contains(text, "{{") {
			return
		}
		h = &varHover{}
		u.hovers[weak.Make(ed)] = h
	}
	if h.text != text {
		h.text, h.refs = text, findVarRefs(text)
	}
	if len(h.refs) == 0 {
		h.inside = false
		return
	}
	u.syncVariables()
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: h, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Press | pointer.Cancel})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			switch e.Kind {
			case pointer.Enter, pointer.Move:
				h.pos, h.inside = e.Position, true
			default:
				h.inside = false
			}
		}
	}

	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	event.Op(gtx.Ops, h)
	pass.Pop()

	// Until the engine has answered, nothing can be called undefined.
	known := u.complete.loaded && u.engine.Resident()
	runes := []rune(text)
	var regs []widget.Region
	hovered, under := -1, image.Rectangle{}
	for i, ref := range h.refs {
		regs = ed.Regions(ref.start, ref.end, regs)
		if len(regs) == 0 {
			continue // scrolled out of view
		}
		col := synVar
		if known && !u.lookupVar(ref.name).defined {
			col = colFail
		}
		for _, r := range regs {
			if h.inside && h.pos.Round().In(r.Bounds) {
				hovered, under = i, r.Bounds
			}
			tint := col
			tint.A = 0x24
			if hovered == i {
				tint.A = 0x40
			}
			paint.FillShape(gtx.Ops, tint, clip.Rect(r.Bounds).Op())
		}
		if len(regs) == 1 {
			u.paintText(gtx, string(runes[ref.start:ref.end]), size, f, col, regs[0])
			continue
		}
		for j := ref.start; j < ref.end; j++ { // wrapped: rune by rune
			regs = ed.Regions(j, j+1, regs)
			for _, r := range regs {
				if r.Bounds.Dx() > 0 {
					u.paintText(gtx, string(runes[j]), size, f, col, r)
					break
				}
			}
		}
	}
	area.Pop()

	if hovered >= 0 && !u.complete.open && u.popup == nil && u.modal == nil && u.palette == nil {
		u.varTooltip(gtx, h, h.refs[hovered].name, under, known)
	}
}

// paintText draws s over the same text of an editor, in another colour.
func (u *UI) paintText(gtx C, s string, size unit.Sp, f font.Font, col color.NRGBA, reg widget.Region) {
	m := op.Record(gtx.Ops)
	paint.ColorOp{Color: col}.Add(gtx.Ops)
	mat := m.Stop()
	lg := gtx
	lg.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	rec, d := record(lg, func(gtx C) D {
		return widget.Label{MaxLines: 1}.Layout(gtx, u.th.Shaper, f, size, s, mat)
	})
	at(gtx, image.Pt(reg.Bounds.Min.X, reg.Bounds.Max.Y-reg.Baseline-(d.Size.Y-d.Baseline)), rec)
}

// tooltipText is the three lines of a variable's tooltip.
func (u *UI) tooltipText(name string, known bool) (value, source string, col color.NRGBA) {
	info := u.lookupVar(name)
	switch {
	case !info.defined && !known:
		return "…", "Looking it up", colMuted
	case !info.defined:
		return "Not defined", "No environment, collection, folder, request or runtime variable has this name", colFail
	case info.secret && info.value != "":
		return masked, info.source + " · secret", synVar
	case info.value == "":
		return "(empty)", info.source, synVar
	}
	if r := []rune(info.value); len(r) > 400 {
		info.value = string(r[:400]) + "…"
	}
	return info.value, info.source, synVar
}

// varTooltip draws the card below the token, or above it when the window ends first.
func (u *UI) varTooltip(gtx C, h *varHover, name string, token image.Rectangle, known bool) {
	value, source, col := u.tooltipText(name, known)
	u.tip = [3]string{name, value, source}
	rec := op.Record(gtx.Ops)
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(380), gtx.Dp(220))}
	call, d := record(g, func(gtx C) D {
		return surface(gtx, radCtl, func(gtx C) D {
			return layout.Inset{Top: 8, Bottom: 8, Left: 10, Right: 10}.Layout(gtx, func(gtx C) D {
				line := func(txt string, sz unit.Sp, c color.NRGBA, f font.Font, max int) layout.Widget {
					return func(gtx C) D {
						l := material.Label(u.th, sz, txt)
						l.Color, l.Font, l.MaxLines = c, f, max
						return l.Layout(gtx)
					}
				}
				bold := monoFont
				bold.Weight = font.Bold
				valueCol := colFg
				if value == "Not defined" {
					valueCol = colFail
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(line(name, codeSp(12), col, bold, 1)),
					layout.Rigid(vgap(4)),
					layout.Rigid(line(value, codeSp(13), valueCol, monoFont, 6)),
					layout.Rigid(vgap(4)),
					layout.Rigid(line(source, 11, colMuted, font.Font{}, 3)),
				)
			})
		})
	})
	// The editor's place in the window follows from where the pointer is in both.
	origin := u.mouse.Sub(h.pos.Round())
	p := image.Pt(token.Min.X, token.Max.Y+gtx.Dp(6))
	if w := u.winSize.X; w > 0 {
		p.X = min(p.X, w-origin.X-d.Size.X-gtx.Dp(6))
		p.X = max(p.X, gtx.Dp(6)-origin.X)
	}
	if win := u.winSize.Y; win > 0 && origin.Y+p.Y+d.Size.Y > win {
		p.Y = token.Min.Y - d.Size.Y - gtx.Dp(6)
	}
	at(gtx, p, call)
	op.Defer(gtx.Ops, rec.Stop())
}
