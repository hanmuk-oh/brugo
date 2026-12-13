package runner

import (
	"path/filepath"
	"testing"
)

// npm's Windows shim names bru.js with backslashes, relative to %dp0%.
func TestShimTargetWindowsCmd(t *testing.T) {
	head := `"%_prog%"  "%dp0%\node_modules\@usebruno\cli\bin\bru.js" %*`
	got := shimTarget([]byte(head), "/npm")
	want := filepath.Join("/npm", "node_modules", "@usebruno", "cli")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestShimTargetShellScript(t *testing.T) {
	got := shimTarget([]byte(`exec node "$basedir/global/node_modules/@usebruno/cli/bin/bru.js" "$@"`), "/pnpm")
	want := filepath.Join("/pnpm", "global", "node_modules", "@usebruno", "cli")
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
