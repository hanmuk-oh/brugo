package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/desktop"
)

// The Preferences screen. Changes apply and are saved as they are made.

var invalidate = op.InvalidateCmd{}

var (
	themes         = []string{"dark", "light"}
	themeLabels    = []string{"Dark", "Light"}
	uiSizes        = []string{"11", "12", "13", "14", "15", "16", "18"}
	codeSizes      = []string{"10", "11", "12", "13", "14", "15", "16", "18", "20"}
	prefProxyModes = []string{"system", "off", "manual"}
	proxyLabels    = []string{"System proxy", "No proxy", "Manual"}
	signInModes    = []string{"window", "system"}
	signInLabels   = []string{"In-app window", "System browser"}
)

type prefsView struct {
	list                                 widget.List
	closeBtn                             widget.Clickable
	themeDD, uiDD, codeDD, proxyDD       dropdown
	historyDD, signInDD                  dropdown
	timeout, caFile, proxyURL, proxySkip widget.Editor
	verify, defaultCAs, follow           widget.Bool
	winCerts                             widget.Bool
}

// onWSL is a variable so that a test can show the WSL-only rows anywhere.
var onWSL = desktop.OnWSL

func (u *UI) loadPrefsView() {
	v, p := &u.tools.prefs, u.cfg.Prefs
	v.list.Axis = layout.Vertical
	for _, ed := range []*widget.Editor{&v.timeout, &v.caFile, &v.proxyURL, &v.proxySkip} {
		ed.SingleLine = true
	}
	v.timeout.Filter = "0123456789"
	v.timeout.SetText("")
	if p.TimeoutMs > 0 {
		v.timeout.SetText(strconv.Itoa(p.TimeoutMs))
	}
	v.caFile.SetText(p.CAFile)
	v.proxyURL.SetText(p.ProxyURL)
	v.proxySkip.SetText(p.ProxyBypass)
	v.verify.Value, v.defaultCAs.Value, v.follow.Value = !p.SkipTLSVerify, !p.CAOnly, !p.NoFollow
	v.winCerts.Value = !p.NoWindowsCerts
}

// setPrefs changes the preferences, saves them and puts them into effect.
func (u *UI) setPrefs(change func(p *config.Preferences)) {
	before := u.cfg.Prefs
	change(&u.cfg.Prefs)
	if u.cfg.Prefs != before {
		u.applyPrefs()
		u.saveConfig()
	}
}

// commitPrefs reads the text fields and check boxes back.
func (u *UI) commitPrefs(gtx C) {
	v := &u.tools.prefs
	changed := false
	for _, ed := range []*widget.Editor{&v.timeout, &v.caFile, &v.proxyURL, &v.proxySkip} {
		for {
			ev, ok := ed.Update(gtx)
			if !ok {
				break
			}
			if _, ok := ev.(widget.ChangeEvent); ok {
				changed = true
			}
		}
	}
	for _, b := range []*widget.Bool{&v.verify, &v.defaultCAs, &v.follow, &v.winCerts} {
		changed = b.Update(gtx) || changed
	}
	if !changed {
		return
	}
	u.setPrefs(func(p *config.Preferences) {
		p.TimeoutMs, _ = strconv.Atoi(v.timeout.Text())
		p.CAFile = strings.TrimSpace(v.caFile.Text())
		p.ProxyURL = strings.TrimSpace(v.proxyURL.Text())
		p.ProxyBypass = strings.TrimSpace(v.proxySkip.Text())
		p.SkipTLSVerify, p.CAOnly, p.NoFollow = !v.verify.Value, !v.defaultCAs.Value, !v.follow.Value
		p.NoWindowsCerts = !v.winCerts.Value
	})
	gtx.Execute(invalidate)
}

func caProblem(path string) string {
	switch {
	case path == "":
		return ""
	case !filepath.IsAbs(path):
		return "Use the full path of the file."
	}
	if st, err := os.Stat(path); err != nil || st.IsDir() {
		return "No such file: requests will fail until this is fixed."
	}
	return ""
}

func proxyProblem(s string) string {
	p, err := url.Parse(s)
	if err != nil || p.Host == "" || (p.Scheme != "http" && p.Scheme != "https") {
		return "Enter a URL such as http://127.0.0.1:3128 (http or https). Until then requests may go out without a proxy."
	}
	return ""
}

