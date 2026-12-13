package format

// Ports of jsonToBru, jsonToCollectionBru, jsonToEnv and the example writer. Entries keep their
// order, enabled or not.

import (
	"slices"
	"sort"
	"strings"
)

func indent(s string, spaces int) string {
	if s == "" {
		return ""
	}
	pad := strings.Repeat(" ", spaces)
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	return pad + strings.ReplaceAll(s, "\n", "\n"+pad)
}

// Blank lines are padded as Bruno pads them, except inside a multi-line body: there the padding is read
// back as part of the body, which would grow with every save.
func indentExample(s string, spaces int) string {
	lines := strings.Split(indent(s, spaces), "\n")
	body := false
	for i, l := range lines {
		if body && strings.TrimSpace(l) == "" {
			lines[i] = strings.TrimPrefix(l, strings.Repeat(" ", spaces))
		}
		if t := strings.TrimSpace(l); t == "content: '''" {
			body = true
		} else if t == "'''" {
			body = false
		}
	}
	return strings.Join(lines, "\n")
}

func indentContent(s string) string {
	lines := strings.Split(indent(s, 6), "\n")
	for i, l := range lines {
		if l == "      " {
			lines[i] = ""
		}
	}
	return strings.Join(lines, "\n")
}

func bruValue(v any) string {
	s := valueString(v)
	if strings.ContainsAny(s, "\r\n") {
		return "'''\n" + indent(s, 2) + "\n'''"
	}
	return s
}

func quotable(k string) bool { return strings.ContainsAny(k, `:"{} `) }

func bruKey(k string) string {
	if quotable(k) {
		return `"` + strings.ReplaceAll(k, `"`, `\"`) + `"`
	}
	return k
}

func annotationText(name string, value any) string {
	if value == nil {
		return "@" + name + "\n"
	}
	s := str(value)
	switch {
	case strings.Contains(s, "\n"):
		if name == "description" {
			s = strings.ReplaceAll(strings.ReplaceAll(s, `\'`, `\\'`), "'''", `\'\'\'`)
		}
		return "@" + name + "('''\n" + indent(s, 2) + "\n''')\n"
	case strings.Contains(s, "'"):
		return "@" + name + `("` + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), `"`, `\"`) + "\")\n"
	}
	return "@" + name + "('" + s + "')\n"
}

// decorators writes an entry's annotations: data type, description, then the others.
func decorators(e M, withType bool) string {
	var b strings.Builder
	dataType := str(e["dataType"])
	if withType && dataType != "" && dataType != "string" {
		b.WriteString(annotationText(dataType, nil))
	}
	var others strings.Builder
	each(e["annotations"], func(a M) {
		name := str(a["name"])
		if name != "description" && !(withType && isDataType(name)) {
			others.WriteString(annotationText(name, a["value"]))
		}
	})
	if d := str(e["description"]); d != "" {
		b.WriteString(annotationText("description", d))
	} else {
		// An empty @description is kept; one with text was cleared by the user.
		each(e["annotations"], func(a M) {
			if a["name"] == "description" && str(a["value"]) == "" {
				b.WriteString(annotationText("description", a["value"]))
			}
		})
	}
	return b.String() + others.String()
}

type bruFile struct{ strings.Builder }

func (f *bruFile) block(name, body string) {
	if f.Len() > 0 {
		f.WriteString("\n")
	}
	f.WriteString(name + " {\n")
	if body != "" {
		f.WriteString(body + "\n")
	}
	f.WriteString("}\n")
}

func (f *bruFile) text(name string, v any) {
	if s := str(v); s != "" {
		f.block(name, indent(s, 2))
	}
}

// lines is a dictionary block with one line per entry.
func (f *bruFile) lines(name string, v any, line func(M) string) {
	var out []string
	each(v, func(e M) { out = append(out, line(e)) })
	if len(out) > 0 {
		f.block(name, indent(strings.Join(out, "\n"), 2))
	}
}

