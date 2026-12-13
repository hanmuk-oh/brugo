package ui

import (
	"fmt"
	"github.com/hanmuk-oh/brugo/internal/collection"
	"slices"
	"strconv"
	"strings"

	"gioui.org/widget"
)

// The collection settings Bruno keeps in brunoConfig: presets, proxy, client certificates and
// protobuf. A part of the config is only rewritten if it was edited, so opening and saving
// leaves the rest (including formats this editor would normalise) as it was.

var (
	presetTypes      = []string{"", "http", "graphql", "grpc", "ws"}
	presetTypeLabels = []string{"Default (HTTP)", "HTTP", "GraphQL", "gRPC", "WebSocket"}

	proxyModes      = []string{"inherit", "on", "off"}
	proxyModeLabels = []string{"System proxy", "This proxy", "No proxy"}

	proxyProtocols = []string{"http", "https", "socks4", "socks5"}

	certTypes      = []string{"cert", "pfx"}
	certTypeLabels = []string{"Certificate + key", "PFX / PKCS#12"}
)

type certRow struct {
	typ                                string
	domain, cert, key, pfx, passphrase widget.Editor
	typeDD                             dropdown
	pickCert, pickKey, pickPfx, del    widget.Clickable
	orig                               map[string]any
}

type pathRow struct {
	path      widget.Editor
	on        widget.Bool // import paths only
	pick, del widget.Clickable
	orig      map[string]any
}

type colSettings struct {
	presetType string
	presetDD   dropdown
	baseURL    widget.Editor

	proxyMode, protocol               string
	modeDD, protoDD                   dropdown
	host, port, user, password, noFor widget.Editor
	auth, reveal                      widget.Bool

	certs   []*certRow
	addCert widget.Clickable

	protos, imports     []*pathRow
	addProto, addImport widget.Clickable

	loaded []string // snapshots as read, to tell which parts were edited
	// overview
	editDocs widget.Clickable
}

func line(value string) widget.Editor {
	e := widget.Editor{SingleLine: true}
	e.SetText(value)
	return e
}

func loadColSettings(config map[string]any) *colSettings {
	c := &colSettings{}
	presets := mapOf(config, "presets")
	c.presetType = str(presets["requestType"])
	c.baseURL = line(str(presets["requestUrl"]))

	p := collection.ReadProxy(config)
	c.proxyMode, c.protocol = p.Mode, p.Protocol
	c.host, c.port = line(p.Host), line(p.Port)
	c.user, c.password = line(p.User), line(p.Password)
	c.noFor = line(p.NoForURL)
	c.auth.Value = p.Auth

	for _, m := range listOf(mapOf(config, "clientCertificates")["certs"]) {
		c.certs = append(c.certs, newCertRow(m))
	}
	proto := mapOf(config, "protobuf")
	for _, m := range listOf(proto["protoFiles"]) {
		c.protos = append(c.protos, newPathRow(m))
	}
	for _, m := range listOf(proto["importPaths"]) {
		c.imports = append(c.imports, newPathRow(m))
	}
	c.loaded = c.snapshots()
	return c
}

func newCertRow(m map[string]any) *certRow {
	v := collection.ReadCert(m)
	r := &certRow{orig: m, typ: v.Type}
	r.domain, r.passphrase = line(v.Domain), line(v.Passphrase)
	r.cert, r.key, r.pfx = line(v.Cert), line(v.Key), line(v.PFX)
	return r
}

func newPathRow(m map[string]any) *pathRow {
	r := &pathRow{orig: m, path: line(str(m["path"]))}
	r.on.Value = enabledOf(m)
	return r
}

const (
	partPresets = iota
	partProxy
	partCerts
	partProtobuf
)

func (c *colSettings) snapshots() []string {
	proxy := lines(c.proxyMode, c.protocol, c.host.Text(), c.port.Text(), c.user.Text(), c.password.Text(),
		c.noFor.Text(), strconv.FormatBool(c.auth.Value))
	var certs, proto []string
	for _, r := range c.certs {
		certs = append(certs, lines(r.typ, r.domain.Text(), r.cert.Text(), r.key.Text(), r.pfx.Text(), r.passphrase.Text()))
	}
	for _, r := range c.protos {
		proto = append(proto, r.path.Text())
	}
	proto = append(proto, "|")
	for _, r := range c.imports {
		proto = append(proto, lines(r.path.Text(), strconv.FormatBool(r.on.Value)))
	}
	return []string{lines(c.presetType, c.baseURL.Text()), proxy, lines(certs...), lines(proto...)}
}

var clone = collection.JSONCopy

// apply writes the edited parts into config.
func (c *colSettings) apply(config map[string]any) {
	now := c.snapshots()
	changed := func(part int) bool { return now[part] != c.loaded[part] }

	if changed(partPresets) {
		collection.SetPresets(config, c.presetType, c.baseURL.Text())
	}
	if changed(partProxy) {
		collection.SetProxy(config, collection.Proxy{Mode: c.proxyMode, Protocol: c.protocol, Host: c.host.Text(), Port: c.port.Text(),
			Auth: c.auth.Value, User: c.user.Text(), Password: c.password.Text(), NoForURL: c.noFor.Text()})
	}
	if changed(partCerts) {
		var certs []any
		for _, r := range c.certs {
			certs = append(certs, r.value())
		}
		collection.SetCerts(config, certs)
	}
	if changed(partProtobuf) {
		var protos, imports []map[string]any
		for _, r := range c.protos {
			protos = append(protos, r.value())
		}
		for _, r := range c.imports {
			m := r.value()
			m["enabled"] = r.on.Value
			imports = append(imports, m)
		}
		collection.SetProtobuf(config, protos, imports)
	}
}

func (r *certRow) value() map[string]any {
	return collection.Cert{Type: r.typ, Domain: r.domain.Text(), Cert: r.cert.Text(), Key: r.key.Text(), PFX: r.pfx.Text(),
		Passphrase: r.passphrase.Text()}.Entry(r.orig)
}

func (r *pathRow) value() map[string]any {
	m := clone(r.orig)
	m["path"] = strings.TrimSpace(r.path.Text())
	return m
}

// configCopy is the brunoConfig with the edits applied (collection drafts only).
func (d *draft) configCopy() map[string]any {
	if d.col == nil {
		return d.config
	}
	cp := clone(d.config)
	d.col.apply(cp)
	return cp
}

// setConfig makes a config that was just written the new baseline.
func (d *draft) setConfig(config map[string]any) {
	d.config = config
	d.col.loaded = loadColSettings(config).snapshots()
}

func (c *colSettings) sections(headers, auth, vars, script, tests, docs section) []section {
	count := func(id, label string, n int) section {
		if n > 0 {
			return section{id, fmt.Sprintf("%s (%d)", label, n)}
		}
		return section{id, label}
	}
	mark := func(id, label string, on bool) section {
		if on {
			return section{id, label + " •"}
		}
		return section{id, label}
	}
	return []section{
		{"overview", "Overview"}, headers, auth, vars, script, tests,
		mark("presets", "Presets", c.presetType != "" || c.baseURL.Len() > 0),
		mark("proxy", "Proxy", c.proxyMode != "inherit"),
		count("certs", "Certificates", len(c.certs)),
		count("protobuf", "Protobuf", len(c.protos)+len(c.imports)),
		docs,
	}
}

func without[T comparable](list []T, v T) []T {
	return slices.DeleteFunc(slices.Clone(list), func(e T) bool { return e == v })
}
