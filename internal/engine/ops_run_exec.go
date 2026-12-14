package engine

// One request: pre-request script, send, post-response variables and script, assertions, tests.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
	"github.com/hanmuk-oh/brugo/internal/engine/script"
)

// Bodies larger than this are not sent a second time as exact bytes.
const rnMaxExactBody = 32 << 20

// rnResult is one request's outcome, in the shape of a report entry.
type rnResult struct {
	rel, name         string
	status            string // pass|error|skipped
	err               string
	started           time.Time
	took              time.Duration
	req               *model.HTTPRequest
	res               *model.HTTPResponse
	original          []byte // the response body before scripts
	resWord           string // instead of a status: skipped|error
	resText           string
	pre, post         []script.Check
	tests, assertions []script.Check
	next              *string
	stop              bool
}

func (x *rnResult) skip(why string) *rnResult {
	x.status, x.resWord, x.resText = "skipped", "skipped", why
	return x
}

func (x *rnResult) fail(err string) *rnResult {
	x.status, x.resWord, x.err = "error", "error", err
	return x
}

// failed is what stopping on failure counts.
func (x *rnResult) failed() bool {
	if x.status == "skipped" {
		return false
	}
	bad := func(c script.Check) bool { return c.Status == "fail" }
	return x.err != "" || slices.ContainsFunc(x.tests, bad) || slices.ContainsFunc(x.assertions, bad) ||
		slices.ContainsFunc(x.pre, bad) || slices.ContainsFunc(x.post, bad)
}

func rnHeaderObject(list []model.KV) map[string]any {
	out := map[string]any{}
	for _, h := range list {
		v := rnText(h.Value)
		switch old := out[h.Name].(type) {
		case nil:
			out[h.Name] = v
		case []string:
			out[h.Name] = append(old, v)
		case string:
			if strings.EqualFold(h.Name, "set-cookie") {
				out[h.Name] = []string{old, v}
			} else {
				out[h.Name] = old + ", " + v
			}
		}
	}
	return out
}

func (x *rnResult) json() map[string]any {
	checks := func(c []script.Check) []script.Check {
		if c == nil {
			return []script.Check{}
		}
		return c
	}
	req := map[string]any{}
	if x.req != nil {
		req["method"], req["url"], req["headers"] = x.req.Method, x.req.URL, rnHeaderObject(x.req.Headers)
		if b := x.req.Body; len(b) > 0 {
			if utf8.Valid(b) {
				req["data"] = string(b)
			} else {
				req["data"] = fmt.Sprintf("(binary body, %d bytes)", len(b))
			}
		}
	}
	res := map[string]any{}
	switch {
	case x.res != nil:
		res["status"], res["statusText"], res["headers"] = x.res.Status, x.res.StatusText, rnHeaderObject(x.res.Headers)
		res["url"], res["size"], res["responseTime"] = x.res.URL, len(x.original), x.res.DurationMs
		if x.res.Stopped != "" {
			res["stopped"] = x.res.Stopped
		}
		body := x.res.Body
		trimmed := bytes.TrimSpace(body)
		object := (x.req == nil || !x.req.NoParseJSON) && len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed)
		if object {
			res["data"] = json.RawMessage(trimmed)
		} else {
			res["data"] = string(body)
		}
		if len(x.original) <= rnMaxExactBody {
			if !object && utf8.Valid(body) && bytes.Equal(body, x.original) {
				res["bodyExact"] = true
			} else {
				res["bodyBase64"] = x.original
			}
		}
	case x.resWord != "":
		res["status"], res["statusText"], res["size"] = x.resWord, x.resText, 0
	}
	var errText any
	if x.err != "" {
		errText = x.err
	}
	out := map[string]any{
		"test": map[string]any{"filename": x.rel}, "name": x.name, "path": x.rel,
		"status": x.status, "error": errText, "skipped": x.status == "skipped",
		"startedAt": x.started.UnixMilli(), "runDuration": x.took.Seconds(),
		"request": req, "response": res,
		"preRequestTestResults": checks(x.pre), "postResponseTestResults": checks(x.post),
		"testResults": checks(x.tests), "assertionResults": checks(x.assertions),
		"shouldStopRunnerExecution": x.stop,
	}
	if x.next != nil {
		if *x.next == "" {
			out["nextRequestName"] = nil
		} else {
			out["nextRequestName"] = *x.next
		}
	}
	return out
}

// rnExec is the state of one request as it runs.
type rnExec struct {
	r     *rnRun
	m     *rnMerged
	log   *rnLog
	out   *rnResult
	sc    script.Context
	depth int // of bru.runRequest
}

