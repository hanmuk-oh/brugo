package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "brugo")
	c := Load(dir)
	c.Last, c.GlobalEnv, c.Width, c.Height = "/api", "dev", 900, 600
	c.Envs["/api"] = "" // "No environment" is a choice, not an absence
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	got := Load(dir)
	env, chosen := got.Envs["/api"]
	if got.Last != "/api" || got.GlobalEnv != "dev" || got.Width != 900 || got.Height != 600 || !chosen || env != "" {
		t.Fatalf("got %+v", got)
	}
}

func TestBrokenFileIsKeptAside(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte("{oops"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := Load(dir)
	if c.Last != "" || c.Envs == nil {
		t.Fatalf("want defaults, got %+v", c)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "config.json.bad")); err != nil || string(b) != "{oops" {
		t.Fatalf("broken file not preserved: %v", err)
	}
}

func TestNilAndUnsavedConfig(t *testing.T) {
	if err := Load("").Save(); err != nil {
		t.Fatal(err)
	}
}

func TestDirOverride(t *testing.T) {
	t.Setenv("BRUGO_CONFIG_DIR", "/x/y")
	if Dir() != "/x/y" {
		t.Fatal(Dir())
	}
}
