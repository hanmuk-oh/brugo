package format

import (
	"errors"
	"fmt"
	"math"
	"strings"
)

func ymlKV(e M) M {
	out := M{"name": str(e["name"]), "value": str(e["value"]), "enabled": e["disabled"] != true}
	if d := text(e["description"]); strings.TrimSpace(d) != "" {
		out["description"] = d
	}
	return out
}

func ymlKVs(v any) []any { return list(v, func(e M) any { return ymlKV(e) }) }

func ymlParams(v any) []any {
	return list(v, func(e M) any {
		out := ymlKV(e)
		out["type"] = e["type"]
		return out
	})
}

func orNull(v any) any { return or(v, nil) }

func ymlAuth(v any) M {
	out := M{"mode": "none"}
	if v == "inherit" {
		out["mode"] = "inherit"
		return out
	}
	a := obj(v)
	if a == nil {
		return out
	}
	pick := func(keys ...string) M {
		m := M{}
		for _, k := range keys {
			m[k] = orNull(a[k])
		}
		return m
	}
	switch t := str(a["type"]); t {
	case "akamai-edgegrid":
		m := M{"maxBodySize": nil}
		for _, k := range []string{"accessToken", "clientToken", "clientSecret", "nonce", "timestamp", "baseURL", "headersToSign"} {
			m[k] = or(a[k], "")
		}
		if f, ok := a["maxBodySize"].(float64); ok {
			m["maxBodySize"] = f
		}
		out["mode"], out["akamaiEdgegrid"] = t, m
	case "awsv4":
		out["mode"], out[t] = t, pick("accessKeyId", "secretAccessKey", "sessionToken", "service", "region", "profileName")
	case "basic", "digest", "wsse":
		out["mode"], out[t] = t, pick("username", "password")
	case "ntlm":
		out["mode"], out[t] = t, pick("username", "password", "domain")
	case "bearer":
		out["mode"], out[t] = t, M{"token": or(a["token"], "")}
	case "apikey":
		m := pick("key", "value")
		switch a["placement"] {
		case "query":
			m["placement"] = "queryparams"
		case "header":
			m["placement"] = "header"
		default:
			m["placement"] = nil
		}
		out["mode"], out[t] = t, m
	case "oauth1":
		m := pick("consumerKey", "consumerSecret", "accessToken", "accessTokenSecret", "callbackUrl", "verifier", "timestamp", "nonce", "realm")
		m["signatureMethod"] = or(a["signatureMethod"], "HMAC-SHA1")
		m["version"] = or(a["version"], "1.0")
		m["placement"] = or(a["placement"], "header")
		m["includeBodyHash"] = or(a["includeBodyHash"], false)
		if pk := obj(a["privateKey"]); pk != nil {
			m["privateKey"], m["privateKeyType"] = orNull(pk["value"]), pk["type"]
		} else {
			m["privateKey"], m["privateKeyType"] = orNull(a["privateKey"]), "text"
		}
		out["mode"], out[t] = t, m
	case "oauth2":
		out["mode"], out[t] = t, ymlOAuth2(a)
	}
	return out
}

