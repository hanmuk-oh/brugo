package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

var debug = os.Getenv("BRUGO_DEBUG") != ""

func debugf(format string, args ...any) {
	if debug {
		fmt.Fprintf(os.Stderr, "brugo: "+format+"\n", args...)
	}
}

type reply struct {
	ID        int             `json:"id"`
	Ok        *bool           `json:"ok"`
	Event     string          `json:"event"`
	Result    json.RawMessage `json:"result"`
	Done      bool            `json:"done"`
	Cancelled bool            `json:"cancelled"`
	Log       string          `json:"log"`
	Error     string          `json:"error"`
	Vars      map[string]any  `json:"vars"`
	Prompts   []string        `json:"prompts"`
	Version   string          `json:"version"`
	raw       []byte
}

type pending struct {
	onEvent func(reply)
	onDone  func(reply)
}

// link is the connection to the engine, which speaks line-delimited JSON.
type link struct {
	stdin io.WriteCloser

	mu      sync.Mutex
	next    int
	calls   map[int]*pending
	dead    bool
	deadErr error

	ready   chan struct{}
	version string

	onConsole func(line []byte) // guarded by mu
}

func (s *link) read(stdout io.Reader) {
	// A line per message, each in memory of its own: one with a large response in it must not
	// leave a buffer of that size behind for as long as the sidecar runs.
	in := bufio.NewReaderSize(stdout, 64<<10)
	var err error
	for err == nil {
		var line []byte
		line, err = in.ReadBytes('\n')
		var r reply
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		if r.Event == "" {
			r.raw = line
		}
		if r.ID == 0 && r.Event == "console" {
			s.mu.Lock()
			f := s.onConsole
			s.mu.Unlock()
			if f != nil {
				f(line)
			}
			continue
		}
		if r.ID == 0 && r.Event == "ready" {
			close(s.ready)
			continue
		}
		s.mu.Lock()
		p := s.calls[r.ID]
		if p != nil && r.Event == "" && r.Ok != nil {
			delete(s.calls, r.ID)
		}
		s.mu.Unlock()
		switch {
		case p == nil:
		case r.Event != "":
			if p.onEvent != nil {
				p.onEvent(r)
			}
		case r.Ok != nil && p.onDone != nil:
			p.onDone(r)
		}
	}
	if err == io.EOF {
		err = errors.New("the engine closed its output")
	}
	debugf("engine stopped: %v", err)
	s.mu.Lock()
	s.dead, s.deadErr = true, err
	calls := s.calls
	s.calls = map[int]*pending{}
	s.mu.Unlock()
	select {
	case <-s.ready:
	default:
		close(s.ready)
	}
	f := false
	for id, p := range calls {
		if p.onDone != nil {
			p.onDone(reply{ID: id, Ok: &f, Done: true, Error: "engine stopped: " + err.Error()})
		}
	}
}

func (s *link) isDead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dead
}

// call sends a command; onEvent gets streamed events, onDone the final reply (always called once).
func (s *link) call(msg map[string]any, onEvent, onDone func(reply)) int {
	s.mu.Lock()
	if s.dead {
		s.mu.Unlock()
		f := false
		if onDone != nil {
			onDone(reply{Ok: &f, Done: true, Error: "engine stopped"})
		}
		return 0
	}
	s.next++
	id := s.next
	s.calls[id] = &pending{onEvent: onEvent, onDone: onDone}
	msg["id"] = id
	b, _ := json.Marshal(msg)
	_, err := s.stdin.Write(append(b, '\n'))
	if err != nil {
		delete(s.calls, id)
	}
	s.mu.Unlock()
	if err != nil && onDone != nil {
		f := false
		onDone(reply{ID: id, Ok: &f, Done: true, Error: err.Error()})
	}
	return id
}

func (s *link) close() {
	_ = s.stdin.Close()
}
