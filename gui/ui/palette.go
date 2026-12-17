package ui

import (
	"image"
	"slices"
	"strings"
	"unicode"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// The palette works like VS Code's: it searches requests (Ctrl+K, or Ctrl+P with the ">" taken
// out), or commands when the text starts with ">" (Ctrl+P, Ctrl+Shift+P). Type to filter,
// Enter to run.
const commandPrefix = ">"

type command struct {
	title, detail string
	do            func(gtx C)

	node *collection.Node // of a request
	tags []string
}

type palette struct {
	input           widget.Editor
	commands, files []command
	shown           []command
	query           string
	sel             int
	rows            []widget.Clickable
	list            widget.List
	scrim           widget.Clickable
	focused         bool
}

func (u *UI) openPalette(commands bool) {
	p := &palette{commands: u.commands()}
	p.input.SingleLine, p.input.Submit = true, true
	p.list.Axis = layout.Vertical
	if u.col != nil {
		for _, n := range u.col.Nodes {
			if n.IsDir {
				continue
			}
			rel := n.Rel
			detail := strings.TrimRight(n.Method+"  "+rel+"  "+u.tagNote(rel), " ")
			p.files = append(p.files, command{title: n.Name, detail: detail, node: &n, tags: u.tags[rel], do: func(C) {
				for dir := parentDir(rel); dir != ""; dir = parentDir(dir) {
					delete(u.collapsed, dir)
				}
				u.envGuard(func() { u.selected, u.envs = rel, nil })
			}})
		}
	}
	if commands {
		p.input.SetText(commandPrefix)
		p.input.SetCaret(1, 1)
	}
	p.query = p.input.Text()
	p.shown = p.matches()
	u.palette, u.popup = p, nil
}

// matches is what the typed text selects: the prefix picks the list, the rest filters it.
func (p *palette) matches() []command {
	if rest, ok := strings.CutPrefix(p.query, commandPrefix); ok {
		return filterCommands(p.commands, strings.TrimSpace(rest))
	}
	if q := strings.TrimSpace(p.query); strings.HasPrefix(q, "#") { // tags, exactly
		var known []string
		for _, c := range p.files {
			known = append(known, c.tags...)
		}
		query := collection.ParseQuery(q, known)
		return slices.DeleteFunc(slices.Clone(p.files), func(c command) bool { return !query.Match(*c.node, c.tags) })
	}
	return filterCommands(p.files, p.query)
}

// commands are what can be done from here; ones that don't apply are left out.
func (u *UI) commands() []command {
	var out []command
	add := func(title, keys string, do func(C)) { out = append(out, command{title: title, detail: keys, do: do}) }
	plain := func(f func()) func(C) { return func(C) { f() } }
	add("Open Collection…", "", plain(func() { u.browse(pickOpen) }))
	add("New Collection…", "", plain(func() { u.browse(pickNew) }))
	add("Import Collection…", "", plain(u.importCollection))
	add("New Workspace…", "", plain(u.newWorkspace))
	add("Open Workspace…", "", plain(u.openWorkspace))
	add("Zoom In", "Ctrl +", plain(func() { u.zoomBy(1) }))
	add("Zoom Out", "Ctrl -", plain(func() { u.zoomBy(-1) }))
	add("Reset Zoom", "Ctrl 0", plain(u.resetZoom))
	add("Preferences", "", plain(u.openPreferences))
	add("Cookies", "", plain(u.openCookies))
	add("Toggle Devtools", "", plain(u.toggleDevtools))
	add("Check for Updates", "", plain(func() { u.lookForUpdate(true) }))
	if u.col == nil {
		return out
	}
	if n := u.node(u.selected); n != nil && !n.IsDir {
		add("Send Request", "Ctrl+Enter", plain(u.runSelected))
		if !streamMethod(n.Method) {
			add("Generate Code", "", plain(func() { u.generateCode(u.selected) }))
		}
	}
	if p := u.pageFor(u.selected); p != nil {
		add("Save", "Ctrl+S", plain(func() { u.save(p) }))
		add("Close Tab", "Ctrl+W", plain(func() { u.closePage(p) }))
	}
	if u.node(u.selected) != nil {
		add("Rename…", "F2", plain(func() { u.renameItem(u.selected) }))
		add("Clone", "", plain(func() { u.cloneItem(u.selected) }))
		add("Delete…", "Del", plain(func() { u.deleteItem(u.selected) }))
	}
	add("New Request…", "", plain(func() { u.newRequest(u.currentDir()) }))
	add("New Folder…", "", plain(func() { u.newFolder(u.currentDir()) }))
	add("Run Collection", "Ctrl+Shift+Enter", plain(func() { u.Run("", true) }))
	if u.run != nil {
		add("Cancel Run", "Esc", plain(func() { u.run.Cancel() }))
	}
	add("Export Collection…", "", plain(func() { u.exportCollection(u.col.Root) }))
	add("Open Runner", "", plain(func() { u.openRunner("") }))
	if n := u.node(u.selected); n != nil && (n.IsDir || !streamMethod(n.Method)) {
		add("Load Test: "+n.Name+"…", "", plain(func() { u.openLoad(n.Rel) }))
	}
	add("Load Test Collection…", "", plain(func() { u.openLoad("") }))
	add("Collection Settings", "", plain(func() { u.envGuard(func() { u.selected, u.envs = collectionSel, nil }) }))
	add("Edit Environments…", "", plain(u.openEnvs))
	add("Toggle Layout", "", plain(u.toggleLayout))
	u.gitCommands(add)
	add("Reload from Disk", "F5", plain(u.reload))
	add("Reset Runtime Variables", "", plain(func() {
		u.engine.ResetVars()
		u.vars = nil
	}))
	add("Filter Sidebar", "Ctrl+F", func(gtx C) { gtx.Execute(key.FocusCmd{Tag: &u.filter}) })
	add("Search in Response", "Ctrl+Shift+F", plain(u.openFind))
	add("Environment: none", "", plain(func() { u.setEnv(-1) }))
	for i, e := range u.col.Envs {
		add("Environment: "+e, "", plain(func() { u.setEnv(i) }))
	}
	add("Global Environment: none", "", plain(func() { u.setGlobalEnv(-1) }))
	for i, e := range u.globalEnvs {
		add("Global Environment: "+e, "", plain(func() { u.setGlobalEnv(i) }))
	}
	return out
}

// fuzzy scores how well text matches query (letters in order); lower is better.
func fuzzy(text, query string) (int, bool) {
	t := []rune(strings.ToLower(text))
	score, at := 0, 0
	for _, q := range strings.ToLower(query) {
		if unicode.IsSpace(q) {
			continue
		}
		i := slices.Index(t[at:], q)
		if i < 0 {
			return 0, false
		}
		score += i
		at += i + 1
	}
	if i := strings.Index(strings.ToLower(text), strings.ToLower(query)); i >= 0 {
		score = i - 1000 // the words as typed beat scattered letters
	}
	return score, true
}

func filterCommands(all []command, query string) []command {
	if strings.TrimSpace(query) == "" {
		return all
	}
	type hit struct {
		c     command
		score int
	}
	var hits []hit
	for _, c := range all {
		if s, ok := fuzzy(c.title, query); ok {
			hits = append(hits, hit{c, s})
		} else if s, ok := fuzzy(c.detail+" "+c.title, query); ok {
			hits = append(hits, hit{c, s + 2000})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.score - b.score })
	out := make([]command, len(hits))
	for i, h := range hits {
		out[i] = h.c
	}
	return out
}

func (u *UI) closePalette(gtx C) {
	u.palette = nil
	gtx.Execute(key.FocusCmd{Tag: &u.treeTag})
}

func (u *UI) runCommand(gtx C, i int) {
	p := u.palette
	if i < 0 || i >= len(p.shown) {
		return
	}
	u.closePalette(gtx)
	u.git.shown = false // Git commands open it again
	if u.tools.screen != screenNone {
		u.closeToolScreen() // whatever was picked belongs to the main view
	}
	p.shown[i].do(gtx)
}

func (u *UI) layoutPalette(gtx C) {
	p := u.palette
	if p == nil {
		return
	}
	if !p.focused {
		p.focused = true
		gtx.Execute(key.FocusCmd{Tag: &p.input})
	}
	// Keys first, so the arrows move the selection rather than the caret.
	for {
		ev, ok := gtx.Event(
			key.Filter{Focus: &p.input, Name: key.NameUpArrow},
			key.Filter{Focus: &p.input, Name: key.NameDownArrow},
			key.Filter{Name: key.NameEscape},
		)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch e.Name {
		case key.NameEscape:
			u.closePalette(gtx)
			return
		case key.NameUpArrow:
			p.sel = (p.sel + len(p.shown) - 1) % max(len(p.shown), 1)
		case key.NameDownArrow:
			p.sel = (p.sel + 1) % max(len(p.shown), 1)
		}
		p.list.Position.First, p.list.Position.Offset = max(p.sel-6, 0), 0
	}
	submit := false
	for {
		ev, ok := p.input.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	if q := p.input.Text(); q != p.query {
		p.query, p.sel, p.list.Position = q, 0, layout.Position{}
		p.shown = p.matches()
	}
	for len(p.rows) < len(p.shown) {
		p.rows = append(p.rows, widget.Clickable{})
	}
	for i := range p.shown {
		if p.rows[i].Clicked(gtx) {
			u.runCommand(gtx, i)
			return
		}
	}
	if submit {
		u.runCommand(gtx, p.sel)
		return
	}
	if p.scrim.Clicked(gtx) {
		u.closePalette(gtx)
		return
	}

	p.scrim.Layout(gtx, func(gtx C) D {
		paint.FillShape(gtx.Ops, colScrim, clip.Rect{Max: gtx.Constraints.Max}.Op())
		return D{Size: gtx.Constraints.Max}
	})
	layout.N.Layout(gtx, func(gtx C) D {
		return layout.Inset{Top: 56}.Layout(gtx, func(gtx C) D {
			w := min(gtx.Dp(620), gtx.Constraints.Max.X-gtx.Dp(32))
			gtx.Constraints = layout.Constraints{Min: image.Pt(w, 0), Max: image.Pt(w, min(gtx.Dp(440), gtx.Constraints.Max.Y))}
			return swallow(gtx, p, func(gtx C) D {
				return surface(gtx, radCard, func(gtx C) D {
					return layout.UniformInset(10).Layout(gtx, func(gtx C) D { return u.paletteBody(gtx, p) })
				})
			})
		})
	})
}

func (u *UI) paletteBody(gtx C, p *palette) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	hint := "Search requests by name, or type > for commands"
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return u.box(gtx, &p.input, func(gtx C) D {
				e := material.Editor(u.th, &p.input, hint)
				e.TextSize, e.Color, e.HintColor = fsBody, colFg, colMuted
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return e.Layout(gtx)
			})
		}),
		layout.Rigid(vgap(6)),
		layout.Rigid(func(gtx C) D {
			if len(p.shown) == 0 {
				return u.label(fsBody, "Nothing matches", colMuted, font.Font{})(gtx)
			}
			return material.List(u.th, &p.list).Layout(gtx, len(p.shown), func(gtx C, i int) D {
				c := p.shown[i]
				return p.rows[i].Layout(gtx, func(gtx C) D {
					gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(30)))
					if i == p.sel || p.rows[i].Hovered() {
						rounded(gtx, gtx.Constraints.Max, radCtl, colRow)
					}
					return layout.Inset{Left: 8, Right: 8, Top: 5}.Layout(gtx, func(gtx C) D {
						return textRow(gtx,
							layout.Flexed(1, u.label(fsBody, c.title, colFg, font.Font{})),
							layout.Rigid(u.oneLine(c.detail, colMuted, gtx.Dp(300))),
						)
					})
				})
			})
		}),
	)
}
