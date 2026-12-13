package format

// What the .bru blocks mean: ports of bruToJson, collectionBruToJson, envToJson, the example
// parsers and filestore's formats/bru.

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// merge is lodash mergeWith, joining arrays.
func merge(dst, src M) {
	for k, v := range src {
		switch s := v.(type) {
		case M:
			if d, ok := dst[k].(M); ok {
				merge(d, s)
				continue
			}
		case []any:
			if d, ok := dst[k].([]any); ok {
				dst[k] = append(d, s...)
				continue
			}
		}
		dst[k] = v
	}
}

// entry is a pair as a named, possibly disabled ("~") value.
func entry(p pair) M {
	name, enabled := strings.CutPrefix(p.key, "~")
	var value any = p.value
	if p.list != nil {
		value = p.list
	}
	out := M{"name": name, "value": value, "enabled": !enabled}
	if len(p.annotations) > 0 {
		out["annotations"] = p.annotations
		for _, a := range p.annotations {
			if m := obj(a); m["name"] == "description" {
				d := str(m["value"])
				if strings.Contains(d, "\n") {
					d = strings.ReplaceAll(strings.ReplaceAll(d, `\'\'\'`, "'''"), `\\'`, `\'`)
				}
				out["description"] = d
				break
			}
		}
	}
	return out
}

func typed(e M) {
	l := arr(e["annotations"])
	for i := len(l) - 1; i >= 0; i-- {
		if t := str(obj(l[i])["name"]); isDataType(t) {
			if t != "string" {
				e["dataType"] = t
				e["value"] = parseByType(e["value"], t)
			}
			return
		}
	}
}

func entries(ps []pair) []any {
	out := []any{}
	for _, p := range ps {
		out = append(out, entry(p))
	}
	return out
}

func params(ps []pair, kind string) []any {
	out := entries(ps)
	each(out, func(m M) { m["type"] = kind })
	return out
}

func vars(ps []pair, withType bool) []any {
	out := entries(ps)
	each(out, func(m M) {
		if withType {
			typed(m)
		}
		name, local := strings.CutPrefix(str(m["name"]), "@")
		m["name"], m["local"] = name, local
	})
	return out
}

// contentType splits "value @contentType(x)".
func contentType(v string) (string, string) {
	t := strings.TrimRight(v, " \t\n")
	if i := strings.Index(t, "@contentType("); i >= 0 && strings.HasSuffix(t, ")") {
		return strings.TrimRight(t[:i], " \t\n"), t[i+len("@contentType(") : len(t)-1]
	}
	return v, ""
}

func fileArg(v string) (string, bool) {
	if strings.HasPrefix(v, "@file(") && strings.HasSuffix(v, ")") {
		return v[6 : len(v)-1], true
	}
	return v, false
}

func multipart(ps []pair) []any {
	out := entries(ps)
	each(out, func(m M) {
		m["type"] = "text"
		s, ok := m["value"].(string)
		if !ok {
			return
		}
		s, m["contentType"] = contentType(s)
		m["value"] = s
		if inner, ok := fileArg(s); ok {
			files := []any{}
			for _, f := range strings.Split(inner, "|") {
				if f != "" {
					files = append(files, f)
				}
			}
			m["type"], m["value"] = "file", files
		}
	})
	return out
}

func files(ps []pair) []any {
	out := entries(ps)
	each(out, func(m M) {
		s, ok := m["value"].(string)
		if !ok {
			return
		}
		s, ct := contentType(s)
		s, ct = strings.TrimSpace(s), strings.TrimSpace(ct)
		m["value"], m["contentType"] = s, ct
		if path, ok := fileArg(s); ok {
			m["filePath"], m["selected"] = path, m["enabled"]
			delete(m, "value")
			delete(m, "name")
			delete(m, "enabled")
		}
	})
	return out
}

func dict(ps []pair) M {
	m := M{}
	for _, p := range ps {
		if p.list != nil {
			m[p.key] = p.list
		} else {
			m[p.key] = p.value
		}
	}
	return m
}

