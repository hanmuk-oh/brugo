package tui

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// An image is described, not spilled into the response as characters.
func TestBinaryResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write([]byte("\x89PNG\r\n\x1a\nbinary\x00\xff\xfe"))
	}))
	t.Cleanup(srv.Close)
	m, root := setup(t)
	write(t, root, "pic.yml", request("Pic", srv.URL, "200"))
	m.reload()
	m.open("pic.yml")
	press(m, "ctrl+r")
	wait(t, m)
	wantOnScreen(t, m, "Binary body · image/png", "Save Response to File")
}
