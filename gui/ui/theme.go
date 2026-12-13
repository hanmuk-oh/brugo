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
	if light {
		set(ui,
			0xffffff, 0xf6f7f9, 0xffffff, 0xeef0f3, 0xe6e9ee,
			0xe1e4e9, 0xd0d5dd, 0xffffff, 0xf1f3f6,
			0x1d2127, 0x565e6b, 0x9aa1ac, 0x9a5200, 0xffffff,
			0x18703a, 0xbb1f2a, 0x805500, 0x0a6670, 0x0b57b8, 0x7338c4)
		set(syn, 0x0550ae, 0x116329, 0x953800, 0x7338c4, 0x805500, 0x5d6673, 0x57606a)
		colScrim = color.NRGBA{R: 0x10, G: 0x14, B: 0x1c, A: 0x55}
		// Matches are painted over the text, so they stay faint on white.
		colMatch = color.NRGBA{R: 0xf0, G: 0xc8, B: 0x20, A: 0x50}
		colCurrent = color.NRGBA{R: 0xff, G: 0x90, B: 0x10, A: 0x55}
		return
	}
	set(ui,
		0x1e1f22, 0x242529, 0x2a2b30, 0x2c2e33, 0x33353b,
		0x35373d, 0x44474f, 0x2b2d32, 0x35373e,
		0xe3e5e9, 0x9ca1ab, 0x646873, 0xe6a23c, 0x1e1f22,
		0x57c586, 0xf2736d, 0xdfb155, 0x5cc2cd, 0x6fa8f5, 0xb795f0)
	set(syn, 0x78b9f7, 0x9cc77f, 0xd6a06c, 0xc58ae0, 0xe6a23c, 0x808794, 0xa3a9b3)
	colScrim = color.NRGBA{A: 0x99}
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
		TimeoutMs: p.TimeoutMs, Insecure: p.SkipTLSVerify, CAFile: p.CAFile, CAOnly: p.CAOnly,
		ProxyMode: p.ProxyMode, ProxyURL: p.ProxyURL, ProxyBypass: p.ProxyBypass, NoFollow: p.NoFollow,
		CookieFile: u.cfg.CookieFile(),
	})
}
