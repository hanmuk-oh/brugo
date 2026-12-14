package engine

// A load run: some requests are sent once as a run sends them, scripts and all, and then
// resent as they went out, by several senders at once, for a while. Nothing is kept of a
// response but its time, size and status.

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

const (
	rnLoadMaxSenders = 200
	rnLoadMaxSeconds = 30 * 60
	rnLoadTimeoutMs  = 30000 // of a request whose settings name none
)

type rnLoadMsg struct {
	Paths       []string          `json:"paths"` // sent once, in order, before the load
	Load        []string          `json:"load"`  // of those, the ones that are resent
	Concurrency int               `json:"concurrency"`
	Seconds     float64           `json:"seconds"`
	Preview     bool              `json:"preview"` // only say where the requests would go
	Prompts     map[string]string `json:"prompts"`
}

// rnTimes counts durations in steps of 3%, from a microsecond up: enough to tell percentiles
// without keeping a duration per request.
type rnTimes struct {
	n     [rnTimeSteps]int
	count int
	sum   time.Duration
	max   time.Duration
}

const rnTimeSteps = 700

var rnTimeLog = math.Log(1.03)

func (t *rnTimes) add(d time.Duration) {
	i := 0
	if us := float64(d) / float64(time.Microsecond); us > 1 {
		i = min(int(math.Log(us)/rnTimeLog)+1, rnTimeSteps-1)
	}
	t.n[i]++
	t.count++
	t.sum += d
	t.max = max(t.max, d)
}

// at is the duration that the share p of the requests stayed under, in milliseconds.
func (t *rnTimes) at(p float64) float64 {
	if t.count == 0 {
		return 0
	}
	want, seen := int(math.Ceil(p*float64(t.count))), 0
	for i, n := range t.n {
		if seen += n; seen >= want {
			return min(math.Exp(float64(i)*rnTimeLog)/1000, float64(t.max)/float64(time.Millisecond))
		}
	}
	return float64(t.max) / float64(time.Millisecond)
}

type rnLoadStats struct {
	mu            sync.Mutex
	all, second   rnTimes
	failed, bytes int
	secondFailed  int
	status        map[int]int
	errors        map[string]int
	series        []map[string]any
	opened        time.Time // when the second being counted began
}

func (s *rnLoadStats) note(res *model.HTTPResponse, err error, took time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all.add(took)
	s.second.add(took)
	bad := err != nil
	if err != nil {
		if text := err.Error(); len(s.errors) < 20 || s.errors[text] > 0 {
			s.errors[text]++
		} else {
			s.errors["other errors"]++
		}
	} else {
		s.status[res.Status]++
		s.bytes += len(res.Body)
		bad = res.Status >= 400
	}
	if bad {
		s.failed++
		s.secondFailed++
	}
}

// tick closes the second that has passed.
func (s *rnLoadStats) tick(second int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.second.count > 0 || second > 0 {
		s.series = append(s.series, map[string]any{"t": second, "requests": s.second.count, "failed": s.secondFailed,
			"p50": s.second.at(0.5), "p95": s.second.at(0.95)})
	}
	s.second, s.secondFailed, s.opened = rnTimes{}, 0, time.Now()
}

// finish closes the last second. What trickled in after a point just closed belongs to that
// point: a sliver of a second on its own would read as the server slowing down.
func (s *rnLoadStats) finish() {
	s.mu.Lock()
	if n := len(s.series); n > 0 && time.Since(s.opened) < 500*time.Millisecond {
		last := s.series[n-1]
		last["requests"] = last["requests"].(int) + s.second.count
		last["failed"] = last["failed"].(int) + s.secondFailed
		s.second, s.secondFailed = rnTimes{}, 0
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.tick(len(s.series))
}

func (s *rnLoadStats) summary(elapsed time.Duration) map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	out := map[string]any{"elapsedMs": ms(elapsed), "requests": s.all.count, "failed": s.failed, "bytes": s.bytes,
		"p50": s.all.at(0.5), "p95": s.all.at(0.95), "p99": s.all.at(0.99), "max": ms(s.all.max), "mean": 0.0, "rps": 0.0}
	if s.all.count > 0 {
		out["mean"] = ms(s.all.sum) / float64(s.all.count)
	}
	if elapsed > 0 {
		out["rps"] = float64(s.all.count) / elapsed.Seconds()
	}
	return out
}

type rnLoadShot struct {
	rel  string
	req  *model.HTTPRequest
	opts httpx.Options
}

