package tui

// The preferences the engine honours. They apply and are saved as they are changed.

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/desktop"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// applyPrefs puts the stored preferences into effect.
func (m *Model) applyPrefs() {
	p := m.cfg.Prefs
	m.eng.SetPrefs(runner.Prefs{
		TimeoutMs: p.TimeoutMs, Insecure: p.SkipTLSVerify, CAFile: p.CAFile, CAOnly: p.CAOnly, NoWindowsCerts: p.NoWindowsCerts,
		ProxyMode: p.ProxyMode, ProxyURL: p.ProxyURL, ProxyBypass: p.ProxyBypass, NoFollow: p.NoFollow,
		CookieFile: m.cfg.CookieFile(),
	})
}

func (m *Model) setPrefs(change func(p *config.Preferences)) {
	before := m.cfg.Prefs
	change(&m.cfg.Prefs)
	if m.cfg.Prefs != before {
		m.applyPrefs()
		m.saveConfig()
	}
}

var proxyModes = []struct{ id, label string }{{"", "System proxy"}, {"off", "No proxy"}, {"manual", "Manual"}}

type prefRow struct {
	name  string
	value func(p config.Preferences) string
	// A row either switches something or holds a text.
	toggle func(p *config.Preferences)
	get    func(p config.Preferences) string
	set    func(p *config.Preferences, v string)
	// drop opens the choices of a row that has them.
	drop func(m *Model, anchor string)
}

func yesNo(b bool) string {
	if b {
		return "[x] yes"
	}
	return "[ ] no"
}

// onWSL is a variable so that a test can show the WSL-only row anywhere.
var onWSL = desktop.OnWSL

var prefRows = []prefRow{
	{name: "Request timeout (ms)",
		get: func(p config.Preferences) string {
			if p.TimeoutMs <= 0 {
				return ""
			}
			return strconv.Itoa(p.TimeoutMs)
		},
		set: func(p *config.Preferences, v string) { p.TimeoutMs, _ = strconv.Atoi(v) }},
	{name: "Follow redirects",
		value:  func(p config.Preferences) string { return yesNo(!p.NoFollow) },
		toggle: func(p *config.Preferences) { p.NoFollow = !p.NoFollow }},
	{name: "Verify SSL certificates",
		value:  func(p config.Preferences) string { return yesNo(!p.SkipTLSVerify) },
		toggle: func(p *config.Preferences) { p.SkipTLSVerify = !p.SkipTLSVerify }},
	{name: "CA certificate (PEM)",
		get: func(p config.Preferences) string { return p.CAFile },
		set: func(p *config.Preferences, v string) { p.CAFile = v }},
	{name: "Also trust default CAs",
		value:  func(p config.Preferences) string { return yesNo(!p.CAOnly) },
		toggle: func(p *config.Preferences) { p.CAOnly = !p.CAOnly }},
	{name: "Check for updates at start",
		value:  func(p config.Preferences) string { return yesNo(!p.NoUpdateCheck) },
		toggle: func(p *config.Preferences) { p.NoUpdateCheck = !p.NoUpdateCheck }},
	{name: "Proxy",
		value: func(p config.Preferences) string {
			i := slices.IndexFunc(proxyModes, func(x struct{ id, label string }) bool { return x.id == p.ProxyMode })
			return proxyModes[max(i, 0)].label + " ▾"
		},
		drop: dropProxy},
	{name: "Proxy URL",
		get: func(p config.Preferences) string { return p.ProxyURL },
		set: func(p *config.Preferences, v string) { p.ProxyURL = v }},
	{name: "Proxy bypass",
		get: func(p config.Preferences) string { return p.ProxyBypass },
		set: func(p *config.Preferences, v string) { p.ProxyBypass = v }},
	{name: "External editor (^O)",
		value: func(p config.Preferences) string {
			for _, c := range editorChoices() {
				if c.command == p.Editor {
					return c.label + " ▾"
				}
			}
			return clean(p.Editor) + " ▾"
		},
		drop: dropEditor},
}

func dropProxy(m *Model, anchor string) {
	var labels []string
	cur := 0
	for j, x := range proxyModes {
		labels = append(labels, x.label)
		if x.id == m.cfg.Prefs.ProxyMode {
			cur = j
		}
	}
	m.openDrop(anchor, labels, cur, func(j int) {
		m.setPrefs(func(p *config.Preferences) { p.ProxyMode = proxyModes[j].id })
	})
}

func dropEditor(m *Model, anchor string) {
	list := editorChoices()
	var labels []string
	cur := len(list) // another command
	for j, c := range list {
		labels = append(labels, c.label)
		if c.command == m.cfg.Prefs.Editor {
			cur = j
		}
	}
	labels = append(labels, "Other command…")
	m.openDrop(anchor, labels, cur, func(j int) {
		set := func(v string) { m.setPrefs(func(p *config.Preferences) { p.Editor = v }) }
		if j < len(list) {
			set(list[j].command)
			return
		}
		// The blink of the cursor is all that is lost with the command.
		m.prompt("Editor command (it must wait until the file is closed)", m.cfg.Prefs.Editor, set)
	})
}

