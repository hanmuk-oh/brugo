package runner

import (
	_ "embed"
	"encoding/json"
	"errors"
	"slices"
)

// WebSocket and gRPC requests. bru run can't send them, so there is no fallback: they need the
// resident engine.

//go:embed sidecar_stream.js
var sidecarStreamJS []byte

// Files are initialised in name order, so this lands after sidecar_extra.js.
func init() { sidecarJS = append(slices.Clip(sidecarJS), sidecarStreamJS...) }

var errNoStreams = errors.New("WebSocket and gRPC need the resident engine (bru internals not available)")

// StreamRequest names a connection to open.
type StreamRequest struct {
	Conn    string         // the caller's name for it, used to send on it and close it
	Path    string         // collection-relative request file
	Draft   map[string]any // unsaved editor state to use instead of the file, or nil
	Prompts map[string]string
	Send    int // index of the message to send first; -1 = none (WebSocket)
}

// StreamEvent is something that happened on a connection. Type is one of connecting, open,
// upgrade, out, in, metadata, status, info, error, close.
type StreamEvent struct {
	Type      string
	At        int64 // Unix milliseconds
	Text      string
	Name      string // gRPC: status name, or the call type on "open"
	Code      int    // close code or gRPC status
	Size      int    // bytes of a message
	Binary    bool   // Text is a hex dump
	Truncated bool
	Headers   []Header // request headers, response headers, metadata or trailers
}

// StreamDone ends a connection. With Prompts nothing was sent: answers are needed first.
type StreamDone struct {
	Error   string
	Prompts []string
}

// GrpcMethod is one method a server or proto file offers.
type GrpcMethod struct {
	Path   string // "/package.Service/Method"
	Type   string // unary, client-streaming, server-streaming, bidi-streaming
	Sample string // an example request message
}

// GrpcInfo is what a gRPC request can call.
type GrpcInfo struct {
	Methods    []GrpcMethod
	ProtoFiles []string // the collection's, from its Protobuf settings
	Error      string   // why Methods is empty
	Prompts    []string
}

func (r StreamRequest) args() map[string]any {
	args := map[string]any{"conn": r.Conn, "path": r.Path}
	if r.Draft != nil {
		args["draft"] = r.Draft
	}
	if r.Prompts != nil {
		args["prompts"] = r.Prompts
	}
	if r.Send >= 0 {
		args["send"] = r.Send
	}
	return args
}

func (e *Engine) resident() *sidecar {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.sc == nil || e.sc.isDead() {
		return nil
	}
	return e.sc
}

// Connect opens a WebSocket connection (op "wsConnect") or starts a gRPC call ("grpcStart").
// onEvent and done are called from background goroutines, done exactly once at the end.
func (e *Engine) Connect(op string, r StreamRequest, onEvent func(StreamEvent), done func(StreamDone)) {
	go func() {
		e.wait()
		sc := e.resident()
		if sc == nil {
			done(StreamDone{Error: errNoStreams.Error()})
			return
		}
		msg := r.args()
		msg["op"] = op
		sc.call(msg,
			func(rep reply) {
				var ev StreamEvent
				if json.Unmarshal(rep.Result, &ev) == nil {
					onEvent(ev)
				}
			},
			func(rep reply) {
				d := StreamDone{Prompts: rep.Prompts}
				if rep.Ok != nil && !*rep.Ok {
					d.Error = rep.Error
				}
				done(d)
			})
	}()
}

// tell sends a command about an open connection; problems come back as events of that stream.
func (e *Engine) tell(msg map[string]any) {
	if sc := e.resident(); sc != nil {
		sc.call(msg, nil, nil)
	}
}

// StreamSend sends a message; typ is json, xml or text.
func (e *Engine) StreamSend(conn, text, typ string) {
	e.tell(map[string]any{"op": "streamSend", "conn": conn, "text": text, "type": typ})
}

// StreamHalfClose says no more client messages will follow (gRPC).
func (e *Engine) StreamHalfClose(conn string) {
	e.tell(map[string]any{"op": "streamEnd", "conn": conn})
}

// StreamClose disconnects or cancels.
func (e *Engine) StreamClose(conn string) {
	e.tell(map[string]any{"op": "streamClose", "conn": conn})
}

// GrpcMethods asks the server (reflection) or the request's proto file what can be called. It
// blocks; a failure to load is reported in GrpcInfo.Error.
func (e *Engine) GrpcMethods(r StreamRequest) (GrpcInfo, error) {
	var info GrpcInfo
	r.Send = -1
	out, err := e.Call("grpcMethods", r.args())
	if err != nil {
		return info, err
	}
	b, err := json.Marshal(out)
	if err == nil {
		// "error" of a successful reply says why the list is empty.
		err = json.Unmarshal(b, &info)
	}
	return info, err
}
