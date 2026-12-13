// Package wstest is the WebSocket server the tests of the runner and the window talk to.
package wstest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// Start serves until the test ends and returns the host and port. It greets each connection with
// what it asked for, then echoes. "bye" closes with 4001, "binary" and "big" answer with four
// bytes and a long integer, and a path under /reject is refused.
func Start(t testing.TB) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(serve))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func serve(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/reject") {
		http.Error(w, "no entry", http.StatusUnauthorized)
		return
	}
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := r.Context()
	hello, _ := json.Marshal(struct {
		Hello  string `json:"hello"`
		Auth   string `json:"auth"`
		Custom string `json:"custom"`
	}{r.URL.RequestURI(), r.Header.Get("Authorization"), r.Header.Get("X-Custom")})
	if c.Write(ctx, websocket.MessageText, hello) != nil {
		return
	}
	for {
		kind, data, err := c.Read(ctx)
		if err != nil {
			return
		}
		switch string(data) {
		case "bye":
			c.Close(4001, "see you")
			return
		case "binary":
			kind, data = websocket.MessageBinary, []byte{0, 1, 2, 255}
		case "big":
			kind, data = websocket.MessageText, []byte(`{"id": 9007199254740993}`)
		}
		if c.Write(ctx, kind, data) != nil {
			return
		}
	}
}
