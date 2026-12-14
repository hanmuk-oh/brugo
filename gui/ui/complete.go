package ui

import (
	"encoding/json"
	"image"
	"image/color"
	"slices"
	"strings"
	"time"
	"unicode"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/jscomplete"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Autocomplete for {{variables}} and built-in {{$functions}}: it opens by itself after "{{",
// or on Ctrl+Space in any request editor. Code completion (jscomplete.go) uses the same list.

type variable struct{ name, value, source string }

type suggestion = jscomplete.Suggestion

const modeEnv = "env" // an environment variable's value

type completer struct {
	target    *widget.Editor // the focused editor, as of the last frame
	lang      int
	open      bool
	forced    bool // opened with Ctrl+Space, so no "{{" is needed
	start     int  // rune offset where the typed prefix begins
	braces    bool // the prefix follows "{{"
	sel       int
	dismissed int // start offset that Esc closed, -1 = none
	items     []suggestion
	rows      []widget.Clickable
	list      widget.List
	show      bool // the target was laid out in this frame
	visible   int  // rows that fit

	vars     []variable
	funcs    []string
	fetchFor string // request the variables were last asked for

	// for the colouring of {{variables}}
	secrets map[string]bool // "source\x00name" of those declared secret
	loaded  bool            // the engine has answered for this collection
	key     string          // what vars were fetched for, see varsKey

	away        bool   // tag of the area around the open list
	beforeSpace string // editor text when Ctrl+Space was pressed
	spaceAt     int

	text  string // of the target in the last frame: code completion opens on typing
	caret int
	code  bool // the open list is code, not variables

	resp     *runner.Result // the response whose body is decoded below
	respBody any

	envKeys []string // of .env, names only
	envRoot string
	envRead time.Time
}

func isNameRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_-.$", r)
}

// completionAt finds what is being typed at caret.
func completionAt(text []rune, caret int, forced bool) (start int, braces, ok bool) {
	caret = min(max(caret, 0), len(text))
	for i := caret; i >= 2; i-- {
		if c := text[i-1]; c == '\n' || c == '}' {
			break
		}
		if text[i-1] == '{' && text[i-2] == '{' {
			return i, true, true
		}
	}
	if !forced {
		return 0, false, false
	}
	for start = caret; start > 0 && isNameRune(text[start-1]); start-- {
	}
	return start, false, true
}

var scriptGetter = map[string]string{
	"runtime": "bru.getVar", "env": "bru.getEnvVar", "global": "bru.getGlobalEnvVar",
	"collection": "bru.getCollectionVar", "folder": "bru.getFolderVar", "request": "bru.getRequestVar",
}

// suggestions lists what matches prefix, names that start with it first.
func suggestions(vars []variable, funcs []string, lang int, braces bool, prefix string) []suggestion {
	want := strings.ToLower(prefix)
	var head, tail []suggestion
	add := func(s suggestion, match string) {
		m := strings.ToLower(match)
		switch {
		case strings.HasPrefix(m, want) || strings.HasPrefix(strings.TrimPrefix(m, "$"), want):
			head = append(head, s)
		case strings.Contains(m, want):
			tail = append(tail, s)
		}
	}
	wrap := func(name string) string {
		if braces {
			return name
		}
		return "{{" + name + "}}"
	}
	script := lang == langJS && !braces
	for _, v := range vars {
		s := suggestion{Label: v.name, Detail: v.value, Source: v.source, Insert: wrap(v.name)}
		if script {
			get := scriptGetter[v.source]
			if get == "" {
				continue
			}
			s.Insert = get + `("` + v.name + `")`
		}
		if secretName(v.name) || secretValue(v.value) {
			s.Detail = masked
		}
		add(s, v.name)
	}
	if script {
		return append(head, tail...)
	}
	for _, f := range funcs {
		add(suggestion{Label: "$" + f, Source: "function", Insert: wrap("$" + f)}, "$"+f)
	}
	return append(head, tail...)
}

// fetchVariables asks the engine what is defined for the selected request.
func (u *UI) fetchVariables() {
	c := &u.complete
	if u.col == nil || !u.engine.Resident() {
		return
	}
	path := u.selected
	if path == collectionSel {
		path = ""
	}
	c.fetchFor = path
	u.call("completions", map[string]any{"path": path}, func(out map[string]any) {
		c.vars, c.funcs, c.secrets, c.loaded = nil, nil, map[string]bool{}, true
		for _, v := range listOf(out["variables"]) {
			c.vars = append(c.vars, variable{str(v["name"]), str(v["value"]), str(v["source"])})
			if secret, _ := v["secret"].(bool); secret {
				c.secrets[str(v["source"])+"\x00"+str(v["name"])] = true
			}
		}
		if arr, ok := out["functions"].([]any); ok {
			for _, f := range arr {
				c.funcs = append(c.funcs, str(f))
			}
		}
		slices.Sort(c.funcs)
	})
}

// draftVariables are the page's own variables, including ones not saved yet.
func (u *UI) draftVariables() []variable {
	var out []variable
	if p := u.pageFor(u.selected); p != nil && p.draft != nil {
		source := [...]string{kindRequest: "request", kindFolder: "folder", kindCollection: "collection"}[p.draft.kind]
		for _, r := range p.draft.preVars {
			if r.on.Value && r.key.Text() != "" {
				out = append(out, variable{r.key.Text(), r.val.Text(), source})
			}
		}
	}
	return out
}

func (u *UI) allVariables() []variable { return mergeVariables(u.draftVariables(), u.complete.vars) }

// mergeVariables puts the page's unsaved variables before the known ones and in place of those
// they would replace. One that a run would not use, a runtime variable having its name, is left
// out: the list shows what a run would send.
func mergeVariables(draft, known []variable) []variable {
	source := map[string]string{}
	for _, v := range known {
		source[v.name] = v.source
	}
	var out []variable
	seen := map[string]bool{}
	for _, v := range draft {
		if s, ok := source[v.name]; ok && jscomplete.Outranks(s, v.source) {
			continue
		}
		if !seen[v.name] {
			seen[v.name] = true
			out = append(out, v)
		}
	}
	for _, v := range known {
		if !seen[v.name] {
			out = append(out, v)
		}
	}
	return out
}

func (c *completer) close() { c.open, c.forced = false, false }

// completionKeys runs before any editor sees the frame's keys, so that the list gets the
// arrows, Enter, Tab and Esc while it is open.
func (u *UI) completionKeys(gtx C) {
	c := &u.complete
	ed := c.target
	if ed == nil || u.modal != nil {
		return
	}
	for i := range c.rows {
		if c.rows[i].Clicked(gtx) && c.open && i < len(c.items) {
			u.accept(i)
			gtx.Execute(key.FocusCmd{Tag: ed})
		}
	}
	filters := []key.Filter{{Focus: ed, Name: key.NameSpace, Required: key.ModShortcut}}
	if c.open && len(c.items) > 0 {
		for _, n := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NameReturn, key.NameEnter, key.NameTab, key.NameEscape} {
			filters = append(filters, key.Filter{Focus: ed, Name: n})
		}
	}
	for _, f := range filters {
		for {
			ev, ok := gtx.Event(f)
			if !ok {
				break
			}
			e, ok := ev.(key.Event)
			if !ok || e.State != key.Press {
				continue
			}
			switch e.Name {
			case key.NameSpace:
				// Windows also types the space; remember the text so it can be taken out again.
				c.beforeSpace = ed.Text()
				c.spaceAt, _ = ed.Selection()
				c.forced, c.open, c.dismissed, c.sel = true, true, -1, 0
				u.fetchVariables()
			case key.NameUpArrow:
				c.sel = (c.sel + len(c.items) - 1) % max(len(c.items), 1)
			case key.NameDownArrow:
				c.sel = (c.sel + 1) % max(len(c.items), 1)
			case key.NameReturn, key.NameEnter, key.NameTab:
				u.accept(c.sel)
			case key.NameEscape:
				c.dismissed = c.start
				c.close()
			}
			c.scrollToSelection()
		}
	}
}

func (c *completer) scrollToSelection() {
	visible := max(c.visible, 1)
	switch {
	case c.sel < c.list.Position.First:
		c.list.Position.First, c.list.Position.Offset = c.sel, 0
	case c.sel >= c.list.Position.First+visible:
		c.list.Position.First, c.list.Position.Offset = c.sel-visible+1, 0
	}
}

func (c *completer) dropTypedSpace() {
	if c.beforeSpace == "" {
		return
	}
	old, now := []rune(c.beforeSpace), []rune(c.target.Text())
	if at := c.spaceAt; at <= len(old) && string(now) == string(old[:at])+" "+string(old[at:]) {
		c.target.SetCaret(at+1, at)
		c.target.Insert("")
		c.beforeSpace = ""
	} else if string(now) != string(old) {
		c.beforeSpace = "" // something else was typed
	}
}

// accept replaces the typed prefix with suggestion i.
func (u *UI) accept(i int) {
	c := &u.complete
	if c.target == nil || i < 0 || i >= len(c.items) {
		return
	}
	ed := c.target
	text := []rune(ed.Text())
	caret, _ := ed.Selection()
	item := c.items[i]
	start := max(c.start-item.Back, 0)
	s, from, to := item.Insert, 0, 0
	if c.code {
		s, from, to = jscomplete.WithIndent(s, jscomplete.LineIndent(text, min(start, len(text))))
	}
	after := ""
	if caret <= len(text) {
		after = string(text[caret:min(caret+2, len(text))])
	}
	if c.braces && after != "}}" {
		s += "}}"
	}
	ed.SetCaret(caret, start)
	ed.Insert(s)
	if c.braces && after == "}}" {
		ed.MoveCaret(2, 2)
	}
	if c.code {
		ed.SetCaret(start+to, start+from)
	}
	c.close()
	c.dismissed = -1
	c.text = ed.Text() // inserting is not typing: don't open again
	c.caret, _ = ed.Selection()
}

// completionMode is what the editor holds, "" for plain text.
func (u *UI) completionMode(ed *widget.Editor, lang int) string {
	if s := u.envs; s != nil {
		if s.draft != nil && slices.ContainsFunc(s.draft.rows, func(r *envRow) bool { return &r.val == ed }) {
			return modeEnv
		}
		return ""
	}
	if p := u.pageFor(u.selected); p != nil && p.draft != nil {
		d := p.draft
		switch {
		case ed == &d.pre:
			return jscomplete.ModePre
		case ed == &d.post:
			return jscomplete.ModePost
		case lang != langJS && slices.ContainsFunc(d.asserts, func(r *kvRow) bool { return &r.key == ed }):
			return jscomplete.ModeAssert
		}
	}
	if lang == langJS {
		return jscomplete.ModeTests
	}
	return ""
}

// jsContext gathers what code completion knows: the last response of the selected request.
func (u *UI) jsContext(mode string) jscomplete.Context {
	c := &u.complete
	out := jscomplete.Context{Mode: mode}
	r := u.results[u.selected]
	if r == nil {
		return out
	}
	if r != c.resp {
		c.resp, c.respBody = r, nil
		if r.Away { // borrowed: it goes back unless it is the one on screen
			u.bodies.load(r)
			defer u.bodies.park(r)
		}
		body := r.Raw
		if body == "" {
			body = r.Body
		}
		if len(body) <= 4<<20 {
			if json.Unmarshal([]byte(body), &c.respBody) != nil {
				c.respBody = nil
			}
		}
	}
	out.Body = c.respBody
	for _, h := range r.Headers {
		out.Headers = append(out.Headers, strings.ToLower(h.Key))
	}
	slices.Sort(out.Headers)
	out.Headers = slices.Compact(out.Headers)
	return out
}

// envVariablesFor is the list for an environment value: of .env only the names, never a value.
func (u *UI) envVariablesFor(now time.Time) []variable {
	c := &u.complete
	if root := u.col.Root; root != c.envRoot || now.Sub(c.envRead) > time.Second {
		c.envKeys, c.envRoot, c.envRead = collection.DotEnvKeys(root), root, now
	}
	var out []variable
	for _, k := range c.envKeys {
		out = append(out, variable{name: processEnv + k, source: ".env"})
	}
	for _, v := range u.allVariables() {
		if v.source != ".env" {
			out = append(out, v)
		}
	}
	return out
}

const processEnv = "process.env."

// completion is called right after an editor is laid out, in the editor's coordinates.
func (u *UI) completion(gtx C, ed *widget.Editor, lang int) {
	c := &u.complete
	if ed.ReadOnly || u.modal != nil {
		return
	}
	focused := gtx.Focused(ed)
	if !focused && c.target == ed && c.open {
		// Clicking a suggestion moves the focus to it for a moment.
		for i := range c.rows {
			focused = focused || gtx.Focused(&c.rows[i]) || c.rows[i].Pressed()
		}
	}
	if !focused {
		if c.target == ed {
			c.close()
			c.target = nil
		}
		return
	}
	if c.target != ed {
		c.close()
		c.target, c.dismissed = ed, -1
		c.text = ed.Text()
		c.caret, _ = ed.Selection()
		gtx.Execute(op.InvalidateCmd{}) // so completionKeys knows the editor next frame
	}
	c.lang = lang

	for {
		if _, ok := gtx.Event(pointer.Filter{Target: &c.away, Kinds: pointer.Press}); !ok {
			break
		}
		if c.open {
			c.dismissed = c.start
			c.close()
			gtx.Execute(op.InvalidateCmd{})
			return
		}
	}
	c.dropTypedSpace()
	full := ed.Text()
	text := []rune(full)
	caret, end := ed.Selection()
	typed, moved := full != c.text, caret != c.caret
	c.text, c.caret = full, caret
	start, braces, ok := completionAt(text, caret, c.forced)
	var fields []suggestion // from a GraphQL schema or for code
	if lang == langGraphQL && !braces && caret == end {
		if at, items, found := u.gqlSuggest(text, caret, c.forced); found {
			start, fields, ok = at, items, true
		}
	}
	mode, code := u.completionMode(ed, lang), false
	if !braces && caret == end && caret <= len(text) {
		switch mode {
		case jscomplete.ModePre, jscomplete.ModePost, jscomplete.ModeTests, jscomplete.ModeAssert:
			// Unlike {{ }}, code is everywhere: open only when something is typed, so that the
			// arrows keep moving through the script.
			if !c.forced && !typed && (!c.open || moved) {
				c.close()
				if moved {
					c.dismissed = -1
				}
				return
			}
			code = true
			res, found := jscomplete.Suggest(u.jsContext(mode), text, caret, c.forced)
			start, ok = res.Start, found || c.forced
			fields = res.Items
			if c.forced && !res.Member && mode != jscomplete.ModeAssert {
				fields = append(fields, suggestions(u.allVariables(), nil, langJS, false, res.Prefix)...)
			}
			if fields == nil {
				fields = []suggestion{}
			}
		case modeEnv:
			// "process.env." typed without braces would be sent as it is: complete it with them.
			word := caret
			for word > 0 && isNameRune(text[word-1]) {
				word--
			}
			if prefix := string(text[word:caret]); strings.HasPrefix(prefix, processEnv) && (c.open || typed || c.forced) {
				start, ok = word, true
				fields = []suggestion{}
				for _, s := range suggestions(u.envVariablesFor(gtx.Now), nil, langNone, false, prefix) {
					if s.Source == ".env" {
						fields = append(fields, s)
					}
				}
			}
		}
	}
	if !ok || caret != end || (start == c.dismissed && !c.forced) {
		c.close()
		if !ok {
			c.dismissed = -1
		}
		return
	}
	if !c.open {
		c.open, c.sel, c.list.Position = true, 0, layout.Position{}
		u.fetchVariables()
	}
	c.start, c.braces, c.code = start, braces, code
	if c.items = fields; fields == nil {
		var vars []variable
		if mode == modeEnv {
			vars = u.envVariablesFor(gtx.Now)
		} else {
			vars = u.allVariables()
		}
		c.items = suggestions(vars, c.funcs, lang, braces, string(text[start:min(caret, len(text))]))
		for i, s := range c.items {
			if c.secrets[s.Source+"\x00"+s.Label] {
				c.items[i].Detail = masked
			}
		}
	}
	c.sel = min(c.sel, max(len(c.items)-1, 0))
	if len(c.items) == 0 {
		return
	}
	for len(c.rows) < len(c.items) {
		c.rows = append(c.rows, widget.Clickable{})
	}
	markCaret(gtx, ed.CaretCoords().Round())
	c.show = true
}

// The list is drawn from the root, where the window's edges are known. The editor only marks
// where its caret is.
const (
	caretName           = "Completion caret"
	completionPanelName = "Completion list"
)

// markCaret names the area of the line the caret is on; p is its place on the baseline. It is
// deferred to stand outside every clip: caretLine can't see areas nested inside another that
// has semantics of its own, such as a scrolling list.
func markCaret(gtx C, p image.Point) {
	m := op.Record(gtx.Ops)
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Min: p.Sub(image.Pt(0, gtx.Sp(codeSp(13)))), Max: p.Add(image.Pt(1, gtx.Dp(6)))}.Push(gtx.Ops)
	semantic.DescriptionOp(caretName).Add(gtx.Ops)
	area.Pop()
	pass.Pop()
	op.Defer(gtx.Ops, m.Stop())
}

