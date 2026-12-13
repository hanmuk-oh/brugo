package httpx

import (
	"compress/gzip"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/coder/websocket"
	"github.com/klauspost/compress/zstd"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

func vars() *model.Scopes {
	return &model.Scopes{
		Process: map[string]string{"TOKEN": "p1"},
		Env:     map[string]any{"host": "example.com", "t": "{{process.env.TOKEN}}", "n": float64(5), "a": "env"},
		Runtime: map[string]any{"a": "run", "obj": map[string]any{"k": []any{"x", map[string]any{"z": "deep"}}},
			"name": "{{a}}!", "loop": "{{loop}}", "q": `say "hi"`},
	}
}

func TestInterpolate(t *testing.T) {
	v := vars()
	for in, want := range map[string]string{
		"{{host}}/{{a}}":              "example.com/run",
		"{{t}} {{process.env.TOKEN}}": "p1 p1",
		"{{obj.k[1].z}} {{n}}":        "deep 5",
		"{{name}}":                    "run!",
		"{{loop}} {{nope}} {{$no}}":   "{{loop}} {{nope}} {{$no}}",
		"{{obj}}":                     `{"k":["x",{"z":"deep"}]}`,
	} {
		if got := v.Interpolate(in); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
	for _, name := range model.DynamicNames() {
		if got := v.Interpolate("{{$" + name + "}}"); got == "" || strings.Contains(got, "{{") {
			t.Errorf("$%s gave %q", name, got)
		}
	}
}

func str(s string) *string { return &s }

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "f.txt"), []byte("FILE"), 0o600)
	r := &model.Request{Method: "post", URL: "{{host}}/u/:id/x?q=a b&z=%20",
		Params:  []model.KV{{Name: "id", Value: "{{n}}", Type: "path", Enabled: true}},
		Headers: []model.KV{{Name: "X-A", Value: "{{a}}", Enabled: true}, {Name: "off", Value: "1"}},
		Auth:    model.Auth{Mode: "apikey", APIKey: map[string]any{"key": "k", "value": "v v", "placement": "queryparams"}},
		Body:    model.Body{Mode: "json", JSON: str("{\n// c\n\"s\":\"{{a}}//not\"}")},
	}
	got, err := Build(r, vars(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Method != "POST" || got.URL != "http://example.com/u/5/x?q=a%20b&z=%20&k=v+v" {
		t.Error(got.Method, got.URL)
	}
	if string(got.Body) != "{\n\n\"s\":\"run//not\"}" {
		t.Errorf("body %q", got.Body)
	}
	if ct, _ := header(got, "content-type"); ct != "application/json" || len(got.Headers) != 2 {
		t.Error(got.Headers)
	}
	if u := EncodeURL("http://h:1/a b/%41?x=%20&y=a#b"); u != "http://h:1/a%20b/A?x=%2520&y=a%23b" {
		t.Error(u)
	}

	r = &model.Request{URL: "http://h", Body: model.Body{Mode: "graphql",
		GraphQL: &model.GraphQL{Query: "{a}", Variables: `{"v":"{{a}}"}`}}}
	got, err = Build(r, vars(), dir)
	if err != nil || string(got.Body) != `{"query":"{a}","variables":{"v":"run"}}` {
		t.Error(err, string(got.Body))
	}
	r.Body = model.Body{Mode: "formUrlEncoded", FormURLEncoded: []model.KV{{Name: "a b", Value: "{{q}}", Enabled: true}}}
	got, _ = Build(r, vars(), dir)
	if string(got.Body) != "a+b=say+%22hi%22" {
		t.Error(string(got.Body))
	}
	r.Body = model.Body{Mode: "file", File: []model.FileRef{{FilePath: "f.txt", ContentType: "text/x", Selected: true}}}
	got, _ = Build(r, vars(), dir)
	if ct, _ := header(got, "content-type"); ct != "text/x" || string(got.Body) != "FILE" {
		t.Error(ct, string(got.Body))
	}
	r.Body = model.Body{Mode: "multipartForm", MultipartForm: []model.KV{
		{Name: "t", Value: "{{a}}", Type: "text", Enabled: true},
		{Name: "f", Value: []any{"f.txt"}, Type: "file", Enabled: true},
	}}
	got, err = Build(r, vars(), dir)
	if err != nil {
		t.Fatal(err)
	}
	ct, _ := header(got, "content-type")
	req := httptest.NewRequest("POST", "/", strings.NewReader(string(got.Body)))
	req.Header.Set("Content-Type", ct)
	if req.FormValue("t") != "run" {
		t.Error(ct, string(got.Body))
	}
	f, h, err := req.FormFile("f")
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := io.ReadAll(f); string(data) != "FILE" || h.Filename != "f.txt" {
		t.Error(h.Filename, string(data))
	}
}

func request(url string) *model.HTTPRequest { return &model.HTTPRequest{Method: "GET", URL: url} }

func TestDecompression(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e := r.URL.Query().Get("e")
		w.Header().Set("Content-Encoding", e)
		var c io.WriteCloser
		switch e {
		case "gzip":
			c = gzip.NewWriter(w)
		case "deflate":
			c = zlib.NewWriter(w)
		case "br":
			c = brotli.NewWriter(w)
		case "zstd":
			c, _ = zstd.NewWriter(w)
		}
		c.Write([]byte("hello hello"))
		c.Close()
	}))
	defer s.Close()
	for _, e := range []string{"gzip", "deflate", "br", "zstd"} {
		got, err := Send(context.Background(), request(s.URL+"?e="+e), Options{})
		if err != nil || string(got.Body) != "hello hello" || got.StatusText != "OK" {
			t.Error(e, err, got)
		}
	}
}

