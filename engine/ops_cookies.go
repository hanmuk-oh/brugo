package engine

// Preferences, the cookie jar and the process's own figures.

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/hanmuk-oh/brugo/engine/httpx"
)

func init() {
	register("prefs", prefsOp)
	register("cookieList", cookieList)
	register("cookieSave", cookieSave)
	register("cookieDelete", cookieDelete)
	register("cookieClear", cookieClear)
	register("stats", statsOp)
}

// prefsValues are the send settings that apply to every collection (runner.Prefs).
type prefsValues struct {
	Timeout     int    `json:"timeout"`
	Insecure    bool   `json:"insecure"`
	CACert      string `json:"cacert"`
	CAOnly      bool   `json:"caOnly"`
	ProxyMode   string `json:"proxyMode"`
	ProxyURL    string `json:"proxyUrl"`
	ProxyBypass string `json:"proxyBypass"`
	NoFollow    bool   `json:"noFollow"`
	CookieFile  string `json:"cookieFile"`
}

// prefsGet reads State["prefs"], a json.RawMessage.
func prefsGet(s *Session) (p prefsValues) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if raw, ok := s.State["prefs"].(json.RawMessage); ok {
		json.Unmarshal(raw, &p) // was marshalled from a valid object
	}
	return p
}

// prefsOp merges the given preferences into those in force.
func prefsOp(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Prefs map[string]json.RawMessage }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	old := prefsGet(s)
	s.mu.Lock()
	all := map[string]json.RawMessage{}
	if raw, ok := s.State["prefs"].(json.RawMessage); ok {
		json.Unmarshal(raw, &all)
	}
	maps.Copy(all, m.Prefs)
	raw, err := json.Marshal(all)
	if err == nil {
		s.State["prefs"] = json.RawMessage(raw)
	}
	_, haveJar := s.State["jar"]
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// Without a cookie file the jar lives in memory.
	if file := prefsGet(s).CookieFile; !haveJar || file != old.CookieFile {
		jar, err := httpx.OpenJar(file)
		if err != nil {
			return nil, fmt.Errorf("cookies: %w", err)
		}
		// The cookies gathered so far stay, as in Bruno: they join those of the file.
		if before, err := cookieJar(s); err == nil && haveJar {
			for _, c := range before.All() {
				if err := (jarStore{jar}).Put(c); err != nil {
					return nil, fmt.Errorf("cookies: %w", err)
				}
			}
		}
		s.mu.Lock()
		s.State["jar"] = jar
		s.mu.Unlock()
	}
	return nil, nil
}

// cookieStore is what these commands need of *httpx.Jar. A cookie is {key, value, domain,
// path, expires (RFC 3339 or ""), secure, httpOnly, hostOnly}. Changes are saved by the jar.
type cookieStore interface {
	All() []map[string]any // cookies not yet expired
	Put(cookie map[string]any) error
	Remove(domain, path, key string) error
	ClearDomain(domain string) error // "" = all
}

func cookieJar(s *Session) (cookieStore, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.State["jar"] == nil {
		jar, err := httpx.OpenJar("")
		if err != nil {
			return nil, err
		}
		s.State["jar"] = jar
	}
	switch jar := s.State["jar"].(type) {
	case *httpx.Jar:
		return jarStore{jar}, nil
	case cookieStore:
		return jar, nil
	}
	return nil, errors.New("cookies: no jar")
}

type cookie struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Expires  string `json:"expires"`
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"httpOnly"`
	HostOnly bool   `json:"hostOnly"`
}

func cookieList(s *Session, _ *Call) (map[string]any, error) {
	jar, err := cookieJar(s)
	if err != nil {
		return nil, err
	}
	all := jar.All()
	if all == nil {
		all = []map[string]any{}
	}
	return map[string]any{"cookies": all}, nil
}

// cookieSave adds a cookie; old names the one being edited, if any.
func cookieSave(s *Session, c *Call) (map[string]any, error) {
	var m struct {
		Cookie cookie
		Old    *cookie
	}
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	k := m.Cookie
	k.Domain = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(k.Domain), "."))
	if k.Domain == "" || strings.ContainsAny(k.Domain, " \t\r\n\f\v/") {
		return nil, errors.New("a cookie needs a domain such as example.com")
	}
	if k.Key == "" {
		return nil, errors.New("a cookie needs a name")
	}
	if k.Expires != "" && !cookieDate(k.Expires) {
		return nil, fmt.Errorf("not a date: %s", k.Expires)
	}
	if k.Path == "" {
		k.Path = "/"
	}
	jar, err := cookieJar(s)
	if err != nil {
		return nil, err
	}
	if m.Old != nil {
		if err := jar.Remove(m.Old.Domain, m.Old.Path, m.Old.Key); err != nil {
			return nil, err
		}
	}
	b, err := json.Marshal(k)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, err
	}
	return nil, jar.Put(out)
}

func cookieDate(text string) bool {
	for _, layout := range []string{time.RFC3339, time.RFC1123, time.RFC1123Z, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if _, err := time.Parse(layout, text); err == nil {
			return true
		}
	}
	return false
}

func cookieDelete(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Cookie cookie }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	jar, err := cookieJar(s)
	if err != nil {
		return nil, err
	}
	return nil, jar.Remove(m.Cookie.Domain, m.Cookie.Path, m.Cookie.Key)
}

func cookieClear(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Domain string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	jar, err := cookieJar(s)
	if err != nil {
		return nil, err
	}
	return nil, jar.ClearDomain(m.Domain)
}

func statsOp(*Session, *Call) (map[string]any, error) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	rss, cpu := statsProcess()
	return map[string]any{"rss": rss, "heapUsed": m.HeapAlloc, "heapTotal": m.HeapSys, "pid": os.Getpid(), "cpu": cpu.Microseconds()}, nil
}
