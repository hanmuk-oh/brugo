// Package config is brugo's own settings file. It is separate from the Bruno app's.
package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	dir string // "" = never written

	Last      string             `json:"lastCollection,omitempty"`
	Envs      map[string]string  `json:"environments,omitempty"` // collection root -> env ("" = none)
	GlobalEnv string             `json:"globalEnvironment,omitempty"`
	Workspace string             `json:"workspace,omitempty"` // overrides the workspace lookup
	Width     int                `json:"windowWidth,omitempty"`
	Height    int                `json:"windowHeight,omitempty"`
	Split     float32            `json:"split,omitempty"`   // request pane share
	Stacked   bool               `json:"stacked,omitempty"` // response below the request
	Sidebar   int                `json:"sidebarWidth,omitempty"`
	Splits    map[string]float32 `json:"splits,omitempty"` // other dividers, by screen

	// The Runner: folders that run in parallel by collection root ("" = the collection itself),
	// and how many requests they may have in flight (0 = the default).
	Parallel    map[string][]string `json:"runnerParallel,omitempty"`
	Concurrency int                 `json:"runnerConcurrency,omitempty"`

	Collections []string `json:"collections,omitempty"` // listed in the sidebar when no workspace is active
	Workspaces  []string `json:"workspaces,omitempty"`  // workspace folders brugo knows
	Zoom        float64  `json:"zoom,omitempty"`        // of the whole window; 0 = 100%
	// SkippedUpdate is the release brugo-tui was told not to offer again.
	SkippedUpdate string      `json:"skippedUpdate,omitempty"`
	Prefs         Preferences `json:"preferences"`
	// Engine is what brugo (the window) runs requests with: "node" for Bruno CLI, "" for its own.
	Engine string `json:"engine,omitempty"`
}

// Dir is $BRUGO_CONFIG_DIR, else brugo under the user's config directory
// (%APPDATA% on Windows, ~/.config on Linux).
func Dir() string {
	if d := os.Getenv("BRUGO_CONFIG_DIR"); d != "" {
		return d
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "brugo")
}

func (c *Config) path() string { return filepath.Join(c.dir, "config.json") }

// Load reads dir/config.json. A missing file gives defaults; an unparsable one is moved to
// config.json.bad so the next save can't destroy it.
func Load(dir string) *Config {
	c := &Config{dir: dir}
	if dir != "" {
		if b, err := os.ReadFile(c.path()); err == nil {
			if json.Unmarshal(b, c) != nil {
				_ = os.Rename(c.path(), c.path()+".bad")
				c = &Config{dir: dir}
			}
		}
	}
	if c.Envs == nil {
		c.Envs = map[string]string{}
	}
	return c
}

// Save writes the file atomically.
func (c *Config) Save() error {
	if c.dir == "" {
		return nil
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	tmp := c.path() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, c.path())
}

// File is where brugo keeps another file of its own, "" when settings live in memory only.
func (c *Config) File(name string) string {
	if c.dir == "" {
		return ""
	}
	return filepath.Join(c.dir, name)
}

// WriteFile replaces that file in one step; it may hold request secrets, so only we can read it.
func (c *Config) WriteFile(name string, b []byte) error {
	path := c.File(name)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
