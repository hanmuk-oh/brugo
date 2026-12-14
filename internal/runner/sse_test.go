package runner

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sseCollection has one request to a stream that sends two events and stays open.
func sseCollection(t *testing.T, extra string) (root string) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 2 {
			fmt.Fprintf(w, "event: tick\ndata: line %d\n\n", i)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	root = t.TempDir()
	for name, body := range map[string]string{
		"opencollection.yml": "opencollection: 1.0.0\n\ninfo:\n  name: T\n",
		"events.yml": "info:\n  name: Events\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: " + srv.URL + "\n" + extra +
			"\nruntime:\n  scripts:\n    - type: tests\n      code: |-\n        test(\"got the first\", function () { expect(res.getBody()).to.include(\"line 0\"); });\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestServerEventsAreReportedAsTheyArrive(t *testing.T) {
	e := NewEngine()
	defer e.Close()
	e.Open(sseCollection(t, ""), "")
	got := make(chan ServerEvent, 8)
	e.OnServerEvent(func(rel string, ev ServerEvent) {
		if rel != "events.yml" {
			t.Errorf("event of %q", rel)
		}
		got <- ev
	})
	done := make(chan Done, 1)
	run := e.Run("events.yml", false, func(string, *Result) {}, func(d Done) { done <- d })
	for i := range 2 {
		select {
		case ev := <-got:
			if ev.Event != "tick" || ev.Data != fmt.Sprintf("line %d", i) || ev.At == 0 {
				t.Errorf("event %d: %+v", i, ev)
			}
		case d := <-done:
			t.Fatalf("the run ended first: %s\n%s", d.Summary, d.Log)
		case <-time.After(20 * time.Second):
			t.Fatal("no event while the stream was open")
		}
	}

	// Stopping keeps what was received.
	run.Cancel()
	d := <-done
	r := d.Results["events.yml"]
	if r == nil || r.Status != 200 || r.Stopped != "cancelled" || !strings.Contains(r.Raw, "line 1") {
		t.Fatalf("%+v\n%s", r, d.Summary)
	}
}

// With a timeout a stream that never ends can be tested, in a pipeline too.
func TestAStreamCutByItsTimeoutIsTested(t *testing.T) {
	e := NewEngine()
	defer e.Close()
	e.Open(sseCollection(t, "\nsettings:\n  timeout: 400\n"), "")

	d := runSync(t, e, "events.yml", false)

	r := d.Results["events.yml"]
	if r == nil || r.Status != 200 || r.Stopped != "timeout of 400ms exceeded" || !r.Passed || len(r.Checks) != 1 {
		t.Fatalf("%+v\n%s\n%s", r, d.Summary, d.Log)
	}
}