func TestRedirectAuthCookiesTimeout(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.Method+" auth="+r.Header.Get("Authorization")+" cookie="+r.Header.Get("Cookie"))
	}))
	defer other.Close()
	var first *httptest.Server
	first = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/away":
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "1", Path: "/"})
			http.Redirect(w, r, other.URL, 302)
		case "/here":
			http.Redirect(w, r, "/echo", 307)
		case "/echo":
			b, _ := io.ReadAll(r.Body)
			io.WriteString(w, r.Method+" "+r.Header.Get("Authorization")+" "+r.Header.Get("Cookie")+" "+string(b))
		case "/slow":
			time.Sleep(200 * time.Millisecond)
		}
	}))
	defer first.Close()
	path := filepath.Join(t.TempDir(), "cookies.json")
	jar, _ := OpenJar(path)
	o := Options{Jar: jar}
	r := &model.HTTPRequest{Method: "POST", URL: first.URL + "/away", Body: []byte("b"),
		Headers: []model.KV{{Name: "authorization", Value: "secret"}, {Name: "Cookie", Value: "mine=1"}}}
	got, err := Send(context.Background(), r, o)
	// The jar's cookie goes to the same host on another port, as cookies do; Authorization does not.
	if err != nil || string(got.Body) != "GET auth= cookie=s=1" {
		t.Error(err, string(got.Body))
	}
	r.URL = first.URL + "/here"
	got, _ = Send(context.Background(), r, o)
	if string(got.Body) != "POST secret mine=1; s=1 b" || !strings.HasSuffix(got.URL, "/echo") {
		t.Error(string(got.Body), got.URL)
	}
	got, _ = Send(context.Background(), r, Options{NoRedirects: true})
	if got.Status != 307 {
		t.Error(got.Status)
	}
	slow := request(first.URL + "/slow?key=secret")
	slow.TimeoutMs = 20
	if _, err := Send(context.Background(), slow, o); err == nil || err.Error() != "timeout of 20ms exceeded" {
		t.Error(err)
	}
	again, err := OpenJar(path)
	if err != nil || len(again.List()) != 1 || again.List()[0].Name != "s" {
		t.Error(err, again.List())
	}
}

func TestJar(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cookies.json")
	// As tough-cookie writes it.
	os.WriteFile(path, []byte(`[{"key":"a","value":"1","domain":"x.com","path":"/","hostOnly":false,"creation":"2026-01-01T00:00:00.000Z","lastAccessed":"2026-01-01T00:00:00.000Z"}]`), 0o600)
	j, err := OpenJar(path)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse("https://api.x.com/p/q")
	if j.header(u) != "a=1" {
		t.Error(j.header(u))
	}
	j.SetCookies(u, []string{"bad=1; Domain=com", "other=1; Domain=y.com", "h=2; Secure", "a=; Max-Age=0; Domain=x.com; Path=/"})
	if j.header(u) != "h=2" {
		t.Error(j.header(u))
	}
	c := Cookie{Name: "n", Value: "v", Domain: ".Y.com", Expires: "2099-01-01T00:00:00Z"}
	if err := j.Save(c, nil); err != nil {
		t.Fatal(err)
	}
	list := j.List()
	if len(list) != 2 || list[1].Domain != "y.com" || list[1].Path != "/" {
		t.Fatal(list)
	}
	j.Delete(list[0])
	j.Clear("y.com")
	if len(j.List()) != 0 {
		t.Error(j.List())
	}
	j.Save(c, nil)
	j.Clear("")
	if data, _ := os.ReadFile(path); string(data) != "[]" {
		t.Error(string(data))
	}
}