func ymlOAuth2(a M) any {
	flow := str(a["flow"])
	grant := flow
	if flow == "resource_owner_password_credentials" {
		grant = "password"
	} else if flow != "client_credentials" && flow != "authorization_code" && flow != "implicit" {
		return nil
	}
	o := M{"grantType": grant, "pkce": false, "tokenSource": "access_token", "autoRefreshToken": false, "autoFetchToken": true}
	for _, k := range []string{"username", "password", "callbackUrl", "authorizationUrl", "accessTokenUrl", "clientId", "clientSecret",
		"scope", "state", "credentialsPlacement", "credentialsId", "tokenPlacement", "tokenHeaderPrefix", "tokenQueryKey", "refreshTokenUrl"} {
		o[k] = nil
	}
	set := func(k string, v any) {
		if truthy(v) {
			o[k] = v
		}
	}
	var keys []string
	switch grant {
	case "client_credentials":
		keys = []string{"accessTokenUrl", "refreshTokenUrl", "scope"}
	case "password":
		keys = []string{"accessTokenUrl", "refreshTokenUrl", "scope"}
		set("username", get(a, "resourceOwner", "username"))
		set("password", get(a, "resourceOwner", "password"))
	case "authorization_code":
		keys = []string{"authorizationUrl", "accessTokenUrl", "refreshTokenUrl", "callbackUrl", "scope", "state"}
	case "implicit":
		keys = []string{"authorizationUrl", "callbackUrl", "scope", "state"}
	}
	for _, k := range keys {
		set(k, a[k])
	}
	set("clientId", get(a, "credentials", "clientId"))
	if grant != "implicit" {
		set("clientSecret", get(a, "credentials", "clientSecret"))
		set("credentialsPlacement", get(a, "credentials", "placement"))
	}
	set("credentialsId", get(a, "tokenConfig", "id"))
	set("tokenSource", get(a, "tokenConfig", "source"))
	if p := obj(get(a, "tokenConfig", "placement")); p != nil {
		if v, ok := p["header"]; ok {
			o["tokenPlacement"], o["tokenHeaderPrefix"] = "header", or(v, "")
		} else if v, ok := p["query"]; ok {
			o["tokenPlacement"], o["tokenQueryKey"] = "url", or(v, "")
		}
	}
	extra := M{}
	for _, p := range []struct{ kind, key string }{{"authorization", "authorizationRequest"}, {"token", "accessTokenRequest"}, {"refresh", "refreshTokenRequest"}} {
		if (p.kind == "authorization") != (grant == "authorization_code" || grant == "implicit") && p.kind == "authorization" {
			continue
		}
		if grant == "implicit" && p.kind != "authorization" {
			continue
		}
		l := list(get(a, "additionalParameters", p.key), func(e M) any {
			sendIn := map[string]string{"header": "headers", "query": "queryparams", "body": "body"}[str(e["placement"])]
			if sendIn == "" {
				sendIn = "headers"
			}
			return M{"name": str(e["name"]), "value": str(e["value"]), "sendIn": sendIn, "enabled": true}
		})
		if len(l) > 0 {
			extra[p.kind] = l
		}
	}
	if len(extra) > 0 {
		o["additionalParameters"] = extra
	}
	for _, k := range []string{"autoFetchToken", "autoRefreshToken"} {
		if v, ok := obj(a["settings"])[k]; ok {
			o[k] = v
		}
	}
	if grant == "authorization_code" {
		if p, ok := a["pkce"]; ok {
			o["pkce"] = !truthy(get(p, "disabled"))
		}
	}
	return o
}

func ymlBody(v any) M {
	out := M{"mode": "none", "json": nil, "text": nil, "xml": nil, "sparql": nil,
		"formUrlEncoded": []any{}, "multipartForm": []any{}, "graphql": nil, "file": []any{}}
	b := obj(v)
	switch t := str(b["type"]); t {
	case "json", "text", "xml", "sparql":
		out["mode"], out[t] = t, str(b["data"])
	case "form-urlencoded":
		out["mode"], out["formUrlEncoded"] = "formUrlEncoded", ymlKVs(b["data"])
	case "multipart-form":
		out["mode"], out["multipartForm"] = "multipartForm", list(b["data"], func(e M) any {
			m := ymlKV(e)
			m["type"], m["contentType"] = e["type"], orNull(e["contentType"])
			if e["type"] == "file" {
				m["value"] = or(e["value"], []any{})
			}
			return m
		})
	case "file":
		out["mode"], out["file"] = "file", list(b["data"], func(e M) any {
			m := M{"filePath": str(e["filePath"]), "contentType": str(e["contentType"]), "selected": truthy(e["selected"])}
			if d := text(e["description"]); strings.TrimSpace(d) != "" {
				m["description"] = d
			}
			return m
		})
	}
	return out
}

func ymlVars(v any) []any {
	return list(v, func(e M) any {
		out := M{"name": str(e["name"]), "value": "", "enabled": e["disabled"] != true, "local": false}
		typed := obj(e["value"])
		_, hasType := typed["type"]
		data, hasData := typed["data"]
		if hasType && hasData {
			t := str(typed["type"])
			if !isDataType(t) {
				t = "string"
			}
			out["value"] = parseByType(str(data), t)
			if t != "string" {
				out["dataType"] = t
			}
		} else {
			out["value"] = str(e["value"])
		}
		if d := text(e["description"]); d != "" {
			out["description"] = d
		}
		return out
	})
}

func ymlPostVars(actions any) []any {
	out := []any{}
	each(actions, func(a M) {
		if a["type"] != "set-variable" || a["phase"] != "after-response" {
			return
		}
		v := M{"name": str(get(a, "variable", "name")), "value": str(get(a, "selector", "expression")),
			"enabled": a["disabled"] != true, "local": false}
		if d := text(a["description"]); d != "" {
			v["description"] = d
		}
		out = append(out, v)
	})
	return out
}

