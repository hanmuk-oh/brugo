package runner

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/internal/runner/wstest"
)

func writeFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// conversation collects the events of one connection.
type conversation struct {
	events chan StreamEvent
	end    chan StreamDone
	seen   []StreamEvent
}

func connect(e *Engine, op string, r StreamRequest) *conversation {
	c := &conversation{events: make(chan StreamEvent, 256), end: make(chan StreamDone, 1)}
	e.Connect(op, r, func(ev StreamEvent) { c.events <- ev }, func(d StreamDone) { c.end <- d })
	return c
}

// until waits for an event of typ whose text contains part.
func (c *conversation) until(t *testing.T, typ, part string) StreamEvent {
	t.Helper()
	timeout := time.After(20 * time.Second)
	for {
		select {
		case ev := <-c.events:
			c.seen = append(c.seen, ev)
			if ev.Type == typ && strings.Contains(ev.Text, part) {
				return ev
			}
		case <-timeout:
			t.Fatalf("no %q event containing %q; got %+v", typ, part, c.seen)
		}
	}
}

func (c *conversation) done(t *testing.T) StreamDone {
	t.Helper()
	select {
	case d := <-c.end:
		for len(c.events) > 0 {
			c.seen = append(c.seen, <-c.events)
		}
		return d
	case <-time.After(20 * time.Second):
		t.Fatalf("connection did not end; got %+v", c.seen)
		return StreamDone{}
	}
}

func (c *conversation) find(typ string) *StreamEvent {
	for i := range c.seen {
		if c.seen[i].Type == typ {
			return &c.seen[i]
		}
	}
	return nil
}

func header(list []Header, name string) string {
	for _, h := range list {
		if strings.EqualFold(h.Key, name) {
			return h.Value
		}
	}
	return ""
}

func streamCollection(t *testing.T, ws, format string) (*Engine, string) {
	t.Helper()
	const grpc = "127.0.0.1:1" // gRPC requests are only read
	var files map[string]string
	if format == "yml" {
		files = map[string]string{
			"opencollection.yml": "opencollection: 1.0.0\n\ninfo:\n  name: S\n\nrequest:\n  headers:\n    - name: x-custom\n      value: \"{{who}}\"\n  auth:\n    type: bearer\n    token: \"{{token}}\"\n",
			"environments/local.yml": "name: local\nvariables:\n  - name: wsHost\n    value: " + ws +
				"\n  - name: grpcHost\n    value: " + grpc + "\n  - name: who\n    value: ada\n  - name: token\n    value: s3cret\n",
			"chat.yml":  "info:\n  name: Chat\n  type: websocket\n  seq: 1\n\nwebsocket:\n  url: \"ws://{{wsHost}}/room/{{who}}\"\n  auth: inherit\n  message:\n    type: json\n    data: '{\"from\":\"{{who}}\"}'\n",
			"hello.yml": "info:\n  name: Hello\n  type: grpc\n  seq: 2\n\ngrpc:\n  url: \"{{grpcHost}}\"\n  method: /greet.v1.Greeter/SayHello\n  methodType: unary\n  auth: inherit\n  message: '{\"name\":\"{{who}}\",\"big\":\"9007199254740993\"}'\n",
		}
	} else {
		files = map[string]string{
			"bruno.json":             `{"version":"1","name":"S","type":"collection"}`,
			"collection.bru":         "headers {\n  x-custom: {{who}}\n}\n\nauth {\n  mode: bearer\n}\n\nauth:bearer {\n  token: {{token}}\n}\n",
			"environments/local.bru": "vars {\n  wsHost: " + ws + "\n  grpcHost: " + grpc + "\n  who: ada\n  token: s3cret\n}\n",
			"chat.bru":               "meta {\n  name: Chat\n  type: ws\n  seq: 1\n}\n\nws {\n  url: ws://{{wsHost}}/room/{{who}}\n  body: ws\n  auth: inherit\n}\n\nbody:ws {\n  name: hi\n  type: json\n  content: '''\n    {\"from\":\"{{who}}\"}\n  '''\n}\n",
			"hello.bru":              "meta {\n  name: Hello\n  type: grpc\n  seq: 2\n}\n\ngrpc {\n  url: {{grpcHost}}\n  method: /greet.v1.Greeter/SayHello\n  body: grpc\n  auth: inherit\n  methodType: unary\n}\n\nbody:grpc {\n  name: message 1\n  content: '''\n    {\"name\":\"{{who}}\",\"big\":\"9007199254740993\"}\n  '''\n}\n",
		}
	}
	root := writeFiles(t, files)
	e := NewEngine()
	t.Cleanup(e.Close)
	e.Open(root, "local")
	return e, root
}