func (u *UI) prefsScreen(gtx C) D {
	v := &u.tools.prefs
	u.commitPrefs(gtx)
	p := u.cfg.Prefs
	uiSize, codeSize := fontSizes(p)

	section := func(s string) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 14, Bottom: 10}.Layout(gtx, u.label(fsSmall, s, colMuted, boldFont))
		}
	}
	row := func(name string, w layout.Widget) layout.Widget {
		return func(gtx C) D { return layout.Flex{Axis: layout.Vertical}.Layout(gtx, u.field(name, w)) }
	}
	note := func(txt string, warn bool) layout.Widget {
		return func(gtx C) D {
			if txt == "" {
				return D{}
			}
			col := colMuted
			if warn {
				col = colWarn
			}
			return layout.Inset{Left: 140, Bottom: 8}.Layout(gtx, u.para(fsSmall, txt, col, font.Font{}))
		}
	}
	pick := func(dd *dropdown, values, labels []string, current string, set func(p *config.Preferences, v string)) layout.Widget {
		dd.alignLeft = true
		return func(gtx C) D {
			return u.choice(dd, "", values, labels, current, func(value string) {
				u.setPrefs(func(p *config.Preferences) { set(p, value) })
				gtx.Execute(invalidate)
			})(gtx)
		}
	}
	input := func(ed *widget.Editor, hint string) layout.Widget {
		return func(gtx C) D { return u.input(gtx, ed, hint) }
	}
	theme, mode := "dark", p.ProxyMode
	if p.Theme == "light" {
		theme = "light"
	}
	if !slices.Contains(prefProxyModes, mode) {
		mode = "system"
	}

	signIn := "window"
	if p.SignIn == "system" {
		signIn = "system"
	}

	rows := []layout.Widget{
		section("APPEARANCE"),
		row("Theme", pick(&v.themeDD, themes, themeLabels, theme, func(p *config.Preferences, s string) { p.Theme = s })),
		row("Interface font size", pick(&v.uiDD, uiSizes, nil, strconv.Itoa(uiSize), func(p *config.Preferences, s string) { p.UIFont, _ = strconv.Atoi(s) })),
		row("Code font size", pick(&v.codeDD, codeSizes, nil, strconv.Itoa(codeSize), func(p *config.Preferences, s string) { p.CodeFont, _ = strconv.Atoi(s) })),
		section("REQUESTS"),
		row("Timeout (ms)", input(&v.timeout, "0 = none")),
		note("For requests whose own timeout is \"inherit\" or missing.", false),
		row("Redirects", u.check(&v.follow, "Follow redirects by default")),
		note("For new requests and requests that don't say.", false),
		row("TLS", u.check(&v.verify, "Verify SSL certificates")),
		row("CA certificate", input(&v.caFile, "path of a PEM file, optional")),
		note(caProblem(p.CAFile), true),
		row("", u.check(&v.defaultCAs, "Also trust the default certificates")),
	}
	if onWSL() {
		rows = append(rows,
			row("", u.check(&v.winCerts, "Trust the Windows certificates")),
			note("Asked only when a server's authority is unknown to Linux, as Bruno on Windows would.", false))
	}
	rows = append(rows, []layout.Widget{
		row("OAuth sign-in", pick(&v.signInDD, signInModes, signInLabels, signIn, func(p *config.Preferences, s string) {
			p.SignIn = s
			if s == "window" {
				p.SignIn = ""
			}
		})),
		note("The window is Edge or Chrome with a profile of brugo's own, and takes any callback URL.", false),
		section("RESPONSE HISTORY"),
		row("Keep per request", pick(&v.historyDD, historyLimits, nil, strconv.Itoa(u.historyLimit()), func(p *config.Preferences, s string) { p.HistoryLimit, _ = strconv.Atoi(s) })),
		note("Kept in brugo's settings folder, never in the collection. Bodies over 1 MB are not kept.", false),
		section("PROXY"),
		row("Proxy", pick(&v.proxyDD, prefProxyModes, proxyLabels, mode, func(p *config.Preferences, s string) {
			p.ProxyMode = s
			if s == "system" {
				p.ProxyMode = ""
			}
		})),
	}...)
	if mode == "manual" {
		rows = append(rows,
			row("Proxy URL", input(&v.proxyURL, "http://user:password@host:port")),
			note(proxyProblem(p.ProxyURL), true),
			row("Bypass", input(&v.proxySkip, "hosts, comma separated, e.g. localhost,.corp")))
	}
	rows = append(rows, note("A collection with its own proxy settings keeps using them.", false))
	if !u.engine.Resident() && u.engine.Status() != "starting engine…" {
		rows = append(rows, note("The engine is not running: these settings take effect once it is restarted.", true))
	}

	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.screenHeader("Preferences", &v.closeBtn)),
			layout.Rigid(vgap(8)),
			layout.Rigid(hline),
			layout.Flexed(1, func(gtx C) D {
				return material.List(u.th, &v.list).Layout(gtx, len(rows), func(gtx C, i int) D {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(640))
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return rows[i](gtx)
				})
			}),
		)
	})
}
