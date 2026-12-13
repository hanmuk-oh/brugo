package tui

// The cookie manager. It shows and edits the engine's own jar, the one requests are sent from.

import (
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Cookies…", detail: "the cookie jar", do: m.openCookies}}
	})
}

type cookieLine struct {
	domain string
	count  int
	cookie *runner.Cookie // nil = the domain's heading
}

type cookieScreen struct {
	m      *Model
	lines  []cookieLine
	err    string
	stamp  string
	filter string
	list   picker
	form   *inputForm
}

func (m *Model) openCookies() tea.Cmd {
	s := &cookieScreen{m: m, list: picker{id: "ck"}}
	m.status = ""
	s.load()
	m.show(s)
	return nil
}

func (s *cookieScreen) load() {
	s.stamp, s.err, s.lines = s.m.eng.VarsStamp(), "", nil
	all, err := s.m.eng.Cookies()
	if err != nil {
		s.err = err.Error()
		return
	}
	q := strings.ToLower(s.filter)
	for i := 0; i < len(all); {
		domain, end := all[i].Domain, i+1
		for end < len(all) && all[end].Domain == domain {
			end++
		}
		head := len(s.lines)
		s.lines = append(s.lines, cookieLine{domain: domain, count: end - i})
		for j := i; j < end; j++ {
			if q == "" || strings.Contains(strings.ToLower(domain+" "+all[j].Name), q) {
				s.lines = append(s.lines, cookieLine{domain: domain, cookie: &all[j]})
			}
		}
		if len(s.lines) == head+1 {
			s.lines = slices.Delete(s.lines, head, head+1)
		}
		i = end
	}
	s.list.at = max(min(s.list.at, len(s.lines)-1), 0)
}

func (s *cookieScreen) dirty() bool { return s.form != nil && s.form.dirty() }

func (s *cookieScreen) done(err error) {
	if err != nil {
		s.m.status = err.Error()
	}
	s.load()
}

// edit opens the form for a new cookie (old == nil) or an existing one.
func (s *cookieScreen) edit(old *runner.Cookie, domain string) tea.Cmd {
	c, title := runner.Cookie{Domain: domain, Path: "/", HostOnly: true}, "Add cookie"
	if old != nil {
		c, title = *old, "Edit cookie"
	}
	dom, name, value := textField("Domain", c.Domain), textField("Name", c.Name), textField("Value", c.Value)
	path, expires := textField("Path", c.Path), textField("Expires", c.Expires)
	sub, secure, httpOnly := tickField("Subdomains", !c.HostOnly), tickField("Secure", c.Secure), tickField("HttpOnly", c.HTTPOnly)
	f := &inputForm{m: s.m, title: title, fields: []*formField{dom, name, value, path, expires, sub, secure, httpOnly},
		note: "Expires: e.g. 2030-01-31T00:00:00Z, empty = never"}
	f.cancel = func() { s.form = nil }
	f.save = func() {
		n := runner.Cookie{Domain: strings.TrimSpace(dom.value()), Name: strings.TrimSpace(name.value()), Value: value.value(),
			Path: strings.TrimSpace(path.value()), Expires: strings.TrimSpace(expires.value()),
			Secure: secure.on, HTTPOnly: httpOnly.on, HostOnly: !sub.on}
		if err := s.m.eng.SaveCookie(n, old); err != nil {
			s.m.status = err.Error() // the form stays, with what was typed
			return
		}
		s.form, s.m.status = nil, "Saved cookie "+n.Name
		s.load()
	}
	s.form = f
	return f.focus(0)
}

