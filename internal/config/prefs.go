package config

import "path/filepath"

// Preferences are the settings of the Preferences screen. Zero values are the defaults.
type Preferences struct {
	Theme    string `json:"theme,omitempty"`        // "light", else dark
	UIFont   int    `json:"uiFontSize,omitempty"`   // 0 = 14
	CodeFont int    `json:"codeFontSize,omitempty"` // 0 = 13

	TimeoutMs      int    `json:"requestTimeoutMs,omitempty"` // 0 = none
	SkipTLSVerify  bool   `json:"skipTlsVerification,omitempty"`
	CAFile         string `json:"caCertificate,omitempty"`
	CAOnly         bool   `json:"ignoreDefaultCaCertificates,omitempty"`
	NoWindowsCerts bool   `json:"dontUseWindowsCertificates,omitempty"` // under WSL
	ProxyMode      string `json:"proxyMode,omitempty"`                  // "off" or "manual", else the system's
	ProxyURL       string `json:"proxyUrl,omitempty"`
	ProxyBypass    string `json:"proxyBypass,omitempty"`
	NoFollow       bool   `json:"dontFollowRedirects,omitempty"`

	NoUpdateCheck bool `json:"dontCheckForUpdates,omitempty"` // at start

	HistoryLimit int `json:"responseHistory,omitempty"` // responses kept per request; 0 = 20

	SignIn string `json:"oauthSignIn,omitempty"` // "system" browser, else a window of brugo's own

	Editor string `json:"editor,omitempty"` // command of the terminal version's external editor
}

// CookieFile is where the cookie jar is kept between runs, "" if nothing is persisted.
func (c *Config) CookieFile() string {
	if c.dir == "" {
		return ""
	}
	return filepath.Join(c.dir, "cookies.json")
}