// first is the value of the first pair with that name, "" if there is none.
func first(ps []pair, name string) string {
	for _, p := range ps {
		if p.key == name {
			return p.value
		}
	}
	return ""
}

func safeJSON(ps []pair, name string, fallback any) any {
	var v any
	if json.Unmarshal([]byte(first(ps, name)), &v) != nil || v == nil {
		return fallback
	}
	return v
}

func authBlock(mode string, ps []pair) M {
	pick := func(keys ...string) M {
		m := M{}
		for _, k := range keys {
			m[k] = first(ps, k)
		}
		return m
	}
	f := func(k string) string { return first(ps, k) }
	switch mode {
	case "awsv4":
		return M{mode: pick("accessKeyId", "secretAccessKey", "sessionToken", "service", "region", "profileName")}
	case "basic", "digest", "wsse":
		return M{mode: pick("username", "password")}
	case "ntlm":
		return M{mode: pick("username", "password", "domain")}
	case "bearer":
		return M{mode: pick("token")}
	case "apikey":
		return M{mode: pick("key", "value", "placement")}
	case "akamai-edgegrid":
		m := pick("accessToken", "clientToken", "clientSecret", "nonce", "timestamp", "baseURL", "headersToSign")
		m["maxBodySize"] = nil
		if n, ok := num(f("maxBodySize")); ok && f("maxBodySize") != "" {
			m["maxBodySize"] = n
		}
		return M{"akamaiEdgegrid": m}
	case "oauth1":
		key, isFile := fileArg(f("private_key"))
		kind := "text"
		if isFile {
			kind = "file"
		}
		return M{mode: M{"consumerKey": f("consumer_key"), "consumerSecret": f("consumer_secret"), "accessToken": f("access_token"),
			"accessTokenSecret": f("token_secret"), "callbackUrl": f("callback_url"), "verifier": f("verifier"),
			"signatureMethod": f("signature_method"), "privateKey": key, "privateKeyType": kind, "timestamp": f("timestamp"),
			"nonce": f("nonce"), "version": f("version"), "realm": f("realm"), "placement": f("placement"),
			"includeBodyHash": f("include_body_hash") == "true"}}
	case "oauth2":
		grant := f("grant_type")
		m := M{"grantType": grant}
		snake := map[string]string{"accessTokenUrl": "access_token_url", "refreshTokenUrl": "refresh_token_url", "username": "username",
			"password": "password", "clientId": "client_id", "clientSecret": "client_secret", "scope": "scope", "state": "state",
			"callbackUrl": "callback_url", "authorizationUrl": "authorization_url"}
		var keys []string
		switch grant {
		case "password":
			keys = []string{"accessTokenUrl", "refreshTokenUrl", "username", "password", "clientId", "clientSecret", "scope"}
		case "authorization_code":
			keys = []string{"callbackUrl", "authorizationUrl", "accessTokenUrl", "refreshTokenUrl", "clientId", "clientSecret", "scope", "state"}
			m["pkce"] = safeJSON(ps, "pkce", false)
		case "client_credentials":
			keys = []string{"accessTokenUrl", "refreshTokenUrl", "clientId", "clientSecret", "scope"}
		case "implicit":
			keys = []string{"callbackUrl", "authorizationUrl", "clientId", "scope", "state"}
		default:
			return M{mode: M{}}
		}
		for _, k := range keys {
			m[k] = f(snake[k])
		}
		def := func(k, name string, d any) { m[k] = or(f(name), d) }
		if grant != "implicit" {
			def("credentialsPlacement", "credentials_placement", "body")
			m["autoRefreshToken"] = safeJSON(ps, "auto_refresh_token", false)
		}
		def("credentialsId", "credentials_id", "credentials")
		def("tokenSource", "token_source", "access_token")
		def("tokenPlacement", "token_placement", "header")
		def("tokenHeaderPrefix", "token_header_prefix", "")
		def("tokenQueryKey", "token_query_key", "access_token")
		m["autoFetchToken"] = safeJSON(ps, "auto_fetch_token", true)
		return M{mode: m}
	}
	return nil
}

const oauth2Extra = "auth:oauth2:additional_params:"

