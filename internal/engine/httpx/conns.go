package httpx

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
)

// Conns are the connections of one run, kept open between its requests. Without them every
// request connects afresh, and some thousands in a row use up the machine's ports.
type Conns struct {
	mu         sync.Mutex
	transports map[string]*http.Transport
}

func NewConns() *Conns { return &Conns{} }

// Close drops the connections. The Conns can be used again.
func (c *Conns) Close() {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, t := range c.transports {
		t.CloseIdleConnections()
	}
	c.transports = nil
}

// transport is how a request to u goes out, and what to call when its response has been read.
// Requests share connections only where the certificates and the proxy are set up alike.
func (o Options) transport(u *url.URL) (*http.Transport, func(), error) {
	if o.Conns == nil {
		t, err := newTransport(u, o)
		if err != nil {
			return nil, nil, err
		}
		return t, t.CloseIdleConnections, nil
	}
	var cert ClientCert
	for _, c := range o.ClientCerts {
		if certMatches(c.Domain, u) {
			cert = c
			break
		}
	}
	key := fmt.Sprintf("%t\x00%q\x00%t\x00%t\x00%q\x00%q\x00%q\x00%q", o.Insecure, o.CACert, o.ReplaceRoots, o.WindowsCerts, o.ProxyMode, o.ProxyURL, o.NoProxy, cert)
	c := o.Conns
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.transports[key]; t != nil {
		return t, func() {}, nil
	}
	t, err := newTransport(u, o)
	if err != nil {
		return nil, nil, err
	}
	// Requests of a run that go out beside each other each keep their connection.
	t.MaxIdleConnsPerHost = 256
	t.IdleConnTimeout = 90 * time.Second
	if c.transports == nil {
		c.transports = map[string]*http.Transport{}
	}
	c.transports[key] = t
	return t, func() {}, nil
}
