package tui

// A newer release is offered in a dialog; nothing is replaced without a yes.

import (
	"context"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/update"
)

// latestMsg is what the look for a newer release found.
type latestMsg struct {
	version, current string
	manual           bool // asked for from the palette: answers even when there is nothing new
}

type updatedMsg struct {
	version string
	err     error
}

// CheckUpdates has Init look for a newer release, unless this is a development build or
// BRUGO_NO_UPDATE_CHECK is set.
func (m *Model) CheckUpdates() {
	m.checkUpdates = !m.cfg.Prefs.NoUpdateCheck && update.IsRelease(update.Current()) && os.Getenv("BRUGO_NO_UPDATE_CHECK") == ""
}

// versionLabel names this build; one that isn't of a release has no number worth showing.
func versionLabel() string {
	if v := update.Current(); update.IsRelease(v) {
		return "brugo " + v
	}
	return "brugo development build"
}

// versionShort is the number in the footer's corner, or "dev" for a build that isn't of a release.
func versionShort() string {
	if v := update.Current(); update.IsRelease(v) {
		return v
	}
	return "dev"
}

func lookForUpdate() tea.Msg { return look(false) }

// checkForUpdate is the palette's Check for Updates.
func checkForUpdate() tea.Msg { return look(true) }

func look(manual bool) tea.Msg {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	v, err := update.Latest(ctx) // offline or blocked: say nothing, unless asked
	if err != nil && manual {
		return updatedMsg{err: err}
	}
	return latestMsg{version: v, current: update.Current(), manual: manual}
}

func (m *Model) offerUpdate(msg latestMsg) {
	if msg.manual && !update.IsRelease(msg.current) {
		m.status = "This is a development build; it has no release to update from"
		return
	}
	if !update.Newer(msg.version, msg.current) {
		if msg.manual {
			m.status = "brugo " + msg.current + " is up to date"
		}
		return
	}
	if msg.version == m.cfg.SkippedUpdate && !msg.manual {
		return
	}
	// Not over something the user is in the middle of.
	if m.modal != nil || m.pal != nil || m.drop != nil || m.filtering != nil {
		m.status = msg.version + " is available: quit and run brugo-tui update"
		return
	}
	m.confirm("brugo "+msg.version+" is available (you have "+msg.current+"). Update now?", func() tea.Cmd {
		m.status = "Downloading " + msg.version + "…"
		return func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute) // a slow line needs long
			defer cancel()
			return updatedMsg{msg.version, update.Apply(ctx, msg.version)}
		}
	})
	m.modal.yes, m.modal.no = "Update", func() {
		m.cfg.SkippedUpdate = msg.version
		m.cfg.Save()
	}
}

func (m *Model) updated(msg updatedMsg) {
	if msg.err != nil && msg.version == "" {
		m.status = "Couldn't look for updates: " + clean(msg.err.Error())
		return
	}
	if msg.err != nil {
		m.status = "Update failed: " + clean(msg.err.Error())
		return
	}
	m.status = "Updated to " + msg.version + ". Restart brugo to use it."
}
