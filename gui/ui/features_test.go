package ui

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// saveAll saves the current page and waits for the write.
func (h *harness) saveNow(t *testing.T) {
	t.Helper()
	h.frame()
	h.press("S", key.ModShortcut)
	h.u.waitOps()
	h.frame()
}

func (h *harness) sendNow(t *testing.T, rel string) *runner.Result {
	t.Helper()
	delete(h.u.results, rel)
	h.u.Run(rel, false)
	h.u.WaitRun()
	h.frame()
	r := h.u.results[rel]
	if r == nil {
		t.Fatalf("no result: %s\n%s", h.u.summary, h.u.log)
	}
	return r
}

// showSection selects a section of the page by id.
func (h *harness) showSection(t *testing.T, p *page, id string) {
	t.Helper()
	for i, s := range sections(p.draft) {
		if s.id == id {
			p.section = i
			h.frame()
			h.frame()
			return
		}
	}
	t.Fatalf("no section %q", id)
}

func TestCollectionPresets(t *testing.T) {
	h := liveHarness(t)
	u := h.u
	file := filepath.Join(u.col.Root, "opencollection.yml")
	src := read(t, file)
	src = strings.Replace(src, "info:\n", "# keep this comment\ninfo:\n  summary: kept-summary\n", 1) +
		"other-tool:\n  keep: kept-value\n"
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	p := h.open(t, collectionSel)
	d := p.draft
	for _, s := range sections(d) {
		h.showSection(t, p, s.id)
	}
	if d.refreshDirty(); d.dirty {
		t.Fatal("looking through the settings must not mark them unsaved")
	}
	d.col.presetType = "graphql"
	d.col.baseURL.SetText("http://api.invalid/graphql")
	h.saveNow(t)
	if d.refreshDirty(); d.dirty {
		t.Fatalf("still dirty: %s", u.summary)
	}
	got := read(t, file)
	for _, want := range []string{"# keep this comment", "kept-summary", "kept-value", "presets:", "type: graphql", "url: http://api.invalid/graphql"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}

	u.newRequest("")
	h.u.waitOps()
	if u.create.typ != "graphql-request" {
		t.Errorf("dialog preselects %q", u.create.typ)
	}
	h.answer("Preset")
	n := h.open(t, "Preset.yml").draft
	if n.typ != "graphql-request" || n.method != "POST" || n.url.Text() != "http://api.invalid/graphql" {
		t.Fatalf("preset request: %s %s %s", n.typ, n.method, n.url.Text())
	}
	// A type picked in the dialog wins; the base URL still applies.
	u.newRequest("")
	u.create.typ, u.create.method, u.create.picked = "http-request", "PUT", true
	h.answer("Picked")
	n = h.open(t, "Picked.yml").draft
	if n.typ != "http-request" || n.method != "PUT" || n.url.Text() != "http://api.invalid/graphql" {
		t.Fatalf("picked request: %s %s %s", n.typ, n.method, n.url.Text())
	}

	// Clearing them removes the block and nothing else.
	d = h.open(t, collectionSel).draft
	d.col.presetType = ""
	d.col.baseURL.SetText("")
	h.saveNow(t)
	got = read(t, file)
	if strings.Contains(got, "presets") || !strings.Contains(got, "kept-value") {
		t.Errorf("cleared presets:\n%s", got)
	}
}

func TestCollectionProxyIsUsed(t *testing.T) {
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "proxied "+r.URL.String()+" "+r.Header.Get("Proxy-Authorization"))
	}))
	defer proxy.Close()
	h, p := newLiveRequest(t)
	u := h.u
	p.draft.url.SetText("http://nowhere.invalid/thing")
	h.saveNow(t)

	d := h.open(t, collectionSel).draft
	c := d.col
	c.proxyMode = "on"
	host, port, _ := strings.Cut(strings.TrimPrefix(proxy.URL, "http://"), ":")
	c.host.SetText(host)
	c.port.SetText(port)
	c.auth.Value = true
	c.user.SetText("ann")
	c.password.SetText("pw")
	h.saveNow(t)
	if r := h.sendNow(t, "Ping.yml"); r.Body != "proxied http://nowhere.invalid/thing Basic YW5uOnB3" {
		t.Fatalf("through the proxy: %q %s\n%s", r.Body, r.Error, read(t, u.col.Root, "opencollection.yml"))
	}

	c.proxyMode = "off"
	h.saveNow(t)
	if r := h.sendNow(t, "Ping.yml"); r.Error == "" {
		t.Fatalf("with no proxy the host can't resolve: %q", r.Body)
	}
}

