package ui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"gioui.org/widget"
)

// The parts of a draft that only WebSocket and gRPC requests have: the messages, and the gRPC
// method or the WebSocket connection settings. They round-trip through the same filestore
// objects as the rest.

const (
	typeGRPC = "grpc-request"
	typeWS   = "ws-request"
)

var (
	createTypes      = []string{"http-request", "graphql-request", typeGRPC, typeWS}
	createTypeLabels = []string{"HTTP", "GraphQL", "gRPC", "WebSocket"}

	wsMsgTypes      = []string{"json", "xml", "text"}
	wsMsgTypeLabels = []string{"JSON", "XML", "Text"}

	// The auth modes a connection can carry; the others need the HTTP exchange.
	streamAuthModes = []string{"inherit", "none", "basic", "bearer", "apikey", "oauth2", "wsse"}
)

// streamMethod reports whether a sidebar entry is a WebSocket or gRPC request.
func streamMethod(method string) bool { return method == "WS" || method == "GRPC" }

func (d *draft) isStream() bool { return d.typ == typeWS || d.typ == typeGRPC }

type streamMsg struct {
	name, content widget.Editor
	typ           string // WebSocket only: json, xml or text
	orig          map[string]any
	chip          widget.Clickable
}

type streamDraft struct {
	msgs       []*streamMsg
	sel        int
	methodType string
	protoPath  string
	keepAlive  widget.Editor // the timeout is draft.timeout

	add, del, prettify, sample, sendOne widget.Clickable
	typeDD                              dropdown
	chips                               widget.List
}

func newStreamMsg(m map[string]any, typ string) *streamMsg {
	s := &streamMsg{orig: m, typ: str(m["type"])}
	if s.typ == "" {
		s.typ = typ
	}
	s.name.SingleLine = true
	s.name.SetText(str(m["name"]))
	s.content.SetText(str(m["content"]))
	return s
}

// label is what the message is called in the list.
func (s *streamDraft) label(i int) string {
	if name := strings.TrimSpace(s.msgs[i].name.Text()); name != "" {
		return name
	}
	return fmt.Sprintf("message %d", i+1)
}

// current is the selected message, or nil when there are none.
func (s *streamDraft) current() *streamMsg {
	if len(s.msgs) == 0 {
		return nil
	}
	s.sel = min(max(s.sel, 0), len(s.msgs)-1)
	return s.msgs[s.sel]
}

func (s *streamDraft) addMessage(content string) {
	m := newStreamMsg(map[string]any{"content": content}, "json")
	m.name.SetText(fmt.Sprintf("message %d", len(s.msgs)+1))
	s.msgs = append(s.msgs, m)
	s.sel = len(s.msgs) - 1
}

func (s *streamDraft) remove(i int) {
	if i >= 0 && i < len(s.msgs) {
		s.msgs = slices.Delete(slices.Clone(s.msgs), i, i+1)
		s.sel = max(min(s.sel, len(s.msgs)-1), 0)
	}
}

// bodyKey is the name of the message list in the request body, and its body mode.
func (d *draft) bodyKey() string {
	if d.typ == typeGRPC {
		return "grpc"
	}
	return "ws"
}

func (d *draft) loadStream() {
	req := mapOf(d.raw, "request")
	s := &streamDraft{methodType: str(req["methodType"]), protoPath: str(req["protoPath"])}
	// A gRPC method is a path and keeps its case.
	d.method = str(req["method"])
	for i, m := range listOf(mapOf(req, "body")[d.bodyKey()]) {
		msg := newStreamMsg(m, "json")
		if sel, _ := m["selected"].(bool); sel {
			s.sel = i
		}
		s.msgs = append(s.msgs, msg)
	}
	if len(s.msgs) == 0 {
		s.msgs = []*streamMsg{newStreamMsg(map[string]any{}, "json")}
	}
	s.keepAlive.SingleLine, s.keepAlive.Filter = true, "0123456789"
	s.keepAlive.SetText(numberText(mapOf(d.raw, "settings")["keepAliveInterval"]))
	d.stream = s
}

func (d *draft) snapshotStream(w func(string)) {
	s := d.stream
	w(s.methodType)
	w(s.protoPath)
	w(strconv.Itoa(s.sel))
	w(s.keepAlive.Text())
	w(d.timeout.Text())
	for _, m := range s.msgs {
		w(m.name.Text())
		w(m.typ)
		w(m.content.Text())
	}
}

func (d *draft) applyStream() map[string]any {
	s := d.stream
	req := ensureMap(d.raw, "request")
	d.raw["type"] = d.typ
	req["url"] = d.url.Text()
	req["headers"] = rowsToList(d.headers, "")
	d.applyAuth(req)
	req["docs"] = nilIfEmpty(d.docs.Text())
	vars := ensureMap(req, "vars")
	vars["req"], vars["res"] = rowsToList(d.preVars, ""), rowsToList(d.postVars, "")

	list := []any{}
	for i, m := range s.msgs {
		out := clone(m.orig)
		out["name"], out["content"] = m.name.Text(), m.content.Text()
		if d.typ == typeWS {
			out["type"] = m.typ
			if len(s.msgs) > 1 || out["selected"] != nil {
				out["selected"] = i == s.sel
			}
		}
		list = append(list, out)
	}
	// The placeholder of a request without messages isn't written.
	if len(list) == 1 && s.msgs[0].orig["content"] == nil && s.msgs[0].content.Len() == 0 && s.msgs[0].name.Len() == 0 {
		list = []any{}
	}
	body := ensureMap(req, "body")
	body["mode"], body[d.bodyKey()] = d.bodyKey(), list

	if d.typ == typeGRPC {
		req["method"], req["methodType"] = d.method, s.methodType
		req["protoPath"] = nilIfEmpty(s.protoPath)
		return d.raw
	}
	settings := ensureMap(d.raw, "settings")
	timeout, _ := strconv.Atoi(d.timeout.Text())
	keepAlive, _ := strconv.Atoi(s.keepAlive.Text())
	settings["timeout"], settings["keepAliveInterval"] = timeout, keepAlive
	return d.raw
}

func streamSections(d *draft) []section {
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
	auth := mark("auth", "Auth", d.authMode != "none" && d.authMode != "inherit")
	docs := mark("docs", "Docs", d.docs.Len() > 0)
	var out []section
	if d.typ == typeGRPC {
		msg := section{"message", "Message"}
		if d.clientStreams() {
			msg = count("message", "Messages", len(d.stream.msgs))
		}
		out = []section{msg, count("headers", "Metadata", len(d.headers)), auth}
	} else {
		out = []section{count("message", "Message", len(d.stream.msgs)), count("headers", "Headers", len(d.headers)), auth, {"wssettings", "Settings"}}
	}
	// Bruno has no Vars tab here; show one only when the file already has some.
	if n := len(d.preVars); n > 0 {
		out = append(out, count("vars", "Vars", n))
	}
	return append(out, docs)
}

// clientStreams reports whether the chosen gRPC method takes more than one message.
func (d *draft) clientStreams() bool {
	return d.stream != nil && (d.stream.methodType == "client-streaming" || d.stream.methodType == "bidi-streaming")
}