func TestOAuth(t *testing.T) {
	var challenge string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		out := map[string]any{"access_token": "t-" + r.Form.Get("grant_type"), "expires_in": 3600}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != challenge || r.Form.Get("code") != "c" || r.Form.Get("client_id") != "id" {
				w.WriteHeader(400)
				out = map[string]any{"error": "invalid_grant"}
			}
			out["refresh_token"] = "r"
		case "client_credentials":
			if u, p, _ := r.BasicAuth(); u != "id" || p != "sec" {
				w.WriteHeader(401)
			}
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer s.Close()
	ctx, store := context.Background(), NewTokenStore()

	cc := ParseOAuthConfig(map[string]any{"grantType": "client_credentials", "accessTokenUrl": "{{u}}",
		"clientId": "id", "clientSecret": "sec", "credentialsId": "c1"}, &model.Scopes{Env: map[string]any{"u": s.URL}})
	got, warning := store.Token(ctx, "root", cc, Options{})
	if got != "t-client_credentials" || warning != "" || store.Variables("root")["$oauth2.c1.access_token"] != got {
		t.Fatal(got, warning)
	}
	r := request("http://h/?a=1")
	cc.TokenHeaderPrefix = "Bearer"
	ApplyToken(r, cc, got)
	if v, _ := header(r, "authorization"); v != "Bearer "+got {
		t.Error(v)
	}

	code := ParseOAuthConfig(map[string]any{"grantType": "authorization_code", "accessTokenUrl": s.URL,
		"authorizationUrl": "http://auth.invalid/a", "clientId": "id", "pkce": true, "state": "s", "credentialsId": "c2"}, nil)
	l, err := Listen("")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	flow, err := l.Authorize(code)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(flow.URL)
	challenge = u.Query().Get("code_challenge")
	back := l.Redirect + "?code=c&state=" + url.QueryEscape(flow.State)
	if !flow.Matches(back) {
		t.Error("no match")
	}
	if _, err := flow.Code(l.Redirect + "?code=c&state=x"); err == nil {
		t.Error("state not checked")
	}
	go http.Get(back)
	value, err := l.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Exchange(ctx, "root", flow, value, Options{}); err != nil {
		t.Fatal(err)
	}
	if st := store.Status("root", code); !st.Refreshable || st.AccessToken != "t-authorization_code" || st.ExpiresAt == 0 {
		t.Error(st)
	}
	if err := store.Refresh(ctx, "root", code, Options{}); err != nil {
		t.Fatal(err)
	}
	if st := store.Status("root", code); !st.Refreshable || st.AccessToken != "t-refresh_token" {
		t.Error(st)
	}
	store.Clear("root", code)
	if _, warning := store.Token(ctx, "root", code, Options{}); warning == "" {
		t.Error("no warning")
	}
}

func TestTLSAndProxy(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer s.Close()
	if _, err := Send(context.Background(), request(s.URL), Options{}); err == nil {
		t.Error("certificate not verified")
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0o600)
	for _, o := range []Options{{Insecure: true}, {CACert: ca, ReplaceRoots: true}} {
		if _, err := Send(context.Background(), request(s.URL), o); err != nil {
			t.Error(err)
		}
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "via "+r.URL.Host+" "+r.Header.Get("Proxy-Authorization"))
	}))
	defer proxy.Close()
	o := Options{ProxyMode: "manual", ProxyURL: strings.Replace(proxy.URL, "//", "//u:p@", 1), NoProxy: "skip.invalid"}
	got, err := Send(context.Background(), request("http://target.invalid/x"), o)
	if err != nil || string(got.Body) != "via target.invalid Basic dTpw" {
		t.Error(err, got)
	}
	for host, want := range map[string]bool{"skip.invalid": true, "a.skip.invalid": true, "xskip.invalid": false} {
		if got := bypassed(o.NoProxy, &url.URL{Scheme: "http", Host: host}); got != want {
			t.Error(host, got)
		}
	}
}

func TestWebSocket(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"p"}})
		if err != nil {
			return
		}
		c.Write(r.Context(), websocket.MessageText, []byte(r.Header.Get("X-A")))
		c.Close(websocket.StatusNormalClosure, "")
	}))
	defer s.Close()
	r := request("ws" + strings.TrimPrefix(s.URL, "http"))
	r.Headers = []model.KV{{Name: "X-A", Value: "1"}, {Name: "Sec-WebSocket-Protocol", Value: "p"}}
	c, _, err := DialWebSocket(context.Background(), r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_, data, err := c.Read(context.Background())
	if err != nil || string(data) != "1" || c.Subprotocol() != "p" {
		t.Error(err, string(data))
	}
}