func TestClientCertificateIsUsed(t *testing.T) {
	dir := t.TempDir()
	clientKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "brugo-client"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &clientKey.PublicKey, clientKey)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, r.TLS.PeerCertificates[0].Subject.CommonName)
	}))
	srv.TLS = &tls.Config{ClientAuth: tls.RequireAnyClientCert}
	srv.StartTLS()
	defer srv.Close()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NODE_EXTRA_CA_CERTS", ca)

	h, p := newLiveRequest(t)
	u := h.u
	p.draft.url.SetText(srv.URL)
	h.saveNow(t)
	for name, block := range map[string]*pem.Block{
		"client.crt": {Type: "CERTIFICATE", Bytes: der},
		"client.key": {Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(clientKey)},
	} {
		if err := os.WriteFile(filepath.Join(u.col.Root, name), pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cp := h.open(t, collectionSel)
	u.pathPicker = func(_ bool, done func(string)) { done(filepath.Join(u.col.Root, "client.crt")) }
	h.showSection(t, cp, "certs")
	cert := newCertRow(nil)
	cert.domain.SetText("127.0.0.1")
	cert.cert.SetText("client.crt")
	cert.key.SetText("client.key")
	cp.draft.col.certs = append(cp.draft.col.certs, cert)
	cp.draft.col.protos = append(cp.draft.col.protos, newPathRow(map[string]any{"path": "a.proto"}))
	off := newPathRow(map[string]any{"path": "protos"})
	off.on.Value = false
	cp.draft.col.imports = append(cp.draft.col.imports, off)
	h.saveNow(t)
	if r := h.sendNow(t, "Ping.yml"); r.Body != "brugo-client" {
		t.Fatalf("client cert: %q %s\n%s", r.Body, r.Error, read(t, u.col.Root, "opencollection.yml"))
	}
	u.pages = nil
	c := h.open(t, collectionSel).draft.col
	if len(c.certs) != 1 || c.certs[0].key.Text() != "client.key" || len(c.protos) != 1 || len(c.imports) != 1 || c.imports[0].on.Value {
		t.Fatalf("reloaded: %+v\n%s", c.snapshots(), read(t, u.col.Root, "opencollection.yml"))
	}
}

func TestBruCollectionSettings(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(filepath.Join(root, "bruno.json"), []byte(`{"version":"1","name":"Old","type":"collection","custom":{"keep":1},
"proxy":{"enabled":false,"protocol":"http","hostname":"old","port":1,"auth":{"enabled":false,"username":"","password":""}}}`), 0o644)
	h := liveHarness(t)
	u := h.u
	u.Open(root)
	h.frame()
	p := h.open(t, collectionSel)
	d := p.draft
	if d.col.proxyMode != "off" || d.col.host.Text() != "old" {
		t.Fatalf("older proxy layout: %s %s", d.col.proxyMode, d.col.host.Text())
	}
	d.col.baseURL.SetText("http://base")
	h.saveNow(t)
	got := read(t, root, "bruno.json")
	if !strings.Contains(got, `"enabled": false`) || !strings.Contains(got, `"custom"`) || !strings.Contains(got, "http://base") {
		t.Fatalf("untouched parts must stay: %s", got)
	}
	d.col.proxyMode = "inherit"
	h.saveNow(t)
	got = read(t, root, "bruno.json")
	if strings.Contains(got, `"enabled": false`) || !strings.Contains(got, `"inherit": true`) || !strings.Contains(got, `"hostname": "old"`) {
		t.Fatalf("edited proxy uses the current layout: %s", got)
	}
	u.newRequest("")
	h.answer("R")
	if n := h.open(t, "R.bru").draft; n.url.Text() != "http://base" {
		t.Fatalf("base URL: %q", n.url.Text())
	}
	d = h.open(t, "R.bru").draft
	d.addTag("has space", u.col.Format)
	d.addTag("smoke", u.col.Format)
	d.setBodyMode("file")
	f := d.newFileRow("", "", nil)
	d.files = append(d.files, f)
	d.setFilePath(f, "data.bin")
	h.saveNow(t)
	u.pages = nil
	d = h.open(t, "R.bru").draft
	if len(d.tags) != 1 || d.bodyMode != "file" || len(d.files) != 1 || d.fileSel.Value != d.files[0].id || d.files[0].path.Text() != "data.bin" || d.dirty {
		t.Fatalf("bru round trip: %d %s %d\n%s", len(d.tags), d.bodyMode, len(d.files), read(t, root, "R.bru"))
	}
}

func TestBinaryAndMultipartFiles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			f, hdr, err := r.FormFile("upload")
			if err != nil {
				io.WriteString(w, err.Error())
				return
			}
			b, _ := io.ReadAll(f)
			io.WriteString(w, hdr.Filename+"="+string(b)+" note="+r.FormValue("note"))
			return
		}
		b, _ := io.ReadAll(r.Body)
		io.WriteString(w, r.Header.Get("Content-Type")+" "+string(b))
	}))
	defer srv.Close()
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	inside := filepath.Join(u.col.Root, "payload.json")
	os.WriteFile(inside, []byte(`{"from":"file"}`), 0o644)
	u.pathPicker = func(_ bool, done func(string)) { done(inside) }

	d.method = "POST"
	d.url.SetText(srv.URL)
	d.setBodyMode("file")
	h.showSection(t, p, "body")
	f := d.newFileRow("", "", nil)
	d.files = append(d.files, f)
	u.choosePath(false, func(path string) { d.setFilePath(f, path) })
	if f.path.Text() != "payload.json" || f.ctype.Text() != "application/json" {
		t.Fatalf("chosen: %q %q", f.path.Text(), f.ctype.Text())
	}
	if r := h.sendNow(t, "Ping.yml"); r.Body != `application/json {"from":"file"}` {
		t.Fatalf("unsaved binary body: %q %s", r.Body, r.Error)
	}
	h.saveNow(t)
	if r := h.sendNow(t, "Ping.yml"); r.Body != `application/json {"from":"file"}` {
		t.Fatalf("saved binary body: %q %s\n%s", r.Body, r.Error, read(t, u.col.Root, "Ping.yml"))
	}
	u.generateCode("Ping.yml")
	u.waitOps()
	h.frame()
	u.modal = nil

	d.setBodyMode("multipartForm")
	h.showSection(t, p, "body")
	row := newRow("upload", "", true, nil)
	d.form = append(d.form, row, newRow("note", "typed", true, nil))
	u.choosePath(false, row.setFile)
	if r := h.sendNow(t, "Ping.yml"); r.Body != `payload.json={"from":"file"} note=typed` {
		t.Fatalf("unsaved multipart: %q %s", r.Body, r.Error)
	}
	h.saveNow(t)
	u.pages = nil
	d = h.open(t, "Ping.yml").draft
	if len(d.form) != 2 || !d.form[0].isFile() || d.form[0].val.Text() != "payload.json" || d.dirty {
		t.Fatalf("reloaded form:\n%s", read(t, u.col.Root, "Ping.yml"))
	}
	d.form[0].setText()
	d.form[0].val.SetText("plain")
	h.saveNow(t)
	if got := read(t, u.col.Root, "Ping.yml"); strings.Contains(got, "type: file\n        value") || !strings.Contains(got, "value: plain") {
		t.Fatalf("back to text:\n%s", got)
	}
}