var oauth2ExtraBlocks = []struct{ kind, block, sendIn string }{
	{"authorization", "auth_req:headers", "headers"}, {"authorization", "auth_req:queryparams", "queryparams"},
	{"token", "access_token_req:headers", "headers"}, {"token", "access_token_req:queryparams", "queryparams"}, {"token", "access_token_req:body", "body"},
	{"refresh", "refresh_token_req:headers", "headers"}, {"refresh", "refresh_token_req:queryparams", "queryparams"}, {"refresh", "refresh_token_req:body", "body"},
}

func addOAuth2Extra(auth, raw M) {
	o := obj(auth["oauth2"])
	grant := str(o["grantType"])
	if grant == "" {
		return
	}
	extra := M{}
	for _, b := range oauth2ExtraBlocks {
		if b.kind == "authorization" && grant != "authorization_code" && grant != "implicit" || b.kind != "authorization" && grant == "implicit" {
			continue
		}
		each(raw[oauth2Extra+b.block], func(e M) {
			e["sendIn"] = b.sendIn
			l, _ := extra[b.kind].([]any)
			extra[b.kind] = append(l, e)
		})
	}
	if len(extra) > 0 {
		o["additionalParameters"] = extra
	}
}

var bruMethods = map[string]bool{"get": true, "post": true, "put": true, "delete": true, "patch": true, "options": true, "head": true, "connect": true, "trace": true}

var scriptBlocks = map[string]string{
	"script:pre-request": "req", "script:post-response": "res",
	"script:grpc:before-call-start": "beforeCallStart", "script:grpc:before-message-send": "beforeMessageSend",
	"script:grpc:after-message-receive": "afterMessageReceive", "script:grpc:after-call-end": "afterCallEnd",
}

// bruBlocks reads a request, folder or collection file into bruToJson's shape.
func bruBlocks(content string, collection bool) (M, error) {
	p := newScanner(content)
	out := M{}
	for {
		p.skip(" \t\n")
		if p.end() {
			return out, nil
		}
		name := p.header()
		var part M
		switch {
		case name == "example" && !collection:
			text, err := p.textBlock()
			if err != nil {
				return nil, err
			}
			ex, err := parseExample(text)
			if err != nil {
				return nil, fmt.Errorf("format: example: %w", err)
			}
			part = M{"examples": []any{ex}}
		case name == "body" || name == "tests" || name == "docs" || scriptBlocks[name] != "" ||
			name == "body:json" || name == "body:text" || name == "body:xml" || name == "body:sparql" ||
			name == "body:graphql" || name == "body:graphql:vars":
			text, err := p.textBlock()
			if err != nil {
				return nil, err
			}
			text = outdent(text, 2)
			switch {
			case name == "tests" || name == "docs":
				part = M{name: text}
			case scriptBlocks[name] != "":
				part = M{"script": M{scriptBlocks[name]: text}}
			case name == "body":
				part = M{"http": M{"body": "json"}, "body": M{"json": text}}
			case name == "body:graphql":
				part = M{"body": M{"graphql": M{"query": text}}}
			case name == "body:graphql:vars":
				part = M{"body": M{"graphql": M{"variables": text}}}
			default:
				part = M{"body": M{strings.TrimPrefix(name, "body:"): text}}
			}
		default:
			ps, err := p.dictionary()
			if err != nil {
				return nil, err
			}
			part = bruDictionary(name, ps, collection)
			if part == nil {
				return nil, p.fail(fmt.Sprintf("unknown block %q", name))
			}
		}
		merge(out, part)
	}
}