// scopes is a copy of the variables now in force.
func (e *rnExec) scopes() *model.Scopes {
	r := e.r
	tokens := tokenStore(r.s).Variables(r.col.dir)
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	v := &model.Scopes{
		Process: r.process, Global: rnCopy(r.st.global.vars), Collection: map[string]any{},
		Env: rnCopy(r.st.env.vars), Folder: rnCopy(e.m.folderVars), Request: rnCopy(e.m.vars),
		Runtime: rnCopy(r.s.Runtime),
	}
	for _, kv := range r.col.root.Request.Vars.Req {
		if kv.Enabled {
			v.Collection[kv.Name] = kv.Value
		}
	}
	v.Collection = rnCopy(v.Collection)
	maps.Copy(v.Runtime, tokens)
	if len(r.prompts) > 0 {
		v.Global, v.Collection = rnRewrite(v.Global, r.answer), rnRewrite(v.Collection, r.answer)
		v.Env, v.Runtime = rnRewrite(v.Env, r.answer), rnRewrite(v.Runtime, r.answer)
	}
	return v
}

// scripted runs f, which may change the variables in e.sc.Vars, and keeps what it changed.
// Requests running side by side each work on their own copy.
func (e *rnExec) scripted(f func() script.Outcome) script.Outcome {
	e.sc.Vars = e.scopes()
	v := e.sc.Vars
	before := model.Scopes{
		Global: rnCopy(v.Global), Collection: rnCopy(v.Collection), Env: rnCopy(v.Env),
		Folder: rnCopy(v.Folder), Request: rnCopy(v.Request), Runtime: rnCopy(v.Runtime),
	}
	out := f()

	r := e.r
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	set, gone := rnDiff(before.Runtime, v.Runtime)
	rnMerge(r.s.Runtime, set, gone)
	set, gone = rnDiff(before.Folder, v.Folder)
	rnMerge(e.m.folderVars, set, gone)
	set, gone = rnDiff(before.Request, v.Request)
	rnMerge(e.m.vars, set, gone)

	warn := func(what string, err error) {
		if err != nil {
			e.log.add("warn", "could not save "+what+": "+err.Error())
		}
	}
	set, gone = rnDiff(before.Env, v.Env)
	rnMerge(r.st.env.vars, set, gone)
	warn("the environment", rnSaveEnv(r.s, &r.st.env, set, gone, nil))

	// Global environments are only written when the script asked for it.
	set, gone = rnDiff(before.Global, v.Global)
	rnMerge(r.st.global.vars, set, gone)
	if len(out.PersistGlobal) > 0 {
		warn("the global environment", rnSaveEnv(r.s, &r.st.global, set, gone, out.PersistGlobal))
	}

	set, gone = rnDiff(before.Collection, v.Collection)
	if len(set)+len(gone) > 0 {
		list, changed := rnEditVars(r.col.root.Request.Vars.Req, set, gone, nil, nil)
		if changed {
			r.col.root.Request.Vars.Req = list
			warn("the collection variables", r.col.saveVars(set, gone))
		}
	}

	if out.StopExecution {
		e.out.stop = true
	}
	if out.NextRequest != nil {
		e.out.next = out.NextRequest
	}
	return out
}

// segments runs the scripts one by one, stopping at an uncaught error.
func (e *rnExec) segments(codes []string) (all script.Outcome) {
	for _, code := range codes {
		out := e.scripted(func() script.Outcome { return rnScript(e.r.ctx, code, &e.sc) })
		all.Tests = append(all.Tests, out.Tests...)
		all.SkipRequest = all.SkipRequest || out.SkipRequest
		if out.Error != "" {
			all.Error = out.Error
			break
		}
	}
	return
}

func rnScriptFailure(what, err string) script.Check {
	return script.Check{Status: "fail", Description: what, Error: &err}
}

func rnCloneRequest(r *model.HTTPRequest) *model.HTTPRequest {
	c := *r
	c.Headers, c.Body = slices.Clone(r.Headers), slices.Clone(r.Body)
	return &c
}

