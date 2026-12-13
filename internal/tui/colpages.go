package tui

// The collection settings Bruno keeps in its own configuration: presets, proxy, client
// certificates and protobuf, as the desktop app's pages of the same names. Only a part that was
// edited is written, onto a fresh read of the file.

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

var configTabs = []string{"Presets", "Proxy", "Certificates", "Protobuf"}

const (
	partPresets = iota
	partProxy
	partCerts
	partProtobuf
)

var (
	presetNames = []string{"default", "http", "graphql", "grpc", "ws"}
	proxyNames  = map[string]string{"inherit": "system proxy", "on": "this proxy", "off": "no proxy"}
	certNames   = map[string]string{"cert": "certificate + key", "pfx": "PFX / PKCS#12"}
)

type certState struct {
	collection.Cert
	from map[string]any
}

type protoState struct {
	path string
	on   bool // of an import path
	from map[string]any
}

type configState struct {
	presetType, baseURL string
	proxy               collection.Proxy
	certs               []certState
	protos, imports     []protoState
}

func readConfigState(config map[string]any) configState {
	presets := mapOf(config, "presets")
	c := configState{presetType: str(presets["requestType"]), baseURL: str(presets["requestUrl"]), proxy: collection.ReadProxy(config)}
	for _, m := range listOf(mapOf(config, "clientCertificates")["certs"]) {
		c.certs = append(c.certs, certState{collection.ReadCert(m), m})
	}
	paths := func(list []map[string]any) []protoState {
		var out []protoState
		for _, m := range list {
			on, set := m["enabled"].(bool)
			out = append(out, protoState{str(m["path"]), on || !set, m})
		}
		return out
	}
	pb := mapOf(config, "protobuf")
	c.protos, c.imports = paths(listOf(pb["protoFiles"])), paths(listOf(pb["importPaths"]))
	return c
}

// part is one page as text, to tell what changed.
func (c configState) part(i int) string {
	var b strings.Builder
	switch i {
	case partPresets:
		fmt.Fprintf(&b, "%q %q", c.presetType, c.baseURL)
	case partProxy:
		fmt.Fprintf(&b, "%q", fmt.Sprint(c.proxy))
	case partCerts:
		for _, x := range c.certs {
			fmt.Fprintf(&b, "%q", []string{x.Type, x.Domain, x.Cert.Cert, x.Key, x.PFX, x.Passphrase})
		}
	case partProtobuf:
		for _, x := range c.protos {
			fmt.Fprintf(&b, "%q", x.path)
		}
		b.WriteByte('|')
		for _, x := range c.imports {
			fmt.Fprintf(&b, "%q %v", x.path, x.on)
		}
	}
	return b.String()
}

// apply writes page i into config.
func (c configState) apply(config map[string]any, i int) {
	switch i {
	case partPresets:
		collection.SetPresets(config, c.presetType, c.baseURL)
	case partProxy:
		collection.SetProxy(config, c.proxy)
	case partCerts:
		var out []any
		for _, x := range c.certs {
			out = append(out, x.Entry(x.from))
		}
		collection.SetCerts(config, out)
	case partProtobuf:
		entries := func(list []protoState, enabled bool) []map[string]any {
			var out []map[string]any
			for _, x := range list {
				m := collection.JSONCopy(x.from)
				m["path"] = x.path
				if enabled {
					m["enabled"] = x.on
				}
				out = append(out, m)
			}
			return out
		}
		collection.SetProtobuf(config, entries(c.protos, false), entries(c.imports, true))
	}
}

type configScreen struct {
	m        *Model
	root     string
	tab      int
	now, was configState
	form     *fieldForm
}

// openConfig shows the proxy, certificates, presets and protobuf of the collection.
func (m *Model) openConfig() tea.Cmd {
	out, err := m.eng.Call("readCollection", nil)
	if err != nil {
		m.status = err.Error()
		return nil
	}
	s := &configScreen{m: m, root: m.col.Root, form: newFieldForm("cfgfield:"),
		now: readConfigState(mapOf(out, "config")), was: readConfigState(mapOf(out, "config"))}
	m.enterScreen(s)
	return nil
}

func (s *configScreen) changed(i int) bool { return s.now.part(i) != s.was.part(i) }

func (s *configScreen) dirty() bool {
	for i := range configTabs {
		if s.changed(i) {
			return true
		}
	}
	return false
}