func bruDictionary(name string, ps []pair, collection bool) M {
	switch {
	case name == "meta":
		meta := dict(ps)
		if collection {
			meta["type"] = "collection"
		} else {
			meta["seq"] = or(meta["seq"], 1)
			meta["type"] = or(meta["type"], "http")
		}
		return M{"meta": meta}
	case name == "auth" && collection:
		return M{"auth": M{"mode": or(dict(ps)["mode"], "none")}}
	case name == "settings":
		return M{"settings": bruSettings(dict(ps))}
	case name == "app":
		d := dict(ps)
		return M{"app": M{"code": orNull(d["code"]), "enabled": d["enabled"] == "true"}}
	case name == "grpc" || name == "ws":
		return M{name: dict(ps)}
	case bruMethods[name]:
		d := dict(ps)
		if d["method"] == nil {
			d["method"] = name
		}
		return M{"http": d}
	case name == "http":
		return M{"http": dict(ps)}
	case name == "query" || name == "params:query":
		return M{"params": params(ps, "query")}
	case name == "params:path":
		return M{"params": params(ps, "path")}
	case name == "headers" || name == "metadata":
		return M{name: entries(ps)}
	case name == "assert":
		return M{"assertions": entries(ps)}
	case name == "vars:pre-request":
		return M{"vars": M{"req": vars(ps, true)}}
	case name == "vars:post-response":
		return M{"vars": M{"res": vars(ps, false)}}
	case strings.HasPrefix(name, oauth2Extra):
		return M{name: entries(ps)}
	case strings.HasPrefix(name, "auth:"):
		if a := authBlock(strings.TrimPrefix(name, "auth:"), ps); a != nil {
			return M{"auth": a}
		}
	case name == "body:form-urlencoded":
		return M{"body": M{"formUrlEncoded": entries(ps)}}
	case name == "body:multipart-form":
		return M{"body": M{"multipartForm": multipart(ps)}}
	case name == "body:file":
		return M{"body": M{"file": files(ps)}}
	case name == "body:grpc":
		return M{"body": M{"mode": "grpc", "grpc": []any{M{"name": first(ps, "name"), "content": first(ps, "content")}}}}
	case name == "body:ws":
		return M{"body": M{"mode": "ws", "ws": []any{M{"name": first(ps, "name"), "type": first(ps, "type"),
			"content": first(ps, "content"), "selected": first(ps, "selected") == "true"}}}}
	}
	return nil
}

func bruSettings(s M) M {
	out := M{"encodeUrl": s["encodeUrl"] == "true", "timeout": 0}
	if t, ok := s["timeout"].(string); ok {
		if t == "inherit" {
			out["timeout"] = t
		} else if f, ok := num(t); ok {
			out["timeout"] = int(f)
		}
	}
	for _, k := range []string{"followRedirects", "forwardAuthorizationHeader"} {
		if v, ok := s[k]; ok {
			out[k] = v == "true"
		}
	}
	if truthy(s["maxRedirects"]) {
		if f, ok := num(s["maxRedirects"]); ok && f >= 0 && !math.IsInf(f, 0) {
			out["maxRedirects"] = math.Trunc(f)
		}
	}
	if f, ok := num(s["keepAliveInterval"]); ok && f != 0 {
		out["keepAliveInterval"] = f
	}
	if names := omitHeaders(s["omitHeaders"]); names != nil {
		out["omitHeaders"] = names
	}
	return out
}

func orDefault(v, d any) any {
	if v == nil {
		return d
	}
	return v
}

var bruTypes = map[string]string{"http": "http-request", "graphql": "graphql-request", "grpc": "grpc-request", "ws": "ws-request"}

func seqOf(v any) int {
	if s := str(v); s != "" {
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int(f)
		}
	}
	return 1
}

