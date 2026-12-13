package ui

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Download and "save as example".

var extensions = map[string]string{
	"application/json": "json", "application/xml": "xml", "text/xml": "xml", "text/html": "html",
	"text/plain": "txt", "text/csv": "csv", "text/css": "css", "text/javascript": "js",
	"application/javascript": "js", "image/png": "png", "image/jpeg": "jpg", "image/gif": "gif",
	"image/webp": "webp", "image/svg+xml": "svg", "image/bmp": "bmp", "image/x-icon": "ico",
	"application/pdf": "pdf", "application/zip": "zip", "application/gzip": "gz",
	"audio/mpeg": "mp3", "video/mp4": "mp4", "application/yaml": "yaml",
}

func extensionFor(r *runner.Result) string {
	ct := contentType(r)
	switch ext := extensions[ct]; {
	case ext != "":
		return ext
	case strings.HasSuffix(ct, "+json"):
		return "json"
	case strings.HasSuffix(ct, "+xml"):
		return "xml"
	case isBinary(r):
		return "bin"
	}
	return "txt"
}

func downloadDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return os.TempDir()
	}
	if dir := filepath.Join(home, "Downloads"); isDir(dir) {
		return dir
	}
	return home
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// freePath is dir/name.ext, numbered if that is taken.
func freePath(dir, name, ext string) string {
	p := filepath.Join(dir, name+"."+ext)
	for i := 2; ; i++ {
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) || err != nil {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s (%d).%s", name, i, ext))
	}
}

func fileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || strings.ContainsRune(`\/:*?"<>|`, r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(s))
	if s == "" || strings.Trim(s, ".") == "" {
		return "response"
	}
	return s
}

// downloadBytes is what goes into the file, and a remark if it isn't exactly what was received.
func downloadBytes(r *runner.Result) ([]byte, string, error) {
	if r.BodyDropped {
		return nil, "", errors.New("the body is no longer there")
	}
	if r.Bytes != nil {
		return r.Bytes, "", nil
	}
	if ct := contentType(r); ct != "" && !textualType(ct) {
		return nil, "", errors.New("the engine didn't keep this binary body (too large, or running without the resident engine)")
	}
	return []byte(r.Raw), " (decoded text; the exact bytes weren't available)", nil
}

func (u *UI) download(key string) {
	r, n := u.shownResult(key), u.node(key)
	if r == nil || n == nil {
		return
	}
	u.whole(r)
	data, note, err := downloadBytes(r)
	if err != nil {
		u.summary = "Couldn't download: " + err.Error()
		return
	}
	dir := downloadDir()
	u.prompt("Download response", freePath(dir, fileName(n.Name), extensionFor(r)), "Save", func(path string) {
		if rest, ok := strings.CutPrefix(path, "~"); ok {
			if home, err := os.UserHomeDir(); err == nil {
				path = filepath.Join(home, rest)
			}
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		write := func() {
			if err := os.WriteFile(path, data, 0o644); err != nil {
				u.summary = "Couldn't save: " + err.Error()
				return
			}
			u.summary = fmt.Sprintf("Saved %s to %s%s", humanBytes(len(data)), path, note)
		}
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			u.confirm("Replace file?", path+" already exists.", "Replace", true, write)
			return
		}
		write()
	})
	u.modal.width = 620
}

// exampleResponse is r in filestore's shape. The body is stored as received; binary as base64.
func exampleResponse(r *runner.Result) (map[string]any, error) {
	headers := []any{}
	for _, h := range r.Headers {
		headers = append(headers, map[string]any{"name": h.Key, "value": h.Value, "enabled": true})
	}
	out := map[string]any{"status": r.Status, "statusText": r.StatusText, "headers": headers}
	ct := contentType(r)
	typ, content := "text", r.Raw
	switch {
	case isBinary(r):
		typ, content = "binary", base64.StdEncoding.EncodeToString(r.Bytes)
	case r.Bytes == nil && ct != "" && !textualType(ct):
		return nil, errors.New("the engine didn't keep this binary body")
	default:
		if r.Bytes != nil && utf8.Valid(r.Bytes) {
			content = string(r.Bytes)
		}
		switch {
		case strings.Contains(ct, "json"):
			typ = "json"
		case strings.Contains(ct, "html"):
			typ = "html"
		case strings.Contains(ct, "xml"):
			typ = "xml"
		}
	}
	out["body"] = map[string]any{"type": typ, "content": content}
	return out, nil
}

func (u *UI) saveExample(key string) {
	r, n := u.shownResult(key), u.node(key)
	if r == nil || n == nil || r.Status == 0 {
		return
	}
	u.whole(r)
	response, err := exampleResponse(r)
	if err != nil {
		u.summary = "Couldn't save the example: " + err.Error()
		return
	}
	u.prompt("Save as example", strings.TrimSpace(fmt.Sprintf("%d %s", r.Status, r.StatusText)), "Save", func(name string) {
		u.writeExample(key, name, response)
	})
}

// writeExample appends the example to the request file. An open editor gets the new list too,
// otherwise its next Save would write the file back without it.
func (u *UI) writeExample(key, name string, response map[string]any) {
	args := map[string]any{"path": key, "name": name, "response": response}
	var d *draft
	var before any
	if p := u.pageFor(key); p != nil && p.draft != nil {
		d = p.draft
		obj := d.applyCopy()
		req := mapOf(obj, "request")
		args["request"] = req
		before = d.raw["examples"]
		old, _ := before.([]any)
		d.raw["examples"] = append(old[:len(old):len(old)],
			map[string]any{"name": name, "type": d.raw["type"], "request": req, "response": response})
	}
	file := u.fileOf(key)
	gen := u.gen
	u.pending++
	u.inOrder(func() {
		had := hashFile(file)
		out, err := u.engine.Call("saveExample", args)
		now := hashFile(file)
		u.post(func() {
			u.pending--
			if gen != u.gen {
				return
			}
			if err != nil {
				if d != nil {
					d.raw["examples"] = before
				}
				u.summary = "Couldn't save the example: " + err.Error()
				return
			}
			examples, _ := out["examples"].([]any)
			if d != nil {
				d.raw["examples"] = examples
				// Our own write isn't a change on disk; one that came before it still is.
				if d.diskHash == had {
					d.diskHash = now
				}
			}
			u.summary = fmt.Sprintf("Saved example %q (%d in this request)", name, len(examples))
		})
	})
}
