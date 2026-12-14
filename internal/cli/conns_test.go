package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

// Thousands of requests each on a new connection use up a machine's ports.
func TestRunReusesConnections(t *testing.T) {
	var opened atomic.Int32
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			opened.Add(1)
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)
	root := t.TempDir()
	put(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: C\n  version: \"1\"\n")
	for _, name := range []string{"a", "b", "c"} {
		put(t, root, name+".yml", "info:\n  name: "+name+"\n  type: http\n\nhttp:\n  method: GET\n  url: "+srv.URL+"\n")
	}

	if code, out := run(t, root, "--iteration-count", "2"); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}

	if n := opened.Load(); n != 1 {
		t.Errorf("%d connections for six requests to one server, want 1", n)
	}
}