// caretLine finds, in window coordinates, what markCaret named in the frame so far.
func caretLine(ops *op.Ops) (image.Rectangle, bool) {
	var probe input.Router
	probe.Frame(ops)
	for _, n := range probe.AppendSemantics(nil) {
		if n.Desc.Description == caretName {
			return n.Desc.Bounds, true
		}
	}
	return image.Rectangle{}, false
}

const (
	completionRows  = 8
	completionInset = unit.Dp(3)
	labelMax        = unit.Dp(320)
	detailMax       = unit.Dp(240)
	docMax          = unit.Dp(320) // how wide the description may make the list
)

// layoutCompletion draws the open list under the caret, or above it near the bottom of the
// window. It runs after everything that has an editor.
func (u *UI) layoutCompletion(gtx C) {
	c := &u.complete
	if !c.show || !c.open || len(c.items) == 0 {
		return
	}
	caret, ok := caretLine(gtx.Ops)
	if !ok {
		return
	}
	win, margin := gtx.Constraints.Max, gtx.Dp(sp2)
	rowH := u.completionRowHeight(gtx)
	width := min(u.completionWidth(gtx), win.X-2*margin)
	footer, footerH := u.hintDoc(gtx, width-2*gtx.Dp(completionInset))
	chrome := 2*gtx.Dp(completionInset) + footerH

	rows := min(len(c.items), completionRows)
	below, above := win.Y-margin-caret.Max.Y, caret.Min.Y-margin
	up := rows*rowH+chrome > below && above > below
	space := below
	if up {
		space = above
	}
	rows = max(min(rows, (space-chrome)/rowH), 1)
	c.visible = rows
	size := image.Pt(width, rows*rowH+chrome)
	p := image.Pt(max(min(caret.Min.X, win.X-margin-width), margin), caret.Max.Y)
	if up {
		p.Y = caret.Min.Y - size.Y
	}

	m := op.Record(gtx.Ops)
	// Around the list, the whole window: clicks go on to what they were aimed at.
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect{Max: win}.Push(gtx.Ops)
	event.Op(gtx.Ops, &c.away)
	area.Pop()
	pass.Pop()
	off := op.Offset(p).Push(gtx.Ops)
	named := clip.Rect{Max: size}.Push(gtx.Ops)
	semantic.DescriptionOp(completionPanelName).Add(gtx.Ops)
	named.Pop()
	g := gtx
	g.Constraints = layout.Exact(size)
	// presses in the list are not "outside"
	swallow(g, &c.items, func(gtx C) D { return u.completionList(gtx, rowH, footer) })
	off.Pop()
	op.Defer(gtx.Ops, m.Stop())
}

