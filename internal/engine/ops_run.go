package engine

// The run and cancel commands, and what a run sets up before its first request.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
	"github.com/hanmuk-oh/brugo/internal/engine/script"
)

// The other parts of the engine, replaceable in tests.
var (
	rnBuild  = httpx.Build
	rnSend   = httpx.Send
	rnScript = script.Run
	rnAssert = script.Assert
	rnEval   = script.Eval
)

type rnPrefs struct {
	Insecure       bool   `json:"insecure"`
	CACert         string `json:"cacert"`
	CAOnly         bool   `json:"caOnly"`
	NoWindowsCerts bool   `json:"noWindowsCerts"`
	ProxyMode      string `json:"proxyMode"`
	ProxyURL       string `json:"proxyUrl"`
	NoProxy        string `json:"proxyBypass"`
	Timeout        int    `json:"timeout"`
	NoFollow       bool   `json:"noFollow"`
	CookieFile     string `json:"cookieFile"`
}

// rnRun is one run or connection.
type rnRun struct {
	s       *Session
	st      *rnState
	call    *Call
	ctx     context.Context
	col     *rnCollection
	envName string
	process map[string]string
	prefs   rnPrefs
	jar     *httpx.Jar
	conns   *httpx.Conns // of a run of several requests
	prompts map[string]string
	quiet   bool
	iter    int
	total   int // iterations of a plan that runs several

	logMu sync.Mutex
	log   []string
}

// rnLog is where one request's output goes: the run's, or its own while it runs beside others.
type rnLog struct {
	r     *rnRun
	name  string // "" unless beside others
	lines []string
}

func (l *rnLog) add(level, text string) {
	if l.name != "" && level != "engine" {
		text = "[" + l.name + "] " + text
	}
	l.r.logMu.Lock()
	switch {
	case level == "engine" && l.r.quiet:
	case l.name != "":
		l.lines = append(l.lines, text)
	default:
		l.r.log = append(l.r.log, text)
	}
	l.r.logMu.Unlock()
	if len(text) > 16384 {
		text = strings.ToValidUTF8(text[:16384], "")
	}
	if l.r.call != nil && l.r.call.s != nil {
		// Console output belongs to no command.
		l.r.call.Event("console", map[string]any{"id": 0, "level": level, "text": text, "at": time.Now().UnixMilli()})
	}
}

func (l *rnLog) flush() {
	l.r.logMu.Lock()
	defer l.r.logMu.Unlock()
	l.r.log = append(l.r.log, l.lines...)
	l.lines = nil
}

// rnOpen reads the collection, environments, preferences and cookie jar for a command.
func rnOpen(ctx context.Context, s *Session, c *Call) (*rnRun, error) {
	r := &rnRun{s: s, st: rnStateOf(s), call: c, ctx: ctx}
	s.mu.Lock()
	root, envName, workspace, global := s.Root, s.Env, s.Workspace, s.GlobalEnv
	s.mu.Unlock()
	col, err := rnLoadCollection(root)
	if err != nil {
		return nil, err
	}
	r.col, r.envName, r.process = col, envName, rnProcessEnv(root)

	s.mu.Lock()
	defer s.mu.Unlock()
	if raw, ok := s.State["prefs"].(json.RawMessage); ok {
		if err := json.Unmarshal(raw, &r.prefs); err != nil {
			return nil, fmt.Errorf("preferences: %w", err)
		}
	}
	if err := rnLoadEnv(s, &r.st.env, filepath.Join(root, "environments"), envName, col.format); err != nil {
		return nil, err
	}
	if global != "" && workspace == "" {
		global = ""
	}
	if err := rnLoadEnv(s, &r.st.global, filepath.Join(workspace, "environments"), global, "yml"); err != nil {
		return nil, fmt.Errorf("global %w", err)
	}
	r.jar, _ = s.State["jar"].(*httpx.Jar)
	if r.jar == nil {
		if r.jar, err = httpx.OpenJar(r.prefs.CookieFile); err != nil {
			return nil, err
		}
		s.State["jar"] = r.jar
	}
	return r, nil
}