func TestBulkEditAndReorder(t *testing.T) {
	rows := []*kvRow{newRow("a", "1", true, map[string]any{"description": "kept"}), newRow("b", "x:y", false, nil)}
	text := serializeBulk(rows)
	if text != "a:1\n//b:x:y" {
		t.Fatalf("serialize: %q", text)
	}
	back := parseBulk("// b : x:y\n\nbare\na:2", rows)
	if len(back) != 3 || back[0].on.Value || back[0].val.Text() != "x:y" || back[1].key.Text() != "bare" || back[2].orig["description"] != "kept" {
		t.Fatalf("parse: %s", serializeBulk(back))
	}

	h, p := newLiveRequest(t)
	d := p.draft
	d.url.SetText("http://x/?a=1&b=2")
	h.showSection(t, p, "params")
	b := d.bulks["params"]
	b.on = true
	b.read, b.shown = serializeBulk(d.params), serializeBulk(d.params)
	b.ed.SetText(b.read)
	h.frame()
	b.ed.SetText("c:3\n//d:4\na:1")
	h.frame()
	h.frame()
	if got := d.url.Text(); got != "http://x/?c=3&a=1" || len(d.params) != 3 {
		t.Fatalf("bulk params: %s (%d)", got, len(d.params))
	}
	if b.ed.Text() != "c:3\n//d:4\na:1" {
		t.Fatalf("typed text must be left alone: %q", b.ed.Text())
	}
	d.url.SetText("http://x/?z=9")
	h.frame()
	h.frame()
	if b.ed.Text() != "z:9\n//d:4" {
		t.Fatalf("text follows the URL: %q", b.ed.Text())
	}
	b.on = false

	d.url.SetText("http://x/?a=1&b=2")
	h.frame()
	d.params = d.params[:2]
	moveRow(d.params, 1, 0)
	h.frame()
	if got := d.url.Text(); got != "http://x/?b=2&a=1" {
		t.Fatalf("reordered: %s", got)
	}
}

