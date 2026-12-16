// Package httpx builds and sends requests.
package httpx

type ClientCert struct {
	// The paths are absolute, or relative to the process's folder: the caller resolves them.
	Domain, CertPath, KeyPath, PfxPath, Passphrase string
}

type Options struct {
	Insecure     bool   // don't verify certificates
	CACert       string // extra roots, a PEM file
	ReplaceRoots bool   // trust only CACert
	// WindowsCerts also trusts what Windows' certificate store does, for a server whose
	// authority the other roots don't know. It matters under WSL only.
	WindowsCerts bool
	ProxyMode    string // "off" | "system" | "manual"
	ProxyURL     string // for manual, credentials included
	NoProxy      string
	TimeoutMs    int
	NoRedirects  bool
	MaxRedirects int
	ClientCerts  []ClientCert
	Jar          *Jar   // nil: no cookies
	Conns        *Conns // nil: a connection of its own for every request
	// OnEvent is told of each server-sent event as it arrives.
	OnEvent func(SSEEvent)
}
