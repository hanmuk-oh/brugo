package httpx

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// Cookie has the JSON shape of runner.Cookie.
type Cookie struct {
	Name     string `json:"key"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Expires  string `json:"expires"` // RFC 3339, "" = until cleared
	Secure   bool   `json:"secure"`
	HTTPOnly bool   `json:"httpOnly"`
	HostOnly bool   `json:"hostOnly"` // not sent to subdomains
}

// stored is a cookie as tough-cookie writes it, so both engines read the same file.
type stored struct {
	Key      string `json:"key"`
	Value    string `json:"value"`
	Domain   string `json:"domain"`
	Path     string `json:"path"`
	Expires  string `json:"expires,omitempty"`
	MaxAge   any    `json:"maxAge,omitempty"`
	Secure   bool   `json:"secure,omitempty"`
	HTTPOnly bool   `json:"httpOnly,omitempty"`
	HostOnly bool   `json:"hostOnly"`
	Creation string `json:"creation,omitempty"`
	SameSite string `json:"sameSite,omitempty"`
}

// expiry is zero for a cookie that lasts until cleared.
func (c *stored) expiry() time.Time {
	if age, ok := c.MaxAge.(float64); ok {
		if made, err := time.Parse(time.RFC3339, c.Creation); err == nil {
			return made.Add(time.Duration(min(age, 1e9)) * time.Second)
		}
	}
	t, err := time.Parse(time.RFC3339, c.Expires)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (c *stored) expired(now time.Time) bool {
	t := c.expiry()
	return !t.IsZero() && !t.After(now)
}

func (c *stored) same(domain, path, key string) bool {
	return c.Domain == domain && c.Path == path && c.Key == key
}

// Jar is the cookie jar, kept in a file.
type Jar struct {
	mu      sync.Mutex
	path    string
	cookies []stored
	saved   []byte
}

// OpenJar loads the jar kept at path; "" keeps it in memory only. A file that can't be read
// as a jar is set aside as path.bad, and reported along with an empty jar.
func OpenJar(path string) (*Jar, error) {
	j := &Jar{path: path}
	if path == "" {
		return j, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return j, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &j.cookies)
	}
	if err != nil {
		j.cookies = nil
		os.Rename(path, path+".bad")
		return j, fmt.Errorf("cookies: could not read %s: %w", path, err)
	}
	for i := range j.cookies {
		c := &j.cookies[i]
		c.Domain = strings.ToLower(c.Domain)
		c.Path = cmp.Or(c.Path, "/")
	}
	return j, nil
}

// Flush writes the jar if it has changed. Session cookies are kept too, as Bruno does.
// Header is the Cookie header for a request to an address, "" if there is nothing to send.
func (j *Jar) Header(address string) string {
	u, err := url.Parse(address)
	if j == nil || err != nil {
		return ""
	}
	return j.header(u)
}

func (j *Jar) Flush() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.flush()
}

func (j *Jar) flush() error {
	now := time.Now()
	j.cookies = slices.DeleteFunc(j.cookies, func(c stored) bool { return c.expired(now) })
	if j.path == "" {
		return nil
	}
	list := j.cookies
	if list == nil {
		list = []stored{}
	}
	data, err := json.Marshal(list)
	if err != nil || bytes.Equal(data, j.saved) {
		return err
	}
	if err := writePrivate(j.path, data); err != nil {
		return fmt.Errorf("cookies: could not save: %w", err)
	}
	j.saved = data
	return nil
}

func writePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*") // 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	// On Windows a scanner can hold the file for a moment.
	for i := 0; ; i++ {
		if err = os.Rename(f.Name(), path); err == nil || i >= 10 {
			return err
		}
		time.Sleep(time.Duration(30*(i+1)) * time.Millisecond)
	}
}

func export(c *stored) Cookie {
	out := Cookie{Name: c.Key, Value: c.Value, Domain: c.Domain, Path: c.Path,
		Secure: c.Secure, HTTPOnly: c.HTTPOnly, HostOnly: c.HostOnly}
	if t := c.expiry(); !t.IsZero() {
		out.Expires = t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	return out
}

// List is every cookie that has not expired, by domain, path and name.
func (j *Jar) List() []Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	out := []Cookie{}
	for i := range j.cookies {
		if c := &j.cookies[i]; c.Domain != "" && !c.expired(now) {
			out = append(out, export(c))
		}
	}
	slices.SortFunc(out, func(a, b Cookie) int {
		return cmp.Or(cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Name, b.Name))
	})
	return out
}

func (j *Jar) remove(domain, path, key string) {
	j.cookies = slices.DeleteFunc(j.cookies, func(c stored) bool { return c.same(domain, path, key) })
}

// put adds or replaces a cookie, keeping the age of the one it replaces.
func (j *Jar) put(c stored) {
	for i := range j.cookies {
		if j.cookies[i].same(c.Domain, c.Path, c.Key) {
			c.Creation = j.cookies[i].Creation
			j.cookies[i] = c
			return
		}
	}
	j.cookies = append(j.cookies, c)
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// Save adds c, replacing old if that is given.
func (j *Jar) Save(c Cookie, old *Cookie) error {
	domain := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(c.Domain), "."))
	if domain == "" || strings.ContainsAny(domain, " \t\r\n/") {
		return errors.New("a cookie needs a domain such as example.com")
	}
	if c.Name == "" {
		return errors.New("a cookie needs a name")
	}
	expires := ""
	if c.Expires != "" {
		t, err := time.Parse(time.RFC3339, c.Expires)
		if err != nil {
			return fmt.Errorf("not a date: %s", c.Expires)
		}
		expires = stamp(t)
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if old != nil {
		j.remove(old.Domain, old.Path, old.Name)
	}
	j.put(stored{Key: c.Name, Value: c.Value, Domain: domain, Path: cmp.Or(c.Path, "/"), Expires: expires,
		Secure: c.Secure, HTTPOnly: c.HTTPOnly, HostOnly: c.HostOnly, Creation: stamp(time.Now())})
	return j.flush()
}

func (j *Jar) Delete(c Cookie) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.remove(c.Domain, c.Path, c.Name)
	return j.flush()
}

// Clear empties one domain, or the whole jar for "".
func (j *Jar) Clear(domain string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.cookies = slices.DeleteFunc(j.cookies, func(c stored) bool { return domain == "" || c.Domain == domain })
	return j.flush()
}

func isLocal(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func domainMatches(host, domain string, hostOnly bool) bool {
	if host == domain {
		return true
	}
	return !hostOnly && strings.HasSuffix(host, "."+domain) && net.ParseIP(host) == nil
}

func pathMatches(request, cookie string) bool {
	return request == cookie || strings.HasPrefix(request, cookie) &&
		(strings.HasSuffix(cookie, "/") || request[len(cookie)] == '/')
}

// For is the cookies that would be sent to u, longest path first.
func (j *Jar) For(u *url.URL) []Cookie {
	host, path := strings.ToLower(u.Hostname()), cmp.Or(u.EscapedPath(), "/")
	secure := u.Scheme == "https" || u.Scheme == "wss" || isLocal(host)
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	var found []*stored
	for i := range j.cookies {
		c := &j.cookies[i]
		if !c.expired(now) && (secure || !c.Secure) && domainMatches(host, c.Domain, c.HostOnly) && pathMatches(path, c.Path) {
			found = append(found, c)
		}
	}
	slices.SortStableFunc(found, func(a, b *stored) int {
		return cmp.Or(cmp.Compare(len(b.Path), len(a.Path)), cmp.Compare(a.Creation, b.Creation))
	})
	out := make([]Cookie, len(found))
	for i, c := range found {
		out[i] = export(c)
	}
	return out
}

func (j *Jar) header(u *url.URL) string {
	var pairs []string
	for _, c := range j.For(u) {
		pairs = append(pairs, c.Name+"="+c.Value)
	}
	return strings.Join(pairs, "; ")
}

// SetCookies stores the Set-Cookie lines of a response from u. Call Flush to save.
func (j *Jar) SetCookies(u *url.URL, lines []string) {
	host := strings.ToLower(u.Hostname())
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	for _, line := range lines {
		p, err := http.ParseSetCookie(line)
		if err != nil || p.Name == "" {
			continue
		}
		c := stored{Key: p.Name, Value: p.Value, Domain: host, HostOnly: true, Path: p.Path,
			Secure: p.Secure, HTTPOnly: p.HttpOnly, Creation: stamp(now)}
		if p.Quoted {
			c.Value = `"` + p.Value + `"`
		}
		if d := strings.ToLower(strings.TrimPrefix(p.Domain, ".")); d != "" {
			if !domainMatches(host, d, false) {
				continue
			}
			// A cookie for a public suffix would reach other people's sites.
			if suffix, _ := publicsuffix.PublicSuffix(d); suffix != d {
				c.Domain, c.HostOnly = d, false
			} else if d != host {
				continue
			}
		}
		if !strings.HasPrefix(c.Path, "/") {
			c.Path = "/"
			if i := strings.LastIndexByte(u.EscapedPath(), '/'); i > 0 {
				c.Path = u.EscapedPath()[:i]
			}
		}
		switch {
		case p.MaxAge < 0:
			c.Expires = stamp(time.Unix(0, 0))
		case p.MaxAge > 0:
			c.Expires = stamp(now.Add(time.Duration(min(p.MaxAge, 1e9)) * time.Second))
		case !p.Expires.IsZero():
			c.Expires = stamp(p.Expires)
		}
		if c.expired(now) {
			j.remove(c.Domain, c.Path, c.Key)
		} else {
			j.put(c)
		}
	}
}
