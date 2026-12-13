package engine

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

// A cookie file named after cookies were already received must not lose them.
func TestCookieFileKeepsCookiesReceivedBefore(t *testing.T) {
	s := &Session{State: map[string]any{}}
	call := func(op Handler, msg map[string]any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(msg)
		out, err := op(s, &Call{Raw: b})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	call(cookieSave, map[string]any{"cookie": map[string]any{"key": "sid", "value": "1", "domain": "example.com"}})
	call(prefsOp, map[string]any{"prefs": map[string]any{"cookieFile": filepath.Join(t.TempDir(), "cookies.json")}})
	if got := call(cookieList, nil)["cookies"].([]map[string]any); len(got) != 1 || got[0]["key"] != "sid" {
		t.Fatalf("cookies after naming a file: %v", got)
	}
}
