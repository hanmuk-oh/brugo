package ui

import (
	"testing"

	"github.com/hanmuk-oh/brugo/internal/config"
)

func TestOfferUpdate(t *testing.T) {
	u := &UI{cfg: config.Load("")}
	u.offerUpdate("v0.1.0", "v0.1.0", false)
	if u.modal != nil || u.summary != "" {
		t.Fatal("said something about the version it already is")
	}
	u.offerUpdate("v0.1.0", "v0.1.0", true)
	if u.summary == "" {
		t.Fatal("Check for Updates did not answer")
	}
	u.offerUpdate("v0.2.0", "v0.1.0", false)
	if u.modal == nil || u.modal.ok != "Update" {
		t.Fatalf("not offered: %+v", u.modal)
	}
	u.modal.onCancel()
	u.modal = nil
	u.offerUpdate("v0.2.0", "v0.1.0", false)
	if u.modal != nil {
		t.Fatal("offered a skipped version")
	}
	u.offerUpdate("v0.2.0", "v0.1.0", true)
	if u.modal == nil {
		t.Fatal("Check for Updates did not offer the skipped version")
	}
}

// The command is there whatever the preference says, and with no collection open.
func TestCheckForUpdatesIsAlwaysInThePalette(t *testing.T) {
	for _, off := range []bool{false, true} {
		u := &UI{cfg: config.Load("")}
		u.cfg.Prefs.NoUpdateCheck = off
		found := false
		for _, c := range u.commands() {
			found = found || c.title == "Check for Updates"
		}
		if !found {
			t.Fatalf("no Check for Updates (NoUpdateCheck=%v)", off)
		}
	}
}
