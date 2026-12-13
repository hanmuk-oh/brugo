package httpx

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

type proxyFn = func(*http.Request) (*url.URL, error)

func proxyFunc(o Options) (proxyFn, error) {
	var httpProxy, httpsProxy, bypass string
	switch o.ProxyMode {
	case "manual":
		httpProxy, httpsProxy, bypass = o.ProxyURL, o.ProxyURL, o.NoProxy
	case "system":
		httpProxy, httpsProxy, bypass = envProxy()
		if httpProxy == "" && httpsProxy == "" {
			httpProxy, httpsProxy, bypass = osProxy()
		}
	default:
		return nil, nil
	}
	plainURL, err := parseProxy(httpProxy)
	if err != nil {
		return nil, err
	}
	secureURL, err := parseProxy(httpsProxy)
	if err != nil {
		return nil, err
	}
	return func(r *http.Request) (*url.URL, error) {
		if bypassed(bypass, r.URL) {
			return nil, nil
		}
		if r.URL.Scheme == "https" || r.URL.Scheme == "wss" {
			return secureURL, nil
		}
		return plainURL, nil
	}, nil
}

func envProxy() (httpProxy, httpsProxy, bypass string) {
	get := func(name string) string {
		if v := os.Getenv(strings.ToLower(name)); v != "" {
			return v
		}
		return os.Getenv(name)
	}
	return get("HTTP_PROXY"), get("HTTPS_PROXY"), get("NO_PROXY")
}

func parseProxy(s string) (*url.URL, error) {
	if s == "" {
		return nil, nil
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		// The text can hold a password, so it is not repeated.
		return nil, errors.New("the proxy URL is not a URL")
	}
	switch u.Scheme {
	case "http", "https", "socks5", "socks5h":
	case "socks":
		u.Scheme = "socks5"
	default:
		return nil, fmt.Errorf("unsupported proxy protocol %q", u.Scheme)
	}
	return u, nil
}

// bypassed reports whether the list of hosts to reach directly names u.
func bypassed(list string, u *url.URL) bool {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "wss": "443"}[u.Scheme]
		if port == "" {
			port = "80"
		}
	}
	for _, e := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == ' ' }) {
		e = strings.ToLower(e)
		if e == "*" {
			return true
		}
		if e == "<local>" {
			if !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if h, p, err := net.SplitHostPort(e); err == nil {
			if p != port {
				continue
			}
			e = h
		}
		if _, block, err := net.ParseCIDR(e); err == nil {
			if ip := net.ParseIP(host); ip != nil && block.Contains(ip) {
				return true
			}
			continue
		}
		e = strings.TrimPrefix(e, "*")
		if host == e || host == strings.TrimPrefix(e, ".") || strings.HasPrefix(e, ".") && strings.HasSuffix(host, e) ||
			strings.HasSuffix(host, "."+e) {
			return true
		}
	}
	return false
}