// rnApplyScript puts what a script changed (from before to after) onto the request built
// afterwards from the variables the script left. A changed URL is built from, not put on.
func rnApplyScript(dst, before, after *model.HTTPRequest, vars *model.Scopes) {
	if after.Method != before.Method {
		dst.Method = after.Method
	}
	if !bytes.Equal(after.Body, before.Body) {
		dst.Body = []byte(vars.Interpolate(string(after.Body)))
	}
	if after.TimeoutMs != before.TimeoutMs {
		dst.TimeoutMs = after.TimeoutMs
	}
	dst.MaxRedirects, dst.NoParseJSON = after.MaxRedirects, after.NoParseJSON
	dst.RemovedHeaders = after.RemovedHeaders
	values := func(list []model.KV) map[string][]string {
		m := map[string][]string{}
		for _, h := range list {
			if h.Enabled {
				k := strings.ToLower(h.Name)
				m[k] = append(m[k], rnText(h.Value))
			}
		}
		return m
	}
	was, now := values(before.Headers), values(after.Headers)
	drop := func(k string) {
		dst.Headers = slices.DeleteFunc(dst.Headers, func(h model.KV) bool { return strings.ToLower(h.Name) == k })
	}
	for k := range was {
		if _, ok := now[k]; !ok {
			drop(k)
		}
	}
	for _, name := range after.RemovedHeaders {
		if k := strings.ToLower(name); now[k] == nil {
			drop(k)
		}
	}
	done := map[string]bool{}
	for _, h := range after.Headers {
		k := strings.ToLower(h.Name)
		if !h.Enabled || slices.Equal(was[k], now[k]) {
			continue
		}
		if !done[k] {
			drop(k)
			done[k] = true
		}
		h.Value = vars.Interpolate(rnText(h.Value))
		dst.Headers = append(dst.Headers, h)
	}
}

// rawRequest is the request a pre-request script sees: as written, variables not filled in.
func rawRequest(req *model.Request) *model.HTTPRequest {
	shape := *req
	shape.URL, shape.Params = "http://raw.invalid", nil
	switch shape.Auth.Mode {
	case "bearer", "apikey":
	default:
		shape.Auth = model.Auth{Mode: "none"}
	}
	var body *string
	switch req.Body.Mode {
	case "json":
		body = req.Body.JSON
	case "text":
		body = req.Body.Text
	case "xml":
		body = req.Body.XML
	case "sparql":
		body = req.Body.Sparql
	}
	if req.Body.Mode == "file" || req.Body.Mode == "multipartForm" {
		shape.Body = model.Body{Mode: "none"}
	}
	out, err := httpx.Build(&shape, &model.Scopes{}, "")
	if err != nil {
		out = &model.HTTPRequest{}
		for _, h := range req.Headers {
			if h.Enabled {
				out.Headers = append(out.Headers, h)
			}
		}
	}
	out.Method, out.URL = req.Method, req.URL
	if body != nil && *body != "" {
		out.Body = []byte(*body)
	}
	return out
}

var rnUnsupportedAuth = map[string]bool{
	"digest": true, "ntlm": true, "awsv4": true, "wsse": true, "oauth1": true, "akamaiEdgegrid": true, "akamai-edgegrid": true,
}

// build resolves the request with the variables in force, token included.
func (e *rnExec) build(vars *model.Scopes) (*model.HTTPRequest, error) {
	req := e.m.req
	if rnUnsupportedAuth[req.Auth.Mode] {
		return nil, fmt.Errorf("%s authentication is not supported by this engine", req.Auth.Mode)
	}
	oauth := req.Auth.Mode == "oauth2"
	if oauth {
		req.Auth = model.Auth{Mode: "none"}
	}
	build := rnBuild
	if e.m.settings["encodeUrl"] == true {
		build = httpx.BuildEncoded
	}
	out, err := build(&req, vars, e.r.col.dir)
	if err != nil || !oauth {
		return out, err
	}
	config := httpx.ParseOAuthConfig(e.m.req.Auth.OAuth2, vars)
	if _, ok := e.m.req.Auth.OAuth2["tokenHeaderPrefix"]; !ok {
		config.TokenHeaderPrefix = "Bearer"
	}
	token, warning := tokenStore(e.r.s).Token(e.r.ctx, e.r.col.dir, config, e.r.options(vars, e.m.settings))
	if warning != "" {
		e.log.add("warn", warning)
	}
	httpx.ApplyToken(out, config, token)
	return out, nil
}