// options are how a request to be sent with these settings goes out.
func (r *rnRun) options(vars *model.Scopes, settings map[string]any) httpx.Options {
	p := r.prefs
	o := httpx.Options{
		Insecure: p.Insecure, CACert: p.CACert, ReplaceRoots: p.CAOnly && p.CACert != "",
		WindowsCerts: !p.NoWindowsCerts && !p.Insecure && !(p.CAOnly && p.CACert != ""),
		ProxyMode:    p.ProxyMode, ProxyURL: p.ProxyURL, NoProxy: p.NoProxy,
		TimeoutMs: p.Timeout, NoRedirects: p.NoFollow, MaxRedirects: 5, Jar: r.jar, Conns: r.conns,
	}
	if o.ProxyMode == "" {
		o.ProxyMode = "system"
	}
	// Extra roots set up for the Node CLI keep working.
	if extra := os.Getenv("NODE_EXTRA_CA_CERTS"); o.CACert == "" && extra != "" {
		if _, err := os.Stat(extra); err == nil {
			o.CACert = extra
		}
	}
	if t, ok := rnNumber(settings["timeout"]); ok {
		o.TimeoutMs = t
	}
	if f, ok := settings["followRedirects"].(bool); ok {
		o.NoRedirects = !f
	}
	if n, ok := rnNumber(settings["maxRedirects"]); ok {
		o.MaxRedirects = n
	}
	str := func(m map[string]any, k string) string {
		s, _ := m[k].(string)
		return vars.Interpolate(s)
	}
	// The collection's own proxy wins over the preferences.
	if proxy, ok := r.col.config["proxy"].(map[string]any); ok {
		conf, ok := proxy["config"].(map[string]any)
		if !ok {
			conf = proxy
		}
		switch {
		case proxy["disabled"] == true || proxy["enabled"] == false:
			if proxy["inherit"] != true {
				o.ProxyMode, o.ProxyURL = "off", ""
			}
		case proxy["inherit"] == true || proxy["enabled"] == "global":
		case str(conf, "hostname") != "":
			u := str(conf, "protocol")
			if u == "" {
				u = "http"
			}
			u += "://"
			if auth, ok := conf["auth"].(map[string]any); ok && auth["disabled"] != true && auth["enabled"] != false && str(auth, "username") != "" {
				u += url.UserPassword(str(auth, "username"), str(auth, "password")).String() + "@"
			}
			u += str(conf, "hostname")
			if port := rnText(conf["port"]); port != "" {
				u += ":" + vars.Interpolate(port)
			}
			o.ProxyMode, o.ProxyURL, o.NoProxy = "manual", u, str(conf, "bypassProxy")
		}
	}
	certs, _ := r.col.config["clientCertificates"].(map[string]any)
	list, _ := certs["certs"].([]any)
	for _, v := range list {
		m, _ := v.(map[string]any)
		if m == nil || m["disabled"] == true || str(m, "domain") == "" {
			continue
		}
		file := func(k string) string {
			f := str(m, k)
			if f != "" && !filepath.IsAbs(f) {
				f = filepath.Join(r.col.dir, f)
			}
			return f
		}
		cert := httpx.ClientCert{Domain: str(m, "domain"), Passphrase: str(m, "passphrase")}
		if str(m, "type") == "pfx" {
			cert.PfxPath = file("pfxFilePath")
		} else {
			cert.CertPath, cert.KeyPath = file("certFilePath"), file("keyFilePath")
		}
		o.ClientCerts = append(o.ClientCerts, cert)
	}
	return o
}

func rnNumber(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case float64:
		return int(x), true
	}
	return 0, false
}

func rnText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case float64:
		return fmt.Sprintf("%.0f", x)
	}
	return fmt.Sprint(v)
}

// ---- prompts ----

var rnPrompt = regexp.MustCompile(`\{\{\?([^{}\s](?:[^{}]*[^{}\s])?)\}\}`)

// rnWalk calls f on every string in a value decoded from JSON and puts back what it returns.
func rnWalk(v any, f func(string) string) any {
	switch x := v.(type) {
	case string:
		return f(x)
	case []any:
		for i := range x {
			x[i] = rnWalk(x[i], f)
		}
	case map[string]any:
		for k := range x {
			x[k] = rnWalk(x[k], f)
		}
	}
	return v
}