func (s *cookieScreen) do(action string) tea.Cmd {
	m := s.m
	var cur *cookieLine
	if s.list.at >= 0 && s.list.at < len(s.lines) {
		cur = &s.lines[s.list.at]
	}
	switch action {
	case "close":
		m.closeScreen()
	case "reload":
		s.load()
	case "filter":
		return m.prompt("Filter by domain or name", s.filter, func(v string) { s.filter = v; s.load() })
	case "add":
		domain := ""
		if cur != nil {
			domain = cur.domain
		}
		return s.edit(nil, domain)
	case "edit":
		if cur != nil && cur.cookie != nil {
			return s.edit(cur.cookie, cur.domain)
		}
		if cur != nil {
			return s.edit(nil, cur.domain)
		}
	case "delete":
		if cur != nil && cur.cookie != nil {
			s.done(m.eng.DeleteCookie(*cur.cookie))
		} else if cur != nil {
			return s.do("domain")
		}
	case "domain":
		if cur != nil {
			domain := cur.domain
			m.confirm(clean("Delete all cookies of "+domain+"?"), func() tea.Cmd { s.done(m.eng.ClearCookies(domain)); return nil })
		}
	case "clear":
		if len(s.lines) > 0 || s.filter != "" {
			m.confirm("Delete all cookies?", func() tea.Cmd { s.done(m.eng.ClearCookies("")); return nil })
		}
	}
	return nil
}

var cookieKeys = map[string]string{"esc": "close", "a": "add", "enter": "edit", "delete": "delete", "d": "delete",
	"D": "domain", "X": "clear", "r": "reload", "/": "filter"}

func (s *cookieScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	if s.form != nil {
		if msg.String() == "ctrl+s" {
			s.form.save()
			return nil
		}
		return s.form.key(msg)
	}
	if a, ok := cookieKeys[msg.String()]; ok {
		return s.do(a)
	}
	s.list.key(msg.String(), len(s.lines))
	return nil
}

func (s *cookieScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	if s.form != nil {
		return s.form.click(msg)
	}
	for _, a := range []string{"add", "edit", "delete", "domain", "clear", "filter", "close"} {
		if s.m.in("ckbtn:"+a, msg) {
			return s.do(a)
		}
	}
	if _, ok := s.list.click(s.m, msg, len(s.lines)); ok && msg.Button == tea.MouseRight {
		return s.do("edit")
	}
	return nil
}

func (s *cookieScreen) wheel(delta int) {
	if s.form == nil {
		s.list.wheel(delta/3, len(s.lines))
	}
}

func (s *cookieScreen) update(msg tea.Msg) tea.Cmd {
	if s.form != nil {
		return s.form.update(msg)
	}
	return nil
}

func expiry(s string) string {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "no expiry"
	}
	return t.Local().Format("2006-01-02")
}

func (s *cookieScreen) view(w, h int) string {
	if s.form != nil {
		return s.form.view(w, h)
	}
	m := s.m
	if m.eng.VarsStamp() != s.stamp { // a send may have set some
		s.load()
	}
	in, rows := w-2, max(h-2-3, 1)
	nameW := min(max(in/4, 12), 30)
	list := s.list.view(m, len(s.lines), in, rows, func(i int) string {
		l := s.lines[i]
		if l.cookie == nil {
			return accent.Render(" "+clean(l.domain)) + muted.Render(" ("+strconv.Itoa(l.count)+")")
		}
		c := l.cookie
		flags := ""
		for _, f := range []struct {
			on   bool
			text string
		}{{c.Secure, "S"}, {c.HTTPOnly, "H"}, {!c.HostOnly, "*"}} {
			if f.on {
				flags += f.text
			}
		}
		right := " " + pad(clean(c.Path), 8) + " " + pad(expiry(c.Expires), 10) + " " + pad(flags, 3)
		return "   " + pad(clean(c.Name), nameW) + " " + pad(strings.ReplaceAll(clean(cut(c.Value, 500)), "\n", "⏎"), in-nameW-4-len(right)) + right
	})
	if len(s.lines) == 0 {
		msg := " No cookies yet. Responses with Set-Cookie add them; a adds one."
		if s.err != "" {
			msg = " " + clean(s.err)
		} else if s.filter != "" {
			msg = " No cookie matches " + clean(s.filter)
		}
		list[0] = muted.Render(msg)
	}
	title := accent.Render(" Cookies")
	if s.filter != "" {
		title += muted.Render("  filter: " + clean(s.filter))
	}
	out := append([]string{title}, list...)
	out = append(out, muted.Render(" S secure · H HttpOnly · * subdomains"),
		m.buttons("ckbtn", "add", "Add a", "edit", "Edit ⏎", "delete", "Delete", "domain", "Domain D", "clear", "All X", "filter", "Filter /", "close", "Esc"))
	return box(out, w, h, true)
}