func (u *UI) textSize(gtx C, w layout.Widget) image.Point {
	gtx.Constraints = layout.Constraints{Max: image.Pt(1<<20, 1<<20)}
	m := op.Record(gtx.Ops)
	d := w(gtx)
	m.Stop()
	return d.Size
}

func (u *UI) completionRowHeight(gtx C) int {
	return max(gtx.Dp(22), u.textSize(gtx, u.oneLine("Ag", colFg, 1<<20)).Y+gtx.Dp(sp1))
}

// completionWidth fits the widest of all the suggestions, shown or not, so that it holds
// still while the list is scrolled.
func (u *UI) completionWidth(gtx C) int {
	c := &u.complete
	text := func(s string, limit unit.Dp) int {
		return min(u.textSize(gtx, u.oneLine(s, colFg, 1<<20)).X, gtx.Dp(limit))
	}
	width, doc := 0, 0
	for _, s := range c.items {
		row := 2*gtx.Dp(sp2) + text(s.Label, labelMax)
		if s.Detail != "" {
			row += gtx.Dp(sp4) + text(s.Detail, detailMax)
		}
		if s.Source != "" {
			row += gtx.Dp(sp3) + text(s.Source, detailMax)
		}
		width = max(width, row)
		if s.Doc != "" {
			one := u.textSize(gtx, material.Label(u.th, fsSmall, s.Doc).Layout).X
			doc = max(doc, min(one+2*gtx.Dp(sp2), gtx.Dp(docMax)))
		}
	}
	width += 2 * gtx.Dp(completionInset)
	if len(c.items) > completionRows {
		width += gtx.Dp(material.List(u.th, &c.list).Width())
	}
	return min(max(width, doc+2*gtx.Dp(completionInset), gtx.Dp(180)), gtx.Dp(560))
}

