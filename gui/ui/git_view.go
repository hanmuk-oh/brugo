package ui

// The Git button of the top bar and the Git screen.

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"path"
	"slices"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// gitIcon draws a branch: a trunk, a side line leaving it, and their commits.
func gitIcon(c color.NRGBA) func(C, int) {
	return func(gtx C, px int) {
		s := float32(px)
		stroke := func(build func(p *clip.Path)) {
			var p clip.Path
			p.Begin(gtx.Ops)
			build(&p)
			paint.FillShape(gtx.Ops, c, clip.Stroke{Path: p.End(), Width: max(s*0.11, 1)}.Op())
		}
		stroke(func(p *clip.Path) {
			p.MoveTo(f32.Pt(s*0.28, s*0.2))
			p.LineTo(f32.Pt(s*0.28, s*0.8))
		})
		stroke(func(p *clip.Path) {
			p.MoveTo(f32.Pt(s*0.74, s*0.3))
			p.CubeTo(f32.Pt(s*0.74, s*0.55), f32.Pt(s*0.5, s*0.52), f32.Pt(s*0.28, s*0.66))
		})
		r := s * 0.15
		for _, at := range []f32.Point{{X: 0.28, Y: 0.17}, {X: 0.28, Y: 0.83}, {X: 0.74, Y: 0.27}} {
			center := at.Mul(s)
			dot := image.Rect(int(center.X-r), int(center.Y-r), int(center.X+r+0.5), int(center.Y+r+0.5))
			paint.FillShape(gtx.Ops, c, clip.Ellipse(dot).Op(gtx.Ops))
		}
	}
}

func (u *UI) gitBranchName() string {
	st := &u.git.status
	if st.Detached() {
		if st.DetachedAtName != "" {
			return "detached at " + st.DetachedAtName
		}
		return "detached at " + st.Head[:min(len(st.Head), 7)]
	}
	return st.Branch
}

// gitButton is the top bar's way in: to the repository, or to setting one up. It is inert only
// without git.
func (u *UI) gitButton(gtx C) D {
	u.gitSync()
	g := &u.git
	// Saves, renames and the like have just finished.
	if u.pending > 0 {
		g.sawOps = true
	} else if g.sawOps {
		g.sawOps = false
		u.gitRefresh()
	}
	on := g.probed && !g.missing
	g.tipShown = false
	if g.button.Clicked(gtx) && on {
		if u.gitShown() {
			u.closeGit()
		} else {
			u.openGit(g.tab)
		}
		gtx.Execute(invalidate)
	}
	fg := colFg
	if !on { // not disabled: it has to notice the pointer to say why
		fg = colFaint
	}
	gtx.Constraints.Min = image.Point{}
	dims := g.button.Layout(gtx, func(gtx C) D {
		bg, edge, _ := controlColors(btnSecondary, true, on && (g.button.Hovered() || gtx.Focused(&g.button)), g.button.Pressed())
		if u.gitShown() {
			bg = colRow
		}
		content, inner := record(gtx, func(gtx C) D {
			items := []layout.FlexChild{layout.Rigid(icon(14, gitIcon(fg)))}
			if g.repo == nil {
				items = append(items, layout.Rigid(gap(6)), layout.Rigid(u.label(fsBody, "Git", fg, font.Font{})))
			} else {
				// The top bar is full in a narrow window: the icon and the count remain.
				narrow := u.winSize.X > 0 && u.winSize.X < gtx.Dp(1050)
				items = append(items, layout.Rigid(gap(6)), layout.Rigid(func(gtx C) D {
					if narrow {
						return D{}
					}
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(130))
					l := material.Label(u.th, fsBody, u.gitBranchName())
					l.Color, l.MaxLines = fg, 1
					return l.Layout(gtx)
				}))
				if n := len(g.status.Files); n > 0 {
					items = append(items, layout.Rigid(gap(6)), layout.Rigid(func(gtx C) D {
						return card(gtx, tint(colAccent, 0x30), 8, func(gtx C) D {
							return layout.Inset{Left: 6, Right: 6}.Layout(gtx, u.label(fsCaption, fmt.Sprint(n), colAccent, boldFont))
						})
					}))
				}
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
		})
		size := image.Pt(inner.Size.X+2*gtx.Dp(10), max(gtx.Dp(ctlH), inner.Size.Y+gtx.Dp(sp2)))
		frame(gtx, size, radCtl, bg, edge)
		at(gtx, size.Sub(inner.Size).Div(2), content)
		return D{Size: size}
	})
	if g.missing && g.button.Hovered() {
		g.tipShown = true
		u.tooltip(gtx, image.Pt(0, dims.Size.Y), false, "Git is not installed")
	}
	return dims
}

