package collection

// The collection settings Bruno keeps in bruno.json or opencollection.yml that both interfaces
// edit: presets, proxy, client certificates and protobuf. Each Set writes one part and keeps what
// isn't edited, so parts that weren't touched stay as they were.

import (
	"encoding/json"
	"strconv"
	"strings"
)

func str(v any) string { s, _ := v.(string); return s }

func mapOf(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }

// JSONCopy is a deep copy of m, never nil.
func JSONCopy(m map[string]any) map[string]any {
	out := map[string]any{}
	if len(m) > 0 {
		b, _ := json.Marshal(m)
		_ = json.Unmarshal(b, &out)
	}
	return out
}

// Scalar shows a JSON value that may be a number or a string (a port can be "{{port}}").
func Scalar(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// proxyLayout reads either proxy layout: {inherit, config} or the older {enabled, …}.
func proxyLayout(p map[string]any) (mode string, config map[string]any) {
	mode = "inherit"
	if enabled, old := p["enabled"]; old {
		switch enabled {
		case true:
			mode = "on"
		case false:
			mode = "off"
		}
		return mode, p
	}
	if inherit, ok := p["inherit"].(bool); ok && !inherit {
		mode = "on"
	}
	if off, _ := p["disabled"].(bool); off {
		mode = "off"
	}
	return mode, mapOf(p, "config")
}

// Proxy is the proxy of a collection as edited.
type Proxy struct {
	Mode                     string // inherit, on or off
	Protocol, Host, Port     string
	Auth                     bool
	User, Password, NoForURL string
}

// ReadProxy is the proxy of a brunoConfig.
func ReadProxy(config map[string]any) Proxy {
	mode, p := proxyLayout(mapOf(config, "proxy"))
	auth := mapOf(p, "auth")
	out := Proxy{Mode: mode, Protocol: str(p["protocol"]), Host: str(p["hostname"]), Port: Scalar(p["port"]),
		User: str(auth["username"]), Password: str(auth["password"]), NoForURL: str(p["bypassProxy"])}
	if out.Protocol == "" {
		out.Protocol = "http"
	}
	off, _ := auth["disabled"].(bool)
	if on, old := auth["enabled"].(bool); old {
		off = !on
	}
	out.Auth = !off && (out.User != "" || out.Password != "")
	return out
}

// SetProxy writes the current layout, keeping fields of the old one that aren't edited.
func SetProxy(config map[string]any, p Proxy) {
	old := mapOf(config, "proxy")
	out := JSONCopy(old)
	_, oldConfig := proxyLayout(old)
	cfg := JSONCopy(oldConfig)
	for _, k := range []string{"enabled", "protocol", "hostname", "port", "auth", "bypassProxy"} { // the older layout
		delete(out, k)
	}
	delete(cfg, "enabled")

	auth := JSONCopy(mapOf(cfg, "auth"))
	delete(auth, "enabled")
	delete(auth, "disabled")
	auth["username"], auth["password"] = p.User, p.Password
	if !p.Auth {
		auth["disabled"] = true
	}
	cfg["protocol"], cfg["hostname"], cfg["bypassProxy"] = p.Protocol, strings.TrimSpace(p.Host), p.NoForURL
	port := strings.TrimSpace(p.Port)
	if n, err := strconv.Atoi(port); err == nil {
		cfg["port"] = n
	} else {
		cfg["port"] = port
	}
	cfg["auth"] = auth

	delete(out, "disabled")
	out["inherit"] = p.Mode == "inherit"
	if p.Mode == "off" {
		out["disabled"] = true
	}
	out["config"] = cfg
	config["proxy"] = out
}

// SetPresets writes what new requests start with.
func SetPresets(config map[string]any, requestType, url string) {
	p := JSONCopy(mapOf(config, "presets"))
	p["requestType"], p["requestUrl"] = requestType, strings.TrimSpace(url)
	if p["requestType"] == "" && p["requestUrl"] == "" {
		delete(config, "presets")
	} else {
		config["presets"] = p
	}
}

// Cert is a client certificate as edited.
type Cert struct {
	Type                               string // cert or pfx
	Domain, Cert, Key, PFX, Passphrase string
}

// ReadCert is an entry of clientCertificates.certs.
func ReadCert(m map[string]any) Cert {
	c := Cert{Type: str(m["type"]), Domain: str(m["domain"]), Cert: str(m["certFilePath"]), Key: str(m["keyFilePath"]),
		PFX: str(m["pfxFilePath"]), Passphrase: str(m["passphrase"])}
	if c.Type == "" {
		c.Type = "cert"
	}
	return c
}

// Entry is c as the file has it, keeping what else the entry it came from held.
func (c Cert) Entry(from map[string]any) map[string]any {
	m := JSONCopy(from)
	m["type"], m["domain"], m["passphrase"] = c.Type, strings.TrimSpace(c.Domain), c.Passphrase
	delete(m, "certFilePath")
	delete(m, "keyFilePath")
	delete(m, "pfxFilePath")
	if c.Type == "pfx" {
		m["pfxFilePath"] = c.PFX
	} else {
		m["certFilePath"], m["keyFilePath"] = c.Cert, c.Key
	}
	return m
}

// SetCerts writes the client certificates.
func SetCerts(config map[string]any, entries []any) {
	all := JSONCopy(mapOf(config, "clientCertificates"))
	all["certs"] = append([]any{}, entries...)
	if _, ok := all["enabled"]; !ok {
		all["enabled"] = true
	}
	config["clientCertificates"] = all
}

// SetProtobuf writes the proto files and import paths, each an entry with "path" (and, for an
// import path, "enabled"). Entries without a path are dropped.
func SetProtobuf(config map[string]any, files, imports []map[string]any) {
	pb := JSONCopy(mapOf(config, "protobuf"))
	keep := func(list []map[string]any, typ string) []any {
		out := []any{}
		for _, m := range list {
			m["path"] = strings.TrimSpace(str(m["path"]))
			if m["path"] == "" {
				continue
			}
			if typ != "" && m["type"] == nil {
				m["type"] = typ
			}
			out = append(out, m)
		}
		return out
	}
	pb["protoFiles"], pb["importPaths"] = keep(files, "file"), keep(imports, "")
	config["protobuf"] = pb
}
