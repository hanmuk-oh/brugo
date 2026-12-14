package httpx

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// counted is a server that counts the connections made to it.
func counted(t *testing.T, tls bool) (*httptest.Server, *atomic.Int32) {
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		w.Write([]byte("ok"))
	}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	if tls {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv, &opened
}

func get(t *testing.T, url string, o Options) error {
	t.Helper()
	res, err := Send(context.Background(), &model.HTTPRequest{Method: "GET", URL: url}, o)
	if err == nil && string(res.Body) != "ok" {
		t.Fatalf("body %q", res.Body)
	}
	return err
}

func TestARunSharesItsConnections(t *testing.T) {
	srv, opened := counted(t, false)
	conns := NewConns()
	for _, path := range []string{"/", "/moved", "/", "/"} {
		if err := get(t, srv.URL+path, Options{Conns: conns}); err != nil {
			t.Fatal(err)
		}
	}
	if n := opened.Load(); n != 1 {
		t.Errorf("%d connections for a run of four requests, want 1", n)
	}
	conns.Close()
	if err := get(t, srv.URL, Options{Conns: conns}); err != nil {
		t.Fatal(err)
	}
	if n := opened.Load(); n != 2 {
		t.Errorf("%d connections: the closed run's connection was kept", n)
	}
}

func TestOneRequestAloneConnectsAfresh(t *testing.T) {
	srv, opened := counted(t, false)
	for range 2 {
		if err := get(t, srv.URL, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	if n := opened.Load(); n != 2 {
		t.Errorf("%d connections for two separate requests, want 2", n)
	}
}

// A connection made without checking the certificate must not serve a request that checks.
func TestConnectionsAreNotSharedAcrossSettings(t *testing.T) {
	srv, _ := counted(t, true)
	conns := NewConns()
	defer conns.Close()
	if err := get(t, srv.URL, Options{Conns: conns, Insecure: true}); err != nil {
		t.Fatal(err)
	}
	if err := get(t, srv.URL, Options{Conns: conns}); err == nil {
		t.Error("the unchecked connection was used for a request that checks certificates")
	}
}