func bruItem(content string) (M, error) {
	j, err := bruBlocks(content, false)
	if err != nil {
		return nil, err
	}
	meta := obj(j["meta"])
	tagList := orDefault(meta["tags"], []any{})
	if arr(tagList) == nil {
		tagList = []any{}
	}
	var app any
	if a := obj(j["app"]); a != nil {
		app = a
	}
	base := M{"name": meta["name"], "seq": seqOf(meta["seq"]), "tags": tagList, "settings": orDefault(j["settings"], M{}), "app": app}
	if meta["type"] == "app" {
		base["type"] = "app"
		return base, nil
	}
	kind := str(meta["type"])
	if bruTypes[kind] == "" {
		kind = "http"
	}
	base["type"] = bruTypes[kind]
	body := obj(orDefault(j["body"], M{}))
	auth := obj(orDefault(j["auth"], M{}))
	urlBlock := map[string]string{"grpc": "grpc", "ws": "ws"}[kind]
	url := get(j, "http", "url")
	if urlBlock != "" && get(j, urlBlock, "url") != nil {
		url = get(j, urlBlock, "url")
	}
	r := M{"url": url, "headers": orDefault(j["headers"], []any{}), "auth": auth, "body": body,
		"script": orDefault(j["script"], M{}), "vars": orDefault(j["vars"], M{}),
		"assertions": orDefault(j["assertions"], []any{}), "tests": orDefault(j["tests"], ""), "docs": orDefault(j["docs"], "")}
	switch kind {
	case "grpc":
		r["method"] = orDefault(get(j, "grpc", "method"), "")
		r["headers"] = orDefault(j["metadata"], []any{})
		r["methodType"] = get(j, "grpc", "methodType")
		r["protoPath"] = get(j, "grpc", "protoPath")
	default:
		r["method"] = strings.ToUpper(str(get(j, "http", "method")))
	}
	switch kind {
	case "grpc", "ws":
		auth["mode"] = orDefault(get(j, kind, "auth"), "none")
		if j["body"] == nil {
			r["body"] = M{"mode": kind, kind: []any{M{"name": "message 1", "content": "{}"}}}
		}
	default:
		r["params"] = orDefault(j["params"], []any{})
		auth["mode"] = orDefault(get(j, "http", "auth"), "none")
		body["mode"] = orDefault(get(j, "http", "body"), "none")
	}
	addOAuth2Extra(auth, j)
	base["request"] = r
	base["examples"] = list(j["examples"], func(e M) any {
		return bruExample(e, bruTypes[kind], str(get(j, "http", "method")))
	})
	return base, nil
}

func bruRoot(content string) (M, error) {
	j, err := bruBlocks(content, true)
	if err != nil {
		return nil, err
	}
	auth := obj(orDefault(j["auth"], M{}))
	addOAuth2Extra(auth, j)
	root := M{"request": M{"headers": orDefault(j["headers"], []any{}), "auth": auth, "script": orDefault(j["script"], M{}),
		"vars": orDefault(j["vars"], M{}), "tests": orDefault(j["tests"], "")}, "docs": orDefault(j["docs"], "")}
	if meta := obj(j["meta"]); meta != nil {
		m := M{"name": meta["name"], "tags": tags(meta["tags"])}
		if meta["seq"] != nil {
			m["seq"] = seqOf(meta["seq"])
		}
		root["meta"] = m
	}
	return root, nil
}

func bruEnvironment(content string) (M, error) {
	p := newScanner(content)
	variables := []any{}
	env := M{}
	for {
		p.skip(" \t\n")
		if p.end() {
			env["variables"] = variables
			return env, nil
		}
		switch {
		case p.eat("color:"):
			env["color"] = strings.TrimSpace(p.line())
		case p.eat("extends:"):
			if ext := extendsOf(strings.TrimSpace(p.line())); ext != nil {
				env["extends"] = ext
			}
		default:
			name := p.header()
			switch {
			case name == "extends":
				ps, err := p.array(true)
				if err != nil {
					return nil, err
				}
				names := []any{}
				for _, pr := range ps {
					if pr.key != "" {
						names = append(names, pr.key)
					}
				}
				if ext := extendsOf(names); ext != nil {
					env["extends"] = ext
				}
			case name == "vars":
				ps, err := p.dictionary()
				if err != nil {
					return nil, err
				}
				for _, pr := range ps {
					v := entry(pr)
					typed(v)
					v["secret"], v["type"] = false, "text"
					variables = append(variables, orphanRows(v)...)
				}
			case name == "vars:secret":
				ps, err := p.array(false)
				if err != nil {
					return nil, err
				}
				for _, pr := range ps {
					if pr.key == "" {
						continue
					}
					v := entry(pr)
					typed(v)
					v["secret"], v["type"] = true, "text"
					variables = append(variables, v)
				}
			case strings.HasPrefix(name, "vars:externalsecrets:"):
				kind := strings.TrimPrefix(name, "vars:externalsecrets:")
				ps, err := p.dictionary()
				if err != nil {
					return nil, err
				}
				if key := secretFields[kind]; key != "" {
					l := []any{}
					for _, pr := range ps {
						e := entry(pr)
						if e["name"] == "" {
							continue
						}
						m := M{"name": e["name"], key: pr.value, "enabled": e["enabled"]}
						if a := e["annotations"]; a != nil {
							m["annotations"] = a
						}
						l = append(l, m)
					}
					env["externalSecrets"] = M{"type": kind, "variables": l}
				}
			default:
				return nil, p.fail(fmt.Sprintf("unknown block %q", name))
			}
		}
	}
}

