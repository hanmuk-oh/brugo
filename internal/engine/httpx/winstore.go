package httpx

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/hanmuk-oh/brugo/internal/desktop"
)

// Linux under Windows doesn't see the certificates Windows trusts: a company's own authority,
// say, that the Windows apps all accept. With Options.WindowsCerts, a server whose authority
// the usual roots don't know is checked once more against Windows' certificate store.

// WindowsCerts are the certificates Windows trusts.
type WindowsCerts struct {
	Roots, Intermediates []*x509.Certificate
}

// windowsStore reads the store; tests replace it.
var windowsStore = cachedWindowsStore

var (
	storeMu   sync.Mutex
	storeRead bool
	storeCert *WindowsCerts
	storeErr  error
)

// cachedWindowsStore reads the store the first time it is needed: that takes a second.
func cachedWindowsStore() (*WindowsCerts, error) {
	storeMu.Lock()
	defer storeMu.Unlock()
	if !storeRead {
		storeCert, storeErr = exportWindowsStore()
		storeRead = true
	}
	return storeCert, storeErr
}

// exportScript prints the trusted roots and then the intermediate authorities, as PEM.
const exportScript = `$ErrorActionPreference = 'SilentlyContinue'
function pem($c) { '-----BEGIN CERTIFICATE-----'; [Convert]::ToBase64String($c.RawData, 'InsertLineBreaks'); '-----END CERTIFICATE-----' }
'#roots'
Get-ChildItem Cert:\LocalMachine\Root, Cert:\CurrentUser\Root, Cert:\LocalMachine\AuthRoot | ForEach-Object { pem $_ }
'#intermediates'
Get-ChildItem Cert:\LocalMachine\CA, Cert:\CurrentUser\CA | ForEach-Object { pem $_ }
`

func exportWindowsStore() (*WindowsCerts, error) {
	if !desktop.OnWSL() {
		return nil, errors.New("not running under WSL")
	}
	ps, err := exec.LookPath("powershell.exe")
	if err != nil {
		return nil, errors.New("powershell.exe was not found")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ps, "-NoProfile", "-NonInteractive", "-Command", exportScript).Output()
	if err != nil {
		return nil, fmt.Errorf("powershell.exe: %w", err)
	}
	return parseWindowsStore(out)
}

// parseWindowsStore reads what exportScript printed.
func parseWindowsStore(out []byte) (*WindowsCerts, error) {
	text := strings.ReplaceAll(string(out), "\r", "")
	store := &WindowsCerts{}
	section := ""
	var block strings.Builder
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "#roots" || line == "#intermediates":
			section = line
		case line == "" || section == "":
		default:
			block.WriteString(line + "\n")
			if !strings.HasPrefix(line, "-----END") {
				continue
			}
			der, _ := pem.Decode([]byte(block.String()))
			block.Reset()
			if der == nil {
				continue
			}
			c, err := x509.ParseCertificate(der.Bytes)
			if err != nil {
				continue
			}
			if section == "#roots" {
				store.Roots = append(store.Roots, c)
			} else {
				store.Intermediates = append(store.Intermediates, c)
			}
		}
	}
	if len(store.Roots) == 0 {
		return nil, errors.New("it listed no certificates")
	}
	return store, nil
}

// verifyWithWindows checks the server's certificate against base (nil: the system's roots),
// and when the authority is unknown, against Windows' store too. Anything else wrong with it
// is reported as the standard library would.
func verifyWithWindows(base *x509.CertPool) func(tls.ConnectionState) error {
	return func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return errors.New("the server sent no certificate")
		}
		leaf := cs.PeerCertificates[0]
		inter := x509.NewCertPool()
		for _, c := range cs.PeerCertificates[1:] {
			inter.AddCert(c)
		}
		opts := x509.VerifyOptions{Roots: base, Intermediates: inter, DNSName: cs.ServerName}
		_, err := leaf.Verify(opts)
		var unknown x509.UnknownAuthorityError
		if err == nil || !errors.As(err, &unknown) {
			return err
		}
		store, serr := windowsStore()
		if serr != nil {
			return fmt.Errorf("%w (the Windows certificates could not be read: %v)", err, serr)
		}
		roots := base
		if roots == nil {
			roots, _ = x509.SystemCertPool()
		}
		if roots = roots.Clone(); roots == nil {
			roots = x509.NewCertPool()
		}
		for _, c := range store.Roots {
			roots.AddCert(c)
		}
		for _, c := range store.Intermediates {
			inter.AddCert(c)
		}
		opts.Roots = roots
		if _, err2 := leaf.Verify(opts); err2 != nil {
			return err // the familiar message
		}
		return nil
	}
}