func (s *configScreen) save(force bool) {
	m := s.m
	if !s.dirty() || s.root != m.col.Root {
		return
	}
	out, err := m.eng.Call("readCollection", nil)
	if err != nil {
		m.status = "Not saved: " + err.Error()
		return
	}
	root, config := mapOf(out, "root"), mapOf(out, "config")
	if root == nil {
		root = map[string]any{}
	}
	if config == nil {
		config = map[string]any{}
	}
	disk := readConfigState(config)
	for i, name := range configTabs {
		if s.changed(i) && disk.part(i) != s.was.part(i) && !force {
			m.confirm(name+" was changed by another program. Overwrite it?", func() tea.Cmd { s.save(true); return nil })
			return
		}
	}
	for i := range configTabs {
		if s.changed(i) {
			s.now.apply(config, i)
		}
	}
	if _, err := m.eng.Call("writeCollection", map[string]any{"root": root, "config": config}); err != nil {
		m.status = "Not saved: " + err.Error()
		return
	}
	if out, err := m.eng.Call("readCollection", nil); err == nil {
		s.now = readConfigState(mapOf(out, "config"))
	}
	s.was = readConfigState(config)
	if s.dirty() { // the engine tidied something: what it wrote is the new baseline
		s.was = s.now
	}
	m.status = "Saved"
	m.reload()
}

// ---------------------------------------------------------------- the rows of a page

// row keys are "name" or "list.index.name".
func (s *configScreen) data() formData {
	c := &s.now
	var rows []formRow
	text := func(key, label string) { rows = append(rows, formRow{key: key, label: label}) }
	switch s.tab {
	case partPresets:
		types := slices.DeleteFunc(slices.Clone(presetNames), func(t string) bool { return t == "grpc" && runner.Lacks("grpc") })
		rows = append(rows, formRow{key: "type", label: "Request type", choices: types})
		text("url", "Base URL")
	case partProxy:
		rows = append(rows, formRow{key: "mode", label: "Proxy",
			choices: []string{proxyNames["inherit"], proxyNames["on"], proxyNames["off"]}})
		if c.proxy.Mode == "on" {
			rows = append(rows, formRow{key: "protocol", label: "Protocol", choices: []string{"http", "https", "socks4", "socks5"}})
			text("host", "Host")
			text("port", "Port")
			rows = append(rows, formRow{key: "auth", label: "Auth", toggle: true})
			if c.proxy.Auth {
				text("user", "Username")
				rows = append(rows, formRow{key: "password", label: "Password", secret: true})
			}
			text("bypass", "Bypass")
		}
	case partCerts:
		for i, x := range c.certs {
			k := "certs." + strconv.Itoa(i) + "."
			n := strconv.Itoa(i+1) + " "
			text(k+"domain", n+"Domain")
			rows = append(rows, formRow{key: k + "type", label: n + "Type", choices: []string{certNames["cert"], certNames["pfx"]}})
			if x.Type == "pfx" {
				text(k+"pfx", n+"PFX file")
			} else {
				text(k+"cert", n+"Certificate")
				text(k+"key", n+"Key file")
			}
			rows = append(rows, formRow{key: k + "pass", label: n + "Passphrase", secret: true})
		}
	case partProtobuf:
		for i := range c.protos {
			text("protos."+strconv.Itoa(i)+".path", strconv.Itoa(i+1)+" Proto file")
		}
		for i := range c.imports {
			k := "imports." + strconv.Itoa(i) + "."
			text(k+"path", strconv.Itoa(i+1)+" Import path")
			rows = append(rows, formRow{key: k + "on", label: "  Enabled", toggle: true})
		}
	}
	empty := map[int]string{partCerts: "No client certificates", partProtobuf: "No proto files or import paths"}[s.tab]
	return formData{scope: "config|" + configTabs[s.tab], rows: rows, empty: empty, get: s.get, set: s.set}
}

// at splits a row key of a list.
func at(key string) (list string, i int, name string) {
	p := strings.Split(key, ".")
	if len(p) != 3 {
		return "", 0, key
	}
	i, _ = strconv.Atoi(p[1])
	return p[0], i, p[2]
}

