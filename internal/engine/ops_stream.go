package engine

// WebSocket connections. One is a long command: its events are streamed and the reply arrives
// when the connection is over.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/coder/websocket"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

const rnMaxEventText = 1 << 20

var rnDial = httpx.DialWebSocket

type rnStream struct {
	send      func(text string)
	close     func()
	connected atomic.Bool
}

type rnWSMessage struct {
	Content string `json:"content"`
	Type    string `json:"type"`
}

// rnWSMessages are the messages of a WebSocket request.
func rnWSMessages(req *model.Request) []rnWSMessage {
	var out []rnWSMessage
	for _, m := range req.Body.WS {
		content, _ := m["content"].(string)
		kind, _ := m["type"].(string)
		out = append(out, rnWSMessage{content, kind})
	}
	return out
}

func rnClip(ev map[string]any, text string) map[string]any {
	if len(text) > rnMaxEventText {
		text = strings.ToValidUTF8(text[:rnMaxEventText], "")
		ev["truncated"] = true
	}
	ev["text"] = text
	return ev
}

func rnHandshake(h http.Header) []map[string]string {
	out := []map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(h)) {
		out = append(out, map[string]string{"key": strings.ToLower(name), "value": strings.Join(h[name], ", ")})
	}
	return out
}

func rnHeaderList(list []model.KV) []map[string]string {
	out := []map[string]string{}
	for _, h := range list {
		out = append(out, map[string]string{"key": h.Name, "value": rnText(h.Value)})
	}
	return out
}

type rnConnectMsg struct {
	Conn    string            `json:"conn"`
	Path    string            `json:"path"`
	Draft   *rnDraft          `json:"draft"`
	Prompts map[string]string `json:"prompts"`
	Send    *int              `json:"send"`
}

