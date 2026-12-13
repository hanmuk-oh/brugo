package ui

import (
	"image"

	"gioui.org/font"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
)

// The application tools reached from the status bar, as in Bruno: the Preferences and Cookies
// screens and the devtools panel.

type toolScreen int

const (
	screenNone toolScreen = iota
	screenPrefs
	screenCookies
)

type toolState struct {
	screen                            toolScreen
	prefsBtn, cookiesBtn, devtoolsBtn widget.Clickable
	prefs                             prefsView
	cookies                           cookieView
	dev                               devtools
}

func (u *UI) openPreferences() {
	u.closeMenus()
	u.tools.screen = screenPrefs
	u.loadPrefsView()
}

func (u *UI) openCookies() {
	u.closeMenus()
	u.tools.screen = screenCookies
	u.tools.cookies.list.Axis = layout.Vertical
	u.tools.cookies.filter.SingleLine = true
	u.loadCookies()
}

func (u *UI) closeToolScreen() {
	u.closeMenus()
	u.tools.screen = screenNone
	u.treeFocused = false // give the keyboard back to the sidebar
}

// uncover takes away the screens drawn above the environments and the Runner.
func (u *UI) uncover() {
	u.closeMenus()
	u.tools.screen = screenNone
	u.git.shown = false
}

func (u *UI) toggleDevtools() { u.tools.dev.open = !u.tools.dev.open }

// closeMenus closes any open dropdown of the top bar and the tool screens; reports if one was.
func (u *UI) closeMenus() bool {
	was := false
	p := &u.tools.prefs
	for _, d := range []*dropdown{&u.globalDD, &u.colDD, &p.themeDD, &p.uiDD, &p.codeDD, &p.proxyDD, &u.tools.dev.levelDD} {
		was, d.open = was || d.open, false
	}
	return was
}

func (u *UI) toolShortcuts(gtx C) {
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && !u.closeMenus() {
			u.closeToolScreen()
		}
	}
}

// toolButtons is the status bar's part of this file.
func (u *UI) toolButtons(gtx C) D {
	t := &u.tools
	toggle := func(s toolScreen, open func()) {
		if t.screen == s {
			u.closeToolScreen()
		} else {
			open()
		}
		gtx.Execute(invalidate)
	}
	if t.cookiesBtn.Clicked(gtx) {
		toggle(screenCookies, u.openCookies)
	}
	if t.prefsBtn.Clicked(gtx) {
		toggle(screenPrefs, u.openPreferences)
	}
	if t.devtoolsBtn.Clicked(gtx) {
		u.toggleDevtools()
		gtx.Execute(invalidate)
	}
	link := func(b *widget.Clickable, txt string, on bool) layout.FlexChild {
		return layout.Rigid(func(gtx C) D {
			return b.Layout(gtx, func(gtx C) D {
				col := colMuted
				switch {
				case on:
					col = colAccent
				case b.Hovered():
					col = colFg
				}
				gtx.Constraints.Min = image.Point{}
				return layout.Inset{Left: 8, Right: 8}.Layout(gtx, u.label(fsSmall, txt, col, font.Font{}))
			})
		})
	}
	gtx.Constraints.Min.X = 0
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
		layout.Rigid(u.zoomBadge),
		link(&t.cookiesBtn, "Cookies", t.screen == screenCookies),
		link(&t.prefsBtn, "Preferences", t.screen == screenPrefs),
		link(&t.devtoolsBtn, "Devtools", t.dev.open),
	)
}

func (u *UI) toolScreen(gtx C) D {
	if u.tools.screen == screenCookies {
		return u.cookieScreen(gtx)
	}
	return u.prefsScreen(gtx)
}

// screenHeader is the title row of a tool screen, with its buttons and Close.
func (u *UI) screenHeader(title string, closeBtn *widget.Clickable, buttons ...layout.Widget) layout.Widget {
	return func(gtx C) D {
		if closeBtn.Clicked(gtx) {
			u.closeToolScreen()
			gtx.Execute(invalidate)
		}
		items := []layout.FlexChild{layout.Flexed(1, u.label(fsTitle, title, colFg, boldFont))}
		for _, b := range buttons {
			items = append(items, layout.Rigid(b), layout.Rigid(gap(6)))
		}
		items = append(items, layout.Rigid(u.button(closeBtn, "Close", false, true)))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
	}
}

// withDevtools puts the devtools panel, when open, under main behind a draggable divider.
func (u *UI) withDevtools(main layout.Widget) layout.Widget {
	return func(gtx C) D {
		d := &u.tools.dev
		if !d.open {
			return main(gtx)
		}
		if d.split.keep == nil {
			u.remember(&d.split, "devtools", 0.62)
		}
		return d.split.layout(gtx, true, main, u.devtoolsPanel)
	}
}
