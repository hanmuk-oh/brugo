package format

import (
	"fmt"
	"strings"
)

func ocCommon(o *om, e M) {
	if nonBlank(e["description"]) {
		o.add("description", e["description"])
	}
	if e["enabled"] == false {
		o.add("disabled", true)
	}
}

func ocKVs(v any, withType bool) []any {
	return list(v, func(e M) any {
		o := om{{"name", str(e["name"])}, {"value", str(e["value"])}}
		if withType && e["type"] != nil {
			o.add("type", e["type"])
		}
		ocCommon(&o, e)
		return o
	})
}

func ocAuth(v any) any {
	a := obj(v)
	mode := str(a["mode"])
	if mode == "inherit" {
		return "inherit"
	}
	key := mode
	if mode == "akamai-edgegrid" {
		key = "akamaiEdgegrid"
	}
	c := obj(a[key])
	o := om{{"type", mode}}
	strs := func(keys ...string) {
		for _, k := range keys {
			if s, ok := c[k].(string); ok {
				o.add(k, s)
			}
		}
	}
	switch mode {
	case "awsv4":
		strs("accessKeyId", "secretAccessKey", "sessionToken", "service", "region", "profileName")
	case "basic", "digest", "wsse":
		strs("username", "password")
	case "ntlm":
		strs("username", "password", "domain")
	case "bearer":
		strs("token")
	case "apikey":
		strs("key", "value")
		switch c["placement"] {
		case "header":
			o.add("placement", "header")
		case "queryparams":
			o.add("placement", "query")
		}
	case "oauth1":
		strs("consumerKey", "consumerSecret", "accessToken", "accessTokenSecret", "callbackUrl", "verifier", "signatureMethod")
		if s, ok := c["privateKey"].(string); ok {
			t := "text"
			if c["privateKeyType"] == "file" {
				t = "file"
			}
			o.add("privateKey", om{{"type", t}, {"value", s}})
		}
		strs("timestamp", "nonce", "version", "realm", "placement")
		if b, ok := c["includeBodyHash"].(bool); ok {
			o.add("includeBodyHash", b)
		}
	case "oauth2":
		if c == nil {
			return nil
		}
		return ocOAuth2(c)
	case "akamai-edgegrid":
		strs("accessToken", "clientToken", "clientSecret", "nonce", "timestamp", "baseURL", "headersToSign")
		if f, ok := num(c["maxBodySize"]); ok && c["maxBodySize"] != "" {
			o.add("maxBodySize", int(f))
		}
	default:
		return nil
	}
	return o
}

func ocOAuth2(c M) any {
	grant := str(c["grantType"])
	flow := grant
	switch grant {
	case "password":
		flow = "resource_owner_password_credentials"
	case "client_credentials", "authorization_code", "implicit":
	default:
		return nil
	}
	o := om{{"type", "oauth2"}, {"flow", flow}}
	if grant == "authorization_code" || grant == "implicit" {
		o.str("authorizationUrl", c["authorizationUrl"])
	}
	if grant != "implicit" {
		o.str("accessTokenUrl", c["accessTokenUrl"])
		o.str("refreshTokenUrl", c["refreshTokenUrl"])
	}
	if grant == "authorization_code" || grant == "implicit" {
		o.str("callbackUrl", c["callbackUrl"])
	}
	var cred om
	cred.str("clientId", c["clientId"])
	if grant != "implicit" {
		cred.str("clientSecret", c["clientSecret"])
		cred.str("placement", c["credentialsPlacement"])
	}
	o.sub("credentials", cred)
	if grant == "password" {
		var owner om
		owner.str("username", c["username"])
		owner.str("password", c["password"])
		o.sub("resourceOwner", owner)
	}
	// Bruno puts the additional parameters before these for an authorization code, after them
	// for the other grants.
	scoped := func() {
		o.str("scope", c["scope"])
		if grant == "authorization_code" || grant == "implicit" {
			o.str("state", c["state"])
		}
		if grant == "authorization_code" && c["pkce"] != nil {
			if truthy(c["pkce"]) {
				o.add("pkce", om{})
			} else {
				o.add("pkce", om{{"disabled", true}})
			}
		}
	}
	if grant != "authorization_code" {
		scoped()
	}
	var extra om
	for _, p := range []struct{ kind, key string }{{"authorization", "authorizationRequest"}, {"token", "accessTokenRequest"}, {"refresh", "refreshTokenRequest"}} {
		if p.kind == "authorization" && grant != "authorization_code" && grant != "implicit" || p.kind != "authorization" && grant == "implicit" {
			continue
		}
		var l []any
		each(get(c, "additionalParameters", p.kind), func(e M) {
			place := map[string]string{"headers": "header", "queryparams": "query", "body": "body"}[str(e["sendIn"])]
			name := strings.TrimSpace(str(e["name"]))
			if name == "" || place == "" {
				return
			}
			m := om{{"name", name}, {"placement", place}}
			m.str("value", e["value"])
			l = append(l, m)
		})
		extra.list(p.key, l)
	}
	o.sub("additionalParameters", extra)
	if grant == "authorization_code" {
		scoped()
	}
	var token om
	token.str("id", c["credentialsId"])
	switch str(c["tokenPlacement"]) {
	case "", "header":
		token.add("placement", om{{"header", str(c["tokenHeaderPrefix"])}})
	case "url":
		token.add("placement", om{{"query", str(c["tokenQueryKey"])}})
	}
	token.add("source", or(c["tokenSource"], "access_token"))
	o.add("tokenConfig", token)
	var settings om
	for _, k := range []string{"autoFetchToken", "autoRefreshToken"} {
		if b, ok := c[k].(bool); ok {
			settings.add(k, b)
		}
	}
	o.sub("settings", settings)
	return o
}