func off(e M, key string) string {
	if e[key] == false {
		return "~"
	}
	return ""
}

func entryLine(e M) string {
	return decorators(e, false) + off(e, "enabled") + bruKey(str(e["name"])) + ": " + bruValue(e["value"])
}

// meta writes the meta block; keys in order.
func (f *bruFile) meta(pairs om, tagList []any) {
	var out []string
	for _, p := range pairs {
		out = append(out, "  "+p.k+": "+str(p.v))
	}
	if len(tagList) > 0 {
		out = append(out, "  tags: [")
		for _, t := range tagList {
			out = append(out, "    "+str(t))
		}
		out = append(out, "  ]")
	}
	f.block("meta", strings.Join(out, "\n"))
}

func (f *bruFile) auth(auth M) {
	lines := func(mode string, cfg M, keys ...string) {
		var out []string
		for _, k := range keys {
			out = append(out, k+": "+bruValue(cfg[k]))
		}
		f.block("auth:"+mode, indent(strings.Join(out, "\n"), 2))
	}
	block := func(mode, key string, keys ...string) {
		if c := obj(auth[key]); c != nil {
			lines(mode, c, keys...)
		}
	}
	block("awsv4", "awsv4", "accessKeyId", "secretAccessKey", "sessionToken", "service", "region", "profileName")
	block("basic", "basic", "username", "password")
	block("wsse", "wsse", "username", "password")
	block("bearer", "bearer", "token")
	block("digest", "digest", "username", "password")
	// Bruno leaves a blank line at the end of this one.
	if c := obj(auth["ntlm"]); c != nil {
		f.block("auth:ntlm", indent("username: "+bruValue(c["username"])+"\npassword: "+bruValue(c["password"])+"\ndomain: "+bruValue(c["domain"]), 2)+"\n")
	}
	if c := obj(auth["oauth1"]); c != nil {
		key := str(c["privateKey"])
		if c["privateKeyType"] == "file" {
			key = "@file(" + key + ")"
		}
		lines("oauth1", M{"consumer_key": c["consumerKey"], "consumer_secret": c["consumerSecret"], "access_token": c["accessToken"],
			"token_secret": c["accessTokenSecret"], "callback_url": c["callbackUrl"], "verifier": c["verifier"],
			"signature_method": c["signatureMethod"], "private_key": key, "timestamp": c["timestamp"], "nonce": c["nonce"],
			"version": c["version"], "realm": c["realm"], "placement": c["placement"], "include_body_hash": truthy(c["includeBodyHash"])},
			"consumer_key", "consumer_secret", "access_token", "token_secret", "callback_url", "verifier", "signature_method",
			"private_key", "timestamp", "nonce", "version", "realm", "placement", "include_body_hash")
	}
	if c := obj(auth["oauth2"]); c != nil {
		f.oauth2(c, lines)
	}
	block("apikey", "apikey", "key", "value", "placement")
	block("akamai-edgegrid", "akamaiEdgegrid", "accessToken", "clientToken", "clientSecret", "nonce", "timestamp", "baseURL", "headersToSign", "maxBodySize")
}

