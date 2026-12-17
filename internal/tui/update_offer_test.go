package tui

import (
	"testing"

	"github.com/hanmuk-oh/brugo/internal/update"
)

func TestOffersAnUpdateOnce(t *testing.T) {
	m, _ := setup(t)
	m.Update(latestMsg{version: "v9.0.0", current: "v0.1.0"})
	wantOnScreen(t, m, "v9.0.0", "Update", "Cancel")

	press(m, "esc")
	if m.modal != nil || m.cfg.SkippedUpdate != "v9.0.0" {
		t.Fatalf("modal %v, skipped %q", m.modal, m.cfg.SkippedUpdate)
	}
	m.Update(latestMsg{version: "v9.0.0", current: "v0.1.0"})
	if m.modal != nil {
		t.Fatal("asked again about a version that was turned down")
	}
	m.Update(latestMsg{version: "v9.0.1", current: "v0.1.0"})
	if m.modal == nil {
		t.Fatal("a later version is not offered")
	}
}

func TestHelpShowsTheVersion(t *testing.T) {
	old := update.Version
	update.Version = "v1.2.3"
	t.Cleanup(func() { update.Version = old })
	m, _ := setup(t)
	m.openHelp()
	wantOnScreen(t, m, "Keyboard shortcuts · brugo v1.2.3")
}

func TestNoOfferWithoutANewerRelease(t *testing.T) {
	m, _ := setup(t)
	for _, msg := range []latestMsg{
		{version: "v0.1.0", current: "v0.1.0"},
		{version: "v9.0.0", current: "v0.1.0+dirty"},
		{version: "", current: "v0.1.0"},
	} {
		m.Update(msg)
		if m.modal != nil {
			t.Fatalf("offered for %+v", msg)
		}
	}
}

// The command is there whatever the preference says.
func TestCheckForUpdatesIsAlwaysInThePalette(t *testing.T) {
	m, _ := setup(t)
	for _, off := range []bool{false, true} {
		m.cfg.Prefs.NoUpdateCheck = off
		found := false
		for _, c := range m.commands() {
			found = found || c.title == "Check for Updates"
		}
		if !found {
			t.Fatalf("no Check for Updates (NoUpdateCheck=%v)", off)
		}
	}
}