// tooltip draws a note below at, over whatever comes later; endAt puts its right edge there
// rather than its left one.
func (u *UI) tooltip(gtx C, at image.Point, endAt bool, text string) {
	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(300), gtx.Dp(80))}
	note, dims := record(g, func(gtx C) D {
		return surface(gtx, radCtl, func(gtx C) D {
			return layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 10}.Layout(gtx, u.para(fsSmall, text, colFg, font.Font{}))
		})
	})
	if endAt {
		at.X -= dims.Size.X
	}
	if at.Y < 0 { // a negative y is where the note's foot goes, above
		at.Y -= dims.Size.Y
	} else {
		at.Y += gtx.Dp(6)
	}
	m := op.Record(gtx.Ops)
	op.Offset(at).Add(gtx.Ops)
	note.Add(gtx.Ops)
	op.Defer(gtx.Ops, m.Stop())
}

func (u *UI) gitShortcuts(gtx C) {
	g := &u.git
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: key.NameEscape},
			key.Filter{Name: key.NameF5},
			key.Filter{Name: key.NameReturn, Required: key.ModShortcut},
			key.Filter{Focus: &u.treeTag, Name: key.NameUpArrow},
			key.Filter{Focus: &u.treeTag, Name: key.NameDownArrow},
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
			if u.popup != nil {
				u.popup = nil
			} else if !u.closeMenus() {
				u.closeGit()
			}
		case key.NameF5:
			u.reload()
		case key.NameReturn:
			if g.tab == gitChanges && g.repo != nil {
				u.gitCommit()
			}
		case key.NameUpArrow, key.NameDownArrow:
			if g.tab != gitChanges {
				continue
			}
			all := u.gitSelectable()
			i := slices.Index(all, g.sel)
			if e.Name == key.NameUpArrow {
				i--
			} else {
				i++
			}
			if i >= 0 && i < len(all) {
				u.gitSelectFile(all[i])
			}
		}
	}
}

// ---------------------------------------------------------------- selection

// gitSelectable are the files of the changes list, in the order shown.
func (u *UI) gitSelectable() []gitSel {
	conflicts, staged, unstaged := u.gitFiles()
	var out []gitSel
	for _, f := range conflicts {
		out = append(out, gitSel{false, f.Path})
	}
	for _, f := range staged {
		out = append(out, gitSel{true, f.Path})
	}
	for _, f := range unstaged {
		out = append(out, gitSel{false, f.Path})
	}
	return out
}

// gitSelectFile shows the diff of a changed file; a selection that is gone moves on.
func (u *UI) gitSelectFile(sel gitSel) {
	g := &u.git
	all := u.gitSelectable()
	if !slices.Contains(all, sel) {
		if i := slices.IndexFunc(all, func(s gitSel) bool { return s.path == sel.path }); i >= 0 {
			sel = all[i] // staged or unstaged since
		} else if len(all) > 0 {
			sel = all[0]
		} else {
			g.sel = gitSel{}
			g.view.clear()
			return
		}
	}
	g.sel = sel
	i := slices.IndexFunc(g.status.Files, func(f runner.GitFile) bool { return f.Path == sel.path })
	if i < 0 {
		return
	}
	u.gitShowDiff(u.gitSpecFor(g.status.Files[i], sel.staged))
}

func (u *UI) gitSpecFor(f runner.GitFile, staged bool) gitSpec {
	from := f.Path
	if f.Orig != "" {
		from = f.Orig
	}
	code := f.Work
	spec := gitSpec{title: u.gitTitle(f.Path, "")}
	switch {
	case f.Conflict:
		code = 'U'
		spec.old = gitSide{exists: true, rev: "HEAD", path: f.Path}
		spec.new = gitSide{exists: true, work: true, path: f.Path}
	case staged:
		code = f.Index
		spec.title = u.gitTitle(f.Path, f.Orig)
		spec.old = gitSide{exists: code != 'A', rev: "HEAD", path: from}
		spec.new = gitSide{exists: code != 'D', path: f.Path}
	case f.Untracked:
		code = '?'
		spec.old = gitSide{path: f.Path}
		spec.new = gitSide{exists: true, work: true, path: f.Path}
	default:
		if code != 'R' {
			from = f.Path
		}
		spec.old = gitSide{exists: code != 'A', path: from}
		spec.new = gitSide{exists: code != 'D', work: true, path: f.Path}
	}
	word, _, _ := statusWord(code)
	spec.status = word
	switch {
	case staged:
		spec.status += " · staged"
	case !f.Conflict && !f.Untracked:
		spec.status += " · not staged"
	}
	if !u.gitInside(f) {
		spec.status += " · outside the collection"
	}
	spec.key = fmt.Sprintf("file:%t:%s", staged, f.Path)
	return spec
}

func (u *UI) gitShowCommit(c runner.GitCommit) {
	g := &u.git
	if g.rev != nil && g.rev.id == c.ID {
		g.rev.commit = c // refs may have moved
		u.gitShowRevFile(g.rev.sel)
		return
	}
	rev := &gitRevision{id: c.ID, commit: c}
	g.rev = rev
	g.view.clear()
	g.revFiles.Position = layout.Position{}
	repo := g.repo
	u.gitGo(func() func() {
		ctx := context.Background()
		files, err := repo.CommitChanges(ctx, c)
		message, _ := repo.CommitMessage(ctx, c.ID)
		names := revNames(ctx, repo, files)
		return func() {
			rev.names = names
			u.gitRevisionLoaded(rev, files, message, err)
		}
	})
}