func (f *bruFile) oauth2(c M, lines func(string, M, ...string)) {
	grant := str(c["grantType"])
	var keys []string
	switch grant {
	case "password":
		keys = []string{"access_token_url", "refresh_token_url", "username", "password", "client_id", "client_secret", "scope", "credentials_placement"}
	case "authorization_code":
		keys = []string{"callback_url", "authorization_url", "access_token_url", "refresh_token_url", "client_id", "client_secret", "scope", "state", "pkce", "credentials_placement"}
	case "client_credentials":
		keys = []string{"access_token_url", "refresh_token_url", "client_id", "client_secret", "scope", "credentials_placement"}
	case "implicit":
		keys = []string{"callback_url", "authorization_url", "client_id", "scope", "state"}
	default:
		return
	}
	camel := map[string]string{"access_token_url": "accessTokenUrl", "refresh_token_url": "refreshTokenUrl", "username": "username",
		"password": "password", "client_id": "clientId", "client_secret": "clientSecret", "scope": "scope", "state": "state",
		"callback_url": "callbackUrl", "authorization_url": "authorizationUrl", "credentials_placement": "credentialsPlacement",
		"credentials_id": "credentialsId", "token_source": "tokenSource", "token_placement": "tokenPlacement",
		"token_header_prefix": "tokenHeaderPrefix", "token_query_key": "tokenQueryKey"}
	keys = append(keys, "credentials_id", "token_source", "token_placement")
	if c["tokenPlacement"] == "header" {
		keys = append(keys, "token_header_prefix")
	} else {
		keys = append(keys, "token_query_key")
	}
	values := M{"grant_type": grant}
	for _, k := range keys {
		values[k] = c[camel[k]]
	}
	values["token_source"] = or(c["tokenSource"], "access_token")
	values["pkce"] = truthy(c["pkce"])
	values["auto_fetch_token"] = orDefault(c["autoFetchToken"], true)
	keys = append(append([]string{"grant_type"}, keys...), "auto_fetch_token")
	if grant != "implicit" {
		values["auto_refresh_token"] = orDefault(c["autoRefreshToken"], false)
		keys = append(keys, "auto_refresh_token")
	}
	lines("oauth2", values, keys...)
	for _, b := range oauth2ExtraBlocks {
		var out []any
		each(get(c, "additionalParameters", b.kind), func(e M) {
			if e["sendIn"] == b.sendIn && truthy(e["name"]) {
				out = append(out, e)
			}
		})
		f.lines(oauth2Extra+b.block, out, func(e M) string {
			return decorators(e, false) + off(e, "enabled") + bruKey(str(e["name"])) + ": " + bruValue(e["value"])
		})
	}
}

func (f *bruFile) vars(name string, v any) {
	f.lines(name, v, func(e M) string {
		key := str(e["name"])
		if e["local"] == true {
			key = "@" + key
		}
		return decorators(e, true) + off(e, "enabled") + bruKey(key) + ": " + bruValue(e["value"])
	})
}

func contentTypeSuffix(e M) string {
	if s := str(e["contentType"]); s != "" {
		return " @contentType(" + s + ")"
	}
	return ""
}

func (f *bruFile) body(body M) {
	for _, k := range []string{"json", "text", "xml", "sparql"} {
		f.text("body:"+k, body[k])
	}
	f.lines("body:form-urlencoded", body["formUrlEncoded"], entryLine)
	f.lines("body:multipart-form", body["multipartForm"], func(e M) string {
		value := bruValue(e["value"])
		if e["type"] == "file" {
			var paths []string
			for _, p := range arr(e["value"]) {
				if truthy(p) {
					paths = append(paths, str(p))
				}
			}
			value = "@file(" + strings.Join(paths, "|") + ")"
		}
		return decorators(e, false) + off(e, "enabled") + bruKey(str(e["name"])) + ": " + value + contentTypeSuffix(e)
	})
	f.lines("body:file", body["file"], func(e M) string {
		return decorators(e, false) + off(e, "selected") + "file: @file(" + str(e["filePath"]) + ")" + contentTypeSuffix(e)
	})
	f.text("body:graphql", get(body, "graphql", "query"))
	f.text("body:graphql:vars", get(body, "graphql", "variables"))
	message := func(name string, m M, content string, extra ...string) {
		out := append([]string{"name: " + bruValue(m["name"])}, extra...)
		out = append(out, "content: '''\n"+indent(content, 2)+"\n'''")
		f.block(name, indent(strings.Join(out, "\n"), 2))
	}
	each(body["grpc"], func(m M) { message("body:grpc", m, str(or(m["content"], "{}"))) })
	each(body["ws"], func(m M) {
		var extra []string
		if s := str(m["type"]); s != "" {
			extra = append(extra, "type: "+bruValue(s))
		}
		if truthy(m["selected"]) {
			extra = append(extra, "selected: true")
		}
		message("body:ws", m, str(m["content"]), extra...)
	})
}