func (u *UI) completionList(gtx C, rowH int, footer layout.Widget) D {
	c := &u.complete
	return surface(gtx, radCtl, func(gtx C) D {
		return layout.UniformInset(completionInset).Layout(gtx, func(gtx C) D {
			c.list.Axis = layout.Vertical
			list := material.List(u.th, &c.list)
			if len(c.items) <= completionRows {
				list.AnchorStrategy = material.Overlay
			}
			rows := func(gtx C) D {
				return list.Layout(gtx, len(c.items), func(gtx C, i int) D {
					if i >= len(c.items) {
						return D{}
					}
					s := c.items[i]
					return c.rows[i].Layout(gtx, func(gtx C) D {
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, rowH))
						if i == c.sel || c.rows[i].Hovered() {
							fill(gtx, colRow)
						}
						return layout.Inset{Left: sp2, Right: sp2}.Layout(gtx, func(gtx C) D {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(u.oneLine(s.Label, synVar, gtx.Dp(labelMax))),
								layout.Flexed(1, func(gtx C) D {
									width := gtx.Constraints.Max.X
									var d D
									if s.Detail != "" {
										d = layout.Inset{Left: sp4}.Layout(gtx, u.oneLine(s.Detail, colMuted, 1<<20))
									}
									d.Size.X = width // the source goes to the right edge
									return d
								}),
								layout.Rigid(func(gtx C) D {
									if s.Source == "" {
										return D{}
									}
									return layout.Inset{Left: sp3}.Layout(gtx, u.oneLine(s.Source, colCyan, gtx.Dp(detailMax)))
								}),
							)
						})
					})
				})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Flexed(1, rows), layout.Rigid(footer))
		})
	})
}