func rnDoLoad(s *Session, c *Call) (map[string]any, error) {
	var m rnLoadMsg
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	st := rnStateOf(s)
	st.runMu.Lock()
	defer st.runMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	st.cancels[c.ID] = cancel
	if c.ID < st.cancelBelow {
		cancel()
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(st.cancels, c.ID)
		s.mu.Unlock()
	}()

	r, err := rnOpen(ctx, s, c)
	if err != nil {
		return nil, err
	}
	r.prompts, r.quiet = m.Prompts, true
	nodes, err := r.col.nodes(rnRunMsg{Plan: &rnPlan{Paths: m.Paths}})
	if err != nil {
		return nil, err
	}
	items := make([]*rnMerged, len(nodes))
	for i, n := range nodes {
		items[i] = rnMergeItem(r.col, n, n.item)
	}
	if needed := r.promptNames(items); slices.ContainsFunc(needed, func(n string) bool { _, ok := m.Prompts[n]; return !ok }) {
		return map[string]any{"prompts": needed}, nil
	}
	loaded := func(it *rnMerged) bool { return slices.Contains(m.Load, it.node.rel) }
	if !slices.ContainsFunc(items, loaded) {
		return nil, fmt.Errorf("no request to load")
	}
	top := &rnLog{r: r}

	if m.Preview {
		targets := []map[string]any{}
		for _, it := range items {
			if !loaded(it) {
				continue
			}
			r.fill(it)
			e := &rnExec{r: r, m: it, log: top, out: &rnResult{}}
			method, address := it.req.Method, it.req.URL
			if req, err := e.build(e.scopes()); err == nil {
				method, address = req.Method, req.URL
			}
			targets = append(targets, map[string]any{"rel": it.node.rel, "method": method, "url": address})
		}
		return map[string]any{"targets": targets}, nil
	}

	// Once, as a run would: a login leaves its token, and every request is built.
	senders := min(max(m.Concurrency, 1), rnLoadMaxSenders)
	conns := httpx.NewConns()
	defer conns.Close()
	var shots []rnLoadShot
	for _, it := range items {
		res := r.runItem(it, top, 0)
		if ctx.Err() != nil {
			return map[string]any{"cancelled": true}, nil
		}
		if res.res == nil {
			return nil, fmt.Errorf("%s could not be sent before the load: %s", it.name, res.err)
		}
		if !loaded(it) {
			continue
		}
		e := &rnExec{r: r, m: it, log: top, out: &rnResult{}}
		opts := r.options(e.scopes(), it.settings)
		if res.req.TimeoutMs > 0 {
			opts.TimeoutMs = res.req.TimeoutMs
		}
		if opts.TimeoutMs <= 0 {
			opts.TimeoutMs = rnLoadTimeoutMs
		}
		req := rnCloneRequest(res.req)
		// The cookies as they are now go on the request: the jar is not written a thousand times.
		if cookie := opts.Jar.Header(req.URL); cookie != "" && !slices.ContainsFunc(req.Headers, func(h model.KV) bool { return h.Enabled && strings.EqualFold(h.Name, "cookie") }) {
			req.Headers = append(req.Headers, model.KV{Name: "Cookie", Value: cookie, Enabled: true})
		}
		opts.Jar, opts.Conns, opts.OnEvent = nil, conns, nil
		shots = append(shots, rnLoadShot{it.node.rel, req, opts})
	}

	defer rnCollectLess()()
	seconds := min(max(m.Seconds, 1), rnLoadMaxSeconds)
	stats := &rnLoadStats{status: map[int]int{}, errors: map[string]int{}}
	loadCtx, stop := context.WithTimeout(ctx, time.Duration(seconds*float64(time.Second)))
	defer stop()
	start := time.Now()
	stats.opened = start
	var wg sync.WaitGroup
	for range senders {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for loadCtx.Err() == nil {
				for _, shot := range shots {
					at := time.Now()
					res, err := rnSend(loadCtx, shot.req, shot.opts)
					if loadCtx.Err() != nil {
						return // cut off by the end, not by the server
					}
					stats.note(res, err, time.Since(at))
				}
			}
		}()
	}
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for second := 0; ; second++ {
		select {
		case <-tick.C:
			stats.tick(second)
			c.Event("load", map[string]any{"result": stats.summary(time.Since(start))})
			continue
		case <-finished:
		}
		break
	}
	elapsed := min(time.Since(start), time.Duration(seconds*float64(time.Second)))
	if ctx.Err() != nil {
		elapsed = time.Since(start)
	}
	stats.finish()

	status := map[string]int{}
	for code, n := range stats.status {
		status[fmt.Sprint(code)] = n
	}
	type failure struct {
		Text  string `json:"text"`
		Count int    `json:"count"`
	}
	failures := []failure{}
	for text, n := range stats.errors {
		failures = append(failures, failure{text, n})
	}
	sort.Slice(failures, func(i, j int) bool {
		return failures[i].Count > failures[j].Count || failures[i].Count == failures[j].Count && failures[i].Text < failures[j].Text
	})
	return map[string]any{"stats": stats.summary(elapsed), "series": stats.series, "status": status, "errors": failures,
		"cancelled": ctx.Err() != nil, "senders": senders}, nil
}

func init() { registerAsync("load", rnDoLoad) }