var settingOrder = []string{"encodeUrl", "timeout", "followRedirects", "maxRedirects", "forwardAuthorizationHeader", "keepAliveInterval"}

func (f *bruFile) settings(s M) {
	keys := make([]string, 0, len(s))
	for k := range s {
		if k != "omitHeaders" && s[k] != nil {
			keys = append(keys, k)
		}
	}
	rank := func(k string) int {
		if i := slices.Index(settingOrder, k); i >= 0 {
			return i
		}
		return len(settingOrder)
	}
	sort.Strings(keys)
	sort.SliceStable(keys, func(i, j int) bool { return rank(keys[i]) < rank(keys[j]) })
	var out []string
	for _, k := range keys {
		out = append(out, "  "+k+": "+str(s[k]))
	}
	if names := omitHeaders(s["omitHeaders"]); names != nil {
		out = append(out, "  omitHeaders: [")
		for _, n := range names {
			out = append(out, "    "+str(n))
		}
		out = append(out, "  ]")
	}
	if len(out) > 0 {
		f.block("settings", strings.Join(out, "\n"))
	}
}

func writeBruItem(item M) ([]byte, error) {
	kind := "http"
	for k, t := range bruTypes {
		if t == item["type"] {
			kind = k
		}
	}
	if item["type"] == "app" {
		kind = "app"
	}
	r := obj(item["request"])
	var f bruFile
	f.meta(om{{"name", str(item["name"])}, {"type", kind}, {"seq", or(item["seq"], 1)}}, arr(item["tags"]))
	app := obj(item["app"])

	mode := func(path, d string) string { return str(orDefault(get(r, path, "mode"), d)) }
	url := bruValue(r["url"])
	if strings.ContainsAny(str(r["url"]), "\r\n") {
		url = "'''\n" + indent(str(r["url"]), 4) + "\n'''"
	}
	switch kind {
	case "http", "graphql":
		method := strings.ToLower(str(r["method"]))
		out := []string{"  url: " + url, "  body: " + or(mode("body", "none"), "none").(string), "  auth: " + or(mode("auth", "none"), "none").(string)}
		if !bruMethods[method] {
			out = append([]string{"  method: " + method}, out...)
			method = "http"
		}
		f.block(method, strings.Join(out, "\n"))
	case "grpc", "ws":
		out := []string{"  url: " + url, "  body: " + str(or(mode("body", kind), kind)), "  auth: " + str(or(mode("auth", "none"), "none"))}
		if kind == "grpc" { // in Bruno's order
			out = []string{out[0]}
			for _, kv := range [][2]any{{"method", r["method"]}, {"body", or(mode("body", kind), kind)},
				{"protoPath", r["protoPath"]}, {"auth", or(mode("auth", "none"), "none")}, {"methodType", r["methodType"]}} {
				if s := str(kv[1]); s != "" {
					out = append(out, "  "+str(kv[0])+": "+s)
				}
			}
		}
		f.block(kind, strings.Join(out, "\n"))
	}

	for _, t := range []string{"query", "path"} {
		var l []any
		each(r["params"], func(e M) {
			if str(or(e["type"], "query")) == t {
				l = append(l, e)
			}
		})
		f.lines("params:"+t, l, entryLine)
	}
	if kind == "grpc" {
		f.lines("metadata", r["headers"], entryLine)
	} else {
		f.lines("headers", r["headers"], entryLine)
	}
	f.auth(obj(r["auth"]))
	f.body(obj(r["body"]))
	f.vars("vars:pre-request", get(r, "vars", "req"))
	f.vars("vars:post-response", get(r, "vars", "res"))
	// Assertion keys are read raw, spaces and quotes included.
	f.lines("assert", r["assertions"], func(e M) string {
		return decorators(e, false) + off(e, "enabled") + str(e["name"]) + ": " + bruValue(e["value"])
	})
	for _, k := range scriptKinds {
		for block, key := range scriptBlocks {
			if key == k.key {
				f.text(block, get(r, "script", key))
			}
		}
	}
	f.text("tests", r["tests"])
	if app != nil && (app["enabled"] == true || truthy(app["code"])) {
		var out []string
		if app["enabled"] == true {
			out = append(out, "  enabled: true")
		}
		if code := str(app["code"]); code != "" {
			out = append(out, "  code: '''\n"+indent(code, 4)+"\n  '''")
		}
		f.block("app", strings.Join(out, "\n"))
	}
	f.settings(obj(item["settings"]))
	f.text("docs", r["docs"])
	each(item["examples"], func(e M) { f.block("example", indentExample(bruExampleText(e), 2)) })
	return []byte(f.String()), nil
}