func ocBody(v any) any {
	b := obj(v)
	mode := str(b["mode"])
	switch mode {
	case "json", "text", "xml", "sparql":
		return om{{"type", mode}, {"data", str(b[mode])}}
	case "formUrlEncoded":
		o := om{{"type", "form-urlencoded"}}
		o.list("data", ocKVs(b[mode], false))
		return o
	case "multipartForm":
		o := om{{"type", "multipart-form"}}
		o.list("data", list(b[mode], func(e M) any {
			var value any = str(e["value"])
			if e["type"] == "file" {
				value = or(e["value"], []any{})
			}
			m := om{{"name", str(e["name"])}, {"type", or(e["type"], "text")}, {"value", value}}
			if nonBlank(e["contentType"]) {
				m.add("contentType", e["contentType"])
			}
			ocCommon(&m, e)
			return m
		}))
		return o
	case "file":
		o := om{{"type", "file"}}
		o.list("data", list(b[mode], func(e M) any {
			m := om{{"filePath", str(e["filePath"])}, {"contentType", str(e["contentType"])}, {"selected", truthy(e["selected"])}}
			if nonBlank(e["description"]) {
				m.add("description", e["description"])
			}
			return m
		}))
		return o
	}
	return nil
}

func typedValue(v M) any {
	s := valueString(v["value"])
	if t := str(v["dataType"]); t != "" && t != "string" {
		return om{{"type", t}, {"data", s}}
	}
	return s
}

func ocVars(v any) []any {
	return list(v, func(e M) any {
		o := om{{"name", str(e["name"])}, {"value", typedValue(e)}}
		ocCommon(&o, e)
		return o
	})
}

func ocActions(v any) []any {
	return list(v, func(e M) any {
		scope := "runtime"
		if e["local"] == true {
			scope = "request"
		}
		o := om{{"type", "set-variable"}, {"phase", "after-response"},
			{"selector", om{{"expression", str(e["value"])}, {"method", "jsonq"}}},
			{"variable", om{{"name", str(e["name"])}, {"scope", scope}}}}
		ocCommon(&o, e)
		return o
	})
}

func ocScripts(request any) []any {
	var out []any
	push := func(kind string, code any) {
		if s := strings.TrimSpace(str(code)); s != "" {
			out = append(out, om{{"type", kind}, {"code", s}})
		}
	}
	for _, k := range scriptKinds {
		push(k.kind, get(request, "script", k.key))
	}
	push("tests", get(request, "tests"))
	return out
}

