package ui

// What the Git screen calls a changed file, and opening it from there. Names come from the files
// themselves and are read off the UI goroutine whenever the lists are.

import (
	"context"
	"image"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/gitdiff"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

type gitName = gitdiff.Name

// loadGitNames names the file of each comparison.
func loadGitNames(ctx context.Context, repo *runner.GitRepo, specs []gitSpec) []gitName {
	sides := make([][2]gitdiff.Side, len(specs))
	for i, s := range specs {
		sides[i] = [2]gitdiff.Side{s.old.shared(), s.new.shared()}
	}
	return gitdiff.Names(ctx, repo, sides)
}

// gitLoadNames names the files of the changes list. Those shown stay until the new ones arrive.
func (u *UI) gitLoadNames() {
	g := &u.git
	conflicts, staged, unstaged := u.gitFiles()
	var keys []gitSel
	var specs []gitSpec
	add := func(files []runner.GitFile, isStaged bool) {
		for _, f := range files {
			keys = append(keys, gitSel{isStaged, f.Path})
			specs = append(specs, u.gitSpecFor(f, isStaged))
		}
	}
	add(conflicts, false)
	add(staged, true)
	add(unstaged, false)
	g.nameSeq++
	seq, repo := g.nameSeq, g.repo
	u.gitGo(func() func() {
		names := loadGitNames(context.Background(), repo, specs)
		return func() {
			if g.nameSeq != seq {
				return
			}
			g.names = make(map[gitSel]gitName, len(keys))
			for i, k := range keys {
				g.names[k] = names[i]
			}
		}
	})
}

// gitLineName is a file as a confirmation lists it.
func (u *UI) gitLineName(p string, n gitName) string {
	if label := n.Label(); label != "" && n.Kind != "dotenv" {
		return label + "  ·  " + u.gitRel(p)
	}
	return u.gitRel(p)
}

// ---------------------------------------------------------------- opening

// gitTarget is where in the editor a file of the repository is.
type gitTarget struct {
	dotEnv bool
	env    string // else a collection environment
	key    string // else the page of this item
}

// gitTarget finds the editor for p; false for a file that is gone or not of this collection.
func (u *UI) gitTarget(gtx C, p string) (gitTarget, bool) {
	repo := u.git.repo
	if repo == nil || u.col == nil || !repo.InCollection(p) {
		return gitTarget{}, false
	}
	rel := strings.TrimPrefix(p, repo.Prefix)
	ext, marker := ".yml", "opencollection.yml"
	if u.col.Format == collection.Bru {
		ext, marker = ".bru", "bruno.json"
	}
	dir, base := path.Dir(rel), path.Base(rel)
	switch {
	case rel == ".env":
		return gitTarget{dotEnv: true}, u.hasDotEnv(gtx)
	case rel == marker:
		return gitTarget{key: collectionSel}, true
	case rel == "collection.bru" && ext == ".bru":
		_, err := os.Stat(filepath.Join(u.col.Root, rel))
		return gitTarget{key: collectionSel}, err == nil
	case base == "folder"+ext:
		n := u.node(dir)
		return gitTarget{key: dir}, n != nil && n.IsDir
	case dir == "environments" && path.Ext(base) == ext:
		name := strings.TrimSuffix(base, ext)
		return gitTarget{env: name}, slices.Contains(u.col.Envs, name)
	}
	n := u.node(rel)
	return gitTarget{key: rel}, n != nil && !n.IsDir
}

// gitOpen leaves the Git screen for the editor of t. The selection there is kept.
func (u *UI) gitOpen(t gitTarget) {
	u.closeMenus()
	switch {
	case t.dotEnv:
		u.openEnvsAt(envDotEnv)
	case t.env != "":
		u.openEnvs()
		u.showEnvTab(envCollection, t.env)
	default:
		u.closeGit()
		u.selected = t.key
		if t.key != collectionSel {
			u.revealInTree(t.key)
		}
	}
}

// revealInTree opens the folders around an item of the sidebar and scrolls to it.
func (u *UI) revealInTree(rel string) {
	for d := rel; d != ""; d = parentDir(d) {
		delete(u.collapsed, d)
	}
	row := func() int {
		return slices.IndexFunc(u.visible(), func(i int) bool { return u.col.Nodes[i].Rel == rel })
	}
	i := row()
	if i < 0 { // the filter hides it
		u.filter.SetText("")
		u.picked.Clear()
		i = row()
	}
	if at := u.tree.Position; i >= 0 && (i < at.First || i >= at.First+at.Count-1) {
		u.tree.ScrollTo(max(i-3, 0))
	}
}

// ---------------------------------------------------------------- drawing

func (u *UI) methodTag(method string) layout.Widget {
	return func(gtx C) D {
		if method == "" {
			return D{}
		}
		return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
			gtx.Constraints.Min = image.Point{}
			col := methodColor(method)
			return card(gtx, wash(col, 0.16), 4, func(gtx C) D {
				return layout.Inset{Left: 5, Right: 5}.Layout(gtx, u.label(fsCaption, method, col, font.Font{Typeface: codeFaces, Weight: font.Bold}))
			})
		})
	}
}

// fileEntry is a changed file in a list: what it defines over where it is.
func (u *UI) fileEntry(code byte, p, orig string, inside bool, n gitName) layout.Widget {
	name := n.Label()
	if name == "" {
		return u.fileLine(code, p, orig, inside)
	}
	return func(gtx C) D {
		_, letter, col := statusWord(code)
		fg := colFg
		if !inside {
			fg = colMuted
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(fixedWidth(18, u.label(fsSmall, letter, col, boldFont))),
					layout.Rigid(u.methodTag(n.Method)),
					layout.Flexed(1, func(gtx C) D {
						l := material.Label(u.th, fsBody, name)
						l.Color, l.MaxLines = fg, 1
						return l.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(func(gtx C) D {
				return layout.Inset{Left: 18}.Layout(gtx, func(gtx C) D {
					l := material.Label(u.th, fsCaption, u.gitTitle(p, orig))
					l.Color, l.MaxLines = colMuted, 1
					return l.Layout(gtx)
				})
			}),
		)
	}
}

// diffHeading is the name over a comparison, which opens the file when it can.
func (u *UI) diffHeading(open *widget.Clickable, d *gitDiff) layout.Widget {
	return func(gtx C) D {
		target, ok := u.gitTarget(gtx, d.path)
		if open.Clicked(gtx) && ok {
			u.gitOpen(target)
			gtx.Execute(invalidate)
		}
		text := d.name.Label()
		if text == "" {
			text = d.title
		}
		title := func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.methodTag(d.name.Method)),
				layout.Rigid(func(gtx C) D {
					gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-gtx.Dp(50), 0)
					l := material.Label(u.th, fsBody, text)
					l.Font, l.MaxLines = boldFont, 1
					if ok && open.Hovered() {
						l.Color = colAccent
					}
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx C) D {
					if !ok {
						return D{}
					}
					return layout.Inset{Left: 8}.Layout(gtx, u.label(fsSmall, "open", colAccent, font.Font{}))
				}),
			)
		}
		if !ok {
			return title(gtx)
		}
		return open.Layout(gtx, func(gtx C) D {
			pointer.CursorPointer.Add(gtx.Ops)
			return title(gtx)
		})
	}
}