func (u *UI) gitShowStash(s runner.GitStash) {
	g := &u.git
	if g.rev != nil && g.rev.id == s.ID {
		g.rev.stash = &s
		u.gitShowRevFile(g.rev.sel)
		return
	}
	rev := &gitRevision{id: s.ID, stash: &s, message: s.Message}
	g.rev = rev
	g.view.clear()
	g.revFiles.Position = layout.Position{}
	repo := g.repo
	u.gitGo(func() func() {
		ctx := context.Background()
		files, err := repo.StashChanges(ctx, s)
		names := revNames(ctx, repo, files)
		return func() {
			rev.names = names
			u.gitRevisionLoaded(rev, files, s.Message, err)
		}
	})
}

func (u *UI) gitRevisionLoaded(rev *gitRevision, files []runner.GitChange, message string, err error) {
	g := &u.git
	if g.rev != rev {
		return
	}
	if err != nil {
		g.err = err.Error()
		return
	}
	repo := g.repo
	slices.SortStableFunc(files, func(a, b runner.GitChange) int {
		x, y := repo.InCollection(a.Path), repo.InCollection(b.Path)
		switch {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	})
	rev.files, rev.message = files, message
	u.gitShowRevFile(0)
}

func (u *UI) gitShowRevFile(i int) {
	g := &u.git
	rev := g.rev
	if rev == nil || i < 0 || i >= len(rev.files) {
		return
	}
	rev.sel = i
	f := rev.files[i]
	word, _, _ := statusWord(f.Status)
	if !g.repo.InCollection(f.Path) {
		word += " · outside the collection"
	}
	spec := revSpec(f)
	spec.key, spec.title, spec.status = "rev:"+rev.id+":"+f.Path, u.gitTitle(f.Path, f.Orig), word
	u.gitShowDiff(spec)
}

// revSpec are the two versions of a file a commit or stash changed.
func revSpec(f runner.GitChange) gitSpec {
	from := f.Path
	if f.Orig != "" {
		from = f.Orig
	}
	return gitSpec{
		old: gitSide{exists: f.Old != "", rev: f.Old, path: from},
		new: gitSide{exists: f.New != "", rev: f.New, path: f.Path},
	}
}

func revNames(ctx context.Context, repo *runner.GitRepo, files []runner.GitChange) map[string]gitName {
	specs := make([]gitSpec, len(files))
	for i, f := range files {
		specs[i] = revSpec(f)
	}
	names := map[string]gitName{}
	for i, n := range loadGitNames(ctx, repo, specs) {
		names[files[i].Path] = n
	}
	return names
}

// ---------------------------------------------------------------- layout

func (u *UI) gitScreen(gtx C) D {
	g := &u.git
	u.gitClicks(gtx)
	if g.repo == nil {
		return u.gitSetupScreen(gtx)
	}
	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.gitHeader),
			layout.Rigid(u.gitBanners),
			layout.Rigid(vgap(6)),
			layout.Rigid(u.gitTabs),
			layout.Rigid(hline),
			layout.Rigid(vgap(8)),
			layout.Flexed(1, func(gtx C) D {
				switch g.tab {
				case gitHistory:
					return g.revSplit.layout(gtx, false, pad(u.gitHistoryList, 0, 4), pad(u.gitRevisionPane, 4, 0))
				case gitBranches:
					return u.gitBranchList(gtx)
				case gitStashes:
					return g.revSplit.layout(gtx, false, pad(u.gitStashList, 0, 4), pad(u.gitRevisionPane, 4, 0))
				}
				return g.split.layout(gtx, false, pad(u.gitChangesPane, 0, 4), pad(u.diffPane, 4, 0))
			}),
		)
	})
}

func pad(w layout.Widget, left, right unit.Dp) layout.Widget {
	return func(gtx C) D {
		return layout.Inset{Left: left, Right: right}.Layout(gtx, w)
	}
}

