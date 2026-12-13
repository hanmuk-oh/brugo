package runner

import (
	"cmp"
	"encoding/json"
	"slices"
)

// Cookie is one cookie of the jar the engine sends from.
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

// decode reads an operation's reply into out.
func decode(reply map[string]any, out any) error {
	b, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

// Cookies lists the jar, sorted by domain, path and name.
func (e *Engine) Cookies() ([]Cookie, error) {
	reply, err := e.Call("cookieList", nil)
	if err != nil {
		return nil, err
	}
	var out struct{ Cookies []Cookie }
	if err := decode(reply, &out); err != nil {
		return nil, err
	}
	slices.SortFunc(out.Cookies, func(a, b Cookie) int {
		return cmp.Or(cmp.Compare(a.Domain, b.Domain), cmp.Compare(a.Path, b.Path), cmp.Compare(a.Name, b.Name))
	})
	return out.Cookies, nil
}

// SaveCookie adds c, replacing old if that is given.
func (e *Engine) SaveCookie(c Cookie, old *Cookie) error {
	args := map[string]any{"cookie": c}
	if old != nil {
		args["old"] = *old
	}
	_, err := e.Call("cookieSave", args)
	return err
}

func (e *Engine) DeleteCookie(c Cookie) error {
	_, err := e.Call("cookieDelete", map[string]any{"cookie": c})
	return err
}

// ClearCookies empties one domain, or the whole jar for "".
func (e *Engine) ClearCookies(domain string) error {
	_, err := e.Call("cookieClear", map[string]any{"domain": domain})
	return err
}

// Memory is the resident engine's own account of its memory.
type Memory struct {
	RSS, HeapUsed, HeapTotal uint64
	PID                      int
	CPU                      uint64 // microseconds on the processor since it started
}

func (e *Engine) EngineMemory() (Memory, error) {
	reply, err := e.Call("stats", nil)
	if err != nil {
		return Memory{}, err
	}
	var m Memory
	err = decode(reply, &m)
	return m, err
}