// hintDoc is the line under the list that says what the hovered or selected hint does, and
// its height at width: that of the longest description, so the list doesn't change size.
func (u *UI) hintDoc(gtx C, width int) (layout.Widget, int) {
	c := &u.complete
	doc := ""
	if c.sel < len(c.items) {
		doc = c.items[c.sel].Doc
	}
	first := c.list.Position.First
	for i := first; i < min(first+c.list.Position.Count, len(c.items), len(c.rows)); i++ {
		if c.rows[i].Hovered() {
			doc = c.items[i].Doc
		}
	}
	line := func(doc string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Left: sp2, Right: sp2, Top: sp1, Bottom: completionInset}.Layout(gtx, func(gtx C) D {
				l := material.Label(u.th, fsSmall, doc)
				l.Color, l.MaxLines = colMuted, 3
				return l.Layout(gtx)
			})
		}
	}
	g := gtx
	g.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, 1<<20)}
	height := 0
	for _, s := range c.items {
		if s.Doc != "" {
			m := op.Record(g.Ops)
			height = max(height, line(s.Doc)(g).Size.Y)
			m.Stop()
		}
	}
	footer := func(gtx C) D {
		if height == 0 {
			return D{}
		}
		if doc != "" {
			line(doc)(gtx)
		}
		return D{Size: image.Pt(gtx.Constraints.Max.X, height)}
	}
	return footer, height
}

func (u *UI) oneLine(txt string, col color.NRGBA, maxWidth int) layout.Widget {
	return func(gtx C) D {
		gtx.Constraints.Min.X = 0
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, maxWidth)
		l := material.Label(u.th, fsSmall, strings.ReplaceAll(txt, "\n", " "))
		l.Color, l.Font, l.MaxLines = col, monoFont, 1
		return l.Layout(gtx)
	}
}
