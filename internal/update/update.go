// Package update finds newer releases of brugo and replaces the program with one.
package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

// Version is set by release builds (-ldflags -X).
var Version string

// App is which program this is, as its release file names it: "tui", or "gui" for the desktop app.
var App = "tui"

var repo = "https://github.com/hanmuk-oh/brugo"

const maxDownload = 200 << 20

// Current is the version of this program: the release's, or the one `go install` recorded.
func Current() string {
	if Version != "" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		return info.Main.Version
	}
	return ""
}

var release = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)

// IsRelease tells whether v names a release, as opposed to a local or development build.
func IsRelease(v string) bool { return release.MatchString(v) }

// Newer tells whether latest is a later release than current.
func Newer(latest, current string) bool {
	a, b := release.FindStringSubmatch(latest), release.FindStringSubmatch(current)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x > y
		}
	}
	return false
}

// Latest is the newest release's version. It reads where the "latest" page redirects to,
// which unlike the API has no request limit.
func Latest(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", err
	}
	res.Body.Close()
	to := res.Header.Get("Location")
	if v := path.Base(to); IsRelease(v) {
		return v, nil
	}
	return "", fmt.Errorf("no release found (%s)", res.Status)
}

// asset is the name of this platform's binary in a release.
func asset() string {
	name := "brugo-" + App + "-" + runtime.GOOS + "-" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return name
}

func fetch(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", path.Base(url), res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxDownload+1))
	if err == nil && len(b) > maxDownload {
		err = errors.New("the download is too big")
	}
	return b, err
}

func program() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// Apply replaces this program with the release's binary. It takes effect at the next start.
func Apply(ctx context.Context, version string) error {
	exe, err := program()
	if err != nil {
		return err
	}
	return replace(ctx, version, exe)
}

func replace(ctx context.Context, version, exe string) error {
	base := repo + "/releases/download/" + version + "/"
	sums, err := fetch(ctx, base+"SHA256SUMS")
	if err != nil {
		return err
	}
	want := ""
	for _, line := range strings.Split(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && strings.TrimPrefix(f[1], "*") == asset() {
			want = f[0]
		}
	}
	if want == "" {
		return fmt.Errorf("release %s has no %s", version, asset())
	}
	binary, err := fetch(ctx, base+asset())
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(binary); !strings.EqualFold(hex.EncodeToString(sum[:]), want) {
		return errors.New("the download does not match its checksum")
	}

	// Written next to the program, so that putting it in place is a rename.
	tmp, err := os.CreateTemp(filepath.Dir(exe), filepath.Base(exe)+".new-*")
	if err != nil {
		return fmt.Errorf("can't write next to %s: %w", exe, err)
	}
	defer os.Remove(tmp.Name()) // gone already after a successful rename
	_, err = tmp.Write(binary)
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Rename(tmp.Name(), exe)
	}
	// Windows won't overwrite a running program, but lets it be renamed.
	old := exe + ".old"
	os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), exe); err != nil {
		os.Rename(old, exe)
		return err
	}
	return nil
}

// Cleanup removes the program an earlier update moved aside (Windows).
func Cleanup() {
	if exe, err := program(); err == nil && runtime.GOOS == "windows" {
		os.Remove(exe + ".old")
	}
}