// field is the text a row edits, nil for one that isn't plain text.
func (s *configScreen) field(key string) *string {
	c := &s.now
	list, i, name := at(key)
	switch {
	case list == "certs" && i < len(c.certs):
		x := &c.certs[i]
		return map[string]*string{"domain": &x.Domain, "cert": &x.Cert.Cert, "key": &x.Key, "pfx": &x.PFX, "pass": &x.Passphrase}[name]
	case list == "protos" && i < len(c.protos):
		return &c.protos[i].path
	case list == "imports" && i < len(c.imports) && name == "path":
		return &c.imports[i].path
	case list != "":
		return nil
	}
	return map[string]*string{"url": &c.baseURL, "protocol": &c.proxy.Protocol, "host": &c.proxy.Host, "port": &c.proxy.Port,
		"user": &c.proxy.User, "password": &c.proxy.Password, "bypass": &c.proxy.NoForURL}[name]
}

func (s *configScreen) get(key string) string {
	c := &s.now
	list, i, name := at(key)
	switch {
	case key == "type":
		if c.presetType == "" {
			return "default"
		}
		return c.presetType
	case key == "mode":
		return proxyNames[c.proxy.Mode]
	case key == "auth":
		return strconv.FormatBool(c.proxy.Auth)
	case list == "certs" && name == "type" && i < len(c.certs):
		return certNames[c.certs[i].Type]
	case list == "imports" && name == "on" && i < len(c.imports):
		return strconv.FormatBool(c.imports[i].on)
	}
	if p := s.field(key); p != nil {
		return *p
	}
	return ""
}

func (s *configScreen) set(key, value string) {
	c := &s.now
	list, i, name := at(key)
	switch {
	case key == "type":
		if value == "default" {
			value = ""
		}
		c.presetType = value
	case key == "mode":
		for mode, n := range proxyNames {
			if n == value {
				c.proxy.Mode = mode
			}
		}
	case key == "auth":
		c.proxy.Auth = value == "true"
	case list == "certs" && name == "type" && i < len(c.certs):
		c.certs[i].Type = "cert"
		if value == certNames["pfx"] {
			c.certs[i].Type = "pfx"
		}
	case list == "imports" && name == "on" && i < len(c.imports):
		c.imports[i].on = value == "true"
	default:
		if p := s.field(key); p != nil {
			*p = value
		}
	}
}

// current is the row under the cursor.
func (s *configScreen) current() (formRow, bool) {
	rows := s.data().rows
	if len(rows) == 0 {
		return formRow{}, false
	}
	s.form.at = max(min(s.form.at, len(rows)-1), 0)
	return rows[s.form.at], true
}

func (s *configScreen) last() { s.form.at, s.form.loaded = len(s.data().rows)-1, "" }

// remove takes away the certificate or path the cursor is on.
func (s *configScreen) remove() {
	r, ok := s.current()
	if !ok {
		return
	}
	c := &s.now
	switch list, i, _ := at(r.key); list {
	case "certs":
		c.certs = slices.Delete(slices.Clone(c.certs), i, i+1)
	case "protos":
		c.protos = slices.Delete(slices.Clone(c.protos), i, i+1)
	case "imports":
		c.imports = slices.Delete(slices.Clone(c.imports), i, i+1)
	}
	s.form.loaded = ""
}

// pathRow reports whether the row holds a path that can be browsed to, and what kind.
func (s *configScreen) pathRow() (formRow, int, bool) {
	r, ok := s.current()
	if !ok {
		return r, 0, false
	}
	switch list, _, name := at(r.key); {
	case list == "certs" && (name == "cert" || name == "key" || name == "pfx"), list == "protos":
		return r, pickFile, true
	case list == "imports" && name == "path":
		return r, pickFolder, true
	}
	return r, 0, false
}