func TestWebSocket(t *testing.T) {
	ws := wstest.Start(t)
	for _, format := range []string{"yml", "bru"} {
		t.Run(format, func(t *testing.T) {
			e, _ := streamCollection(t, ws, format)
			c := connect(e, "wsConnect", StreamRequest{Conn: "1", Path: "chat." + format, Send: 0})
			c.until(t, "open", "/room/ada")
			c.until(t, "out", `{"from":"ada"}`) // sent as it opened
			welcome := c.until(t, "in", "hello")
			for _, want := range []string{`"/room/ada"`, "Bearer s3cret", `"custom":"ada"`} {
				if !strings.Contains(welcome.Text, want) {
					t.Errorf("welcome is missing %s: %s", want, welcome.Text)
				}
			}
			c.until(t, "in", `{"from":"ada"}`)
			if up := c.find("upgrade"); up == nil || header(up.Headers, "upgrade") != "websocket" {
				t.Errorf("handshake headers: %+v", up)
			}

			// A later message sees the current variables.
			e.SetEnv("")
			e.SetEnv("local")
			e.StreamSend("1", "again {{who}}", "text")
			c.until(t, "in", "again ada")
			e.StreamSend("1", "big", "text")
			c.until(t, "in", "9007199254740993") // not rounded by parsing
			e.StreamSend("1", "binary", "text")
			if ev := c.until(t, "in", "00 01 02 ff"); !ev.Binary || ev.Size != 4 {
				t.Errorf("binary frame: %+v", ev)
			}
			e.StreamSend("1", "bye", "text")
			if ev := c.until(t, "close", "see you"); ev.Code != 4001 {
				t.Errorf("close code %d", ev.Code)
			}
			if d := c.done(t); d.Error != "" {
				t.Error(d.Error)
			}

			// Disconnecting from our side.
			c = connect(e, "wsConnect", StreamRequest{Conn: "1", Path: "chat." + format, Send: -1})
			c.until(t, "open", "")
			e.StreamClose("1")
			if ev := c.until(t, "close", ""); ev.Code != 1000 {
				t.Errorf("close code %d", ev.Code)
			}
			c.done(t)
			if c.find("out") != nil {
				t.Error("connecting alone must not send")
			}
		})
	}
}

func TestWebSocketFailures(t *testing.T) {
	ws := wstest.Start(t)
	e, root := streamCollection(t, ws, "yml")
	url := func(u string) string {
		name := "bad.yml"
		os.WriteFile(filepath.Join(root, name), []byte("info:\n  name: Bad\n  type: websocket\n\nwebsocket:\n  url: \""+u+"\"\n"), 0o644)
		return name
	}
	c := connect(e, "wsConnect", StreamRequest{Conn: "2", Path: url("ws://" + ws + "/reject"), Send: -1})
	c.until(t, "error", "401")
	c.done(t)

	c = connect(e, "wsConnect", StreamRequest{Conn: "3", Path: url("ws://127.0.0.1:1/"), Send: -1})
	c.until(t, "error", "ECONNREFUSED")
	c.done(t)

	// Prompt variables are asked for before anything is sent.
	path := url("ws://" + ws + "/{{?Room}}")
	if d := connect(e, "wsConnect", StreamRequest{Conn: "4", Path: path, Send: -1}).done(t); len(d.Prompts) != 1 || d.Prompts[0] != "Room" {
		t.Fatalf("prompts: %+v", d)
	}
	c = connect(e, "wsConnect", StreamRequest{Conn: "4", Path: path, Send: -1, Prompts: map[string]string{"Room": "blue"}})
	c.until(t, "in", "/blue")
	e.StreamClose("4")
	c.done(t)

	if d := connect(e, "wsConnect", StreamRequest{Conn: "5", Path: url(""), Send: -1}).done(t); !strings.Contains(d.Error, "URL") {
		t.Errorf("empty URL: %+v", d)
	}
}

// Runs of a folder or collection leave WebSocket and gRPC requests out, and creating one
// writes a file that the sidebar and the parser understand.
func TestStreamFilesAndRuns(t *testing.T) {
	ws := wstest.Start(t)
	for _, format := range []string{"yml", "bru"} {
		e, root := streamCollection(t, ws, format)
		d := runSync(t, e, "", true)
		if len(d.Results) != 0 {
			t.Errorf("%s: run results %+v", format, d.Results)
		}
		for _, typ := range []string{"ws-request", "grpc-request"} {
			out, err := e.Call("newRequest", map[string]any{"dir": "", "name": "New " + typ, "type": typ, "typeChosen": true})
			if err != nil {
				t.Fatal(err)
			}
			rel := out["path"].(string)
			got, err := e.Call("readItem", map[string]any{"path": rel})
			if err != nil {
				t.Fatal(err)
			}
			item := got["item"].(map[string]any)
			body := item["request"].(map[string]any)["body"].(map[string]any)
			if item["type"] != typ || len(body) == 0 {
				b, _ := os.ReadFile(filepath.Join(root, rel))
				t.Errorf("%s %s: %v\n%s", format, typ, item, b)
			}
		}
	}
}

func TestStreamAuth(t *testing.T) {
	ws := wstest.Start(t)
	e, root := streamCollection(t, ws, "yml")
	for _, tc := range []struct{ name, auth, path, header string }{
		{"basic", "type: basic\n    username: \"{{who}}\"\n    password: pw", "/a", "Basic YWRhOnB3"},
		{"apikey query", "type: apikey\n    key: k\n    value: \"{{token}}\"\n    placement: query", "/a?k=s3cret", ""},
	} {
		body := fmt.Sprintf("info:\n  name: Auth\n  type: websocket\n\nwebsocket:\n  url: ws://%s/a\n  auth:\n    %s\n", ws, tc.auth)
		if err := os.WriteFile(filepath.Join(root, "auth.yml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		c := connect(e, "wsConnect", StreamRequest{Conn: tc.name, Path: "auth.yml", Send: -1})
		want := fmt.Sprintf(`"hello":%q,"auth":%q`, tc.path, tc.header)
		c.until(t, "in", want)
		e.StreamClose(tc.name)
		c.done(t)
	}
}
