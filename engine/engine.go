// Package engine runs Bruno collections inside brugo. It speaks the same line-delimited JSON
// protocol as runner/sidecar.js, so that the runner can use either.
package engine

import (
	"bufio"
	"encoding/json"
	"io"
	"sync"
)

// Version is what the engine reports about itself.
const Version = "go-1"

// Call is one command.
type Call struct {
	ID  int
	Op  string
	Raw json.RawMessage // the whole message
	s   *server
}

// Bind decodes the command's fields.
func (c *Call) Bind(v any) error { return json.Unmarshal(c.Raw, v) }

// Event sends a message of a command that is still going.
func (c *Call) Event(name string, fields map[string]any) {
	out := map[string]any{"id": c.ID, "event": name}
	for k, v := range fields {
		out[k] = v
	}
	c.s.send(out)
}

// Session is the state that lasts between commands. Lock mu around the fields.
type Session struct {
	mu        sync.Mutex
	Root      string // collection folder
	Env       string // environment name, "" for none
	Workspace string
	GlobalEnv string
	Runtime   map[string]any // runtime variables
	State     map[string]any // other things a part of the engine keeps, by its own key
}

// Handler answers a command: the fields of its final reply, or an error.
type Handler func(*Session, *Call) (map[string]any, error)

type route struct {
	h     Handler
	async bool
}

var routes = map[string]route{}

// register adds a command that is answered before the next one is read.
func register(op string, h Handler) { routes[op] = route{h: h} }

// registerAsync adds a command that runs beside the others (a run, a connection).
func registerAsync(op string, h Handler) { routes[op] = route{h: h, async: true} }

// closers stop what still waits on a person once the input has closed.
var closers []func(*Session)

type server struct {
	mu  sync.Mutex
	out io.Writer
}

func (s *server) send(v map[string]any) {
	b, err := json.Marshal(v)
	if err != nil {
		b, _ = json.Marshal(map[string]any{"id": v["id"], "ok": false, "done": true, "error": err.Error()})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out.Write(append(b, '\n'))
}

// Serve answers commands read from in until it closes.
func Serve(in io.Reader, out io.Writer) error {
	srv := &server{out: out}
	sess := &Session{Runtime: map[string]any{}, State: map[string]any{}}
	srv.send(map[string]any{"id": 0, "event": "ready"})
	r := bufio.NewReader(in)
	for {
		line, err := r.ReadBytes('\n')
		var head struct {
			ID int    `json:"id"`
			Op string `json:"op"`
		}
		if json.Unmarshal(line, &head) == nil {
			c := &Call{ID: head.ID, Op: head.Op, Raw: line, s: srv}
			rt, ok := routes[head.Op]
			switch {
			case !ok:
				srv.send(map[string]any{"id": head.ID, "ok": false, "error": "unsupported: " + head.Op})
			case rt.async:
				go answer(sess, c, rt.h)
			default:
				answer(sess, c, rt.h)
			}
		}
		if err != nil {
			for _, stop := range closers {
				stop(sess)
			}
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

func answer(sess *Session, c *Call, h Handler) {
	out, err := h(sess, c)
	if out == nil {
		out = map[string]any{}
	}
	out["id"], out["ok"] = c.ID, err == nil
	if err != nil {
		out["error"] = err.Error()
	}
	c.s.send(out)
}

func init() {
	register("ping", func(*Session, *Call) (map[string]any, error) {
		return map[string]any{"version": Version, "nodeVersion": "", "nodePath": ""}, nil
	})
}