// rnRewrite runs f over every string of v, by way of JSON.
func rnRewrite[T any](v T, f func(string) string) T {
	b, err := json.Marshal(v)
	if err != nil {
		return v
	}
	var a any
	if json.Unmarshal(b, &a) != nil {
		return v
	}
	b, err = json.Marshal(rnWalk(a, f))
	var out T
	if err != nil || json.Unmarshal(b, &out) != nil {
		return v
	}
	return out
}

// promptNames are the `{{?name}}` questions of the requests and the variables they see.
func (r *rnRun) promptNames(items []*rnMerged) []string {
	seen := map[string]bool{}
	note := func(s string) string {
		for _, m := range rnPrompt.FindAllStringSubmatch(s, -1) {
			seen[m[1]] = true
		}
		return s
	}
	r.s.mu.Lock()
	shared := []map[string]any{rnCopy(r.st.global.vars), rnCopy(r.st.env.vars), rnCopy(r.s.Runtime)}
	r.s.mu.Unlock()
	for _, m := range items {
		rnRewrite(m.req, note)
		rnRewrite([]any{m.preScripts, m.postScripts, m.tests}, note)
		for _, vars := range append(shared, m.collVars, m.folderVars, m.vars) {
			rnRewrite(vars, note)
		}
	}
	return slices.Sorted(maps.Keys(seen))
}

func (r *rnRun) answer(s string) string {
	if !strings.Contains(s, "{{?") {
		return s
	}
	return rnPrompt.ReplaceAllStringFunc(s, func(m string) string {
		if v, ok := r.prompts[rnPrompt.FindStringSubmatch(m)[1]]; ok {
			return v
		}
		return m
	})
}

// fill puts the answers into a request and its variables.
func (r *rnRun) fill(m *rnMerged) {
	if len(r.prompts) == 0 {
		return
	}
	extra := m.req.Extra
	m.req = rnRewrite(m.req, r.answer)
	m.req.Extra = extra
	m.folderVars, m.vars = rnRewrite(m.folderVars, r.answer), rnRewrite(m.vars, r.answer)
}

