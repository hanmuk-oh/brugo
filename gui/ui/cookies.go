package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The cookie manager. It shows and edits the engine's own jar, the one requests are sent from.

type cookieView struct {
	cookies []runner.Cookie
	loaded  bool
	failed  string
	seenRun chan struct{} // the run whose cookies are shown

	filter                             widget.Editor
	list                               widget.List
	addBtn, clearBtn, closeBtn, reload widget.Clickable
	rows                               map[string]*cookieRow
}

type cookieRow struct{ edit, del, clear widget.Clickable }

type cookieForm struct {
	domain, name, value, path, expires widget.Editor
	secure, httpOnly, subdomains       widget.Bool
}

// cookieOp runs op on the engine, then re-reads the jar. then gets op's error.
func (u *UI) cookieOp(op func() error, then func(error)) {
	u.pending++
	u.inOrder(func() {
		var opErr error
		if op != nil {
			opErr = op()
		}
		list, err := u.engine.Cookies()
		u.post(func() {
			u.pending--
			v := &u.tools.cookies
			v.cookies, v.loaded, v.failed = list, true, ""
			if err != nil {
				v.failed = err.Error()
			}
			if then != nil {
				then(opErr)
			} else if opErr != nil {
				u.summary = "Error: " + opErr.Error()
			}
		})
	})
}

func (u *UI) loadCookies() {
	u.tools.cookies.seenRun = u.runDone
	u.cookieOp(nil, nil)
}

// editCookie opens the dialog for a new cookie (old == nil) or an existing one.
func (u *UI) editCookie(old *runner.Cookie, domain string) {
	f := &cookieForm{}
	for _, ed := range []*widget.Editor{&f.domain, &f.name, &f.value, &f.path, &f.expires} {
		ed.SingleLine = true
	}
	title := "Add cookie"
	f.domain.SetText(domain)
	f.path.SetText("/")
	if old != nil {
		title = "Edit cookie"
		f.domain.SetText(old.Domain)
		f.name.SetText(old.Name)
		f.value.SetText(old.Value)
		f.path.SetText(old.Path)
		f.expires.SetText(old.Expires)
		f.secure.Value, f.httpOnly.Value, f.subdomains.Value = old.Secure, old.HTTPOnly, !old.HostOnly
	}
	m := &modal{title: title, ok: "Save", width: 520}
	m.body = func(gtx C) D {
		input := func(ed *widget.Editor, hint string) layout.Widget {
			return func(gtx C) D { return u.input(gtx, ed, hint) }
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			u.field("Domain", input(&f.domain, "example.com")),
			u.field("Name", input(&f.name, "session")),
			u.field("Value", input(&f.value, "")),
			u.field("Path", input(&f.path, "/")),
			u.field("Expires", input(&f.expires, "e.g. 2030-01-31T00:00:00Z, empty = never")),
			u.field("", u.check(&f.subdomains, "Also send to subdomains")),
			u.field("", u.check(&f.secure, "Secure (HTTPS only)")),
			u.field("", u.check(&f.httpOnly, "HttpOnly")),
		)
	}
	m.onOK = func(string) {
		c := runner.Cookie{
			Domain: strings.TrimSpace(f.domain.Text()), Name: strings.TrimSpace(f.name.Text()), Value: f.value.Text(),
			Path: strings.TrimSpace(f.path.Text()), Expires: strings.TrimSpace(f.expires.Text()),
			Secure: f.secure.Value, HTTPOnly: f.httpOnly.Value, HostOnly: !f.subdomains.Value,
		}
		u.cookieOp(func() error { return u.engine.SaveCookie(c, old) }, func(err error) {
			if err == nil {
				u.summary = "Saved cookie " + c.Name
			} else if u.modal == nil { // back to the dialog, with what was typed
				m.message, u.modal = err.Error(), m
			}
		})
	}
	u.modal = m
}

type cookieLine struct {
	domain string
	count  int
	cookie *runner.Cookie // nil = the domain's heading
}

func (v *cookieView) lines() []cookieLine {
	q := strings.ToLower(strings.TrimSpace(v.filter.Text()))
	var out []cookieLine
	for i := 0; i < len(v.cookies); {
		domain := v.cookies[i].Domain
		end := i + 1
		for end < len(v.cookies) && v.cookies[end].Domain == domain {
			end++
		}
		head := len(out)
		out = append(out, cookieLine{domain: domain, count: end - i})
		for j := i; j < end; j++ {
			c := &v.cookies[j]
			if q == "" || strings.Contains(strings.ToLower(domain+" "+c.Name), q) {
				out = append(out, cookieLine{domain: domain, cookie: c})
			}
		}
		if len(out) == head+1 {
			out = slices.Delete(out, head, head+1)
		}
		i = end
	}
	return out
}

func (v *cookieView) row(key string) *cookieRow {
	if v.rows == nil {
		v.rows = map[string]*cookieRow{}
	}
	r := v.rows[key]
	if r == nil {
		r = &cookieRow{}
		v.rows[key] = r
	}
	return r
}

