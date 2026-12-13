package engine

// The one cookie jar as the cookie commands and the scripts see it.

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
)

func cookieMap(c httpx.Cookie) map[string]any {
	out := map[string]any{}
	b, err := json.Marshal(c)
	if err == nil {
		_ = json.Unmarshal(b, &out)
	}
	return out
}

func cookieMaps(list []httpx.Cookie) []map[string]any {
	out := make([]map[string]any, len(list))
	for i, c := range list {
		out[i] = cookieMap(c)
	}
	return out
}

// cookieOf reads a cookie from the commands or a script.
func cookieOf(m map[string]any) httpx.Cookie {
	str := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := m[k].(string); ok && s != "" {
				return s
			}
		}
		return ""
	}
	c := httpx.Cookie{Name: str("key", "name"), Value: str("value"), Domain: str("domain"), Path: str("path")}
	c.Secure, _ = m["secure"].(bool)
	c.HTTPOnly, _ = m["httpOnly"].(bool)
	c.HostOnly, _ = m["hostOnly"].(bool)
	if text := str("expires"); text != "" && text != "Infinity" {
		c.Expires = text
		for _, layout := range []string{time.RFC3339, time.RFC1123, time.RFC1123Z, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
			if t, err := time.Parse(layout, text); err == nil {
				c.Expires = t.UTC().Format(time.RFC3339Nano)
				break
			}
		}
	}
	return c
}

type jarStore struct{ jar *httpx.Jar }

func (j jarStore) All() []map[string]any      { return cookieMaps(j.jar.List()) }
func (j jarStore) Put(m map[string]any) error { return j.jar.Save(cookieOf(m), nil) }
func (j jarStore) Remove(domain, path, key string) error {
	return j.jar.Delete(httpx.Cookie{Domain: domain, Path: path, Name: key})
}
func (j jarStore) ClearDomain(domain string) error { return j.jar.Clear(domain) }

// scriptJar is script.Cookies.
type scriptJar struct{ jar *httpx.Jar }

func cookieURL(address string) (*url.URL, error) {
	if !strings.Contains(address, "://") {
		address = "http://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("cookies: not a URL")
	}
	return u, nil
}

func (j scriptJar) For(address string) []map[string]any {
	u, err := cookieURL(address)
	if err != nil {
		return nil
	}
	return cookieMaps(j.jar.For(u))
}

func (j scriptJar) Set(address string, m map[string]any) error {
	u, err := cookieURL(address)
	if err != nil {
		return err
	}
	c := cookieOf(m)
	if c.Domain == "" {
		c.Domain, c.HostOnly = u.Hostname(), true
	}
	c.Path = cmp.Or(c.Path, "/")
	return j.jar.Save(c, nil)
}

func (j scriptJar) Delete(address, name string) error {
	u, err := cookieURL(address)
	if err != nil {
		return err
	}
	for _, c := range j.jar.For(u) {
		if c.Name == name {
			if err := j.jar.Delete(c); err != nil {
				return err
			}
		}
	}
	return nil
}

func (j scriptJar) Clear() error { return j.jar.Clear("") }
