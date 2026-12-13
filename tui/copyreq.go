package tui

// Alt+Y copies what the half with the focus shows: the URL, the request tab, the settings
// tab, or the response tab.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) copyFocused() tea.Cmd {
	if m.pane == nil && m.focus == focusResp {
		return m.copyBody()
	}
	m.commit()
	text, what := "", ""
	switch d := m.doc(); {
	case m.pane != nil:
		s := m.pane
		what = settingsTabs[s.tab]
		if s.isForm() {
			text = formText(s.formData())
		} else {
			text = s.now.text[s.tab]
		}
	case d == nil:
		return nil
	case m.focus == focusURL:
		what, text = "URL", d.f.URL
	case m.isForm():
		what, text = m.reqTab, formText(m.formData())
	default:
		what = m.reqTab
		if p := m.tabText(); p != nil {
			text = *p
		}
	}
	if strings.TrimSpace(text) == "" {
		m.status = "Nothing to copy in " + what
		return nil
	}
	m.status = "Copied " + what
	return tea.SetClipboard(text)
}

// formText is the fields of a form as "label: value" lines.
func formText(d formData) string {
	var out []string
	for _, r := range d.rows {
		out = append(out, r.label+": "+d.get(r.key))
	}
	return strings.Join(out, "\n")
}