// orphanRows gives each stacked @description but the last a row of its own, as Bruno does.
func orphanRows(v M) []any {
	var descs, others []any
	for _, a := range arr(v["annotations"]) {
		if obj(a)["name"] == "description" {
			descs = append(descs, a)
		} else {
			others = append(others, a)
		}
	}
	if len(descs) <= 1 {
		return []any{v}
	}
	var out []any
	for _, d := range descs[:len(descs)-1] {
		out = append(out, M{"name": "", "value": "", "type": "text", "secret": false, "enabled": v["enabled"],
			"annotations": []any{d}, "description": str(obj(d)["value"])})
	}
	last := descs[len(descs)-1]
	v["annotations"], v["description"] = append(others, last), str(obj(last)["value"])
	return append(out, v)
}

// parseExample reads the inside of an example block.
func parseExample(content string) (M, error) {
	lines := strings.Split(content, "\n")
	min := -1
	for _, l := range lines {
		if strings.TrimSpace(l) != "" && (min < 0 || indentOf(l) < min) {
			min = indentOf(l)
		}
	}
	for i, l := range lines {
		if strings.TrimSpace(l) != "" {
			lines[i] = l[min:]
		}
	}
	p := newScanner(strings.TrimSpace(strings.Join(lines, "\n")))
	out := M{}
	for {
		p.skip(" \t\n")
		if p.end() {
			return out, nil
		}
		n := strings.IndexByte(p.rest(), ':')
		if n < 0 {
			return nil, p.fail("expected key:")
		}
		key := strings.TrimSpace(p.rest()[:n])
		p.i += n + 1
		p.skip(" \t")
		switch key {
		case "name":
			out["name"] = strings.TrimSpace(p.line())
		case "description":
			if strings.HasPrefix(p.rest(), "'''") {
				if n := strings.Index(p.rest()[3:], "'''"); n >= 0 {
					out["description"] = strings.TrimSpace(outdent(p.rest()[3:3+n], 2))
					p.i += n + 6
					continue
				}
			}
			out["description"] = strings.TrimSpace(p.line())
		case "request", "response":
			text, err := p.textBlock()
			if err != nil {
				return nil, err
			}
			parse := exampleRequest
			if key == "response" {
				parse = exampleResponse
			}
			v, err := parse(outdent(text, 2))
			if err != nil {
				return nil, err
			}
			out[key] = v
		default:
			return nil, p.fail("unknown example key " + key)
		}
	}
}

// exampleKey reads "name:" where the name may itself hold colons.
func exampleKey(p *scanner) string {
	for _, k := range []string{"url", "method", "mode", "params:path", "params:query", "headers", "status", "body:graphql:vars",
		"body:graphql", "body:json", "body:text", "body:xml", "body:sparql", "body:form-urlencoded", "body:multipart-form", "body:file", "body"} {
		start := p.i
		if p.eat(k) {
			p.skip(" \t")
			if p.eat(":") {
				p.skip(" \t")
				return k
			}
			p.i = start
		}
	}
	return ""
}

