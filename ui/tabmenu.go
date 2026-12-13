package ui

import (
	"fmt"
	"slices"

	"gioui.org/io/pointer"
)

// The context menu of the open tabs.

// tabPresses opens the menu of a tab that was right-clicked.
func (u *UI) tabPresses(gtx C, p *page) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: p, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Buttons.Contain(pointer.ButtonSecondary) {
			u.tabMenu(p)
		}
	}
}

func (u *UI) tabMenu(p *page) {
	i := slices.Index(u.pages, p)
	if i < 0 {
		return
	}
	var others, right, saved []*page
	for j, q := range u.pages {
		if q != p {
			others = append(others, q)
		}
		if j > i {
			right = append(right, q)
		}
		if q.draft != nil {
			q.draft.refreshDirty()
		}
		if q.draft == nil || !q.draft.dirty {
			saved = append(saved, q)
		}
	}
	closing := func(label string, which []*page) *menuItem {
		return item(label, func() { u.closePages(which, p) })
	}
	items := []*menuItem{item("Close", func() { u.closePage(p) })}
	if len(others) > 0 {
		items = append(items, closing("Close others", others))
	}
	if len(right) > 0 {
		items = append(items, closing("Close to the right", right))
	}
	if len(saved) > 0 {
		items = append(items, closing("Close saved", saved))
	}
	all := closing("Close all", slices.Clone(u.pages))
	all.sep = true
	show := u.revealItem(p.key)
	show.sep = true
	u.popupAtMouse(append(items, all, show)...)
}

// closePages closes several tabs, asking once if any has unsaved changes. keep is selected if
// it survives and the selected tab didn't.
func (u *UI) closePages(which []*page, keep *page) {
	do := func() {
		u.pages = slices.DeleteFunc(u.pages, func(q *page) bool { return slices.Contains(which, q) })
		if u.pageFor(u.selected) != nil {
			return
		}
		switch {
		case slices.Contains(u.pages, keep):
			u.selected = keep.key
		case len(u.pages) > 0:
			u.selected = u.pages[len(u.pages)-1].key
		default:
			u.selected = ""
		}
	}
	dirty := 0
	for _, q := range which {
		if q.draft != nil {
			q.draft.refreshDirty()
			if q.draft.dirty {
				dirty++
			}
		}
	}
	if dirty > 0 {
		u.confirm("Unsaved changes", fmt.Sprintf("Close %d tab(s) with unsaved changes without saving?", dirty), "Discard", true, do)
		return
	}
	do()
}