// relativePath is path as the configuration has it: relative to the collection when inside it.
func relativePath(root, path string) string {
	if rel, err := filepath.Rel(root, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return path
}

func (s *configScreen) browse() {
	r, mode, ok := s.pathRow()
	if !ok {
		return
	}
	s.m.browse(r.label, s.root, mode, s, func(path string) {
		s.set(r.key, relativePath(s.root, path))
		s.form.loaded = ""
		s.m.screen = s
	})
}

func (s *configScreen) buttons() []zbutton {
	do := func(f func()) func() tea.Cmd { return func() tea.Cmd { f(); return nil } }
	c := &s.now
	out := []zbutton{{"cfgsave", "Save ^S", do(func() { s.save(false) })}}
	switch s.tab {
	case partCerts:
		out = append(out, zbutton{"cfgadd", "Add ^N", do(func() {
			c.certs = append(c.certs, certState{Cert: collection.Cert{Type: "cert"}})
			s.last()
			s.form.at = max(s.form.at-4, 0) // its first row
		})})
	case partProtobuf:
		out = append(out, zbutton{"cfgadd", "+Proto ^N", do(func() {
			c.protos = append(c.protos, protoState{})
			s.form.at, s.form.loaded = len(c.protos)-1, ""
		})}, zbutton{"cfgimport", "+Import ^O", do(func() {
			c.imports = append(c.imports, protoState{on: true})
			s.last()
			s.form.at--
		})})
	}
	if s.tab == partCerts || s.tab == partProtobuf {
		out = append(out, zbutton{"cfgremove", "Remove ^D", do(s.remove)})
		if _, _, ok := s.pathRow(); ok {
			out = append(out, zbutton{"cfgbrowse", "Browse ^B", do(s.browse)})
		}
	}
	label := "Show ^E"
	if s.form.reveal {
		label = "Hide ^E"
	}
	if slices.ContainsFunc(s.data().rows, func(r formRow) bool { return r.secret }) {
		out = append(out, zbutton{"cfgreveal", label, do(func() { s.form.reveal = !s.form.reveal })})
	}
	return append(out, zbutton{"cfgclose", "✕", do(s.m.closeScreen)})
}

var configNotes = map[int]string{
	partPresets:  "Defaults for new requests in this collection.",
	partProxy:    "The proxy requests of this collection go through.",
	partCerts:    "Sent to matching domains (*.example.com works). Paths are relative.",
	partProtobuf: "Used by gRPC requests.",
}

func (s *configScreen) view(w, h int) string {
	m := s.m
	title := accent.Render(" " + cut("Collection configuration: "+clean(m.col.Name), w-6))
	if s.dirty() {
		title += accent.Render(" ●")
	}
	out := []string{title, m.tabBar(configTabs, s.tab, func(i int) string { return "cfgtab:" + strconv.Itoa(i) }),
		m.zoneButtons(s.buttons()), muted.Render(" " + configNotes[s.tab]), ""}
	out = append(out, s.form.view(m, s.data(), w-2, max(h-3-len(out), 1), true)...)
	out = append(out, muted.Render(" F8 / Alt+1-4 pages · Esc closes"))
	return box(out, w, h, true)
}

func (s *configScreen) setTab(i int) { s.tab, s.form.at, s.form.top, s.form.loaded = i, 0, 0, "" }

func (s *configScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	press := func(id string) {
		for _, b := range s.buttons() {
			if b.id == id {
				b.do()
				return
			}
		}
	}
	switch k := msg.String(); k {
	case "esc":
		s.m.closeScreen()
	case "ctrl+s":
		s.save(false)
	case "ctrl+n":
		press("cfgadd")
	case "ctrl+o":
		press("cfgimport")
	case "ctrl+d":
		press("cfgremove")
	case "ctrl+b":
		press("cfgbrowse")
	case "ctrl+e":
		if slices.ContainsFunc(s.data().rows, func(r formRow) bool { return r.secret }) {
			s.form.reveal = !s.form.reveal
			return nil
		}
		cmd, _ := s.form.key(s.m, s.data(), msg)
		return cmd
	case "f8":
		s.setTab((s.tab + 1) % len(configTabs))
	case "alt+1", "alt+2", "alt+3", "alt+4":
		s.setTab(int(k[4] - '1'))
	case "tab":
		if n := len(s.data().rows); n > 0 {
			s.form.at = (s.form.at + 1) % n
		}
	case "shift+tab":
		if n := len(s.data().rows); n > 0 {
			s.form.at = (s.form.at + n - 1) % n
		}
	default:
		cmd, _ := s.form.key(s.m, s.data(), msg)
		return cmd
	}
	return nil
}

func (s *configScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	for i := range configTabs {
		if s.m.in("cfgtab:"+strconv.Itoa(i), msg) {
			s.setTab(i)
			return nil
		}
	}
	if cmd, ok := s.m.zoneClick(s.buttons(), msg); ok {
		return cmd
	}
	s.form.click(s.m, s.data(), msg)
	return nil
}

func (s *configScreen) wheel(delta int)            { s.form.wheel(delta, s.data()) }
func (s *configScreen) update(msg tea.Msg) tea.Cmd { return s.form.update(s.data(), msg) }

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Collection Proxy, Certificates, Presets…", detail: "and protobuf", do: m.openConfig}}
	})
}