// runItem runs one request. It never fails: what went wrong is part of the result.
func (r *rnRun) runItem(m *rnMerged, log *rnLog, depth int) *rnResult {
	out := &rnResult{rel: m.node.rel, name: m.name, status: "pass", started: time.Now()}
	defer func() { out.took = time.Since(out.started) }()
	log.add("engine", "→ "+m.name)
	if depth == 0 {
		r.fill(m)
	}
	e := &rnExec{r: r, m: m, log: log, out: out, depth: depth}
	e.sc = script.Context{
		CollectionPath: r.col.dir, CollectionName: rnText(r.col.config["name"]), EnvName: r.envName,
		RequestPath: m.node.rel, RequestName: m.name, Tags: m.tags, Iteration: r.iter,
		Log: log.add, TotalIterations: r.total,
	}
	if r.jar != nil {
		e.sc.Cookies = scriptJar{r.jar}
	}
	for _, p := range m.req.Params {
		if p.Type == "path" {
			e.sc.PathParams = append(e.sc.PathParams, p)
		}
	}
	e.sc.Send = func(ctx context.Context, req *model.HTTPRequest) (*model.HTTPResponse, error) {
		return rnSend(ctx, req, r.options(e.sc.Vars, m.settings))
	}
	e.sc.Run = e.runRequest

	vars := e.scopes()
	first := rawRequest(&m.req)
	out.req = first
	if len(m.preScripts) == 0 {
		// Nothing to see it; the build below says what is wrong.
	} else if built, err := e.build(vars); err == nil {
		out.req = built
	}
	e.sc.Req = rnCloneRequest(first)
	pre := e.segments(m.preScripts)
	out.pre = pre.Tests
	if r.ctx.Err() != nil {
		return out.skip("cancelled-halted")
	}
	if pre.Error != "" {
		log.add("error", m.node.rel+": pre-request script: "+pre.Error)
		return out.fail(pre.Error)
	}
	if pre.SkipRequest {
		return out.skip("request skipped via pre-request script")
	}

	vars = e.scopes()
	if e.sc.Req.URL != first.URL {
		m.req.URL = e.sc.Req.URL
	}
	req, err := e.build(vars)
	if err != nil {
		log.add("error", m.name+": "+err.Error())
		return out.fail(err.Error())
	}
	rnApplyScript(req, first, e.sc.Req, vars)
	out.req = req
	opts := r.options(vars, m.settings)
	if req.TimeoutMs > 0 {
		opts.TimeoutMs = req.TimeoutMs
	}
	if depth == 0 && r.call != nil {
		opts.OnEvent = func(ev httpx.SSEEvent) {
			r.call.Event("sse", map[string]any{"result": rnClip(map[string]any{
				"rel": m.node.rel, "event": ev.Event, "id": ev.ID, "at": time.Now().UnixMilli()}, ev.Data)})
		}
	}
	res, err := rnSend(r.ctx, req, opts)
	if r.jar != nil {
		if err := r.jar.Flush(); err != nil {
			log.add("warn", err.Error())
		}
	}
	if err != nil {
		if r.ctx.Err() != nil || errors.Is(err, context.Canceled) {
			return out.skip("cancelled-halted")
		}
		log.add("error", m.name+" ("+err.Error()+")")
		return out.fail(err.Error())
	}
	out.res, out.original = res, res.Body
	log.add("engine", fmt.Sprintf("%s (%d %s) - %.0f ms", m.name, res.Status, res.StatusText, res.DurationMs))
	if res.Stopped != "" {
		log.add("warn", m.name+": the event stream was cut short ("+res.Stopped+")")
	}
	if r.ctx.Err() != nil {
		// A stream stopped by hand: what it sent is kept, and nothing more is run on it.
		return out
	}
	e.sc.Req, e.sc.Res = rnCloneRequest(req), res

	for _, v := range m.postVars {
		var err error
		e.scripted(func() script.Outcome {
			var val any
			if val, err = rnEval(r.ctx, rnText(v.Value), &e.sc); err == nil {
				e.sc.Vars.Runtime[v.Name] = val
			}
			return script.Outcome{}
		})
		if err != nil {
			log.add("warn", "post-response variable "+v.Name+": "+err.Error())
		}
	}
	post := e.segments(m.postScripts)
	out.post = post.Tests
	if post.Error != "" {
		log.add("error", m.node.rel+": post-response script: "+post.Error)
		out.post = append(out.post, rnScriptFailure("Post-Response Script Error", post.Error))
	}
	asserts := slices.DeleteFunc(slices.Clone(m.req.Assertions), func(a model.KV) bool { return !a.Enabled })
	if len(asserts) > 0 {
		e.scripted(func() script.Outcome {
			out.assertions = rnAssert(r.ctx, asserts, &e.sc)
			return script.Outcome{}
		})
	}
	tests := e.segments(m.tests)
	out.tests = tests.Tests
	if tests.Error != "" {
		log.add("error", m.node.rel+": tests: "+tests.Error)
		out.tests = append(out.tests, rnScriptFailure("Test Script Error", tests.Error))
	}
	return out
}

// runRequest is bru.runRequest.
func (e *rnExec) runRequest(_ context.Context, rel string) (*model.HTTPResponse, error) {
	if e.depth >= 10 {
		return nil, errors.New("bru.runRequest: nested too deeply")
	}
	p := path.Clean(strings.ReplaceAll(rel, `\`, "/"))
	n := e.r.col.byRel[p]
	if n == nil || n.folder {
		n = e.r.col.byRel[p+"."+string(e.r.col.format)]
	}
	if n == nil || n.folder {
		return nil, fmt.Errorf("bru.runRequest: invalid request path - %s", rel)
	}
	m := rnMergeItem(e.r.col, n, n.item)
	e.r.fill(m)
	res := e.r.runItem(m, e.log, e.depth+1)
	if res.res == nil && res.err != "" {
		return nil, errors.New(res.err)
	}
	return res.res, nil
}
