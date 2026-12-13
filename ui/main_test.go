package ui

import (
	"errors"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	// No test may open a real browser; those that expect one replace this.
	gitBrowse = func(string) error { return errors.New("no browser in tests") }
	// Nor a file manager.
	showPath = func(string, bool) error { return errors.New("no file manager in tests") }
	// Nor a sign-in window: tests that want one name the stand-in.
	os.Setenv("BRUGO_APP_BROWSER", "none")
	os.Unsetenv("BRUGO_BROWSER")
	if os.Getenv("BRUGO_REAL_FONTS") == "" {
		os.Setenv("BRUGO_GO_FONTS", "1")
	}
	// Response bodies are written under the temporary folder: use one of our own.
	tmp, err := os.MkdirTemp("", "brugo-ui-test-")
	if err != nil {
		panic(err)
	}
	os.Setenv("TMPDIR", tmp)
	os.Setenv("TMP", tmp)
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}
