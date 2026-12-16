package httpx

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeStore stands in for Windows' certificate store: it trusts the test server, and counts
// how often it was read.
func fakeStore(t *testing.T, trusted *x509.Certificate, err error) *int {
	t.Helper()
	reads := new(int)
	was := windowsStore
	windowsStore = func() (*WindowsCerts, error) {
		*reads++
		if err != nil {
			return nil, err
		}
		store := &WindowsCerts{}
		if trusted != nil {
			store.Roots = append(store.Roots, trusted)
		}
		return store, nil
	}
	t.Cleanup(func() { windowsStore = was })
	return reads
}

func TestWindowsStoreVouchesForAnUnknownAuthority(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer s.Close()
	send := func(url string, o Options) error {
		_, err := Send(context.Background(), request(url), o)
		return err
	}

	// Without it the certificate is not trusted, and the store is not asked.
	reads := fakeStore(t, s.Certificate(), nil)
	if err := send(s.URL, Options{}); err == nil || !strings.Contains(err.Error(), "unknown authority") {
		t.Fatalf("not trusted by default: %v", err)
	}
	if *reads != 0 {
		t.Errorf("the store was read %d times without being wanted", *reads)
	}

	// With it, the store's roots are taken in when the usual ones don't know the authority.
	if err := send(s.URL, Options{WindowsCerts: true}); err != nil {
		t.Fatalf("the store trusts it: %v", err)
	}
	if *reads != 1 {
		t.Errorf("read %d times, want 1", *reads)
	}

	// A store that doesn't know it changes nothing, and the error stays the familiar one.
	fakeStore(t, nil, nil)
	if err := send(s.URL, Options{WindowsCerts: true}); err == nil || !strings.Contains(err.Error(), "unknown authority") {
		t.Errorf("not in the store either: %v", err)
	}

	// A store that can't be read is said so, beside the error.
	fakeStore(t, nil, errors.New("no powershell"))
	err := send(s.URL, Options{WindowsCerts: true})
	if err == nil || !strings.Contains(err.Error(), "unknown authority") || !strings.Contains(err.Error(), "Windows certificates") || !strings.Contains(err.Error(), "no powershell") {
		t.Errorf("unreadable store: %v", err)
	}
}

// Only the authority is taken from the store: the name and the dates are still checked.
func TestWindowsStoreDoesNotExcuseTheWrongName(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer s.Close()
	reads := fakeStore(t, s.Certificate(), nil)
	// The test certificate is for 127.0.0.1 and example.com, not for localhost.
	port := s.URL[strings.LastIndex(s.URL, ":"):]
	_, err := Send(context.Background(), request("https://localhost"+port), Options{WindowsCerts: true})
	if err == nil || !strings.Contains(err.Error(), "valid for") && !strings.Contains(err.Error(), "not localhost") {
		t.Fatalf("a certificate for another name was accepted or failed oddly: %v", err)
	}
	if *reads != 0 {
		t.Errorf("the store was read for a name that is wrong anyway")
	}
}

// serverOf is a TLS server with a certificate of its own: the ones httptest makes are all alike.
func serverOf(t *testing.T) *httptest.Server {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test " + t.Name()},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true, IsCA: true, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	s.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	s.StartTLS()
	t.Cleanup(s.Close)
	return s
}

// Trusting only the given file means just that.
func TestWindowsStoreIsLeftOutWhenOnlyTheFileIsTrusted(t *testing.T) {
	trusted, other := serverOf(t), serverOf(t)
	reads := fakeStore(t, other.Certificate(), nil) // the store knows the one the file doesn't
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pemBytes(trusted.Certificate()), 0o600); err != nil {
		t.Fatal(err)
	}
	o := Options{WindowsCerts: true, CACert: ca, ReplaceRoots: true}
	if _, err := Send(context.Background(), request(trusted.URL), o); err != nil {
		t.Fatalf("the file's own: %v", err)
	}
	if _, err := Send(context.Background(), request(other.URL), o); err == nil {
		t.Fatal("trusted something outside the file")
	}
	if *reads != 0 {
		t.Error("the store was read")
	}
}

func pemBytes(c *x509.Certificate) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.Raw})
}

func TestParseWindowsStore(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer s.Close()
	pemOf := func() string { return string(pemBytes(s.Certificate())) }
	out := "#roots\r\n" + strings.ReplaceAll(pemOf(), "\n", "\r\n") + "#intermediates\r\n" + pemOf() + pemOf()
	got, err := parseWindowsStore([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Roots) != 1 || len(got.Intermediates) != 2 {
		t.Errorf("roots %d, intermediates %d", len(got.Roots), len(got.Intermediates))
	}
	if _, err := parseWindowsStore([]byte("Access denied")); err == nil {
		t.Error("garbage was taken for a store")
	}
}
