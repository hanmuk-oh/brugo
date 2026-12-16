package ui

import (
	"image/color"

	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Themes and font sizes. The colours are the package variables every screen draws with, so
// switching theme is assigning them.

// The palette. Surfaces step up from the page (colBg) through the bars and sidebar (colPanel)
// to menus and dialogs (colCard); colHover and colRow mark rows under the pointer and chosen
// ones. The accent is kept for the one primary action, the active tab and focus.
var (
	colBg, colPanel, colCard, colHover, colRow           color.NRGBA
	colBorder, colCtlBorder, colCtl, colCtlHover         color.NRGBA
	colFg, colMuted, colFaint, colAccent, colOnAccent    color.NRGBA
	colPass, colFail, colWarn, colCyan, colPut, colPatch color.NRGBA
	colScrim                                             color.NRGBA
)

func init() { setColors(false) }

func setColors(light bool) {
	set := func(dst []*color.NRGBA, v ...uint32) {
		for i, c := range v {
			*dst[i] = rgb(c)
		}
	}
	ui := []*color.NRGBA{
		&colBg, &colPanel, &colCard, &colHover, &colRow,
		&colBorder, &colCtlBorder, &colCtl, &colCtlHover,
		&colFg, &colMuted, &colFaint, &colAccent, &colOnAccent,
		&colPass, &colFail, &colWarn, &colCyan, &colPut, &colPatch,
	}
	syn := []*color.NRGBA{&synKey, &synString, &synNumber, &synKeyword, &synVar, &synComment, &synPunct}
	// Both take after the app icon: navy surfaces and its violet for the accent.
	if light {
		set(ui,
			0xffffff, 0xf6f5fc, 0xffffff, 0xefedfa, 0xe6e2f7,
			0xe3e0f0, 0xcfcae6, 0xffffff, 0xf2f0fb,
			0x1d1a33, 0x57536f, 0x9a96b2, 0x6a2fd9, 0xffffff,
			0x18703a, 0xbb1f2a, 0x805500, 0x0a6670, 0x0b57b8, 0x9c2f8a)
		set(syn, 0x0550ae, 0x116329, 0x953800, 0x6a2fd9, 0x805500, 0x5d5a73, 0x57536a)
		colScrim = color.NRGBA{R: 0x14, G: 0x10, B: 0x28, A: 0x55}
		// Matches are painted over the text, so they stay faint on white.
		colMatch = color.NRGBA{R: 0xf0, G: 0xc8, B: 0x20, A: 0x50}
		colCurrent = color.NRGBA{R: 0xff, G: 0x90, B: 0x10, A: 0x55}
		return
	}
	set(ui,
		0x17152a, 0x1c1a33, 0x24213f, 0x272449, 0x312c58,
		0x2e2b4c, 0x3a365a, 0x24213f, 0x302c54,
		0xe8e4fb, 0xa6a2c3, 0x6b678c, 0x9d72ff, 0x130c38,
		0x3fd08a, 0xff7069, 0xf2c14e, 0x5cc8d8, 0x6aadff, 0xdb8cf0)
	set(syn, 0x7ab8ff, 0x9cd67f, 0xffb27a, 0xcf86ff, 0xf2c14e, 0x827da6, 0xaaa6c8)
	colScrim = color.NRGBA{R: 0x06, G: 0x04, B: 0x14, A: 0xa6}
	colMatch = color.NRGBA{R: 0xf0, G: 0xc8, B: 0x40, A: 0x48}
	colCurrent = color.NRGBA{R: 0xff, G: 0x80, B: 0x10, A: 0x90}
}

func materialColors() material.Palette {
	return material.Palette{Bg: colBg, Fg: colFg, ContrastBg: colAccent, ContrastFg: colOnAccent}
}

const (
	defaultUIFont   = 14
	defaultCodeFont = 13
)

// Sizes in the code are written for the default fonts. textScale stretches all of them to the
// chosen UI size; codeScale then corrects the monospace ones to the chosen code size.
var textScale, codeScale float32 = 1, 1

func codeSp(v unit.Sp) unit.Sp { return v * unit.Sp(codeScale) }

func scaleText(gtx *C) { gtx.Metric.PxPerSp *= textScale }

// followByDefault is what a request without a redirect setting does.
var followByDefault = true

func fontSizes(p config.Preferences) (ui, code int) {
	ui, code = p.UIFont, p.CodeFont
	if ui <= 0 {
		ui = defaultUIFont
	}
	if code <= 0 {
		code = defaultCodeFont
	}
	return min(max(ui, 11), 18), min(max(code, 10), 20)
}

// applyPrefs puts the stored preferences into effect, in the window and in the engine.
func (u *UI) applyPrefs() {
	p := u.cfg.Prefs
	setColors(p.Theme == "light")
	u.th.Palette = materialColors()
	clear(u.spans) // they remember their colours
	ui, code := fontSizes(p)
	textScale = float32(ui) / defaultUIFont
	codeScale = float32(code) / defaultCodeFont / textScale
	followByDefault = !p.NoFollow
	u.engine.SetPrefs(runner.Prefs{
		TimeoutMs: p.TimeoutMs, Insecure: p.SkipTLSVerify, CAFile: p.CAFile, CAOnly: p.CAOnly, NoWindowsCerts: p.NoWindowsCerts,
		ProxyMode: p.ProxyMode, ProxyURL: p.ProxyURL, ProxyBypass: p.ProxyBypass, NoFollow: p.NoFollow,
		CookieFile: u.cfg.CookieFile(),
	})
}