// prefProblem says what is wrong with the settings, if anything.
func prefProblem(p config.Preferences) string {
	if p.CAFile != "" {
		if !filepath.IsAbs(p.CAFile) {
			return "CA certificate: use the full path of the file."
		}
		if st, err := os.Stat(p.CAFile); err != nil || st.IsDir() {
			return "CA certificate: no such file, requests will fail until this is fixed."
		}
	}
	if p.ProxyMode == "manual" {
		u, err := url.Parse(p.ProxyURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return "Proxy URL: enter one such as http://127.0.0.1:3128."
		}
	}
	return ""
}

type prefScreen struct {
	m *Model
	p picker
}

func (m *Model) openPrefs() { m.enterScreen(&prefScreen{m: m, p: picker{id: "pref"}}) }

// prefList is the rows to show: "Windows certificates" only where there is a Windows to ask.
func prefList() []prefRow {
	if !onWSL() {
		return prefRows
	}
	at := slices.IndexFunc(prefRows, func(r prefRow) bool { return r.name == "Also trust default CAs" }) + 1
	return slices.Insert(slices.Clone(prefRows), at, prefRow{name: "Windows certificates (WSL)",
		value:  func(p config.Preferences) string { return yesNo(!p.NoWindowsCerts) },
		toggle: func(p *config.Preferences) { p.NoWindowsCerts = !p.NoWindowsCerts }})
}

// edit changes the row the cursor is on.
func (s *prefScreen) edit() tea.Cmd {
	m, i := s.m, s.p.at
	r := prefList()[i]
	switch {
	case r.toggle != nil:
		m.setPrefs(r.toggle)
	case r.drop != nil:
		r.drop(m, "pref"+strconv.Itoa(i))
	default:
		return m.prompt(r.name, r.get(m.cfg.Prefs), func(v string) {
			if _, err := strconv.Atoi(v); i == 0 && err != nil {
				m.status = "The timeout is a number of milliseconds"
				return
			}
			m.setPrefs(func(p *config.Preferences) { r.set(p, v) })
		})
	}
	return nil
}

func (s *prefScreen) clearValue() {
	if r := prefList()[s.p.at]; r.set != nil {
		s.m.setPrefs(func(p *config.Preferences) { r.set(p, "") })
	} else if r.name == "External editor (^O)" {
		s.m.setPrefs(func(p *config.Preferences) { p.Editor = "" })
	}
}

func (s *prefScreen) buttons() []zbutton {
	return []zbutton{
		{"prefedit", "Change ⏎", s.edit},
		{"prefclear", "Clear value Del", func() tea.Cmd { s.clearValue(); return nil }},
		{"prefclose", "Close Esc", func() tea.Cmd { s.m.closeScreen(); return nil }},
	}
}

func (s *prefScreen) view(w, h int) string {
	p := s.m.cfg.Prefs
	out := []string{accent.Render(" Preferences"), s.m.zoneButtons(s.buttons()), ""}
	out = append(out, s.p.view(s.m, len(prefList()), w-2, len(prefList()), func(i int) string {
		r := prefList()[i]
		v := ""
		if r.value != nil {
			v = r.value(p)
		} else {
			v = clean(r.get(p))
			if u, err := url.Parse(v); err == nil && u.User != nil {
				v = u.Redacted()
			}
			if v == "" {
				v = muted.Render("none")
			}
		}
		return " " + pad(r.name, 26) + v
	})...)
	out = append(out, "", muted.Render(" A request's or collection's own settings win over these."))
	if problem := prefProblem(p); problem != "" {
		out = append(out, "")
		out = append(out, strings.Split(lipgloss.NewStyle().Foreground(cFail).Width(w-4).Render(" "+problem), "\n")...)
	}
	return box(out, w, h, true)
}

func (s *prefScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	switch k := msg.String(); k {
	case "esc", "q":
		s.m.closeScreen()
	case "enter", "space":
		return s.edit()
	case "delete", "backspace":
		s.clearValue()
	default:
		s.p.key(k, len(prefList()))
	}
	return nil
}

func (s *prefScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	if cmd, ok := s.m.zoneClick(s.buttons(), msg); ok {
		return cmd
	}
	if _, ok := s.p.click(s.m, msg, len(prefList())); ok {
		return s.edit()
	}
	return nil
}

func (s *prefScreen) wheel(delta int)        { s.p.wheel(delta, len(prefList())) }
func (s *prefScreen) update(tea.Msg) tea.Cmd { return nil }

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Preferences…", detail: "timeout, TLS, proxy", do: func() tea.Cmd { m.openPrefs(); return nil }}}
	})
}
