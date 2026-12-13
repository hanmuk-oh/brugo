package httpx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

const maxMessage = 32 << 20

// DialWebSocket connects with the headers, TLS and proxy of a request. ctx bounds the
// connecting only; the header is that of the handshake's answer. Redirects are not followed.
func DialWebSocket(ctx context.Context, r *model.HTTPRequest, o Options) (*websocket.Conn, http.Header, error) {
	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, nil, plain(err)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	}
	transport, err := newTransport(u, o)
	if err != nil {
		return nil, nil, err
	}
	timeout := r.TimeoutMs
	if timeout <= 0 {
		timeout = o.TimeoutMs
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
		defer cancel()
	}

	h := http.Header{}
	for _, kv := range r.Headers {
		if kv.Name != "" {
			h.Add(strings.TrimSpace(kv.Name), strings.TrimSpace(text(kv.Value)))
		}
	}
	options := &websocket.DialOptions{HTTPHeader: h}
	for _, v := range h.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(v, ",") {
			options.Subprotocols = append(options.Subprotocols, strings.TrimSpace(p))
		}
	}
	for _, name := range []string{"Sec-WebSocket-Protocol", "Sec-WebSocket-Key", "Sec-WebSocket-Version",
		"Sec-WebSocket-Extensions", "Connection", "Upgrade"} {
		h.Del(name)
	}
	if h.Get("User-Agent") == "" {
		h.Set("User-Agent", userAgent)
	}
	options.Host = h.Get("Host")
	addCookies(h, u, o.Jar)
	options.HTTPClient = &http.Client{
		Transport:     transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	conn, resp, err := websocket.Dial(ctx, u.String(), options)
	if resp != nil && o.Jar != nil {
		o.Jar.SetCookies(u, resp.Header.Values("Set-Cookie"))
		o.Jar.Flush()
	}
	if err != nil {
		transport.CloseIdleConnections()
		if resp != nil && resp.StatusCode != http.StatusSwitchingProtocols {
			return nil, nil, fmt.Errorf("unexpected server response: %d", resp.StatusCode)
		}
		return nil, nil, plain(err)
	}
	conn.SetReadLimit(maxMessage)
	return conn, resp.Header, nil
}
