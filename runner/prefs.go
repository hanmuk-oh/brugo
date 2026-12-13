package runner

// Prefs are the send settings that apply to every collection.
type Prefs struct {
	TimeoutMs   int    `json:"timeout"` // 0 = none; a request's own timeout wins
	Insecure    bool   `json:"insecure"`
	CAFile      string `json:"cacert"`
	CAOnly      bool   `json:"caOnly"`    // trust only CAFile
	ProxyMode   string `json:"proxyMode"` // "off", "manual", else the system's
	ProxyURL    string `json:"proxyUrl"`
	ProxyBypass string `json:"proxyBypass"`
	NoFollow    bool   `json:"noFollow"`   // for requests that don't say
	CookieFile  string `json:"cookieFile"` // "" = cookies are forgotten on exit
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

// execPrefs is what the `bru run` fallback can honour: not the timeout, the redirect default
// or cookies.
func (e *Engine) execPrefs() (flags, environ []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.prefs
	if p == nil {
		return nil, nil
	}
	if p.Insecure {
		flags = append(flags, "--insecure")
	} else if p.CAFile != "" {
		flags = append(flags, "--cacert", p.CAFile)
		if p.CAOnly {
			flags = append(flags, "--ignore-truststore")
		}
	}
	switch p.ProxyMode {
	case "off":
		flags = append(flags, "--noproxy")
	case "manual":
		for _, k := range []string{"http_proxy", "https_proxy", "HTTP_PROXY", "HTTPS_PROXY"} {
			environ = append(environ, k+"="+p.ProxyURL)
		}
		environ = append(environ, "no_proxy="+p.ProxyBypass, "NO_PROXY="+p.ProxyBypass)
	}
	return flags, environ
}