// gitClicks handles the buttons that don't belong to a row.
func (u *UI) gitClicks(gtx C) {
	g := &u.git
	idle := g.busy == ""
	clicked := func(b *widget.Clickable, do func()) {
		if b.Clicked(gtx) {
			do()
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	for i := range g.tabs {
		clicked(&g.tabs[i], func() { u.gitSetTab(gitTab(i)) })
	}
	clicked(&g.closeBtn, u.closeGit)
	clicked(&g.branchBtn, func() { u.gitSetTab(gitBranches) })
	clicked(&g.cancelBtn, func() {
		if g.cancel != nil {
			g.cancel()
		}
	})
	clicked(&g.dismissBtn, func() { g.err, g.notice, g.link = "", "", "" })
	clicked(&g.linkBtn, func() {
		if err := gitBrowse(g.link); err != nil {
			g.err = "Couldn't open a browser: " + err.Error()
		}
	})
	if !idle {
		return
	}
	clicked(&g.fetchBtn, u.gitFetch)
	clicked(&g.pullBtn, u.gitPull)
	clicked(&g.pushBtn, u.gitPush)
	clicked(&g.prBtn, u.gitPullRequest)
	clicked(&g.stashBtn, u.gitStash)
	clicked(&g.newBranchBtn, func() { u.gitNewBranch("") })
	clicked(&g.abortBtn, u.gitAbort)
	clicked(&g.commitBtn, u.gitCommit)
}

func (u *UI) gitHeader(gtx C) D {
	g := &u.git
	st := &g.status
	idle := g.busy == ""
	sub := ""
	switch {
	case st.Head == "":
		sub = "no commits yet"
	case st.Detached():
		sub = ""
	case st.Upstream == "":
		sub = "not published"
	case st.UpstreamGone:
		sub = st.Upstream + " is gone"
	default:
		sub = st.Upstream
		if st.Ahead > 0 {
			sub += fmt.Sprintf("  ↑%d", st.Ahead)
		}
		if st.Behind > 0 {
			sub += fmt.Sprintf("  ↓%d", st.Behind)
		}
	}
	// The counts say how far behind and ahead the branch is.
	pull, push := "Pull", "Push"
	pullStyle, pushStyle := btnStyle{}, btnStyle{}
	if st.Behind > 0 {
		pull = fmt.Sprintf("Pull %d", st.Behind)
		pullStyle.lead = arrowDown
		if idle {
			pullStyle.kind = btnPrimary
		}
	}
	if st.Ahead > 0 {
		push = fmt.Sprintf("Push %d", st.Ahead)
		pushStyle.lead = arrowUp
		if idle && !u.gitOnMain() {
			pushStyle.kind = btnPrimary
		}
	}
	remote := len(st.Remotes) > 0
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(icon(18, gitIcon(colAccent))),
				layout.Rigid(gap(8)),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(260))
					gtx.Constraints.Min.X = 0
					return g.branchBtn.Layout(gtx, func(gtx C) D {
						l := material.Label(u.th, fsTitle, u.gitBranchName())
						l.Font, l.MaxLines = boldFont, 1
						return l.Layout(gtx)
					})
				}),
				layout.Rigid(gap(12)),
				layout.Flexed(1, func(gtx C) D {
					l := material.Label(u.th, fsSmall, sub)
					l.Color, l.MaxLines = colMuted, 1
					return l.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(u.button(&g.fetchBtn, "Fetch", false, idle && remote)),
		layout.Rigid(gap(6)),
		layout.Rigid(u.push(&g.pullBtn, pull, pullStyle, idle && st.Upstream != "")),
		layout.Rigid(gap(6)),
		layout.Rigid(u.push(&g.pushBtn, push, pushStyle, idle && remote && st.Branch != "" && st.Head != "")),
		layout.Rigid(gap(6)),
		layout.Rigid(u.button(&g.prBtn, "Pull request", false, idle && remote && st.Branch != "" && st.Head != "")),
		layout.Rigid(gap(18)),
		layout.Rigid(u.button(&g.stashBtn, "Stash…", false, idle && len(st.Files) > 0 && st.Head != "")),
		layout.Rigid(gap(6)),
		layout.Rigid(u.button(&g.closeBtn, "Close", false, true)),
	)
}

func (u *UI) banner(col color.NRGBA, text string, buttons ...layout.Widget) layout.FlexChild {
	return layout.Rigid(func(gtx C) D {
		return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
			return card(gtx, wash(col, 0.15), radCtl, func(gtx C) D {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Inset{Top: 6, Bottom: 6, Left: 10, Right: 8}.Layout(gtx, func(gtx C) D {
					items := []layout.FlexChild{
						layout.Rigid(u.dot(col)),
						layout.Rigid(gap(8)),
						layout.Flexed(1, func(gtx C) D {
							l := material.Label(u.th, fsBody, text)
							l.MaxLines = 8
							return l.Layout(gtx)
						}),
					}
					for _, b := range buttons {
						items = append(items, layout.Rigid(gap(6)), layout.Rigid(b))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
				})
			})
		})
	})
}

