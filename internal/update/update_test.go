package update

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// releases serves a latest release the way GitHub does.
func releases(t *testing.T, version string, binary []byte, sum string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			http.Redirect(w, r, "/releases/tag/"+version, http.StatusFound)
		case "/releases/download/" + version + "/SHA256SUMS":
			fmt.Fprintf(w, "0000  other\n%s  %s\n", sum, asset())
		case "/releases/download/" + version + "/" + asset():
			w.Write(binary)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	old := repo
	repo = srv.URL
	t.Cleanup(func() { repo = old })
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"v0.1.2", "v0.1.1", true},
		{"v0.10.0", "v0.9.9", true},
		{"v1.0.0", "v0.9.9", true},
		{"v0.1.1", "v0.1.1", false},
		{"v0.1.0", "v0.1.1", false},
		// Builds that are not of a release are left alone.
		{"v0.1.2", "", false},
		{"v0.1.2", "(devel)", false},
		{"v0.1.2", "v0.1.1+dirty", false},
		{"v0.1.2", "v0.1.2-0.20261213012439-20b5ce366688", false},
		{"nightly", "v0.1.1", false},
	} {
		if got := Newer(c.latest, c.current); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.latest, c.current, got)
		}
	}
}

func TestLatest(t *testing.T) {
	releases(t, "v0.2.0", nil, "")
	got, err := Latest(context.Background())
	if err != nil || got != "v0.2.0" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestReplaceChecksTheDownload(t *testing.T) {
	binary := []byte("new program")
	exe := filepath.Join(t.TempDir(), "brugo-tui")
	read := func() string { b, _ := os.ReadFile(exe); return string(b) }
	os.WriteFile(exe, []byte("old program"), 0o755)

	releases(t, "v0.2.0", binary, "deadbeef")
	if err := replace(context.Background(), "v0.2.0", exe); err == nil {
		t.Fatal("a wrong checksum was accepted")
	}
	if read() != "old program" {
		t.Fatalf("program = %q", read())
	}

	releases(t, "v0.2.0", binary, fmt.Sprintf("%x", sha256.Sum256(binary)))
	if err := replace(context.Background(), "v0.2.0", exe); err != nil {
		t.Fatal(err)
	}
	if read() != "new program" {
		t.Fatalf("program = %q", read())
	}
	if st, _ := os.Stat(exe); st.Mode().Perm()&0o100 == 0 && filepath.Separator == '/' {
		t.Errorf("mode = %v", st.Mode())
	}
	left, _ := filepath.Glob(exe + ".*")
	if filepath.Separator == '/' && len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
