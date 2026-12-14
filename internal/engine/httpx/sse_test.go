package httpx

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// events serves n events and then, unless told to end, keeps the response open.
func events(t *testing.T, n int, end bool) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
		for i := range n {
			fmt.Fprintf(w, ": a comment\nevent: tick\nid: %d\ndata: line %d\ndata: more\n\n", i, i)
			w.(http.Flusher).Flush()
		}
		if !end {
			<-r.Context().Done()
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEventsArriveWhileTheResponseIsOpen(t *testing.T) {
	srv := events(t, 2, false)
	got := make(chan SSEEvent, 8)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan *model.HTTPResponse, 1)
	go func() {
		res, err := Send(ctx, &model.HTTPRequest{Method: "GET", URL: srv.URL}, Options{OnEvent: func(e SSEEvent) { got <- e }})
		if err != nil {
			t.Error(err)
		}
		done <- res
	}()
	for i := range 2 {
		select {
		case e := <-got:
			if want := (SSEEvent{Event: "tick", ID: fmt.Sprint(i), Data: fmt.Sprintf("line %d\nmore", i)}); e != want {
				t.Errorf("event %d: %+v", i, e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("no event while the response was still open")
		}
	}

	// Stopped by hand, what came so far is the response.
	cancel()
	res := <-done
	if res == nil || res.Status != 200 || res.Stopped != "cancelled" {
		t.Fatalf("%+v", res)
	}
	if want := ": a comment\nevent: tick\nid: 0\ndata: line 0\ndata: more\n\n: a comment\nevent: tick\nid: 1\ndata: line 1\ndata: more\n\n"; string(res.Body) != want {
		t.Errorf("body %q", res.Body)
	}
}

func TestAStreamCutByTheTimeoutIsAResponse(t *testing.T) {
	srv := events(t, 1, false)
	res, err := Send(context.Background(), &model.HTTPRequest{Method: "GET", URL: srv.URL, TimeoutMs: 300}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stopped != "timeout of 300ms exceeded" || len(res.Body) == 0 {
		t.Errorf("stopped %q, body %q", res.Stopped, res.Body)
	}
}

func TestAStreamThatEnds(t *testing.T) {
	srv := events(t, 3, true)
	var got []string
	res, err := Send(context.Background(), &model.HTTPRequest{Method: "GET", URL: srv.URL}, Options{OnEvent: func(e SSEEvent) { got = append(got, e.ID) }})
	if err != nil {
		t.Fatal(err)
	}
	if res.Stopped != "" || !slices.Equal(got, []string{"0", "1", "2"}) {
		t.Errorf("stopped %q, events %v", res.Stopped, got)
	}
}

func TestEventFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data:no space\r\n\r\ndata:  two\nretry: 5\n\nevent: empty\n\ndata\n\ndata: last, with no blank line")
	}))
	defer srv.Close()
	var got []SSEEvent
	if _, err := Send(context.Background(), &model.HTTPRequest{Method: "GET", URL: srv.URL}, Options{OnEvent: func(e SSEEvent) { got = append(got, e) }}); err != nil {
		t.Fatal(err)
	}
	// As a browser reads them: an event without data is not one, nor is an unfinished last one.
	if want := []SSEEvent{{Data: "no space"}, {Data: " two"}, {Data: ""}}; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
}

// Anything else that never ends is still an error, with nothing kept.
func TestOnlyEventStreamsAreKept(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "partial")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	if res, err := Send(context.Background(), &model.HTTPRequest{Method: "GET", URL: srv.URL, TimeoutMs: 200}, Options{}); err == nil {
		t.Errorf("%+v", res)
	}
}