func TestAssertionOperatorsAndTags(t *testing.T) {
	for in, want := range map[string][2]string{
		"eq 200": {"eq", "200"}, "200": {"eq", "200"}, "isNull": {"isNull", ""},
		"contains a b": {"contains", "a b"}, "": {"eq", ""},
	} {
		if op, arg := parseAssert(in); op != want[0] || arg != want[1] {
			t.Errorf("%q: %q %q", in, op, arg)
		}
	}
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.asserts = append(d.asserts, newRow("res.status", "200", true, nil), newRow("res.body", "", true, nil))
	h.saveNow(t)
	h.showSection(t, p, "assert")
	if d.refreshDirty(); d.dirty || d.asserts[0].val.Text() != "200" {
		t.Fatal("showing an assertion must not rewrite it")
	}
	d.asserts[0].arg.SetText("201")
	d.asserts[1].op = "isDefined"
	d.asserts[1].composed = composeAssert("isDefined", "")
	d.asserts[1].val.SetText(d.asserts[1].composed)
	h.frame()
	h.frame()
	d.addTag("smoke", u.col.Format)
	d.addTag("two words", u.col.Format)
	d.addTag("smoke", u.col.Format)
	d.addTag("bad!", u.col.Format)
	if len(d.tags) != 2 || d.tagError == "" {
		t.Fatalf("tags: %d %q", len(d.tags), d.tagError)
	}
	h.saveNow(t)
	got := read(t, u.col.Root, "Ping.yml")
	for _, want := range []string{"eq 201", "isDefined", "- smoke", "- two words"} {
		if !strings.Contains(got, strings.TrimPrefix(want, "eq ")) {
			t.Errorf("missing %q:\n%s", want, got)
		}
	}
	u.pages = nil
	d = h.open(t, "Ping.yml").draft
	if len(d.tags) != 2 || d.asserts[0].val.Text() != "eq 201" || d.asserts[1].val.Text() != "isDefined" {
		t.Fatalf("reloaded: %d %q\n%s", len(d.tags), d.asserts[0].val.Text(), got)
	}
}