var scriptKinds = []struct{ key, kind string }{
	{"req", "before-request"}, {"res", "after-response"},
	{"beforeCallStart", "grpc:before-call-start"}, {"beforeMessageSend", "grpc:before-message-send"},
	{"afterMessageReceive", "grpc:after-message-receive"}, {"afterCallEnd", "grpc:after-call-end"},
}

// ymlScripts fills request.script and request.tests.
func ymlScripts(scripts any, request M) {
	s := M{"req": nil, "res": nil}
	var tests any
	each(scripts, func(e M) {
		code := e["code"]
		if !truthy(code) {
			return
		}
		if e["type"] == "tests" {
			tests = code
		}
		for _, k := range scriptKinds {
			if e["type"] == k.kind {
				s[k.key] = code
			}
		}
	})
	request["script"], request["tests"] = s, tests
}

func ymlAssertions(v any) []any {
	return list(v, func(e M) any {
		value := str(e["operator"])
		if e["value"] != nil {
			value = str(e["operator"]) + " " + str(e["value"])
		}
		out := M{"name": str(e["expression"]), "value": value, "enabled": e["disabled"] != true}
		if d := text(e["description"]); strings.TrimSpace(d) != "" {
			out["description"] = d
		}
		return out
	})
}

func toBool(v any, fallback bool) bool {
	switch v {
	case true, "true":
		return true
	case false, "false":
		return false
	}
	return fallback
}

func maxRedirects(v any) int {
	switch v.(type) {
	case float64, int, interface{ Int64() (int64, error) }:
		if f, ok := num(v); ok && f >= 0 && !math.IsInf(f, 0) {
			return int(f)
		}
	}
	return 5
}

func ymlHTTPSettings(s M) M {
	timeout := any(0)
	switch t := s["timeout"].(type) {
	case float64:
		timeout = t
	case string:
		if t == "inherit" {
			timeout = t
		}
	}
	out := M{
		"encodeUrl":                  toBool(s["encodeUrl"], true),
		"timeout":                    timeout,
		"followRedirects":            toBool(s["followRedirects"], true),
		"maxRedirects":               maxRedirects(s["maxRedirects"]),
		"forwardAuthorizationHeader": toBool(s["forwardAuthorizationHeader"], true),
	}
	if names := omitHeaders(s["omitHeaders"]); names != nil {
		out["omitHeaders"] = names
	}
	return out
}

