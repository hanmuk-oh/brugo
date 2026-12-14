package script

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// host is what prelude.js builds the script API on.
func (m *machine) host() *goja.Object {
	c := m.c
	h := m.vm.NewObject()
	set := func(name string, v any) { h.Set(name, v) }
	undef := goja.Undefined()

	set("cwd", c.CollectionPath)
	set("envName", c.EnvName)
	set("collectionName", c.CollectionName)
	iteration := map[string]any{"index": c.Iteration, "total": c.TotalIterations}
	set("iteration", m.toJS(iteration))

	// variables
	set("get", func(scope, key string) goja.Value {
		if scope == "process" {
			if c.Vars != nil {
				if v, ok := c.Vars.Process[key]; ok {
					return m.vm.ToValue(v)
				}
			}
			return undef
		}
		if v, ok := (*m.scope(scope))[key]; ok {
			return m.toJS(v)
		}
		return undef
	})
	set("has", func(scope, key string) bool {
		_, ok := (*m.scope(scope))[key]
		return ok
	})
	set("set", func(scope, key string, value goja.Value) {
		s := m.scope(scope)
		v := m.fromJS(value)
		if old, ok := (*s)[key]; ok && reflect.DeepEqual(old, v) {
			return
		}
		if *s == nil {
			*s = map[string]any{}
		}
		(*s)[key] = v
		m.changed(scope)
	})
	set("del", func(scope, key string) {
		s := m.scope(scope)
		if _, ok := (*s)[key]; !ok || scope == "env" && key == "__name__" {
			return
		}
		delete(*s, key)
		m.changed(scope)
	})
	set("clear", func(scope string) {
		for k := range *m.scope(scope) {
			if scope == "env" && k == "__name__" {
				continue
			}
			delete(*m.scope(scope), k)
			m.changed(scope)
		}
	})
	set("all", func(scope string) goja.Value {
		all := map[string]any{}
		for k, v := range *m.scope(scope) {
			if scope != "env" || k != "__name__" {
				all[k] = v
			}
		}
		return m.toJS(all)
	})
	set("persist", func(scope, key string) {
		switch scope {
		case "env":
			m.out.PersistEnv = append(m.out.PersistEnv, key)
		case "global":
			m.out.PersistGlobal = append(m.out.PersistGlobal, key)
		}
	})
	set("interpolate", func(v goja.Value) goja.Value {
		if v == nil || c.Vars == nil {
			return v
		}
		if _, ok := v.(*goja.Object); !ok {
			if s, ok := v.Export().(string); ok {
				return m.vm.ToValue(c.Vars.Interpolate(s))
			}
			return v
		}
		s, err := m.stringify(undef, v)
		if err != nil {
			panic(err)
		}
		out, err := m.parse(undef, m.vm.ToValue(c.Vars.Interpolate(s.String())))
		if err != nil {
			return v
		}
		return out
	})

	// runner, console, tests
	set("skip", func() { m.out.SkipRequest = true })
	set("stop", func() { m.out.StopExecution = true })
	set("next", func(name string) { m.out.NextRequest = &name })
	set("log", func(level, text string) {
		if c.Log != nil {
			c.Log(level, text)
		}
	})
	set("result", func(description, status string, failure goja.Value) {
		check := Check{Description: description, Status: status}
		if failure != nil && !goja.IsUndefined(failure) {
			s := failure.String()
			check.Error = &s
		}
		m.out.Tests = append(m.out.Tests, check)
	})
	set("assertions", func() goja.Value {
		list := []map[string]any{}
		for _, a := range c.Assertions {
			op, operand, _ := parseOperator(a.RhsExpr)
			r := map[string]any{"status": a.Status, "lhsExpr": a.LhsExpr, "rhsExpr": a.RhsExpr, "operator": op, "rhsOperand": operand}
			if a.Error != nil {
				r["error"] = *a.Error
			}
			list = append(list, r)
		}
		return m.toJS(list)
	})

	// timers and requests
	set("timer", func(ms float64, fn goja.Callable) {
		ms = math.Max(0, math.Min(ms, math.MaxInt32))
		m.timers = append(m.timers, timer{time.Now().Add(time.Duration(ms * float64(time.Millisecond))), func() error {
			_, err := fn(undef)
			return err
		}})
	})
	set("send", m.send)
	set("run", m.run)

	m.hostRequest(set)
	m.hostResponse(set)
	m.hostCookies(set)

	set("quick", assertQuick)
	set("quickExpect", expectQuick)

	// libraries
	set("lib", func(name string) goja.Value {
		p, err := program(name)
		if err != nil {
			m.throw("Cannot find module %s", name)
		}
		f, err := m.vm.RunProgram(p)
		if err != nil {
			panic(err)
		}
		fn, _ := goja.AssertFunction(f)
		module, exports := m.vm.NewObject(), m.vm.NewObject()
		module.Set("exports", exports)
		if _, err := fn(undef, module, exports); err != nil {
			panic(err)
		}
		return module.Get("exports")
	})
	set("jsonSchema", schemaMismatch)
	set("random", func(n int) goja.ArrayBuffer {
		if n < 0 || n > 65536 {
			m.throw("getRandomValues: too many bytes")
		}
		b := make([]byte, n)
		rand.Read(b)
		return m.vm.NewArrayBuffer(b)
	})
	// As the atob and btoa packages do under Node: one character per byte, never failing.
	set("atob", func(s string) string {
		s = strings.Map(func(r rune) rune {
			switch {
			case r == '-':
				return '+'
			case r == '_':
				return '/'
			case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '+', r == '/':
				return r
			}
			return -1
		}, s)
		if len(s)%4 == 1 {
			s = s[:len(s)-1]
		}
		b, _ := base64.RawStdEncoding.DecodeString(s)
		out := make([]rune, len(b))
		for i, x := range b {
			out[i] = rune(x)
		}
		return string(out)
	})
	set("btoa", func(s string) string {
		b := make([]byte, 0, len(s))
		for _, r := range s {
			b = append(b, byte(r))
		}
		return base64.StdEncoding.EncodeToString(b)
	})

	// local modules, kept inside the collection
	set("resolve", func(dir, mod string) string {
		if dir == "" {
			dir = c.CollectionPath
		}
		file := mod
		if !filepath.IsAbs(file) {
			file = filepath.Join(dir, file)
		}
		if filepath.Ext(file) == "" {
			file += ".js"
		}
		rel, err := filepath.Rel(c.CollectionPath, file)
		if c.CollectionPath == "" || err != nil || !filepath.IsLocal(rel) {
			m.throw("Cannot find module %s: it is outside the collection", mod)
		}
		return file
	})
	set("dirname", filepath.Dir)
	set("read", func(file string) string {
		b, err := os.ReadFile(file)
		if err != nil {
			m.throw("Cannot find module %s", file)
		}
		return string(b)
	})
	return h
}