func rnWSConnect(s *Session, c *Call) (map[string]any, error) {
	var msg rnConnectMsg
	if err := c.Bind(&msg); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st := rnStateOf(s)
	var closing atomic.Bool
	var live atomic.Pointer[websocket.Conn]
	me := &rnStream{send: func(string) {}}
	emit := func(ev map[string]any) {
		s.mu.Lock()
		current := st.streams[msg.Conn] == me
		s.mu.Unlock()
		if current {
			ev["at"] = time.Now().UnixMilli()
			c.Event("stream", map[string]any{"result": ev})
		}
	}
	me.close = func() {
		if !closing.CompareAndSwap(false, true) {
			return
		}
		conn := live.Load()
		if conn == nil {
			cancel()
			return
		}
		go func() {
			// A server that never answers the close frame must not leave the command hanging.
			stuck := time.AfterFunc(3*time.Second, cancel)
			defer stuck.Stop()
			_ = conn.Close(websocket.StatusNormalClosure, "Client initiated close")
		}()
	}
	s.mu.Lock()
	old := st.streams[msg.Conn]
	st.streams[msg.Conn] = me
	early := c.ID < st.closeBelow[msg.Conn]
	s.mu.Unlock()
	if old != nil {
		old.close()
	}
	defer func() {
		s.mu.Lock()
		if st.streams[msg.Conn] == me {
			delete(st.streams, msg.Conn)
		}
		s.mu.Unlock()
	}()
	if early {
		return nil, nil
	}

	r, err := rnOpen(ctx, s, c)
	if err != nil {
		return nil, err
	}
	r.prompts = msg.Prompts
	n := r.col.byRel[strings.ReplaceAll(msg.Path, `\`, "/")]
	if n == nil || n.folder {
		return nil, fmt.Errorf("not a request: %s", msg.Path)
	}
	item := n.item
	if msg.Draft != nil {
		if item, err = msg.Draft.apply(item); err != nil {
			return nil, err
		}
	}
	if item.Type != "ws-request" {
		return nil, fmt.Errorf("not a WebSocket request: %s", msg.Path)
	}
	m := rnMergeItem(r.col, n, item)
	messages := rnWSMessages(&m.req)

	// Prompt questions, those of the messages included.
	needed := r.promptNames([]*rnMerged{m})
	for _, x := range messages {
		for _, q := range rnPrompt.FindAllStringSubmatch(x.Content, -1) {
			needed = append(needed, q[1])
		}
	}
	for _, name := range needed {
		if _, ok := msg.Prompts[name]; !ok {
			return map[string]any{"prompts": needed}, nil
		}
	}
	r.fill(m)

	log := &rnLog{r: r}
	e := &rnExec{r: r, m: m, log: log, out: &rnResult{}}
	vars := e.scopes()
	m.req.Method, m.req.Body = "GET", model.Body{Mode: "none"}
	if strings.TrimSpace(vars.Interpolate(m.req.URL)) == "" {
		return nil, errors.New("enter a URL first")
	}
	req, err := e.build(vars)
	if err != nil {
		return nil, err
	}

	// Variables are looked up on every use, so a message sent later sees the current ones.
	write := func(text string) {
		conn := live.Load()
		if conn == nil || !me.connected.Load() {
			emit(map[string]any{"type": "error", "text": "not connected yet"})
			return
		}
		now := *e
		if fresh, err := rnOpen(ctx, s, c); err == nil {
			fresh.prompts = msg.Prompts
			now.r = fresh
		}
		text = now.scopes().Interpolate(now.r.answer(text))
		wctx, done := context.WithTimeout(ctx, 30*time.Second)
		defer done()
		if err := conn.Write(wctx, websocket.MessageText, []byte(text)); err != nil {
			emit(map[string]any{"type": "error", "text": err.Error()})
			return
		}
		emit(rnClip(map[string]any{"type": "out", "size": len(text)}, text))
	}
	s.mu.Lock()
	me.send = write
	s.mu.Unlock()

	emit(map[string]any{"type": "connecting", "text": "Connecting to " + req.URL, "headers": rnHeaderList(req.Headers)})
	opts := r.options(vars, m.settings)
	dialCtx := ctx
	if opts.TimeoutMs > 0 {
		var done context.CancelFunc
		dialCtx, done = context.WithTimeout(ctx, time.Duration(opts.TimeoutMs)*time.Millisecond)
		defer done()
	}
	conn, shake, err := rnDial(dialCtx, req, opts)
	if err != nil {
		if !closing.Load() {
			text := err.Error()
			// Windows sockets report their own number (WSAECONNREFUSED) for it.
			var errno syscall.Errno
			if errors.As(err, &errno) && (errno == syscall.ECONNREFUSED || errno == 10061) {
				text += " (ECONNREFUSED)"
			}
			emit(map[string]any{"type": "error", "text": text})
		}
		return nil, nil
	}
	defer conn.CloseNow()
	conn.SetReadLimit(64 << 20)
	live.Store(conn)
	me.connected.Store(true)
	if closing.Load() {
		return nil, nil
	}
	emit(map[string]any{"type": "upgrade", "text": "Handshake complete", "headers": rnHandshake(shake)})
	emit(map[string]any{"type": "open", "text": "Connected to " + req.URL})
	if i := msg.Send; i != nil && *i >= 0 && *i < len(messages) {
		write(messages[*i].Content)
	}
	if ms, ok := rnNumber(m.settings["keepAliveInterval"]); ok && ms > 0 {
		go func() {
			tick := time.NewTicker(time.Duration(ms) * time.Millisecond)
			defer tick.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-tick.C:
					if conn.Ping(ctx) != nil {
						return
					}
				}
			}
		}()
	}
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			code, reason := int(websocket.CloseStatus(err)), ""
			var closed websocket.CloseError
			if errors.As(err, &closed) {
				reason = closed.Reason
			}
			switch {
			case closing.Load():
				code = int(websocket.StatusNormalClosure)
			case code < 0:
				emit(map[string]any{"type": "error", "text": err.Error()})
				code = int(websocket.StatusAbnormalClosure)
			}
			emit(map[string]any{"type": "close", "code": code, "text": reason})
			return nil, nil
		}
		ev := map[string]any{"type": "in", "size": len(data), "binary": typ == websocket.MessageBinary}
		if typ == websocket.MessageBinary {
			head := data[:min(len(data), 4096)]
			ev["truncated"] = len(data) > len(head)
			ev["text"] = strings.TrimSpace(fmt.Sprintf("% x", head))
			emit(ev)
		} else {
			emit(rnClip(ev, string(data)))
		}
	}
}

func init() {
	registerAsync("wsConnect", rnWSConnect)
	// Handled before the next command is read, so messages keep the order they were sent in.
	register("streamSend", func(s *Session, c *Call) (map[string]any, error) {
		var m struct{ Conn, Text string }
		if err := c.Bind(&m); err != nil {
			return nil, err
		}
		st := rnStateOf(s)
		s.mu.Lock()
		stream := st.streams[m.Conn]
		var send func(string)
		if stream != nil {
			send = stream.send
		}
		s.mu.Unlock()
		if send == nil {
			return nil, errors.New("not connected")
		}
		send(m.Text)
		return nil, nil
	})
	register("streamEnd", func(*Session, *Call) (map[string]any, error) { return nil, nil }) // gRPC only
	register("streamClose", func(s *Session, c *Call) (map[string]any, error) {
		var m struct{ Conn string }
		if err := c.Bind(&m); err != nil {
			return nil, err
		}
		st := rnStateOf(s)
		s.mu.Lock()
		stream := st.streams[m.Conn]
		if stream == nil {
			st.closeBelow[m.Conn] = c.ID
		}
		s.mu.Unlock()
		if stream != nil {
			stream.close()
		}
		return nil, nil
	})
}