func (u *UI) gitBanners(gtx C) D {
	g := &u.git
	st := &g.status
	idle := g.busy == ""
	var items []layout.FlexChild
	switch {
	case st.State != "":
		text := "A " + st.State + " is in progress."
		conflicts, _, _ := u.gitFiles()
		switch {
		case len(conflicts) > 0:
			text += fmt.Sprintf(" %d file(s) have conflicts: resolve them in an editor, stage them, then commit.", len(conflicts))
		case st.State == "merge" || st.State == "revert" || st.State == "cherry-pick":
			text += " Commit to finish it."
		default:
			text += " Finish it in a terminal, or abort."
		}
		items = append(items, u.banner(colFail, text, u.button(&g.abortBtn, "Abort "+st.State, false, idle)))
	case st.Detached():
		items = append(items, u.banner(colCyan, "Detached HEAD: you're looking at a commit, on no branch. New commits here are easy to lose; create a branch to keep them.",
			u.button(&g.newBranchBtn, "New branch…", true, idle)))
	case u.gitOnMain():
		items = append(items, u.banner(colWarn, "You're on "+st.Branch+". Create a branch before committing or pushing.",
			u.button(&g.newBranchBtn, "New branch…", true, idle)))
	}
	if g.busy != "" {
		var buttons []layout.Widget
		if g.cancel != nil {
			buttons = append(buttons, u.button(&g.cancelBtn, "Cancel", false, true))
		}
		items = append(items, u.banner(colAccent, g.busy+"…", buttons...))
	}
	if g.probeErr != "" {
		items = append(items, u.banner(colFail, g.probeErr))
	}
	if g.err != "" || g.notice != "" {
		col, text := colPass, g.notice
		if g.err != "" {
			col, text = colFail, g.err
		}
		var buttons []layout.Widget
		if g.link != "" {
			buttons = append(buttons, u.button(&g.linkBtn, "Open in browser", false, true))
		}
		buttons = append(buttons, u.button(&g.dismissBtn, "Dismiss", false, true))
		items = append(items, u.banner(col, text, buttons...))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
}

func (u *UI) gitTabs(gtx C) D {
	g := &u.git
	names := []string{"Changes", "History", "Branches", "Stashes"}
	if n := len(g.status.Files); n > 0 {
		names[0] = fmt.Sprintf("Changes (%d)", n)
	}
	if n := g.status.Stashes; n > 0 {
		names[3] = fmt.Sprintf("Stashes (%d)", n)
	}
	var items []layout.FlexChild
	for i, name := range names {
		items = append(items, layout.Rigid(u.tabButton(&g.tabs[i], name, g.tab == gitTab(i))))
	}
	items = append(items, layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }))
	if g.tab == gitHistory {
		if g.logAll.Update(gtx) {
			u.gitLoadTab()
		}
		items = append(items, layout.Rigid(u.check(&g.logAll, "All branches")))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
}

func (u *UI) gitRow(key string) *gitRow {
	r := u.git.rows[key]
	if r == nil {
		r = &gitRow{}
		u.git.rows[key] = r
	}
	return r
}

// linkButton is a quiet text button inside a list row.
func (u *UI) linkButton(c *widget.Clickable, text string, hover color.NRGBA) layout.Widget {
	return func(gtx C) D {
		return c.Layout(gtx, func(gtx C) D {
			col := colMuted
			if c.Hovered() {
				col = hover
			}
			return layout.Inset{Top: 3, Bottom: 3, Left: 5, Right: 5}.Layout(gtx, u.label(fsSmall, text, col, font.Font{}))
		})
	}
}

// openClicked follows a row's "open".
func (u *UI) openClicked(gtx C, r *gitRow, p string) {
	if r.open.Clicked(gtx) {
		if t, ok := u.gitTarget(gtx, p); ok {
			u.gitOpen(t)
			gtx.Execute(invalidate)
		}
	}
}

// openButtons puts the way into the editor before a row's buttons, for a file that has one.
// Looked up only for the rows drawn.
func (u *UI) openButtons(gtx C, r *gitRow, p string, buttons ...layout.Widget) []layout.Widget {
	if _, ok := u.gitTarget(gtx, p); !ok {
		return buttons
	}
	return append([]layout.Widget{u.linkButton(&r.open, "open", colAccent)}, buttons...)
}

// listRow is a selectable row with its own buttons beside (not inside) the clickable part.
func (u *UI) listRow(gtx C, r *gitRow, selected bool, content layout.Widget, buttons ...layout.Widget) D {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	m := op.Record(gtx.Ops)
	items := []layout.FlexChild{layout.Flexed(1, func(gtx C) D {
		return r.click.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Inset{Top: 4, Bottom: 4, Left: 8, Right: 4}.Layout(gtx, content)
		})
	})}
	for _, b := range buttons {
		items = append(items, layout.Rigid(b))
	}
	dims := layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
	call := m.Stop()
	switch {
	case selected:
		rounded(gtx, dims.Size, radCtl, colRow)
		bar := image.Rect(0, gtx.Dp(5), gtx.Dp(3), dims.Size.Y-gtx.Dp(5))
		paint.FillShape(gtx.Ops, colAccent, clip.UniformRRect(bar, gtx.Dp(1)).Op(gtx.Ops))
	case r.click.Hovered():
		rounded(gtx, dims.Size, radCtl, colHover)
	}
	call.Add(gtx.Ops)
	return dims
}