// scope is the variable map of that name, never nil as a pointer.
func (m *machine) scope(name string) *map[string]any {
	if name == "iteration" {
		return &m.c.IterationData
	}
	s := m.c.Vars
	if s == nil {
		s = &model.Scopes{}
		m.c.Vars = s
	}
	switch name {
	case "global":
		return &s.Global
	case "collection":
		return &s.Collection
	case "env":
		return &s.Env
	case "folder":
		return &s.Folder
	case "request":
		return &s.Request
	}
	return &s.Runtime
}

func (m *machine) changed(scope string) {
	switch scope {
	case "env":
		m.out.EnvChanged, m.c.EnvChanged = true, true
	case "global":
		m.out.GlobalChanged, m.c.GlobalChanged = true, true
	}
}

func (m *machine) url() string {
	if m.c.Req == nil {
		return ""
	}
	if m.c.Vars == nil {
		return m.c.Req.URL
	}
	return m.c.Vars.Interpolate(m.c.Req.URL)
}

func headerValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// removeHeaders drops the headers whose name matches.
func removeHeaders(list []model.KV, match func(string) bool) []model.KV {
	var out []model.KV
	for _, h := range list {
		if !match(h.Name) {
			out = append(out, h)
		}
	}
	return out
}

func (m *machine) hostRequest(set func(string, any)) {
	r := m.c.Req
	undef := goja.Undefined()
	set("request", func() goja.Value {
		if r == nil {
			return goja.Null()
		}
		params := []map[string]any{}
		for _, p := range m.c.PathParams {
			if p.Enabled {
				params = append(params, map[string]any{"name": p.Name, "value": p.Value, "type": "path"})
			}
		}
		tags := m.c.Tags
		if tags == nil {
			tags = []string{}
		}
		return m.toJS(map[string]any{"name": m.c.RequestName, "tags": tags, "pathParams": params, "timeout": r.TimeoutMs})
	})
	set("url", func() string { return r.URL })
	set("setUrl", func(v string) { r.URL = v })
	set("method", func() string { return r.Method })
	set("setMethod", func(v string) { r.Method = v })
	set("timeout", func() int { return r.TimeoutMs })
	set("setTimeout", func(ms int) { r.TimeoutMs = ms })
	set("setMaxRedirects", func(n int) { r.MaxRedirects = &n })
	set("noParse", func() { r.NoParseJSON = true })

	set("headers", func() goja.Value {
		o := m.vm.NewObject()
		for _, h := range r.Headers {
			if h.Enabled {
				o.Set(h.Name, headerValue(h.Value))
			}
		}
		return o
	})
	set("headerEntries", func() goja.Value {
		list := []map[string]any{}
		for _, h := range r.Headers {
			e := map[string]any{"key": h.Name, "value": headerValue(h.Value)}
			if !h.Enabled {
				e["disabled"] = true
			}
			list = append(list, e)
		}
		return m.toJS(list)
	})
	setHeader := func(name string, value goja.Value) {
		at := len(r.Headers)
		for i, h := range r.Headers {
			if h.Enabled && h.Name == name {
				at = i
				break
			}
		}
		rest := removeHeaders(r.Headers[min(at+1, len(r.Headers)):], func(n string) bool { return n == name })
		head := append([]model.KV(nil), r.Headers[:at]...)
		if value != nil && !goja.IsNull(value) {
			head = append(head, model.KV{Name: name, Value: value.String(), Enabled: true})
		}
		r.Headers = append(head, rest...)
	}
	set("setHeader", setHeader)
	set("setHeaders", func(pairs [][]string) {
		r.Headers = nil
		for _, p := range pairs {
			r.Headers = append(r.Headers, model.KV{Name: p[0], Value: p[1], Enabled: true})
		}
	})
	set("deleteHeader", func(name string) {
		r.Headers = removeHeaders(r.Headers, func(n string) bool { return n == name })
		r.RemovedHeaders = append(r.RemovedHeaders, name)
	})
	set("removeHeaderAnyCase", func(name string) {
		r.Headers = removeHeaders(r.Headers, func(n string) bool { return strings.EqualFold(n, name) })
	})

	set("reqBody", func() goja.Value {
		if r == nil || len(r.Body) == 0 {
			return undef
		}
		return m.vm.ToValue(string(r.Body))
	})
	set("setBody", func(body goja.Value, isJSON bool) {
		if body == nil || goja.IsNull(body) {
			r.Body = nil
			return
		}
		r.Body = []byte(body.String())
		if !isJSON {
			return
		}
		for _, h := range r.Headers {
			if h.Enabled && strings.EqualFold(h.Name, "content-type") {
				return
			}
		}
		r.Headers = append(r.Headers, model.KV{Name: "content-type", Value: "application/json", Enabled: true})
	})
	set("setBodyBytes", func(b goja.ArrayBuffer, offset, length int) {
		r.Body = bytes.Clone(b.Bytes()[offset : offset+length])
	})
}