func TestPickFileAndFolder(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, "z-folder"), 0o755)
	os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0o644)
	p := newPicker(pickAny, dir, nil)
	if len(p.entries) != 2 || p.entries[0].name != "z-folder" || !p.entries[1].file {
		t.Fatalf("folders first, then files: %+v", p.entries)
	}
	p.accept()
	if p.result != "" || p.err == "" {
		t.Fatal("nothing selected")
	}
	p.selected = 1
	p.accept()
	if p.result != filepath.Join(dir, "a.txt") {
		t.Fatalf("file: %q", p.result)
	}
	p = newPicker(pickFolder, dir, nil)
	if len(p.entries) != 1 {
		t.Fatalf("folders only: %d", len(p.entries))
	}
	p.accept()
	if p.result != dir {
		t.Fatalf("current folder: %q", p.result)
	}
	if relPath(dir, filepath.Join(dir, "x", "y")) != "x/y" || relPath(dir, filepath.Dir(dir)) != filepath.Dir(dir) {
		t.Fatal("paths inside the collection are stored relative")
	}
}

// The last character typed must be in a save that follows at once.
func TestTypingIsSavedAtOnce(t *testing.T) {
	h, p := newLiveRequest(t)
	d := p.draft
	d.asserts = append(d.asserts, newRow("res.status", "eq 2", true, nil))
	h.showSection(t, p, "assert")
	arg := &d.asserts[0].arg
	h.router.Source().Execute(key.FocusCmd{Tag: arg})
	h.frame()
	arg.SetCaret(arg.Len(), arg.Len())
	h.typeText("00")
	if got := d.asserts[0].val.Text(); got != "eq 200" {
		t.Fatalf("assertion: %q (arg %q)", got, arg.Text())
	}
	h.showSection(t, p, "headers")
	b := d.bulks["headers"]
	if b == nil {
		h.frame()
		b = d.bulks["headers"]
	}
	b.on = true
	h.frame()
	h.router.Source().Execute(key.FocusCmd{Tag: &b.ed})
	h.frame()
	h.typeText("X-A:1")
	if len(d.headers) != 1 || d.headers[0].key.Text() != "X-A" || d.headers[0].val.Text() != "1" {
		t.Fatalf("bulk headers: %q (%q)", serializeBulk(d.headers), b.ed.Text())
	}
}

func TestParseMarkdown(t *testing.T) {
	blocks := parseMarkdown("# Title\n\nsome **bold** and\nmore\n\n- one\n  - two\n1. three\n\n```\ncode\n  x\n```\n> q\n> r\n---\n|a|b|\n|-|-|")
	var kinds []mdKind
	for _, b := range blocks {
		kinds = append(kinds, b.kind)
	}
	want := []mdKind{mdHeading, mdPara, mdItem, mdItem, mdItem, mdCode, mdQuote, mdRule, mdCode}
	if len(kinds) != len(want) {
		t.Fatalf("kinds %v", kinds)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds %v", kinds)
		}
	}
	if blocks[1].text != "some **bold** and more" || blocks[3].level != 1 || blocks[5].text != "code\n  x" || blocks[6].text != "q r" {
		t.Fatalf("%+v", blocks)
	}
	spans := parseInline("a `c*d` **b _i_** [t](http://u) snake_case_name", mdSpan{})
	var got []string
	for _, s := range spans {
		tag := ""
		if s.code {
			tag += "c"
		}
		if s.bold {
			tag += "b"
		}
		if s.italic {
			tag += "i"
		}
		if s.link {
			tag += "l"
		}
		got = append(got, tag+":"+s.text)
	}
	want2 := "::a |c:c*d|: |b:b |bi:i|: |l:t|: (http://u)|: snake_case_name"
	if s := strings.Join(got, "|"); s != strings.Replace(want2, "::a ", ":a ", 1) {
		t.Fatalf("spans %q", s)
	}
}

