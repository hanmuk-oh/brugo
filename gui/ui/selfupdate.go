package ui

// A newer release is offered in a dialog; nothing is replaced without a yes.

import (
	"context"
	"os"
	"time"

	"github.com/hanmuk-oh/brugo/internal/update"
)

// CheckUpdates looks for a newer release in the background and offers it, unless this is a
// development build, there is no window, or BRUGO_NO_UPDATE_CHECK is set.
func (u *UI) CheckUpdates() {
	if u.invalidate == nil || u.cfg.Prefs.NoUpdateCheck || !update.IsRelease(update.Current()) || os.Getenv("BRUGO_NO_UPDATE_CHECK") != "" {
		return
	}
	u.lookForUpdate(false)
}

// lookForUpdate asks GitHub for the latest release and offers it. manual is the palette's
// Check for Updates: it answers when there is nothing new, and offers a version again that
// was skipped.
func (u *UI) lookForUpdate(manual bool) {
	current := update.Current()
	if manual && !update.IsRelease(current) {
		u.summary = "This is a development build; it has no release to update from"
		return
	}
	if manual {
		u.summary = "Looking for updates…"
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		latest, err := update.Latest(ctx)
		u.post(func() {
			if err != nil && manual {
				u.summary = "Couldn't look for updates: " + err.Error()
				return
			}
			u.offerUpdate(latest, current, manual)
		})
	}()
}

func (u *UI) offerUpdate(latest, current string, manual bool) {
	if !update.Newer(latest, current) {
		if manual {
			u.summary = "brugo " + current + " is up to date"
		}
		return
	}
	if latest == u.cfg.SkippedUpdate && !manual {
		return
	}
	// Not over something the user is in the middle of.
	if u.modal != nil {
		u.summary = "brugo " + latest + " is available (you have " + current + "). Check for Updates in the palette"
		return
	}
	u.confirm("Update brugo?", "brugo "+latest+" is available (you have "+current+"). It is checked "+
		"against the release's SHA256SUMS and takes effect when you restart brugo.", "Update", false, func() {
		u.summary = "Downloading " + latest + "…"
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute) // a slow line needs long
			defer cancel()
			err := update.Apply(ctx, latest)
			u.post(func() {
				title, message := "Updated", "brugo "+latest+" is in place. Restart brugo to use it."
				if err != nil {
					title, message = "Update failed", err.Error()
				}
				// The status line is taken by every request sent meanwhile, so the answer is a dialog.
				if u.modal == nil {
					u.modal = &modal{title: title, message: message}
				} else {
					u.summary = title + ": " + message
				}
			})
		}()
	})
	u.modal.onCancel = func() {
		u.cfg.SkippedUpdate = latest
		u.cfg.Save()
	}
}