// headerObject is Node's view of response headers: repeats joined, set-cookie a list.
func headerObject(headers []model.KV) map[string]any {
	out := map[string]any{}
	for _, h := range headers {
		name, value := strings.ToLower(h.Name), headerValue(h.Value)
		if name == "set-cookie" {
			list, _ := out[name].([]string)
			out[name] = append(list, value)
		} else if old, ok := out[name].(string); ok {
			out[name] = old + ", " + value
		} else {
			out[name] = value
		}
	}
	return out
}

var bom = []byte("\ufeff")

func (m *machine) hostResponse(set func(string, any)) {
	r := m.c.Res
	set("response", func() goja.Value {
		if r == nil {
			return goja.Null()
		}
		headers, _ := json.Marshal(headerObject(r.Headers))
		return m.toJS(map[string]any{
			"status": r.Status, "statusText": r.StatusText, "headers": string(headers),
			"responseTime": math.Round(r.DurationMs), "url": r.URL,
			"parse": m.c.Req == nil || !m.c.Req.NoParseJSON,
		})
	})
	set("resBody", func() string { return string(bytes.TrimPrefix(r.Body, bom)) })
	set("resSize", func() int { return len(r.Body) })
	set("setResBody", func(s string) { r.Body = []byte(s) })
	set("byteLength", func(s string) int { return len(s) })
	set("resHeaderEntries", func() goja.Value {
		list := []map[string]any{}
		for _, h := range r.Headers {
			list = append(list, map[string]any{"key": h.Name, "value": headerValue(h.Value)})
		}
		return m.toJS(list)
	})
}

func (m *machine) hostCookies(set func(string, any)) {
	jar := func() Cookies {
		if m.c.Cookies == nil {
			m.throw("cookies are not available here")
		}
		return m.c.Cookies
	}
	target := func(url goja.Value) string {
		if url == nil || goja.IsNull(url) || goja.IsUndefined(url) {
			return m.url()
		}
		return url.String()
	}
	check := func(err error) {
		if err != nil {
			m.throw("%s", err.Error())
		}
	}
	set("cookiesFor", func(url goja.Value) goja.Value {
		list := jar().For(target(url))
		if list == nil {
			list = []map[string]any{}
		}
		return m.toJS(list)
	})
	set("cookieSet", func(url goja.Value, cookie map[string]any) { check(jar().Set(target(url), cookie)) })
	set("cookieDelete", func(url goja.Value, name string) { check(jar().Delete(target(url), name)) })
	set("cookieClear", func() { check(jar().Clear()) })
}