var operators = map[string]bool{ // true: takes no value
	"eq": false, "neq": false, "gt": false, "gte": false, "lt": false, "lte": false, "in": false, "notIn": false,
	"contains": false, "notContains": false, "length": false, "matches": false, "notMatches": false,
	"startsWith": false, "endsWith": false, "between": false,
	"isEmpty": true, "isNotEmpty": true, "isNull": true, "isUndefined": true, "isDefined": true, "isTruthy": true,
	"isFalsy": true, "isJson": true, "isNumber": true, "isString": true, "isBoolean": true, "isArray": true,
}

func ocAssertions(v any) []any {
	return list(v, func(e M) any {
		s := str(e["value"])
		op, value := "eq", any(s)
		if s != "" {
			first, rest, _ := strings.Cut(strings.TrimSpace(s), " ")
			if unary, ok := operators[first]; ok {
				op, value = first, rest
				if unary {
					value = nil
				}
			}
		}
		o := om{{"expression", str(e["name"])}, {"operator", op}}
		if value != nil {
			o.add("value", value)
		}
		ocCommon(&o, e)
		return o
	})
}

func timeoutSetting(v any) any {
	if v == "inherit" {
		return v
	}
	if f, ok := num(v); ok && f > 0 {
		if _, isString := v.(string); !isString {
			return v
		}
	}
	return 0
}

func ocExample(e M) any {
	o := om{{"name", or(e["name"], "Untitled Example")}}
	if nonBlank(e["description"]) {
		o.add("description", e["description"])
	}
	if r := obj(e["request"]); r != nil {
		q := om{{"url", str(r["url"])}, {"method", or(str(r["method"]), "GET")}}
		q.list("headers", ocKVs(r["headers"], false))
		q.list("params", ocKVs(r["params"], true))
		if b := ocBody(r["body"]); b != nil {
			q.add("body", b)
		}
		o.add("request", q)
	}
	if r := obj(e["response"]); r != nil {
		q := om{}
		if f, ok := num(r["status"]); ok && f > 0 && f == float64(int(f)) {
			q.add("status", int(f))
		}
		if nonBlank(r["statusText"]) {
			q.add("statusText", r["statusText"])
		}
		q.list("headers", list(r["headers"], func(h M) any { return om{{"name", str(h["name"])}, {"value", str(h["value"])}} }))
		if t := get(r, "body", "type"); truthy(t) {
			if c, ok := obj(r["body"])["content"]; ok {
				q.add("body", om{{"type", t}, {"data", valueString(c)}})
			}
		}
		o.add("response", q)
	}
	return o
}

