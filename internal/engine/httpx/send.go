package httpx

import (
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
	"software.sslmate.com/src/go-pkcs12"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

const (
	userAgent    = "bruno-runtime/4.4.0"
	maxBody      = 256 << 20 // decompressed
	maxRedirects = 5
)

// Send sends it. An HTTP error status is a response, not an error.
func Send(ctx context.Context, r *model.HTTPRequest, o Options) (*model.HTTPResponse, error) {
	start := time.Now()
	timeout := r.TimeoutMs
	if timeout <= 0 {
		timeout = o.TimeoutMs
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
		defer cancel()
	}
	fail := func(err error) (*model.HTTPResponse, error) {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) && timeout > 0 {
			return nil, fmt.Errorf("timeout of %dms exceeded", timeout)
		}
		return nil, plain(err)
	}
	if o.Jar != nil {
		defer o.Jar.Flush()
	}

	u, err := url.Parse(r.URL)
	if err != nil {
		return nil, plain(err)
	}
	limit := o.MaxRedirects
	if limit <= 0 {
		limit = maxRedirects
	}
	if r.MaxRedirects != nil {
		limit = max(0, *r.MaxRedirects)
	}
	method, body := r.Method, r.Body
	headers := requestHeaders(r)
	for hop := 0; ; hop++ {
		if u.Scheme != "http" && u.Scheme != "https" {
			return nil, fmt.Errorf("unsupported protocol %q", u.Scheme)
		}
		transport, done, err := o.transport(u)
		if err != nil {
			return nil, err
		}
		var reader io.Reader
		if len(body) > 0 {
			reader = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
		if err != nil {
			return nil, plain(err)
		}
		req.Header = headers.Clone()
		if host := req.Header.Get("Host"); host != "" {
			req.Host = host
		}
		addCookies(req.Header, u, o.Jar)
		resp, err := transport.RoundTrip(withUserInfo(req))
		if err != nil {
			done()
			return fail(err)
		}
		if o.Jar != nil {
			o.Jar.SetCookies(u, resp.Header.Values("Set-Cookie"))
		}

		next := redirect(u, resp)
		if next != nil && !o.NoRedirects && hop < limit {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			done()
			if resp.StatusCode <= 303 && method != "HEAD" {
				method, body = "GET", nil
				headers.Del("Content-Type")
				headers.Del("Content-Length")
			}
			if !sameOrigin(u, next) {
				for _, name := range []string{"Authorization", "Proxy-Authorization", "Cookie", "Host"} {
					headers.Del(name)
				}
			}
			u = next
			continue
		}

		out := &model.HTTPResponse{
			Status:     resp.StatusCode,
			StatusText: strings.TrimSpace(strings.TrimPrefix(resp.Status, fmt.Sprint(resp.StatusCode))),
			URL:        u.String(),
		}
		decoded := false
		if isEventStream(resp.Header) {
			var stopped bool
			out.Body, decoded, stopped, err = readEvents(resp, method, o.OnEvent, ctx.Done())
			if stopped {
				_, failure := fail(ctx.Err())
				if out.Stopped = "cancelled"; !errors.Is(failure, context.Canceled) {
					out.Stopped = failure.Error()
				}
			}
		} else {
			out.Body, decoded, err = readBody(resp, method)
		}
		resp.Body.Close()
		done()
		if err != nil {
			return fail(err)
		}
		if decoded {
			resp.Header.Del("Content-Encoding")
		}
		out.Headers = responseHeaders(resp)
		out.DurationMs = float64(time.Since(start).Microseconds()) / 1000
		return out, nil
	}
}

// plain drops the URL from an error, as it can carry keys and tokens.
func plain(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

func requestHeaders(r *model.HTTPRequest) http.Header {
	h := http.Header{}
	for _, kv := range r.Headers {
		if kv.Name == "" || strings.EqualFold(kv.Name, "content-length") {
			continue
		}
		h.Add(strings.TrimSpace(kv.Name), strings.TrimSpace(text(kv.Value)))
	}
	for name, value := range map[string]string{
		"Accept":          "application/json, text/plain, */*",
		"Accept-Encoding": "gzip, deflate, br, zstd",
		"User-Agent":      userAgent,
	} {
		removed := slices.ContainsFunc(r.RemovedHeaders, func(n string) bool { return strings.EqualFold(n, name) })
		if _, ok := h[name]; !ok && !removed {
			h.Set(name, value)
		} else if !ok && name == "User-Agent" {
			h.Set(name, "") // or net/http adds its own
		}
	}
	return h
}

// withUserInfo turns user:password@host into basic auth.
func withUserInfo(req *http.Request) *http.Request {
	if info := req.URL.User; info != nil && req.Header.Get("Authorization") == "" {
		password, _ := info.Password()
		req.SetBasicAuth(info.Username(), password)
	}
	return req
}

func addCookies(h http.Header, u *url.URL, jar *Jar) {
	if jar == nil {
		return
	}
	stored := jar.header(u)
	if stored == "" {
		return
	}
	var names []string
	values := map[string]string{}
	for _, list := range []string{strings.Join(h.Values("Cookie"), "; "), stored} {
		for _, pair := range strings.Split(list, ";") {
			name, value, _ := strings.Cut(pair, "=")
			if name = strings.TrimSpace(name); name == "" {
				continue
			}
			if _, ok := values[name]; !ok {
				names = append(names, name)
			}
			values[name] = strings.TrimSpace(value)
		}
	}
	for i, name := range names {
		names[i] = name + "=" + values[name]
	}
	h.Set("Cookie", strings.Join(names, "; "))
}

func redirect(from *url.URL, resp *http.Response) *url.URL {
	switch resp.StatusCode {
	case 301, 302, 303, 307, 308:
		if to, err := url.Parse(resp.Header.Get("Location")); err == nil && resp.Header.Get("Location") != "" {
			return from.ResolveReference(to)
		}
	}
	return nil
}

func sameOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if u.Scheme == "https" || u.Scheme == "wss" {
			return "443"
		}
		return "80"
	}
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

// readBody reads and decompresses, keeping only the decompressed bytes.
func readBody(resp *http.Response, method string) ([]byte, bool, error) {
	r, decoded, closeDecoder, err := decoder(resp, method)
	if err != nil || r == nil {
		return nil, false, err
	}
	defer closeDecoder()
	var buf bytes.Buffer
	if n := resp.ContentLength; !decoded && n > 0 && n <= maxBody {
		buf.Grow(int(n) + bytes.MinRead)
	}
	if _, err := buf.ReadFrom(io.LimitReader(r, maxBody+1)); err != nil {
		return nil, false, err
	}
	if buf.Len() > maxBody {
		return nil, false, fmt.Errorf("the response is over %d MB", maxBody>>20)
	}
	return buf.Bytes(), decoded, nil
}

// decoder is the body as it was before the server compressed it. A nil reader is an empty body.
func decoder(resp *http.Response, method string) (r io.Reader, decoded bool, done func(), err error) {
	r, done = resp.Body, func() {}
	if method != "HEAD" && resp.StatusCode != 204 && resp.StatusCode != 304 {
		encodings := strings.Split(resp.Header.Get("Content-Encoding"), ",")
		slices.Reverse(encodings)
		for _, e := range encodings {
			e = strings.ToLower(strings.TrimSpace(e))
			if e != "gzip" && e != "x-gzip" && e != "deflate" && e != "br" && e != "zstd" {
				if e == "" || e == "identity" {
					continue
				}
				break // not one we know: hand over what there is
			}
			in := bufio.NewReader(r)
			if _, err := in.Peek(1); err == io.EOF {
				return nil, false, done, nil
			}
			switch e {
			case "gzip", "x-gzip":
				r, err = gzip.NewReader(in)
			case "deflate":
				// Meant to be zlib; some servers send the bare stream.
				if h, _ := in.Peek(2); len(h) == 2 && h[0]&0x0f == 8 && (int(h[0])<<8|int(h[1]))%31 == 0 {
					r, err = zlib.NewReader(in)
				} else {
					r = flate.NewReader(in)
				}
			case "br":
				r = brotli.NewReader(in)
			case "zstd":
				var z *zstd.Decoder
				z, err = zstd.NewReader(in, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(64<<20))
				if err == nil {
					r, done = z, z.Close
				}
			}
			if err != nil {
				return nil, false, done, fmt.Errorf("could not decompress the response: %w", err)
			}
			decoded = true
		}
	}
	return r, decoded, done, nil
}

func responseHeaders(resp *http.Response) []model.KV {
	h := resp.Header
	if len(resp.TransferEncoding) > 0 {
		h.Set("Transfer-Encoding", strings.Join(resp.TransferEncoding, ", "))
	}
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	slices.Sort(names)
	var out []model.KV
	for _, name := range names {
		for _, v := range h[name] {
			out = append(out, model.KV{Name: strings.ToLower(name), Value: v, Enabled: true})
		}
	}
	return out
}

// newTransport is a connection setup for one URL: its certificate and proxy.
func newTransport(u *url.URL, o Options) (*http.Transport, error) {
	config, err := tlsConfig(u, o)
	if err != nil {
		return nil, err
	}
	proxy, err := proxyFunc(o)
	if err != nil {
		return nil, err
	}
	return &http.Transport{
		Proxy:              proxy,
		TLSClientConfig:    config,
		DisableCompression: true,
	}, nil
}

func certMatches(domain string, u *url.URL) bool {
	if domain == "" {
		return false
	}
	pattern := `^(https:\/\/|grpc:\/\/|grpcs:\/\/|ws:\/\/|wss:\/\/)?` +
		strings.ReplaceAll(regexp.QuoteMeta(domain), `\*`, `.*`)
	re, err := regexp.Compile(pattern)
	return err == nil && re.MatchString(u.String())
}

func tlsConfig(u *url.URL, o Options) (*tls.Config, error) {
	config := &tls.Config{InsecureSkipVerify: o.Insecure}
	var base *x509.CertPool // nil: the system's
	if o.CACert != "" && !o.Insecure {
		data, err := os.ReadFile(o.CACert)
		if err != nil {
			return nil, fmt.Errorf("CA certificate: %w", err)
		}
		pool := x509.NewCertPool()
		if !o.ReplaceRoots {
			if system, err := x509.SystemCertPool(); err == nil {
				pool = system
			}
		}
		if !pool.AppendCertsFromPEM(data) {
			return nil, errors.New("CA certificate: no certificate in the file")
		}
		config.RootCAs, base = pool, pool
	}
	if o.WindowsCerts && !o.Insecure && !o.ReplaceRoots {
		// The checking is done here, to the standard library's rules, so that the store is
		// read only for a server the usual roots turn down.
		config.InsecureSkipVerify = true
		config.VerifyConnection = verifyWithWindows(base)
	}
	for _, c := range o.ClientCerts {
		if !certMatches(c.Domain, u) {
			continue
		}
		cert, err := loadCert(c)
		if err != nil {
			return nil, fmt.Errorf("client certificate: %w", err)
		}
		config.Certificates = []tls.Certificate{cert}
		break
	}
	return config, nil
}

func loadCert(c ClientCert) (tls.Certificate, error) {
	var none tls.Certificate
	if c.PfxPath != "" {
		data, err := os.ReadFile(c.PfxPath)
		if err != nil {
			return none, err
		}
		key, leaf, chain, err := pkcs12.DecodeChain(data, c.Passphrase)
		if err != nil {
			return none, err
		}
		cert := tls.Certificate{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf}
		for _, ca := range chain {
			cert.Certificate = append(cert.Certificate, ca.Raw)
		}
		return cert, nil
	}
	certPEM, err := os.ReadFile(c.CertPath)
	if err != nil {
		return none, err
	}
	keyPEM, err := os.ReadFile(c.KeyPath)
	if err != nil {
		return none, err
	}
	// An old-style encrypted key is opened here; PKCS#8 encryption is not supported.
	if block, _ := pem.Decode(keyPEM); block != nil && c.Passphrase != "" && x509.IsEncryptedPEMBlock(block) {
		der, err := x509.DecryptPEMBlock(block, []byte(c.Passphrase))
		if err != nil {
			return none, err
		}
		keyPEM = pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: der})
	}
	return tls.X509KeyPair(certPEM, keyPEM)
}