// fileLine is the mark, name and folder of a changed file.
func (u *UI) fileLine(code byte, p, orig string, inside bool) layout.Widget {
	return func(gtx C) D {
		_, letter, col := statusWord(code)
		shown := u.gitRel(strings.TrimSuffix(p, "/"))
		name, dir := path.Base(shown), path.Dir(shown)
		if orig != "" && path.Base(orig) != path.Base(p) {
			name = path.Base(orig) + " → " + name
		}
		if dir == "." {
			dir = ""
		}
		fg := colFg
		if !inside {
			fg = colMuted
		}
		return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
			layout.Rigid(fixedWidth(18, u.label(fsSmall, letter, col, boldFont))),
			layout.Rigid(func(gtx C) D {
				l := material.Label(u.th, fsBody, name)
				l.Color, l.MaxLines = fg, 1
				return l.Layout(gtx)
			}),
			layout.Rigid(gap(8)),
			layout.Flexed(1, func(gtx C) D {
				l := material.Label(u.th, fsCaption, dir)
				l.Color, l.MaxLines = colMuted, 1
				return l.Layout(gtx)
			}),
		)
	}
}

func (u *UI) groupHeader(title string, buttons ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		items := []layout.FlexChild{layout.Flexed(1, u.label(fsCaption, title, colMuted, boldFont))}
		for _, b := range buttons {
			items = append(items, layout.Rigid(b))
		}
		return layout.Inset{Top: 8, Bottom: 2, Left: 8}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
		})
	}
}

func (u *UI) gitChangesPane(gtx C) D {
	g := &u.git
	conflicts, staged, unstaged := u.gitFiles()
	idle := g.busy == ""
	var rows []layout.Widget

	group := func(title string, files []runner.GitFile, isStaged bool, headButtons ...layout.Widget) {
		if len(files) == 0 {
			return
		}
		rows = append(rows, u.groupHeader(fmt.Sprintf("%s (%d)", title, len(files)), headButtons...))
		outside := false
		for _, f := range files {
			sel := gitSel{isStaged, f.Path}
			r := u.gitRow(fmt.Sprintf("file:%t:%s", isStaged, f.Path))
			inside := u.gitInside(f)
			if !inside && !outside {
				outside = true
				var buttons []layout.Widget
				if !isStaged {
					if g.stageOutside.Clicked(gtx) && idle {
						u.gitStage(slices.DeleteFunc(slices.Clone(files), u.gitInside))
					}
					buttons = append(buttons, u.linkButton(&g.stageOutside, "stage these", colAccent))
				}
				rows = append(rows, u.groupHeader("OUTSIDE THE COLLECTION", buttons...))
			}
			code := f.Work
			switch {
			case f.Conflict:
				code = 'U'
			case f.Untracked:
				code = '?'
			case isStaged:
				code = f.Index
			}
			orig := ""
			if isStaged {
				orig = f.Orig
			}
			if r.click.Clicked(gtx) {
				u.gitSelectFile(sel)
				gtx.Execute(key.FocusCmd{Tag: &u.treeTag})
			}
			var buttons []layout.Widget
			switch {
			case f.Conflict:
				if r.a.Clicked(gtx) && idle {
					u.gitStage([]runner.GitFile{f})
				}
				buttons = []layout.Widget{u.linkButton(&r.a, "mark resolved", colPass)}
			case isStaged:
				if r.a.Clicked(gtx) && idle {
					u.gitUnstage([]runner.GitFile{f})
				}
				buttons = []layout.Widget{u.linkButton(&r.a, "unstage", colAccent)}
			default:
				if r.a.Clicked(gtx) && idle {
					u.gitStage([]runner.GitFile{f})
				}
				if r.b.Clicked(gtx) && idle {
					u.gitDiscard([]runner.GitFile{f})
				}
				buttons = []layout.Widget{u.linkButton(&r.a, "stage", colAccent), u.linkButton(&r.b, "discard", colFail)}
			}
			u.openClicked(gtx, r, f.Path)
			selected, name := g.sel == sel, g.names[sel]
			rows = append(rows, func(gtx C) D {
				return u.listRow(gtx, r, selected, u.fileEntry(code, f.Path, orig, inside, name), u.openButtons(gtx, r, f.Path, buttons...)...)
			})
		}
	}

	// "All" means the collection's files when there are others besides.
	ours := func(files []runner.GitFile) []runner.GitFile {
		if in := slices.DeleteFunc(slices.Clone(files), func(f runner.GitFile) bool { return !u.gitInside(f) }); len(in) > 0 {
			return in
		}
		return files
	}
	if g.stageAll.Clicked(gtx) && idle {
		u.gitStage(ours(unstaged))
	}
	if g.unstageAll.Clicked(gtx) && idle {
		u.gitUnstage(staged)
	}
	if g.discardAll.Clicked(gtx) && idle {
		u.gitDiscard(ours(unstaged))
	}
	group("CONFLICTS", conflicts, false)
	group("STAGED", staged, true, u.linkButton(&g.unstageAll, "unstage all", colAccent))
	group("CHANGES", unstaged, false, u.linkButton(&g.stageAll, "stage all", colAccent), u.linkButton(&g.discardAll, "discard all", colFail))

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx C) D {
			if len(rows) == 0 {
				msg := "Nothing changed. The working tree is clean."
				if g.loading {
					msg = "Reading the repository…"
				}
				return layout.Center.Layout(gtx, u.para(fsBody, msg, colMuted, font.Font{}))
			}
			return material.List(u.th, &g.list).Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
		}),
		layout.Rigid(vgap(8)),
		layout.Rigid(func(gtx C) D { return u.gitCommitBox(gtx, staged) }),
	)
}

