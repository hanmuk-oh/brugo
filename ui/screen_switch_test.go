package ui

import "testing"

// Whatever screen is showing, asking for another one brings that one to the front.
func TestAskingForAScreenShowsIt(t *testing.T) {
	h := liveHarness(t)
	u := h.u
	front := func() string {
		switch {
		case u.tools.screen == screenPrefs:
			return "prefs"
		case u.tools.screen == screenCookies:
			return "cookies"
		case u.gitShown():
			return "git"
		case u.envs != nil:
			return "envs"
		case u.runnerShown():
			return "runner"
		}
		return "request"
	}
	want := func(step, screen string) {
		t.Helper()
		h.frame()
		u.waitJobs()
		for u.git.jobs > 0 { // git answers in the background
			(<-u.events)()
		}
		h.frame()
		if got := front(); got != screen {
			t.Errorf("%s: showing %s, want %s", step, got, screen)
		}
	}
	u.openEnvsAt(envDotEnv)
	want("open .env", "envs")
	u.openPreferences()
	want("preferences", "prefs")
	u.openEnvsAt(envDotEnv)
	want(".env again, from preferences", "envs")
	u.openPreferences()
	u.openEnvsAt(envCollection)
	want("environments from preferences", "envs")
	u.openRunner("")
	u.openPreferences()
	u.openRunner("")
	want("runner from preferences", "runner")
	u.openGit(gitChanges)
	want("git", "git")
	u.openEnvsAt(envDotEnv)
	want(".env from git", "envs")
	u.openGit(gitChanges)
	u.openRunner("")
	want("runner from git", "runner")
}