// override sets environment variables from outside. They are kept like secrets: a script that
// writes the environment leaves their values out of the file.
func (r *rnRun) override(vars map[string]string) {
	if len(vars) == 0 {
		return
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	e := &r.st.env
	if e.secret == nil {
		e.secret = map[string]bool{}
	}
	for name, value := range vars {
		e.vars[name], e.secret[name] = value, true
	}
}

// ---- run ----

type rnDraft struct {
	Type     *string         `json:"type"`
	Name     *string         `json:"name"`
	Request  json.RawMessage `json:"request"`
	Settings map[string]any  `json:"settings"`
}

// apply puts unsaved editor state over a copy of the request from disk.
func (d *rnDraft) apply(item *model.Item) (*model.Item, error) {
	out := *item
	if d.Type != nil {
		out.Type = *d.Type
	}
	if d.Name != nil {
		out.Name = *d.Name
	}
	if d.Settings != nil {
		out.Settings = d.Settings
	}
	if len(d.Request) > 0 {
		var req model.Request
		if err := json.Unmarshal(d.Request, &req); err != nil {
			return nil, fmt.Errorf("draft: %w", err)
		}
		req.Extra = item.Request.Extra
		out.Request = req
	}
	return &out, nil
}

type rnRunMsg struct {
	Target    string            `json:"target"`
	Recursive bool              `json:"recursive"`
	Draft     *rnDraft          `json:"draft"`
	Plan      *rnPlan           `json:"plan"`
	Prompts   map[string]string `json:"prompts"`
	// EnvVars override the environment for as long as the process lasts (run --env-var).
	EnvVars map[string]string `json:"envVars"`
	// Quiet leaves the engine's line per request out of the log.
	Quiet bool `json:"quiet"`
}

// nodes are the requests a run command names, in order.
func (c *rnCollection) nodes(m rnRunMsg) ([]*rnNode, error) {
	lookup := func(p string) *rnNode {
		p = path.Clean(strings.ReplaceAll(p, `\`, "/"))
		if p == "." {
			p = ""
		}
		return c.byRel[p]
	}
	var out []*rnNode
	add := func(n *rnNode, recursive bool) {
		if n.folder {
			out = append(out, n.requests(recursive)...)
		} else {
			out = append(out, n)
		}
	}
	if m.Plan != nil {
		for _, p := range m.Plan.Paths {
			if n := lookup(p); n != nil {
				add(n, false)
			}
		}
	} else {
		n := lookup(m.Target)
		if n == nil {
			return nil, fmt.Errorf("not found in the collection: %s", m.Target)
		}
		add(n, m.Recursive)
	}
	// WebSocket and gRPC requests are connections, not part of a run.
	return slices.DeleteFunc(out, func(n *rnNode) bool { return n.item.Type == "ws-request" || n.item.Type == "grpc-request" }), nil
}

func rnDoRun(s *Session, c *Call) (map[string]any, error) {
	var m rnRunMsg
	if err := c.Bind(&m); err != nil {
		return map[string]any{"done": true}, err
	}
	st := rnStateOf(s)
	st.runMu.Lock()
	defer st.runMu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	st.cancels[c.ID] = cancel
	if c.ID < st.cancelBelow {
		cancel()
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(st.cancels, c.ID)
		s.mu.Unlock()
	}()

	var r *rnRun
	done := func(extra map[string]any, err error) (map[string]any, error) {
		out := map[string]any{"done": true, "cancelled": ctx.Err() != nil, "halt": "", "log": ""}
		if r != nil {
			r.logMu.Lock()
			out["log"] = strings.Join(r.log, "\n")
			r.logMu.Unlock()
		}
		s.mu.Lock()
		out["vars"] = rnCopy(s.Runtime)
		s.mu.Unlock()
		maps.Copy(out, extra)
		return out, err
	}
	if ctx.Err() != nil {
		return done(nil, nil)
	}

	r, err := rnOpen(ctx, s, c)
	if err != nil {
		return done(nil, err)
	}
	r.prompts, r.quiet = m.Prompts, m.Quiet
	r.override(m.EnvVars)
	top := &rnLog{r: r}
	for _, w := range r.col.warnings {
		top.add("warn", w)
	}
	nodes, err := r.col.nodes(m)
	if err != nil {
		return done(nil, err)
	}
	items := make([]*rnMerged, len(nodes))
	for i, n := range nodes {
		item := n.item
		if m.Draft != nil && m.Plan == nil && len(nodes) == 1 {
			if item, err = m.Draft.apply(item); err != nil {
				return done(nil, err)
			}
		}
		items[i] = rnMergeItem(r.col, n, item)
	}
	needed := r.promptNames(items)
	for _, name := range needed {
		if _, ok := m.Prompts[name]; !ok {
			return done(map[string]any{"prompts": needed}, nil)
		}
	}

	if len(items) > 1 || (m.Plan != nil && m.Plan.Iterations > 1) {
		defer rnCollectLess()()
		r.conns = httpx.NewConns()
		defer r.conns.Close()
	}

	if m.Plan != nil {
		halt, err := r.runPlan(*m.Plan, items)
		return done(map[string]any{"halt": halt}, err)
	}
	for _, it := range items {
		if ctx.Err() != nil {
			break
		}
		res := r.runItem(it, top, 0)
		c.Event("result", map[string]any{"result": res.json()})
	}
	return done(nil, nil)
}

func init() {
	registerAsync("run", rnDoRun)
	register("cancel", func(s *Session, c *Call) (map[string]any, error) {
		st := rnStateOf(s)
		s.mu.Lock()
		defer s.mu.Unlock()
		// A run sent before this but not started yet must stop too.
		st.cancelBelow = c.ID
		for _, cancel := range st.cancels {
			cancel()
		}
		return nil, nil
	})
	unsupported := func(*Session, *Call) (map[string]any, error) {
		return nil, errors.New("gRPC is not supported by this engine")
	}
	register("grpcStart", unsupported)
	register("grpcMethods", unsupported)
}
