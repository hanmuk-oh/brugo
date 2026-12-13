package collection

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Global environments live in a Bruno workspace: a folder with workspace.yml and environments/*.yml.

func isWorkspace(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "workspace.yml"))
	return err == nil && !st.IsDir()
}

// FindWorkspace returns the workspace enclosing the collection (as bru run does), else the first
// of fallbacks that is one, else "".
func FindWorkspace(root string, fallbacks []string) string {
	for dir := root; ; dir = filepath.Dir(dir) {
		if isWorkspace(dir) {
			return dir
		}
		if dir == filepath.Dir(dir) {
			break
		}
	}
	for _, f := range fallbacks {
		if f != "" && isWorkspace(f) {
			return f
		}
	}
	return ""
}

// DefaultWorkspaces lists where the Bruno app keeps its default workspace. Under WSL the
// Windows app's one counts too.
func DefaultWorkspaces() []string {
	var out []string
	if cfg, err := os.UserConfigDir(); err == nil { // %APPDATA% on Windows
		out = append(out, filepath.Join(cfg, "bruno", "default-workspace"))
	}
	if runtime.GOOS == "linux" {
		win, _ := filepath.Glob("/mnt/c/Users/*/AppData/Roaming/bruno/default-workspace")
		out = append(out, win...)
	}
	return out
}

// GlobalEnvs lists the workspace's environment names.
func GlobalEnvs(workspace string) []string {
	if workspace == "" {
		return nil
	}
	entries, _ := os.ReadDir(filepath.Join(workspace, "environments"))
	var out []string
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".yml" {
			out = append(out, strings.TrimSuffix(e.Name(), ".yml"))
		}
	}
	slices.Sort(out)
	return out
}
