package tui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Saving a response: the body into a file, or the whole of it into the request as an example.

const maxExactBody = 32 << 20

// exactBody holds the bytes of the newest response, the only one that has them.
type exactBody struct {
	of    *runner.Result
	bytes []byte
	raw   string
}

// keepResponse is called for a response just received, before its bytes are let go.
func (m *Model) keepResponse(rel string, r *runner.Result) {
	m.record(rel, r)
	m.runState.exact = exactBody{}
	if len(r.Bytes) <= maxExactBody && len(r.Raw) <= maxExactBody {
		m.runState.exact = exactBody{r, r.Bytes, r.Raw}
	}
}

func mediaType(r *runner.Result, b []byte) string {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Key, "content-type") {
			if t, _, err := mime.ParseMediaType(h.Value); err == nil {
				return t
			}
			return strings.ToLower(strings.TrimSpace(h.Value))
		}
	}
	if len(b) > 0 {
		t, _, _ := mime.ParseMediaType(http.DetectContentType(b))
		return t
	}
	return ""
}

func textType(ct string) bool {
	if ct == "" || strings.HasPrefix(ct, "text/") {
		return true
	}
	for _, s := range []string{"json", "xml", "javascript", "urlencoded", "yaml", "graphql"} {
		if strings.Contains(ct, s) {
			return true
		}
	}
	return false
}

func (m *Model) bytesOf(r *runner.Result) ([]byte, string) {
	if x := m.runState.exact; x.of == r {
		return x.bytes, x.raw
	}
	return r.Bytes, r.Raw
}

// binary reports whether the body can't be shown as text.
func (m *Model) binary(r *runner.Result) bool {
	b, _ := m.bytesOf(r)
	ct := mediaType(r, b)
	if len(b) == 0 {
		return !textType(ct)
	}
	return strings.HasPrefix(ct, "image/") && ct != "image/svg+xml" ||
		!textType(ct) && (!utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0)
}

// content is the body as received, or failing that the text of it, with a remark saying so.
func (m *Model) content(r *runner.Result) (data []byte, note string, err error) {
	b, raw := m.bytesOf(r)
	switch {
	case b != nil:
		return b, "", nil
	case !textType(mediaType(r, nil)):
		return nil, "", errors.New("the bytes of this binary body are gone; send the request again")
	case raw != "":
		return []byte(raw), " (decoded text; the exact bytes weren't available)", nil
	case strings.HasSuffix(r.Body, cutMark) || strings.HasSuffix(r.Body, "(send again for the whole body)"):
		return nil, "", errors.New("only the start of this body was kept; send the request again")
	}
	return []byte(r.Body), " (the text as shown; the exact bytes weren't kept)", nil
}

var extensions = map[string]string{
	"application/json": "json", "application/xml": "xml", "text/xml": "xml", "text/html": "html",
	"text/plain": "txt", "text/csv": "csv", "text/css": "css", "text/javascript": "js",
	"application/javascript": "js", "image/png": "png", "image/jpeg": "jpg", "image/gif": "gif",
	"image/webp": "webp", "image/svg+xml": "svg", "application/pdf": "pdf", "application/zip": "zip",
	"application/yaml": "yaml",
}

// downloadPath is a free name in the Downloads folder.
func downloadPath(name, ext string) (dir, path string) {
	dir, err := os.UserHomeDir()
	if err != nil {
		dir = os.TempDir()
	} else if st, err := os.Stat(filepath.Join(dir, "Downloads")); err == nil && st.IsDir() {
		dir = filepath.Join(dir, "Downloads")
	}
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	if strings.Trim(name, ".") == "" {
		name = "response"
	}
	path = filepath.Join(dir, name+"."+ext)
	for i := 2; ; i++ {
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) || err != nil {
			return dir, path
		}
		path = filepath.Join(dir, fmt.Sprintf("%s (%d).%s", name, i, ext))
	}
}

// ask is m.prompt with a box wide enough for its input.
func (m *Model) ask(title, value string, ok func(string)) tea.Cmd {
	cmd := m.prompt(title, value, ok)
	m.modalInput.SetWidth(min(max(len(title), 40), m.w-6))
	m.modalInput.CursorEnd()
	return cmd
}

func (m *Model) saveBody(rel string, r *runner.Result) tea.Cmd {
	if r == nil || r.Status == 0 {
		m.status = "No response to save"
		return nil
	}
	data, note, err := m.content(r)
	if err != nil {
		m.status = "Couldn't save: " + err.Error()
		return nil
	}
	name := "response"
	if n := m.node(rel); n != nil {
		name = n.Name
	}
	ext := extensions[mediaType(r, data)]
	if ext == "" {
		ext = "txt"
		if m.binary(r) {
			ext = "bin"
		}
	}
	dir, def := downloadPath(name, ext)
	return m.ask("Save the response body to (relative: Downloads)", def, func(path string) {
		if rest, ok := strings.CutPrefix(path, "~"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, rest)
			}
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		write := func() tea.Cmd {
			if err := os.WriteFile(path, data, 0o644); err != nil {
				m.status = "Couldn't save: " + err.Error()
			} else {
				m.status = fmt.Sprintf("Saved %s to %s%s", size(len(data)), path, note)
			}
			return nil
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			m.confirm("Replace "+clean(filepath.Base(path))+"?", write)
			return
		}
		write()
	})
}

// exampleResponse is r in the engine's shape. Binary bodies are stored as base64.
func (m *Model) exampleResponse(r *runner.Result) (map[string]any, error) {
	data, _, err := m.content(r)
	if err != nil {
		return nil, err
	}
	headers := []any{}
	for _, h := range r.Headers {
		headers = append(headers, map[string]any{"name": h.Key, "value": h.Value, "enabled": true})
	}
	typ, content := "text", string(data)
	switch ct := mediaType(r, data); {
	case m.binary(r):
		typ, content = "binary", base64.StdEncoding.EncodeToString(data)
	case !utf8.Valid(data):
		_, content = m.bytesOf(r)
	case strings.Contains(ct, "json"):
		typ = "json"
	case strings.Contains(ct, "html"):
		typ = "html"
	case strings.Contains(ct, "xml"):
		typ = "xml"
	}
	return map[string]any{"status": r.Status, "statusText": r.StatusText, "headers": headers,
		"body": map[string]any{"type": typ, "content": content}}, nil
}

func (m *Model) saveExample(rel string, r *runner.Result) tea.Cmd {
	if r == nil || r.Status == 0 || m.node(rel) == nil {
		m.status = "No response to save as an example"
		return nil
	}
	response, err := m.exampleResponse(r)
	if err != nil {
		m.status = "Couldn't save the example: " + err.Error()
		return nil
	}
	return m.ask("Save as example", strings.TrimSpace(fmt.Sprintf("%d %s", r.Status, r.StatusText)), func(name string) {
		args := map[string]any{"path": rel, "name": name, "response": response}
		d := m.docs[rel]
		if d != nil && d.dirty() {
			args["request"] = mapOf(d.f.apply(d.item), "request")
		}
		out, err := m.eng.Call("saveExample", args)
		if err != nil {
			m.status = "Couldn't save the example: " + err.Error()
			return
		}
		examples := listOf(out["examples"])
		// An open request keeps the new list, or its next save would drop it.
		if d != nil {
			d.item["examples"] = out["examples"]
			if again, err := m.read(rel); err == nil {
				d.disk = again.f // the example was added by brugo itself
			}
		}
		m.status = fmt.Sprintf("Saved example %q (%d in this request)", clean(name), len(examples))
	})
}