func (u *UI) gitCommitBox(gtx C, staged []runner.GitFile) D {
	g := &u.git
	u.autoIndent(gtx, &g.msg)
	for {
		if _, ok := g.msg.Update(gtx); !ok {
			break
		}
	}
	outside := 0
	for _, f := range staged {
		if !u.gitInside(f) {
			outside++
		}
	}
	note, col := fmt.Sprintf("%d staged", len(staged)), colMuted
	if outside > 0 {
		note, col = fmt.Sprintf("%d staged · %d outside the collection", len(staged), outside), colWarn
	}
	if n := u.unsaved(); n > 0 {
		note, col = note+fmt.Sprintf(" · %d unsaved edit(s) not included", n), colWarn
	}
	label := "Commit"
	if u.gitOnMain() && g.status.State == "" {
		label = "Commit to " + g.status.Branch + "…"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return area(gtx, func(gtx C) D {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, gtx.Dp(56))
				gtx.Constraints.Max.Y = gtx.Dp(56)
				e := material.Editor(u.th, &g.msg, "Commit message (Ctrl+Enter commits)")
				e.TextSize, e.Color, e.HintColor = fsBody, colFg, colMuted
				return e.Layout(gtx)
			})
		}),
		layout.Rigid(vgap(6)),
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.label(fsSmall, note, col, font.Font{})),
				layout.Rigid(gap(8)),
				layout.Rigid(u.button(&g.commitBtn, label, true, g.busy == "" && (len(g.status.Files) > 0 || g.status.State == "merge"))),
			)
		}),
	)
}

// twoLines is a list entry: a title and a muted line under it.
func (u *UI) twoLines(title, detail string, mark string) layout.Widget {
	return func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				l := material.Label(u.th, fsBody, title)
				l.MaxLines = 1
				return l.Layout(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
					layout.Rigid(func(gtx C) D {
						if mark == "" {
							return D{}
						}
						gtx.Constraints.Max.X = gtx.Constraints.Max.X / 2
						return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
							return card(gtx, wash(colCyan, 0.15), radSm, func(gtx C) D {
								return layout.Inset{Left: 5, Right: 5}.Layout(gtx, func(gtx C) D {
									l := material.Label(u.th, fsCaption, mark)
									l.Color, l.MaxLines = colCyan, 1
									return l.Layout(gtx)
								})
							})
						})
					}),
					layout.Flexed(1, func(gtx C) D {
						l := material.Label(u.th, fsCaption, detail)
						l.Color, l.MaxLines = colMuted, 1
						return l.Layout(gtx)
					}),
				)
			}),
		)
	}
}

func (u *UI) gitHistoryList(gtx C) D {
	g := &u.git
	if len(g.log) == 0 {
		return u.para(fsBody, "No commits yet", colMuted, font.Font{})(gtx)
	}
	for _, c := range g.log {
		if u.gitRow("log:" + c.ID).click.Clicked(gtx) {
			u.gitShowCommit(c)
		}
	}
	return material.List(u.th, &g.list).Layout(gtx, len(g.log), func(gtx C, i int) D {
		c := g.log[i]
		detail := c.Short + " · " + c.Author + " · " + c.Date
		if c.Unpushed {
			detail = "↑ not pushed · " + detail
		}
		return u.listRow(gtx, u.gitRow("log:"+c.ID), g.rev != nil && g.rev.id == c.ID,
			u.twoLines(c.Subject, detail, strings.Join(c.Refs, ", ")))
	})
}