func writeYmlItem(item M) ([]byte, error) {
	kind := ""
	for k, t := range ymlTypes {
		if t == item["type"] {
			kind = k
		}
	}
	if kind == "" {
		return nil, fmt.Errorf("format: unsupported item type %q", str(item["type"]))
	}
	r := obj(item["request"])
	info := om{{"name", or(str(item["name"]), "Untitled Request")}, {"type", kind}}
	if truthy(item["seq"]) {
		info.add("seq", item["seq"])
	}
	info.list("tags", arr(item["tags"]))
	if nonBlank(item["description"]) {
		info.add("description", item["description"])
	}

	var block om
	switch kind {
	case "http", "graphql":
		def := "GET"
		if kind == "graphql" {
			def = "POST"
		}
		block.add("method", or(str(r["method"]), def))
		block.add("url", str(r["url"]))
		block.list("headers", ocKVs(r["headers"], false))
		block.list("params", ocKVs(r["params"], true))
		if kind == "http" {
			if b := ocBody(r["body"]); b != nil {
				block.add("body", b)
			}
		} else if get(r, "body", "mode") == "graphql" {
			var b om
			b.str("query", get(r, "body", "graphql", "query"))
			b.str("variables", get(r, "body", "graphql", "variables"))
			block.sub("body", b)
		}
	case "websocket":
		block.add("url", str(r["url"]))
		block.list("headers", ocKVs(r["headers"], false))
		msgs := arr(get(r, "body", "ws"))
		if get(r, "body", "mode") == "ws" && len(msgs) > 0 {
			m := obj(msgs[0])
			if len(msgs) == 1 && !nonBlank(m["name"]) && nonBlank(m["content"]) {
				block.add("message", om{{"type", or(m["type"], "text")}, {"data", str(m["content"])}})
			} else {
				var l []any
				for i, v := range msgs {
					m := obj(v)
					l = append(l, om{{"title", or(str(m["name"]), fmt.Sprintf("message %d", i+1))}, {"selected", truthy(m["selected"])},
						{"message", om{{"type", or(m["type"], "text")}, {"data", str(m["content"])}}}})
				}
				block.add("message", l)
			}
		}
	case "grpc":
		block.add("url", str(r["url"]))
		block.add("method", str(r["method"]))
		block.str("methodType", r["methodType"])
		block.str("protoFilePath", r["protoPath"])
		block.list("metadata", ocKVs(r["headers"], false))
		if get(r, "body", "mode") == "grpc" {
			var l []any
			for i, v := range arr(get(r, "body", "grpc")) {
				m := obj(v)
				l = append(l, om{{"title", or(str(m["name"]), fmt.Sprintf("message %d", i+1))}, {"message", str(m["content"])}})
			}
			block.list("message", l)
		}
	}
	if a := ocAuth(r["auth"]); a != nil {
		block.add("auth", a)
	}
	doc := om{{"info", info}, {kind, block}}

	var runtime om
	runtime.list("variables", ocVars(get(r, "vars", "req")))
	runtime.list("scripts", ocScripts(r))
	if kind != "websocket" {
		runtime.list("assertions", ocAssertions(r["assertions"]))
	}
	if kind == "http" || kind == "graphql" {
		runtime.list("actions", ocActions(get(r, "vars", "res")))
	}
	doc.sub("runtime", runtime)

	s := obj(item["settings"])
	switch {
	case kind == "http" || kind == "graphql":
		forward := s["forwardAuthorizationHeader"]
		if forward == nil {
			forward = true
		}
		o := om{{"encodeUrl", toBool(s["encodeUrl"], true)}, {"timeout", timeoutSetting(s["timeout"])},
			{"followRedirects", toBool(s["followRedirects"], true)}, {"maxRedirects", maxRedirects(s["maxRedirects"])},
			{"forwardAuthorizationHeader", forward}}
		o.list("omitHeaders", omitHeaders(s["omitHeaders"]))
		doc.add("settings", o)
	case kind == "websocket" && s != nil:
		n := func(v any) any {
			if f, ok := num(v); ok {
				return int(f)
			}
			return 0
		}
		doc.add("settings", om{{"timeout", n(s["timeout"])}, {"keepAliveInterval", n(s["keepAliveInterval"])}})
	}
	if kind == "http" || kind == "graphql" {
		doc.list("examples", list(item["examples"], ocExample))
	}
	if nonBlank(r["docs"]) {
		doc.add("docs", r["docs"])
	}
	if app := obj(item["app"]); app != nil && (truthy(app["code"]) || app["enabled"] == true) {
		var o om
		if app["enabled"] == true {
			o.add("enabled", true)
		}
		o.str("code", app["code"])
		doc.add("app", o)
	}
	return writeYAML(doc)
}

func ocDefaults(root M) om {
	r := obj(root["request"])
	var o om
	o.list("headers", ocKVs(r["headers"], false))
	if a := ocAuth(r["auth"]); a != nil {
		o.add("auth", a)
	}
	o.list("variables", ocVars(get(r, "vars", "req")))
	o.list("actions", ocActions(get(r, "vars", "res")))
	o.list("scripts", ocScripts(r))
	return o
}

func ocDocs(o *om, root M) {
	if nonBlank(root["docs"]) {
		o.add("docs", om{{"content", root["docs"]}, {"type", "text/markdown"}})
	}
}

func writeYmlFolder(root M) ([]byte, error) {
	info := om{{"name", or(str(get(root, "meta", "name")), "Untitled Folder")}, {"type", "folder"}}
	if seq := get(root, "meta", "seq"); truthy(seq) {
		info.add("seq", seq)
	}
	info.list("tags", tags(get(root, "meta", "tags")))
	doc := om{{"info", info}}
	doc.sub("request", ocDefaults(root))
	ocDocs(&doc, root)
	return writeYAML(doc)
}

