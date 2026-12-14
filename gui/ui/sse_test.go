package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A response that is a stream of events shows them as they come, not once it is over.
func TestServerSentEventsShowLive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for i := range 2 {
			fmt.Fprintf(w, "event: tick\ndata: {\"n\": %d}\n\n", i)
			w.(http.Flusher).Flush()
		}
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	h, p := newLiveRequest(t)
	u := h.u
	p.draft.url.SetText(srv.URL)
	h.frame()

	u.Run(p.key, false)
	h.wait(t, "two events", func() bool { l := u.sse[p.key]; return l != nil && len(l.log) == 2 })
	if u.run == nil {
		t.Fatal("the events came only once the run was over")
	}
	if got := logText(u.sse[p.key]); got != "in tick  {\"n\":0}\nin tick  {\"n\":1}\n" {
		t.Errorf("events:\n%s", got)
	}
	h.frame()
	h.shot(t, "sse-live")

	// Stopping keeps what came.
	u.run.Cancel()
	u.WaitRun()
	h.frame()
	r := u.results[p.key]
	if r == nil || r.Status != 200 || r.Stopped != "cancelled" || !strings.Contains(r.Raw, `{"n": 1}`) {
		t.Fatalf("%+v", r)
	}
	if !u.eventsShown(p.key) {
		t.Error("the events are gone once the stream is over")
	}
	h.shot(t, "sse-stopped")
	u.sseBody.Click()
	h.frame()
	if u.eventsShown(p.key) {
		t.Error("the body can't be seen")
	}

	// The next send starts over.
	u.Run(p.key, false)
	h.wait(t, "the new stream", func() bool { l := u.sse[p.key]; return l != nil && len(l.log) >= 1 && u.run != nil })
	if n := len(u.sse[p.key].log); n > 2 {
		t.Errorf("%d events: the last run's are still there", n)
	}
	if !u.eventsShown(p.key) {
		t.Error("a new stream shows its body, not its events")
	}
	u.run.Cancel()
	u.WaitRun()
}