func (u *UI) gitRevisionPane(gtx C) D {
	g := &u.git
	rev := g.rev
	if rev == nil {
		return D{Size: gtx.Constraints.Max}
	}
	idle := g.busy == ""
	do := func(b *widget.Clickable, f func()) {
		if b.Clicked(gtx) && idle {
			f()
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	title, detail, body := "", "", ""
	var buttons []layout.Widget
	add := func(b *widget.Clickable, text string) {
		buttons = append(buttons, u.button(b, text, false, idle))
	}
	if s := rev.stash; s != nil {
		title, detail = s.Message, s.Ref
		do(&g.revPop, func() { u.gitPop(*s) })
		do(&g.revDrop, func() { u.gitDrop(*s, rev.files) })
		add(&g.revPop, "Pop")
		add(&g.revDrop, "Drop…")
	} else {
		c := rev.commit
		title, detail = c.Subject, c.ID[:min(len(c.ID), 12)]+" · "+c.Author+" · "+c.Date
		if _, rest, ok := strings.Cut(rev.message, "\n"); ok {
			body = strings.TrimSpace(rest)
		}
		do(&g.revCheckout, func() { u.gitCheckoutCommit(c) })
		do(&g.revBranch, func() { u.gitNewBranch(c.ID) })
		do(&g.revReset, func() { u.gitReset(c) })
		do(&g.revRevert, func() { u.gitRevert(c) })
		add(&g.revCheckout, "Check out")
		add(&g.revBranch, "Branch here…")
		add(&g.revReset, "Reset…")
		add(&g.revRevert, "Revert")
	}
	for i := range rev.files {
		r := u.gitRow("rev:" + rev.files[i].Path)
		if r.click.Clicked(gtx) {
			u.gitShowRevFile(i)
		}
		u.openClicked(gtx, r, rev.files[i].Path)
	}
	outside := 0
	for _, f := range rev.files {
		if !g.repo.InCollection(f.Path) {
			outside++
		}
	}
	count := fmt.Sprintf("%d FILE(S)", len(rev.files))
	if outside > 0 {
		count += fmt.Sprintf(" · %d OUTSIDE THE COLLECTION", outside)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.label(fsBody, title, colFg, boldFont)),
		layout.Rigid(vgap(2)),
		layout.Rigid(u.para(fsSmall, detail, colMuted, font.Font{})),
		layout.Rigid(func(gtx C) D {
			if body == "" {
				return D{}
			}
			return layout.Inset{Top: 4}.Layout(gtx, func(gtx C) D {
				l := material.Label(u.th, fsBody, body)
				l.MaxLines = 4
				return l.Layout(gtx)
			})
		}),
		layout.Rigid(vgap(8)),
		layout.Rigid(func(gtx C) D {
			var items []layout.FlexChild
			for _, b := range buttons {
				items = append(items, layout.Rigid(b), layout.Rigid(gap(6)))
			}
			return layout.Flex{}.Layout(gtx, items...)
		}),
		layout.Rigid(vgap(10)),
		layout.Rigid(u.label(fsCaption, count, colMuted, boldFont)),
		layout.Rigid(vgap(4)),
		layout.Rigid(func(gtx C) D {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y*2/5, gtx.Dp(180))
			gtx.Constraints.Min.Y = 0
			return material.List(u.th, &g.revFiles).Layout(gtx, len(rev.files), func(gtx C, i int) D {
				f := rev.files[i]
				r := u.gitRow("rev:" + f.Path)
				return u.listRow(gtx, r, rev.sel == i,
					u.fileEntry(f.Status, f.Path, f.Orig, g.repo.InCollection(f.Path), rev.names[f.Path]), u.openButtons(gtx, r, f.Path)...)
			})
		}),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, u.diffPane),
	)
}

func (u *UI) gitStashList(gtx C) D {
	g := &u.git
	if len(g.stashes) == 0 {
		return u.para(fsBody, "The stash is empty. Stash… puts your changes aside for later.", colMuted, font.Font{})(gtx)
	}
	for _, s := range g.stashes {
		if u.gitRow("stash:" + s.ID).click.Clicked(gtx) {
			u.gitShowStash(s)
		}
	}
	return material.List(u.th, &g.list).Layout(gtx, len(g.stashes), func(gtx C, i int) D {
		s := g.stashes[i]
		return u.listRow(gtx, u.gitRow("stash:"+s.ID), g.rev != nil && g.rev.id == s.ID, u.twoLines(s.Message, s.Ref, ""))
	})
}

func (u *UI) gitBranchList(gtx C) D {
	g := &u.git
	idle := g.busy == ""
	var rows []layout.Widget
	if g.status.Head == "" {
		rows = append(rows, u.para(fsBody, "Branches appear after the first commit.", colMuted, font.Font{}))
	}
	remotes := false
	rows = append(rows, u.groupHeader("LOCAL", u.button(&g.newBranchBtn, "New branch…", false, idle)))
	for _, b := range g.branches {
		if b.Remote && !remotes {
			remotes = true
			rows = append(rows, u.groupHeader("REMOTE"))
		}
		r := u.gitRow(fmt.Sprintf("branch:%t:%s", b.Remote, b.Name))
		detail := b.Date + " · " + b.Subject
		mark := ""
		switch {
		case b.Current:
			mark = "current"
		case b.Upstream != "":
			mark = b.Upstream
		}
		if b.Track != "" {
			mark += " " + b.Track
		}
		if r.a.Clicked(gtx) && idle {
			u.gitSwitch(b)
		}
		if r.b.Clicked(gtx) && idle {
			u.gitDeleteBranch(b.Name)
		}
		var buttons []layout.Widget
		switch {
		case b.Current:
		case b.Remote:
			buttons = []layout.Widget{u.linkButton(&r.a, "check out", colAccent)}
		default:
			buttons = []layout.Widget{u.linkButton(&r.a, "switch", colAccent), u.linkButton(&r.b, "delete", colFail)}
		}
		current := b.Current
		rows = append(rows, func(gtx C) D {
			return u.listRow(gtx, r, current, u.twoLines(b.Name, detail, mark), buttons...)
		})
	}
	return material.List(u.th, &g.list).Layout(gtx, len(rows), func(gtx C, i int) D { return rows[i](gtx) })
}