func writeYmlCollection(config, root M) ([]byte, error) {
	info := om{{"name", or(str(config["name"]), "Untitled Collection")}}
	info.str("version", str(config["version"]))
	doc := om{{"opencollection", "1.0.0"}, {"info", info}}

	var conf om
	var protobuf om
	protobuf.list("protoFiles", list(get(config, "protobuf", "protoFiles"), func(e M) any {
		return om{{"type", "file"}, {"path", e["path"]}}
	}))
	protobuf.list("importPaths", list(get(config, "protobuf", "importPaths"), func(e M) any {
		o := om{{"path", e["path"]}}
		if e["enabled"] == false {
			o.add("disabled", true)
		}
		return o
	}))
	conf.sub("protobuf", protobuf)
	p := obj(config["proxy"])
	if c := obj(p["config"]); c != nil {
		if inherit, ok := p["inherit"]; ok {
			auth := om{{"username", or(get(c, "auth", "username"), "")}, {"password", or(get(c, "auth", "password"), "")}}
			if get(c, "auth", "disabled") == true {
				auth.add("disabled", true)
			}
			o := om{{"inherit", inherit}, {"config", om{{"protocol", or(c["protocol"], "http")}, {"hostname", or(c["hostname"], "")},
				{"port", or(c["port"], "")}, {"auth", auth}, {"bypassProxy", or(c["bypassProxy"], "")}}}}
			if p["disabled"] == true {
				o.add("disabled", true)
			}
			conf.add("proxy", o)
		}
	}
	var certs []any
	each(get(config, "clientCertificates", "certs"), func(c M) {
		var o om
		switch c["type"] {
		case "cert":
			o = om{{"domain", c["domain"]}, {"type", "pem"}, {"certificateFilePath", c["certFilePath"]}, {"privateKeyFilePath", c["keyFilePath"]}}
		case "pfx":
			o = om{{"domain", c["domain"]}, {"type", "pkcs12"}, {"pkcs12FilePath", c["pfxFilePath"]}}
		default:
			return
		}
		if truthy(c["passphrase"]) {
			o.add("passphrase", c["passphrase"])
		}
		if c["disabled"] == true {
			o.add("disabled", true)
		}
		certs = append(certs, o)
	})
	conf.list("clientCertificates", certs)
	doc.sub("config", conf)

	doc.sub("request", ocDefaults(root))
	ocDocs(&doc, root)
	doc.add("bundled", false)

	var ext om
	ext.list("ignore", arr(config["ignore"]))
	var presets, request om
	request.str("type", get(config, "presets", "requestType"))
	request.str("url", get(config, "presets", "requestUrl"))
	presets.sub("request", request)
	presets.str("defaultEnvironment", get(config, "presets", "defaultEnvironment"))
	ext.sub("presets", presets)
	var scripts om
	scripts.list("additionalContextRoots", arr(get(config, "scripts", "additionalContextRoots")))
	if f := get(config, "scripts", "flow"); f == "sandwich" || f == "sequential" {
		scripts.add("flow", f)
	}
	ext.sub("scripts", scripts)
	ext.list("openapi", arr(config["openapi"]))
	var extensions om
	extensions.sub("bruno", ext)
	doc.add("extensions", extensions)
	return writeYAML(doc)
}

func writeYmlEnvironment(env M) ([]byte, error) {
	doc := om{{"name", str(env["name"])}}
	if ext := extendsOf(env["extends"]); len(ext) == 1 {
		doc.add("extends", ext[0])
	} else if len(ext) > 1 {
		doc.add("extends", ext)
	}
	doc.str("color", env["color"])
	doc.list("variables", list(env["variables"], func(v M) any {
		var o om
		if v["secret"] == true {
			o = om{{"secret", true}, {"name", str(v["name"])}}
			if t := str(v["dataType"]); t != "" && t != "string" {
				o.add("type", t)
			}
		} else {
			o = om{{"name", str(v["name"])}, {"value", typedValue(v)}}
		}
		if v["enabled"] == false {
			o.add("disabled", true)
		}
		o.str("description", v["description"])
		return o
	}))
	es := obj(env["externalSecrets"])
	if key := secretFields[str(es["type"])]; key != "" {
		l := []any{}
		each(es["variables"], func(v M) {
			if !truthy(v["name"]) {
				return
			}
			o := om{{"name", v["name"]}, {key, str(v[key])}}
			if v["enabled"] == false {
				o.add("disabled", true)
			}
			l = append(l, o)
		})
		doc.add("externalSecrets", om{{"type", es["type"]}, {"variables", l}})
	}
	return writeYAML(doc)
}