func expiryText(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "no expiry"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func (u *UI) cookieScreen(gtx C) D {
	v := &u.tools.cookies
	if u.run == nil && v.seenRun != u.runDone { // a run may have set cookies
		u.loadCookies()
	}
	if v.addBtn.Clicked(gtx) {
		u.editCookie(nil, "")
	}
	if v.reload.Clicked(gtx) {
		u.loadCookies()
	}
	if v.clearBtn.Clicked(gtx) {
		u.confirm("Clear cookies", fmt.Sprintf("Delete all %d cookies?", len(v.cookies)), "Delete", true, func() {
			u.cookieOp(func() error { return u.engine.ClearCookies("") }, nil)
		})
	}
	lines := v.lines()
	ok := v.loaded && v.failed == ""
	return layout.Inset{Left: 16, Right: 16, Top: 10, Bottom: 8}.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Min = gtx.Constraints.Max
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(u.screenHeader("Cookies", &v.closeBtn,
				u.buttonWith(&v.addBtn, plusIcon, "Add cookie", true, ok),
				u.button(&v.reload, "Refresh", false, true),
				u.button(&v.clearBtn, "Clear all", false, ok && len(v.cookies) > 0))),
			layout.Rigid(vgap(8)),
			layout.Rigid(func(gtx C) D { return u.input(gtx, &v.filter, "Filter by domain or name") }),
			layout.Rigid(vgap(8)),
			layout.Flexed(1, func(gtx C) D {
				msg := ""
				switch {
				case !v.loaded:
					msg = "Loading…"
				case v.failed != "":
					msg = "Cookies can't be shown: " + v.failed + ". The fallback engine keeps them for one run only."
				case len(v.cookies) == 0:
					msg = "No cookies yet. Responses with Set-Cookie add them, and they are sent with later requests."
				case len(lines) == 0:
					msg = "No cookie matches the filter."
				}
				if msg != "" {
					return u.para(fsBody, msg, colMuted, font.Font{})(gtx)
				}
				return material.List(u.th, &v.list).Layout(gtx, len(lines), func(gtx C, i int) D {
					return u.cookieLine(gtx, lines[i])
				})
			}),
		)
	})
}

func (u *UI) cookieLine(gtx C, l cookieLine) D {
	v := &u.tools.cookies
	cell := func(txt string, col func() font.Font, muted bool) layout.Widget {
		return func(gtx C) D {
			m := material.Label(u.th, fsBody, strings.ReplaceAll(txt, "\n", " "))
			m.MaxLines, m.Font = 1, col()
			if muted {
				m.Color = colMuted
			}
			return layout.Inset{Right: 10}.Layout(gtx, m.Layout)
		}
	}
	plain := func() font.Font { return font.Font{} }
	mono := func() font.Font { return monoFont }
	if l.cookie == nil {
		r := v.row(l.domain)
		if r.clear.Clicked(gtx) {
			domain := l.domain
			u.confirm("Delete cookies", "Delete all cookies of "+domain+"?", "Delete", true, func() {
				u.cookieOp(func() error { return u.engine.ClearCookies(domain) }, nil)
			})
		}
		if r.edit.Clicked(gtx) {
			u.editCookie(nil, l.domain)
		}
		return layout.Inset{Top: 12, Bottom: 4}.Layout(gtx, func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.label(fsBody, l.domain, colFg, boldFont)),
				layout.Rigid(gap(10)),
				layout.Flexed(1, u.label(fsSmall, fmt.Sprintf("%d", l.count), colMuted, font.Font{})),
				layout.Rigid(u.buttonWith(&r.edit, plusIcon, "Cookie", false, true)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&r.clear, "Delete all", false, true)),
			)
		})
	}
	c := *l.cookie
	r := v.row(c.Domain + "\x00" + c.Path + "\x00" + c.Name)
	if r.edit.Clicked(gtx) {
		u.editCookie(&c, c.Domain)
	}
	if r.del.Clicked(gtx) {
		u.cookieOp(func() error { return u.engine.DeleteCookie(c) }, nil)
	}
	var flags []string
	if c.Secure {
		flags = append(flags, "Secure")
	}
	if c.HTTPOnly {
		flags = append(flags, "HttpOnly")
	}
	if !c.HostOnly {
		flags = append(flags, "subdomains")
	}
	return layout.Inset{Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx C) D {
				gtx.Constraints.Min.Y = 0
				return textRow(gtx,
					layout.Flexed(0.2, cell(c.Name, mono, false)),
					layout.Flexed(0.32, cell(c.Value, mono, false)),
					layout.Flexed(0.12, cell(c.Path, mono, true)),
					layout.Flexed(0.18, cell(expiryText(c.Expires), plain, true)),
					layout.Flexed(0.18, cell(strings.Join(flags, ", "), plain, true)),
				)
			}),
			layout.Rigid(u.button(&r.edit, "Edit", false, true)),
			layout.Rigid(gap(6)),
			layout.Rigid(u.button(&r.del, "Delete", false, true)),
		)
	})
}
