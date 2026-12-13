package runner

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// What happened since brugo started: console output and the requests that were sent.

//go:embed sidecar_extra.js
var sidecarExtraJS []byte

// The sidecar is one script, written out from sidecarJS.
func init() { sidecarJS = append(slices.Clip(sidecarJS), sidecarExtraJS...) }

const (
	maxLogs     = 2000
	maxNetwork  = 300
	maxKeptBody = 32 << 10 // request and response body bytes kept per network entry
)

// LogEntry is one console call of a script, or a line of the engine's own output.
type LogEntry struct {
	At    time.Time
	Level string // log, info, warn, error, debug, engine
	Text  string
}

// NetworkEntry is one request that was sent.
type NetworkEntry struct {
	ID                  int
	At                  time.Time
	Rel, Method, URL    string
	Status              int
	StatusText, Error   string
	DurationMs          float64
	Size                int
	ReqHeaders, Headers []Header
	ReqBody, Body       string
}

type session struct {
	mu      sync.Mutex
	logs    []LogEntry
	logsRev int
	net     []NetworkEntry
	netRev  int
}

func (s *session) add(entries ...LogEntry) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, entries...)
	if n := len(s.logs) - maxLogs; n > 0 {
		s.logs = s.logs[n:]
	}
	s.logsRev++
}

// console takes one "console" event of the sidecar.
func (s *session) console(line []byte) {
	var m struct {
		Level, Text string
		At          int64
	}
	if json.Unmarshal(line, &m) == nil {
		s.add(LogEntry{At: time.UnixMilli(m.At), Level: m.Level, Text: StripANSI(m.Text)})
	}
}

// text records the output of a `bru run`, which only arrives when it is over.
func (s *session) text(log string) {
	now := time.Now()
	var out []LogEntry
	for _, l := range strings.Split(strings.TrimRight(log, "\n"), "\n") {
		if l != "" {
			out = append(out, LogEntry{At: now, Level: "engine", Text: l})
		}
	}
	s.add(out...)
}

func kept(body string) string {
	if len(body) <= maxKeptBody {
		return body
	}
	cut := strings.ToValidUTF8(body[:maxKeptBody], "")
	return fmt.Sprintf("%s\n… %d more bytes not kept", cut, len(body)-len(cut))
}

// recording notes every sent request before handing its result on.
func (s *session) recording(next func(string, *Result)) func(string, *Result) {
	return func(rel string, r *Result) {
		if !r.Skipped {
			e := NetworkEntry{
				At: r.Started, Rel: rel, Method: r.Method, URL: r.URL, Status: r.Status, StatusText: r.StatusText,
				Error: r.Error, DurationMs: r.DurationMs, Size: r.Size, ReqHeaders: r.ReqHeaders, Headers: r.Headers,
				ReqBody: kept(r.ReqBody), Body: kept(r.Body),
			}
			if e.At.IsZero() {
				e.At = time.Now()
			}
			s.mu.Lock()
			s.netRev++
			e.ID = s.netRev
			s.net = append(s.net, e)
			if n := len(s.net) - maxNetwork; n > 0 {
				s.net = slices.Delete(s.net, 0, n)
			}
			s.mu.Unlock()
		}
		next(rel, r)
	}
}

// Console returns the console output, oldest first, and a number that changes when it does.
func (e *Engine) Console() ([]LogEntry, int) {
	s := &e.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.logs), s.logsRev
}

// ConsoleRev is the number Console returns, without copying.
func (e *Engine) ConsoleRev() int {
	e.session.mu.Lock()
	defer e.session.mu.Unlock()
	return e.session.logsRev
}

func (e *Engine) ClearConsole() {
	s := &e.session
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = nil
	s.logsRev++
}

// Network returns the requests sent so far, oldest first.
func (e *Engine) Network() []NetworkEntry {
	s := &e.session
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.net)
}

func (e *Engine) ClearNetwork() {
	s := &e.session
	s.mu.Lock()
	defer s.mu.Unlock()
	s.net = nil
}

func (s *sidecar) listen(f func([]byte)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onConsole = f
}
