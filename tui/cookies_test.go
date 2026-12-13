package tui

import (
	"testing"
)

func jar(t *testing.T, m *Model) string {
	t.Helper()
	list, err := m.eng.Cookies()
	if err != nil {
		t.Fatal(err)
	}
	s := ""
	for _, c := range list {
		s += c.Domain + " " + c.Name + "=" + c.Value + ";"
	}
	return s
}

func TestCookieManager(t *testing.T) {
	m, _ := setup(t)
	openCommand(t, m, "cookies")
	wantOnScreen(t, m, "No cookies")
	press(m, "a", "example.com", "tab", "sid", "tab", "one", "enter")
	press(m, "a")
	fits(t, m)
	press(m, "tab", "theme", "tab", "dark", "enter")
	press(m, "a")
	m.screen.(*cookieScreen).form.fields[0].input.SetValue("other.org")
	press(m, "tab", "k", "tab", "v", "enter")
	if got := jar(t, m); got != "example.com sid=one;example.com theme=dark;other.org k=v;" {
		t.Fatalf("%q %q", got, m.status)
	}
	wantOnScreen(t, m, "example.com", "sid", "other.org")
	m.screen.(*cookieScreen).list.at = 0
	press(m, "down", "enter") // edit sid
	press(m, "tab", "tab", "2", "enter")
	if got := jar(t, m); got != "example.com sid=one2;example.com theme=dark;other.org k=v;" {
		t.Fatalf("%q %q", got, m.status)
	}
	m.screen.(*cookieScreen).list.at = 0
	press(m, "down", "delete")
	if got := jar(t, m); got != "example.com theme=dark;other.org k=v;" {
		t.Fatalf("%q", got)
	}
	m.screen.(*cookieScreen).list.at = 0
	press(m, "D", "y")
	if got := jar(t, m); got != "other.org k=v;" {
		t.Fatalf("%q", got)
	}
	click(t, m, "ckbtn:clear", 1, 0)
	press(m, "y")
	if got := jar(t, m); got != "" {
		t.Fatalf("%q", got)
	}
	press(m, "a", "x", "esc")
	wantOnScreen(t, m, "Discard")
}