func writeBruRoot(root M, folder bool) []byte {
	r := obj(root["request"])
	var f bruFile
	if meta := obj(root["meta"]); truthy(meta["name"]) || truthy(meta["seq"]) {
		pairs := om{{"name", str(meta["name"])}}
		if truthy(meta["seq"]) {
			pairs.add("seq", meta["seq"])
		}
		var tagList []any
		if folder {
			tagList = tags(meta["tags"])
		}
		f.meta(pairs, tagList)
	}
	f.lines("headers", r["headers"], entryLine)
	if mode := str(get(r, "auth", "mode")); mode != "" {
		f.block("auth", "  mode: "+mode)
	}
	f.auth(obj(r["auth"]))
	f.vars("vars:pre-request", get(r, "vars", "req"))
	f.vars("vars:post-response", get(r, "vars", "res"))
	f.text("script:pre-request", get(r, "script", "req"))
	f.text("script:post-response", get(r, "script", "res"))
	f.text("tests", r["tests"])
	f.text("docs", root["docs"])
	return []byte(f.String())
}

func writeBruEnvironment(env M) []byte {
	var out strings.Builder
	switch ext := extendsOf(env["extends"]); {
	case len(ext) == 1:
		out.WriteString("extends: " + str(ext[0]) + "\n")
	case len(ext) > 1:
		var names []string
		for _, e := range ext {
			n := str(e)
			if strings.ContainsAny(n, `[],"`) {
				n = `"` + strings.ReplaceAll(strings.ReplaceAll(n, `\`, `\\`), `"`, `\"`) + `"`
			}
			names = append(names, "  "+n)
		}
		out.WriteString("extends [\n" + strings.Join(names, ",\n") + "\n]\n")
	}
	var plain, secret []string
	each(env["variables"], func(v M) {
		line := decorators(v, true) + off(v, "enabled") + str(v["name"])
		if v["secret"] == true {
			secret = append(secret, indent(line, 2))
		} else {
			plain = append(plain, indent(line+": "+bruValue(v["value"]), 2))
		}
	})
	if len(plain) > 0 || len(secret) == 0 {
		out.WriteString("vars {\n")
		for _, l := range plain {
			out.WriteString(l + "\n")
		}
		out.WriteString("}\n")
	}
	if len(secret) > 0 {
		out.WriteString("vars:secret [\n" + strings.Join(secret, ",\n") + "\n]\n")
	}
	es := obj(env["externalSecrets"])
	if key := secretFields[str(es["type"])]; key != "" {
		out.WriteString("vars:externalsecrets:" + str(es["type"]) + " {\n")
		each(es["variables"], func(v M) {
			var a strings.Builder
			each(v["annotations"], func(m M) { a.WriteString(annotationText(str(m["name"]), m["value"])) })
			out.WriteString(indent(a.String()+off(v, "enabled")+str(v["name"])+": "+bruValue(v[key]), 2) + "\n")
		})
		out.WriteString("}\n")
	}
	if s := str(env["color"]); s != "" {
		out.WriteString("color: " + s + "\n")
	}
	return []byte(out.String())
}

// bruExampleText is jsonToExampleBru.
func bruExampleText(e M) string {
	var b strings.Builder
	if s := str(e["name"]); s != "" {
		b.WriteString("name: " + s + "\n")
	}
	if d := str(e["description"]); d != "" {
		b.WriteString("description: " + bruValue(d) + "\n")
	}
	r := obj(e["request"])
	body := obj(r["body"])
	b.WriteString("\nrequest: {\n  url: " + str(r["url"]) + "\n  method: " + str(r["method"]) + "\n")
	if m := str(body["mode"]); m != "" {
		b.WriteString("  mode: " + m + "\n")
	}
	dictionary := func(name string, v any, line func(M) string) {
		var out []string
		each(v, func(m M) { out = append(out, line(m)) })
		if len(out) > 0 {
			b.WriteString("  " + name + ": {\n" + indent(strings.Join(out, "\n"), 4) + "\n  }\n\n")
		}
	}
	plain := func(m M) string {
		return off(m, "enabled") + bruKey(str(m["name"])) + ": " + bruValue(m["value"])
	}
	for _, t := range []string{"query", "path"} {
		var l []any
		each(r["params"], func(m M) {
			if m["type"] == t {
				l = append(l, m)
			}
		})
		dictionary("params:"+t, l, plain)
	}
	dictionary("headers", r["headers"], plain)
	text := func(name string, v any) {
		if s := str(v); s != "" {
			b.WriteString("  " + name + ": {\n" + indent(s, 4) + "\n  }\n\n")
		}
	}
	for _, k := range []string{"json", "text", "xml", "sparql"} {
		text("body:"+k, body[k])
	}
	text("body:graphql", get(body, "graphql", "query"))
	text("body:graphql:vars", get(body, "graphql", "variables"))
	dictionary("body:form-urlencoded", body["formUrlEncoded"], plain)
	dictionary("body:multipart-form", body["multipartForm"], func(m M) string {
		value := bruValue(m["value"])
		if m["type"] == "file" {
			var paths []string
			for _, p := range arr(m["value"]) {
				paths = append(paths, str(p))
			}
			value = "@file(" + strings.Join(paths, "|") + ")"
		}
		return off(m, "enabled") + bruKey(str(m["name"])) + ": " + value + contentTypeSuffix(m)
	})
	dictionary("body:file", body["file"], func(m M) string {
		return off(m, "selected") + "file: @file(" + str(m["filePath"]) + ")" + contentTypeSuffix(m)
	})
	out := strings.TrimRight(b.String(), "\n") + "\n}\n"
	resp := obj(e["response"])
	if resp == nil {
		return strings.TrimRight(out, "\n")
	}
	b.Reset()
	b.WriteString(out + "\nresponse: {\n")
	dictionary("headers", resp["headers"], func(m M) string { return bruKey(str(m["name"])) + ": " + bruValue(m["value"]) })
	if truthy(resp["status"]) || truthy(resp["statusText"]) {
		b.WriteString("  status: {\n")
		if resp["status"] != nil {
			b.WriteString("    code: " + str(resp["status"]) + "\n")
		}
		if resp["statusText"] != nil {
			b.WriteString("    text: " + str(resp["statusText"]) + "\n")
		}
		b.WriteString("  }\n\n")
	}
	if rb := obj(resp["body"]); rb != nil {
		b.WriteString("  body: {\n")
		if t := str(rb["type"]); t != "" {
			b.WriteString("    type: " + t + "\n")
		}
		if c, ok := rb["content"]; ok {
			b.WriteString("    content: '''\n" + indentContent(valueString(c)) + "\n    '''\n")
		}
		b.WriteString("  }\n\n")
	}
	return strings.TrimSuffix(b.String(), "\n") + "}"
}