func TestShotFeatures(t *testing.T) {
	if _, ok := os.LookupEnv("BRUGO_SHOT"); !ok {
		t.Skip("set BRUGO_SHOT to take screenshots")
	}
	h, p := newLiveRequest(t)
	u, d := h.u, p.draft
	d.method = "POST"
	d.url.SetText("http://127.0.0.1:8799/users?page=1&limit=20&q=ada")
	d.params = nil
	h.showSection(t, p, "params")
	d.url.SetText("http://127.0.0.1:8799/users/:id?page=1&limit=20&q=ada")
	h.frame()
	h.shot(t, "params")
	d.bulks["params"].on = true
	d.bulks["params"].ed.SetText("")
	d.bulks["params"].read, d.bulks["params"].shown = "", ""
	d.bulks["params"].ed.SetText("page:1\n//limit:20\nq:ada")
	h.showSection(t, p, "params")
	h.shot(t, "params-bulk")
	d.setBodyMode("multipartForm")
	row := newRow("upload", "", true, nil)
	row.setFile("fixtures/avatar.png")
	d.form = append(d.form, row, newRow("note", "hello", true, nil))
	h.showSection(t, p, "body")
	h.shot(t, "multipart")
	d.setBodyMode("file")
	for i, path := range []string{"fixtures/payload.json", "fixtures/other-rather-long-file-name.bin"} {
		f := d.newFileRow("", "", nil)
		d.files = append(d.files, f)
		if i == 0 {
			d.setFilePath(f, path)
		} else {
			f.path.SetText(path)
			f.ctype.SetText("application/octet-stream")
		}
	}
	h.frame()
	h.shot(t, "filebody")
	d.asserts = append(d.asserts, newRow("res.status", "eq 200", true, nil), newRow("res.body.items", "isArray", true, nil), newRow("res.body.name", "contains Ada", true, nil))
	h.showSection(t, p, "assert")
	h.shot(t, "assert")
	d.asserts[0].opDD.open = true
	h.shot(t, "assert-open")
	d.asserts[0].opDD.open = false
	d.addTag("smoke", u.col.Format)
	d.addTag("regression suite", u.col.Format)
	h.showSection(t, p, "settings")
	h.shot(t, "tags")
	md := "# Users API\n\nReturns **all users**, _paged_. See [the guide](https://example.com/guide) and set `page` and `limit`.\n\n## Errors\n\n- `401` when the token is missing\n- `429` when you go too fast, which happens sooner than you would think if you send requests in a tight loop\n  - nested item\n1. first\n\n> Note: tokens expire.\n\n```\ncurl -H 'x: y' http://example.com\n```\n\n---\n\n| a | b |\n|---|---|\n| 1 | 2 |"
	d.docs.SetText(md)
	h.showSection(t, p, "docs")
	h.shot(t, "docs-edit")
	d.preview = true
	h.shot(t, "docs-preview")

	cp := h.open(t, collectionSel)
	c := cp.draft.col
	cp.draft.docs.SetText(md)
	h.showSection(t, cp, "overview")
	h.shot(t, "overview")
	c.presetType = "http"
	c.baseURL.SetText("{{host}}/api/")
	h.showSection(t, cp, "presets")
	h.shot(t, "presets")
	c.proxyMode = "on"
	c.host.SetText("proxy.local")
	c.port.SetText("8080")
	c.auth.Value = true
	c.user.SetText("ann")
	c.password.SetText("secret")
	h.showSection(t, cp, "proxy")
	h.shot(t, "proxy")
	cert := newCertRow(nil)
	cert.domain.SetText("*.example.com")
	cert.cert.SetText("certs/client.crt")
	cert.key.SetText("certs/client.key")
	pfx := newCertRow(map[string]any{"type": "pfx", "domain": "other.example.com", "pfxFilePath": "certs/a.pfx"})
	c.certs = append(c.certs, cert, pfx)
	h.showSection(t, cp, "certs")
	h.shot(t, "certs")
	c.protos = append(c.protos, newPathRow(map[string]any{"path": "proto/service.proto"}))
	c.imports = append(c.imports, newPathRow(map[string]any{"path": "proto"}))
	h.showSection(t, cp, "protobuf")
	h.shot(t, "protobuf")
}