func omitHeaders(v any) []any {
	var out []any
	for _, n := range arr(v) {
		if s, ok := n.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func ymlExample(e M, itemType string) M {
	out := M{"name": or(e["name"], "Untitled Example"), "type": itemType, "request": nil, "response": nil}
	if d := text(e["description"]); strings.TrimSpace(d) != "" {
		out["description"] = d
	}
	if r := obj(e["request"]); r != nil {
		out["request"] = M{"url": str(r["url"]), "method": or(str(r["method"]), "GET"),
			"headers": ymlKVs(r["headers"]), "params": ymlParams(r["params"]), "body": ymlBody(r["body"])}
	}
	if r := obj(e["response"]); r != nil {
		resp := M{"status": nil, "statusText": orNull(r["statusText"]), "headers": ymlKVs(r["headers"]), "body": nil}
		if f, ok := num(r["status"]); ok {
			resp["status"] = f
		}
		if b := obj(r["body"]); b != nil {
			resp["body"] = M{"type": or(b["type"], "text"), "content": or(b["data"], "")}
		}
		out["response"] = resp
	}
	return out
}

var ymlTypes = map[string]string{"http": "http-request", "graphql": "graphql-request", "grpc": "grpc-request", "websocket": "ws-request"}

func ymlItem(doc M) (M, error) {
	info := obj(doc["info"])
	kind := str(or(info["type"], doc["type"]))
	itemType := ymlTypes[kind]
	if itemType == "" {
		return nil, fmt.Errorf("format: unsupported item type %q", kind)
	}
	block := obj(doc[kind])
	runtime := obj(doc["runtime"])
	auth := or(block["auth"], runtime["auth"]) // runtime.auth: early 3.0 files
	r := M{
		"url":  str(block["url"]),
		"auth": ymlAuth(auth),
		"vars": M{"req": ymlVars(runtime["variables"]), "res": []any{}},
		"docs": orNull(doc["docs"]),
	}
	ymlScripts(runtime["scripts"], r)
	item := M{"type": itemType, "seq": intOr(or(info["seq"], 1), 1), "name": or(str(info["name"]), "Untitled Request"),
		"tags": or(info["tags"], []any{}), "request": r, "settings": nil, "examples": []any{}}
	if d := text(info["description"]); strings.TrimSpace(d) != "" {
		item["description"] = d
	}
	r["assertions"] = ymlAssertions(runtime["assertions"])
	settings := obj(doc["settings"])
	switch kind {
	case "http", "graphql":
		r["method"] = or(str(block["method"]), map[string]string{"http": "GET", "graphql": "POST"}[kind])
		r["headers"] = ymlKVs(block["headers"])
		r["params"] = ymlParams(block["params"])
		r["vars"].(M)["res"] = ymlPostVars(runtime["actions"])
		if kind == "http" {
			r["body"] = ymlBody(block["body"])
		} else {
			b := ymlBody(nil)
			b["mode"] = "graphql"
			b["graphql"] = M{"query": str(get(block, "body", "query")), "variables": str(get(block, "body", "variables"))}
			r["body"] = b
		}
		if settings != nil {
			item["settings"] = ymlHTTPSettings(settings)
		}
		if app := obj(doc["app"]); app != nil {
			item["app"] = M{"enabled": app["enabled"] == true, "code": orNull(app["code"])}
		}
		item["examples"] = list(doc["examples"], func(e M) any { return ymlExample(e, itemType) })
	case "websocket":
		r["headers"] = ymlKVs(block["headers"])
		msgs := []any{}
		switch msg := block["message"].(type) {
		case []any:
			for i, e := range msg {
				msgs = append(msgs, M{"name": or(str(get(e, "title")), fmt.Sprintf("message %d", i+1)),
					"type": or(get(e, "message", "type"), "text"), "content": str(get(e, "message", "data")),
					"selected": truthy(get(e, "selected"))})
			}
		case M:
			if nonBlank(str(msg["data"])) {
				msgs = append(msgs, M{"name": "", "type": or(msg["type"], "text"), "content": str(msg["data"])})
			}
		}
		r["body"] = M{"mode": "ws", "ws": msgs}
		ws := M{"timeout": 0, "keepAliveInterval": 0}
		for _, k := range []string{"timeout", "keepAliveInterval"} {
			if f, ok := settings[k].(float64); ok {
				ws[k] = f
			}
		}
		item["settings"] = ws
	case "grpc":
		r["method"] = str(block["method"])
		r["methodType"] = str(block["methodType"])
		r["protoPath"] = str(block["protoFilePath"])
		r["headers"] = ymlKVs(block["metadata"])
		msgs := []any{}
		switch msg := block["message"].(type) {
		case []any:
			for i, e := range msg {
				msgs = append(msgs, M{"name": or(str(get(e, "title")), fmt.Sprintf("message %d", i+1)), "content": str(get(e, "message"))})
			}
		case string:
			if nonBlank(msg) {
				msgs = append(msgs, M{"name": "", "content": msg})
			}
		}
		r["body"] = M{"mode": "grpc", "grpc": msgs}
		item["settings"] = M{}
	}
	return item, nil
}

// ymlDefaults reads the request defaults of a folder or a collection.
func ymlDefaults(v any) M {
	q := obj(v)
	r := M{"headers": ymlKVs(q["headers"]), "auth": ymlAuth(q["auth"]),
		"vars": M{"req": ymlVars(q["variables"]), "res": ymlPostVars(q["actions"])}}
	ymlScripts(q["scripts"], r)
	return r
}

func ymlFolder(doc M) M {
	info := obj(doc["info"])
	meta := M{"name": or(str(info["name"]), "Untitled Folder"), "tags": tags(info["tags"])}
	if f, ok := info["seq"].(float64); ok {
		meta["seq"] = int(f)
	}
	root := M{"meta": meta, "request": ymlDefaults(doc["request"]), "docs": nil}
	if d := text(doc["docs"]); strings.TrimSpace(d) != "" {
		root["docs"] = d
	}
	return root
}

func tags(v any) []any {
	out := []any{}
	seen := map[string]bool{}
	for _, t := range arr(v) {
		if s := strings.TrimSpace(str(t)); s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func ymlCollection(doc M) (config, root M) {
	config = M{"opencollection": or(doc["opencollection"], "1.0.0"), "name": or(str(get(doc, "info", "name")), "Untitled Collection"),
		"type": "collection", "ignore": []any{}}
	if v := str(get(doc, "info", "version")); v != "" {
		config["version"] = v
	}
	ext := obj(get(doc, "extensions", "bruno"))
	if a := arr(ext["ignore"]); a != nil {
		config["ignore"] = a
	}
	if p := obj(ext["presets"]); p != nil && (truthy(p["request"]) || truthy(p["defaultEnvironment"])) {
		presets := M{"requestType": or(get(p, "request", "type"), ""), "requestUrl": or(get(p, "request", "url"), "")}
		if truthy(p["defaultEnvironment"]) {
			presets["defaultEnvironment"] = p["defaultEnvironment"]
		}
		config["presets"] = presets
	}
	scripts := M{}
	if roots := arr(get(ext, "scripts", "additionalContextRoots")); len(roots) > 0 {
		scripts["additionalContextRoots"] = roots
	}
	if f := get(ext, "scripts", "flow"); f == "sandwich" || f == "sequential" {
		scripts["flow"] = f
	}
	if len(scripts) > 0 {
		config["scripts"] = scripts
	}
	// Kept as written; filestore only normalises it.
	if a := arr(ext["openapi"]); len(a) > 0 {
		config["openapi"] = a
	}
	conf := obj(doc["config"])
	if p := obj(conf["protobuf"]); p != nil {
		config["protobuf"] = M{
			"protoFiles":  list(p["protoFiles"], func(e M) any { return M{"path": e["path"]} }),
			"importPaths": list(p["importPaths"], func(e M) any { return M{"path": e["path"], "enabled": e["disabled"] != true} }),
		}
	}
	proxyOf := func(inherit bool, c M) M {
		return M{"inherit": inherit, "config": M{"protocol": or(c["protocol"], "http"), "hostname": or(c["hostname"], ""), "port": or(c["port"], ""),
			"auth": M{"username": or(get(c, "auth", "username"), ""), "password": or(get(c, "auth", "password"), "")}, "bypassProxy": or(c["bypassProxy"], "")}}
	}
	config["proxy"] = proxyOf(true, nil)
	p := obj(conf["proxy"])
	if inherit, ok := p["inherit"].(bool); ok && obj(p["config"]) != nil {
		proxy := proxyOf(inherit, obj(p["config"]))
		if p["disabled"] == true {
			proxy["disabled"] = true
		}
		if get(p, "config", "auth", "disabled") == true {
			proxy["config"].(M)["auth"].(M)["disabled"] = true
		}
		config["proxy"] = proxy
	}
	if certs := arr(conf["clientCertificates"]); len(certs) > 0 {
		out := []any{}
		each(certs, func(c M) {
			var m M
			switch c["type"] {
			case "pem":
				m = M{"type": "cert", "certFilePath": c["certificateFilePath"], "keyFilePath": c["privateKeyFilePath"]}
			case "pkcs12":
				m = M{"type": "pfx", "pfxFilePath": c["pkcs12FilePath"]}
			default:
				return
			}
			m["domain"], m["passphrase"] = c["domain"], or(c["passphrase"], "")
			if c["disabled"] == true {
				m["disabled"] = true
			}
			out = append(out, m)
		})
		config["clientCertificates"] = M{"certs": out}
	}
	root = M{}
	if truthy(doc["request"]) {
		root["request"] = ymlDefaults(doc["request"])
	}
	if d := text(doc["docs"]); d != "" {
		root["docs"] = d
	}
	return config, root
}

func ymlEnvironment(doc M) (M, error) {
	if doc == nil {
		return nil, errors.New("format: empty environment")
	}
	vars := list(doc["variables"], func(e M) any {
		v := M{"name": str(e["name"]), "value": "", "type": "text", "enabled": e["disabled"] != true, "secret": e["secret"] == true}
		if e["secret"] == true {
			if t := str(e["type"]); t != "" && t != "string" && t != "null" {
				v["dataType"] = t
			}
		} else if typed := obj(e["value"]); typed["type"] != nil && typed["data"] != nil {
			t := str(typed["type"])
			v["value"] = str(typed["data"])
			if isDataType(t) && t != "string" {
				v["value"], v["dataType"] = parseByType(str(typed["data"]), t), t
			}
		} else {
			v["value"] = str(e["value"])
		}
		if d := text(e["description"]); d != "" {
			v["description"] = d
		}
		return v
	})
	env := M{"name": or(str(doc["name"]), "Untitled Environment"), "variables": vars, "color": orNull(doc["color"])}
	if ext := extendsOf(doc["extends"]); ext != nil {
		env["extends"] = ext
	}
	if es := obj(doc["externalSecrets"]); es != nil {
		if key := secretFields[str(es["type"])]; key != "" {
			l := []any{}
			each(es["variables"], func(e M) {
				if truthy(e["name"]) {
					l = append(l, M{"name": str(e["name"]), "enabled": e["disabled"] != true, key: str(e[key])})
				}
			})
			env["externalSecrets"] = M{"type": es["type"], "variables": l}
		}
	}
	return env, nil
}
