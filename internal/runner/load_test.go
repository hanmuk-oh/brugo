package runner

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// loadServer wants the token that /login gives, and counts what it is asked.
type loadServer struct {
	*httptest.Server
	logins, me, bad atomic.Int32
	mu              sync.Mutex
	now, most       int // requests in flight
}

func newLoadServer(t *testing.T) *loadServer {
	s := &loadServer{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, _ *http.Request) {
		s.logins.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"s3cret"}`))
	})
	mux.HandleFunc("GET /me", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.now++
		s.most = max(s.most, s.now)
		s.mu.Unlock()
		defer func() { s.mu.Lock(); s.now--; s.mu.Unlock() }()
		time.Sleep(5 * time.Millisecond)
		if r.Header.Get("Authorization") != "Bearer s3cret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		s.me.Add(1)
		_, _ = w.Write([]byte(`{"name":"kevin"}`))
	})
	mux.HandleFunc("GET /bad", func(w http.ResponseWriter, _ *http.Request) {
		s.bad.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func loadEngine(t *testing.T, s *loadServer) *Engine {
	root := writeCollection(t, s.URL)
	bad := "info:\n  name: Bad\n  type: http\n  seq: 3\n\nhttp:\n  method: GET\n  url: \"{{baseUrl}}/bad\"\n"
	if err := os.WriteFile(filepath.Join(root, "bad.yml"), []byte(bad), 0o644); err != nil {
		t.Fatal(err)
	}
	e := NewEngine()
	t.Cleanup(e.Close)
	e.Open(root, "local")
	return e
}

func loadSync(t *testing.T, e *Engine, p LoadPlan, onTick func(LoadStats)) LoadDone {
	t.Helper()
	if onTick == nil {
		onTick = func(LoadStats) {}
	}
	ch := make(chan LoadDone, 1)
	e.RunLoad(p, onTick, func(d LoadDone) { ch <- d })
	select {
	case d := <-ch:
		return d
	case <-time.After(60 * time.Second):
		t.Fatal("the load run did not end")
		return LoadDone{}
	}
}

// The requests are sent once as a run would, scripts and all, and after that only resent:
// the login happens once, and its token is on every request that follows.
func TestLoadRun(t *testing.T) {
	s := newLoadServer(t)
	e := loadEngine(t, s)
	var ticks []LoadStats
	var mu sync.Mutex

	d := loadSync(t, e, LoadPlan{Paths: []string{"login.yml", "me.yml"}, Load: []string{"me.yml"}, Concurrency: 4, Duration: 2 * time.Second},
		func(st LoadStats) { mu.Lock(); ticks = append(ticks, st); mu.Unlock() })

	if d.Error != "" {
		t.Fatal(d.Error)
	}
	st := d.Stats
	if s.logins.Load() != 1 {
		t.Errorf("%d logins, want the one before the load", s.logins.Load())
	}
	// The one send before the load is not counted.
	if sent := int(s.me.Load()) - 1; st.Requests < 100 || st.Requests > sent || st.Requests < sent-4 {
		t.Errorf("%d requests counted, the server answered %d", st.Requests, sent)
	}
	if st.Failed != 0 || d.Status[200] != st.Requests {
		t.Errorf("failed %d, by status %v", st.Failed, d.Status)
	}
	if s.most != 4 {
		t.Errorf("%d requests at once, want 4", s.most)
	}
	if st.P50 < 5 || st.P50 > 200 || st.P95 < st.P50 || st.P99 < st.P95 || st.Max < st.P99 || st.Mean < 5 {
		t.Errorf("times: %+v", st)
	}
	if st.Elapsed < 1900*time.Millisecond || st.Elapsed > 4*time.Second {
		t.Errorf("ran for %s", st.Elapsed)
	}
	if st.RPS < 100 {
		t.Errorf("%.0f requests a second", st.RPS)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ticks) < 1 || ticks[0].Requests == 0 || ticks[0].Requests >= st.Requests {
		t.Errorf("progress: %+v", ticks)
	}
	total := 0
	for _, p := range d.Series {
		total += p.Requests
	}
	// A point a second: what trickles in after the last one belongs to it, not to a sliver
	// of a third that would look like the server slowing down.
	if len(d.Series) != 2 || total != st.Requests {
		t.Errorf("series of %d points, %d requests in all", len(d.Series), total)
	}
}

func TestLoadCountsFailures(t *testing.T) {
	s := newLoadServer(t)
	e := loadEngine(t, s)

	d := loadSync(t, e, LoadPlan{Paths: []string{"bad.yml"}, Load: []string{"bad.yml"}, Concurrency: 2, Duration: time.Second}, nil)

	if d.Error != "" || d.Stats.Requests == 0 || d.Stats.Failed != d.Stats.Requests || d.Status[500] != d.Stats.Requests {
		t.Errorf("%+v", d)
	}
}

// Before anything is sent, the addresses can be shown to be agreed to.
func TestLoadTargets(t *testing.T) {
	s := newLoadServer(t)
	e := loadEngine(t, s)

	targets, _, err := e.LoadTargets(LoadPlan{Paths: []string{"login.yml", "me.yml"}, Load: []string{"me.yml"}})

	if err != nil || len(targets) != 1 || targets[0] != (LoadTarget{Rel: "me.yml", Method: "GET", URL: s.URL + "/me"}) {
		t.Errorf("%+v %v", targets, err)
	}
	if n := s.logins.Load() + s.me.Load(); n != 0 {
		t.Errorf("%d requests sent just to say where they would go", n)
	}
}

func TestLoadStopsWhenCancelled(t *testing.T) {
	s := newLoadServer(t)
	e := loadEngine(t, s)
	ch := make(chan LoadDone, 1)
	var once sync.Once
	var run Canceler
	started := make(chan struct{})
	run = e.RunLoad(LoadPlan{Paths: []string{"bad.yml"}, Load: []string{"bad.yml"}, Concurrency: 2, Duration: time.Minute},
		func(LoadStats) { once.Do(func() { close(started) }) }, func(d LoadDone) { ch <- d })
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("no progress")
	}

	run.Cancel()

	select {
	case d := <-ch:
		if !d.Cancelled || d.Stats.Requests == 0 || d.Stats.Elapsed > 10*time.Second {
			t.Errorf("%+v", d)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("it went on")
	}
}

// What the request before the load could not get, the load would only repeat.
func TestLoadNeedsItsSetupToAnswer(t *testing.T) {
	s := newLoadServer(t)
	e := loadEngine(t, s)
	s.Close()

	d := loadSync(t, e, LoadPlan{Paths: []string{"me.yml"}, Load: []string{"me.yml"}, Concurrency: 2, Duration: time.Second}, nil)

	if d.Error == "" || d.Stats.Requests != 0 {
		t.Errorf("%+v", d)
	}
}

func TestLoadLimits(t *testing.T) {
	for _, c := range []struct {
		in, want LoadPlan
	}{
		{LoadPlan{}, LoadPlan{Concurrency: 1, Duration: time.Second}},
		{LoadPlan{Concurrency: 5000, Duration: 5 * time.Hour}, LoadPlan{Concurrency: MaxLoadConcurrency, Duration: MaxLoadDuration}},
		{LoadPlan{Concurrency: 10, Duration: 90 * time.Second}, LoadPlan{Concurrency: 10, Duration: 90 * time.Second}},
	} {
		if got := c.in.Limited(); got.Concurrency != c.want.Concurrency || got.Duration != c.want.Duration {
			t.Errorf("%+v: %+v", c.in, got)
		}
	}
}