func exampleRequest(content string) (M, error) {
	p := newScanner(content)
	out := M{}
	for {
		p.skip(" \t\n")
		if p.end() {
			return out, nil
		}
		var part M
		switch key := exampleKey(p); key {
		case "url", "method":
			part = M{key: strings.TrimSpace(p.line())}
		case "mode":
			part = M{"body": M{"mode": or(strings.TrimSpace(p.line()), "none")}}
		case "body:json", "body:text", "body:xml", "body:sparql", "body:graphql", "body:graphql:vars":
			text, err := p.textBlock()
			if err != nil {
				return nil, err
			}
			text = outdent(text, 2)
			switch key {
			case "body:graphql":
				part = M{"body": M{"mode": "graphql", "graphql": M{"query": text}}}
			case "body:graphql:vars":
				part = M{"body": M{"mode": "graphql", "graphql": M{"variables": text}}}
			default:
				mode := strings.TrimPrefix(key, "body:")
				part = M{"body": M{"mode": mode, mode: text}}
			}
		case "params:path", "params:query", "headers", "body:form-urlencoded", "body:multipart-form", "body:file":
			ps, err := p.dictionary()
			if err != nil {
				return nil, err
			}
			switch key {
			case "params:path":
				part = M{"params": params(ps, "path")}
			case "params:query":
				part = M{"params": params(ps, "query")}
			case "headers":
				part = M{"headers": entries(ps)}
			case "body:form-urlencoded":
				part = M{"body": M{"mode": "formUrlEncoded", "formUrlEncoded": entries(ps)}}
			case "body:multipart-form":
				part = M{"body": M{"mode": "multipartForm", "multipartForm": multipart(ps)}}
			default:
				part = M{"body": M{"mode": "file", "file": files(ps)}}
			}
		default:
			return nil, p.fail("unknown example request key")
		}
		merge(out, part)
	}
}

func exampleResponse(content string) (M, error) {
	p := newScanner(content)
	out := M{}
	for {
		p.skip(" \t\n")
		if p.end() {
			return out, nil
		}
		switch exampleKey(p) {
		case "headers":
			ps, err := p.dictionary()
			if err != nil {
				return nil, err
			}
			out["headers"] = entries(ps)
		case "status":
			ps, err := p.dictionary()
			if err != nil {
				return nil, err
			}
			out["status"], out["statusText"] = or(first(ps, "code"), "200"), or(first(ps, "text"), "OK")
		case "body":
			text, err := p.textBlock()
			if err != nil {
				return nil, err
			}
			body := M{}
			b := newScanner(text)
			for {
				b.skip(" \t\n")
				if b.end() {
					break
				}
				if b.eat("type:") {
					body["type"] = strings.TrimSpace(b.line())
				} else if b.eat("content:") {
					b.skip(" \t")
					n := -1
					if b.eat("'''") {
						n = strings.Index(b.rest(), "'''")
					}
					if n < 0 {
						return nil, p.fail("bad example response content")
					}
					c := strings.TrimSuffix(b.rest()[:n], "  ")
					c = strings.TrimSuffix(strings.TrimPrefix(c, "\n"), "\n")
					body["content"] = outdent(c, 4)
					b.i += n + 3
				} else {
					return nil, p.fail("unknown example response body key")
				}
			}
			out["body"] = body
		default:
			return nil, p.fail("unknown example response key")
		}
	}
}

// bruExample is filestore's bruExampleToJson.
func bruExample(j M, itemType, method string) M {
	status, statusText := orDefault(get(j, "response", "status"), "200"), orDefault(get(j, "response", "statusText"), "OK")
	if _, ok := num(status); !ok {
		if _, ok := num(statusText); ok {
			status, statusText = statusText, status // swapped by old Postman imports
		}
	}
	code, ok := num(status)
	if !ok || code == 0 {
		code = 200
	}
	return M{
		"type": itemType, "name": j["name"], "description": orDefault(j["description"], ""),
		"request": M{
			"method":  or(get(j, "request", "method"), method),
			"url":     get(j, "request", "url"),
			"headers": orDefault(get(j, "request", "headers"), []any{}),
			"body":    orDefault(get(j, "request", "body"), M{"mode": "none"}),
			"params":  orDefault(get(j, "request", "params"), []any{}),
		},
		"response": M{
			"headers": list(get(j, "response", "headers"), func(h M) any { return M{"name": h["name"], "value": h["value"]} }),
			"status":  code, "statusText": or(statusText, "OK"),
			"body": M{"type": orDefault(get(j, "response", "body", "type"), "json"), "content": orDefault(get(j, "response", "body", "content"), "")},
		},
	}
}
