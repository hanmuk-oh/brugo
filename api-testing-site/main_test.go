package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

func TestHTTPEndpoints(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	envelope := func(ns, id string) string {
		return `<s:Envelope xmlns:s="` + ns + `"><s:Body><GetUser><id>` + id + `</id></GetUser></s:Body></s:Envelope>`
	}
	tests := []struct {
		name, method, path, contentType, body string
		code                                  int
		want                                  string
	}{
		{"list", "GET", "/users", "", "", 200, `"name":"Alice"`},
		{"create", "POST", "/users", "application/json", `{"name":"Carol"}`, 201, `"id":3`},
		{"update", "PUT", "/users/3", "application/json", `{"name":"Dan"}`, 200, `"name":"Dan"`},
		{"delete", "DELETE", "/users/3", "", "", 204, ""},
		{"missing", "GET", "/users/3", "", "", 404, "user not found"},
		{"echo", "PATCH", "/echo?a=1", "", "hi", 200, `"body":"hi"`},
		{"injected status", "GET", "/users?status=503", "", "", 503, "injected status"},
		{"bad status", "GET", "/users?status=9", "", "", 400, "status must be"},
		{"delay", "GET", "/users?delay=10ms", "", "", 200, "Alice"},
		{"graphql", "POST", "/graphql", "application/json", `{"query":"{user(id:1){name}}"}`, 200, `"name":"Alice"`},
		{"soap 1.1", "POST", "/soap", "text/xml", envelope(soap11, "1"), 200, "<name>Alice</name>"},
		{"soap 1.1 fault", "POST", "/soap", "text/xml", envelope(soap11, "99"), 500, "<faultstring>user not found</faultstring>"},
		{"soap 1.2 fault", "POST", "/soap", "application/soap+xml", envelope(soap12, "99"), 500, "<soap:Text>user not found</soap:Text>"},
		{"sse", "GET", "/sse", "", "", 200, `data: {"seq":5}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(tt.method, srv.URL+tt.path, strings.NewReader(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Content-Type", tt.contentType)
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tt.code || !strings.Contains(string(body), tt.want) {
				t.Errorf("got %d %s, want %d containing %q", res.StatusCode, body, tt.code, tt.want)
			}
		})
	}
}

func TestWebSocketEcho(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, srv.URL+"/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	if _, msg, err := c.Read(ctx); err != nil || string(msg) != "ping" {
		t.Fatalf("got %q, %v", msg, err)
	}
}
