package runner

// Prefs are the send settings that apply to every collection.
type Prefs struct {
	TimeoutMs      int    `json:"timeout"` // 0 = none; a request's own timeout wins
	Insecure       bool   `json:"insecure"`
	CAFile         string `json:"cacert"`
	CAOnly         bool   `json:"caOnly"`         // trust only CAFile
	NoWindowsCerts bool   `json:"noWindowsCerts"` // under WSL, don't ask Windows about unknown authorities
	ProxyMode      string `json:"proxyMode"`      // "off", "manual", else the system's
	ProxyURL       string `json:"proxyUrl"`
	ProxyBypass    string `json:"proxyBypass"`
	NoFollow       bool   `json:"noFollow"`   // for requests that don't say
	CookieFile     string `json:"cookieFile"` // "" = cookies are forgotten on exit
}

// SetPrefs applies p to requests sent from now on.
func (e *Engine) SetPrefs(p Prefs) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.prefs = &p
	e.sendPrefs()
}

// sendPrefs needs e.mu held.
func (e *Engine) sendPrefs() {
	if e.sc != nil && e.prefs != nil {
		e.sc.call(map[string]any{"op": "prefs", "prefs": *e.prefs}, nil, nil)
	}
}
