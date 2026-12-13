package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// wsHandler echoes every message back to the sender.
func wsHandler(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return // Accept has already written the error response
	}
	defer c.CloseNow()
	echo(r.Context(), c)
}

func echo(ctx context.Context, c *websocket.Conn) {
	for {
		typ, msg, err := c.Read(ctx)
		if err != nil {
			return
		}
		if err := c.Write(ctx, typ, msg); err != nil {
			return
		}
	}
}

// pace reads ?count and ?interval of an endpoint that sends one message at a time.
func pace(r *http.Request) (count int, interval time.Duration) {
	interval, err := time.ParseDuration(r.URL.Query().Get("interval"))
	if err != nil || interval <= 0 || interval > time.Minute {
		interval = time.Second
	}
	return intParam(r, "count", 5, 1, 100), interval
}

// sseHandler sends five events, one per second; ?count, ?interval and ?event change that.
func sseHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	rc := http.NewResponseController(w)
	count, interval := pace(r)
	name := r.URL.Query().Get("event")
	for i := 1; i <= count; i++ {
		if name != "" && !strings.ContainsAny(name, "\r\n") {
			fmt.Fprintf(w, "event: %s\n", name)
		}
		fmt.Fprintf(w, "id: %d\ndata: {\"seq\":%d}\n\n", i, i)
		if err := rc.Flush(); err != nil {
			return
		}
		if i == count {
			return
		}
		select {
		case <-time.After(interval):
		case <-r.Context().Done():
			return
		}
	}
}

// tickerHandler pushes messages nobody asked for over a WebSocket, then closes it.
func tickerHandler(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(r.Context()) // notices the client leaving
	count, interval := pace(r)
	for i := 1; i <= count; i++ {
		if err := c.Write(ctx, websocket.MessageText, fmt.Appendf(nil, `{"tick":%d}`, i)); err != nil {
			return
		}
		if i == count {
			break
		}
		select {
		case <-time.After(interval):
		case <-ctx.Done():
			return
		}
	}
	c.Close(websocket.StatusNormalClosure, "done")
}
