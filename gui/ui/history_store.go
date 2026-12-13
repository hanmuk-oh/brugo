package ui

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Response history on disk, under brugo's settings folder and never in a collection:
//
//	history/<hash of the collection root>/<request path>/<time>.json
//
// A file is two lines of JSON: what the list shows, then the rest of the response. Folders
// mirror the collection, so renaming or deleting an item is renaming or deleting a directory.

const (
	maxSavedBody  = 1 << 20  // larger response bodies are not kept
	maxSavedFile  = 16 << 20 // nothing we write is larger, escaping included
	maxMetaLine   = 64 << 10
	maxSavedText  = 2000 // bytes of one error, check or header value
	maxSavedItems = 2000 // checks, headers
)

type savedMeta struct {
	At         time.Time `json:"at"`
	Status     int       `json:"status,omitempty"`
	StatusText string    `json:"statusText,omitempty"`
	Ms         float64   `json:"ms"`
	Size       int       `json:"size,omitempty"`
	Passed     bool      `json:"passed,omitempty"`
	Error      string    `json:"error,omitempty"`
	Dropped    bool      `json:"bodyNotKept,omitempty"`
}

type savedData struct {
	Method     string          `json:"method,omitempty"`
	URL        string          `json:"url,omitempty"`
	Headers    []runner.Header `json:"headers,omitempty"`
	Checks     []runner.Check  `json:"checks,omitempty"`
	Raw        string          `json:"raw,omitempty"`
	RawIsBytes bool            `json:"rawIsBytes,omitempty"`
	Bytes      []byte          `json:"bytes,omitempty"`
}

func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

// packResult is what is kept of a response sent at the given time.
func packResult(r *runner.Result, at time.Time) (savedMeta, savedData) {
	m := savedMeta{
		At: at, Status: r.Status, StatusText: cutText(r.StatusText, 200), Ms: r.DurationMs,
		Size: max(r.Size, len(r.Bytes)), Passed: r.Passed, Error: cutText(r.Error, maxSavedText),
	}
	if m.Size == 0 {
		m.Size = len(r.Raw)
	}
	d := savedData{Method: r.Method, URL: cutText(r.URL, 16<<10)}
	for _, h := range r.Headers[:min(len(r.Headers), maxSavedItems)] {
		d.Headers = append(d.Headers, runner.Header{Key: cutText(h.Key, maxSavedText), Value: cutText(h.Value, 4*maxSavedText)})
	}
	for _, c := range r.Checks[:min(len(r.Checks), maxSavedItems)] {
		c.Msg = cutText(c.Msg, maxSavedText)
		d.Checks = append(d.Checks, c)
	}
	switch {
	case r.BodyDropped || len(r.Raw) > maxSavedBody || len(r.Bytes) > maxSavedBody:
		m.Dropped = true
	case r.Bytes != nil && r.Raw == string(r.Bytes):
		d.Bytes, d.RawIsBytes = r.Bytes, true
	default:
		d.Bytes, d.Raw = r.Bytes, r.Raw
	}
	return m, d
}

// result turns a kept response back into what the response pane shows.
func (m savedMeta) result(d savedData) *runner.Result {
	r := &runner.Result{
		Passed: m.Passed, Error: m.Error, Method: d.Method, URL: d.URL, Status: m.Status,
		StatusText: m.StatusText, DurationMs: m.Ms, Checks: d.Checks, Headers: d.Headers,
		Raw: d.Raw, Started: m.At, Size: m.Size, Bytes: d.Bytes, BodyDropped: m.Dropped,
	}
	if d.RawIsBytes {
		r.Raw = string(d.Bytes)
		r.ShareBody()
	}
	r.Body = r.Raw
	if t := strings.TrimSpace(r.Raw); strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
		var b bytes.Buffer
		if json.Indent(&b, []byte(t), "", "  ") == nil {
			r.Body = b.String()
		}
	}
	return r
}

// historyDir is where the responses of rel (a request or folder) are kept under base, "" if
// nothing is to be written. rel "" is the whole collection.
func historyDir(base, root, rel string) string {
	if base == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(filepath.Clean(root)))
	dir := filepath.Join(base, fmt.Sprintf("%x", sum[:12]))
	if rel == "" {
		return dir
	}
	p := filepath.FromSlash(rel)
	if !filepath.IsLocal(p) || filepath.Clean(p) == "." {
		return ""
	}
	return filepath.Join(dir, p)
}

// writeSaved adds a file to dir in one step, readable only by us.
func writeSaved(dir, name string, m savedMeta, d savedData) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b) // one line each
	enc.SetEscapeHTML(false)
	if err := errors.Join(enc.Encode(m), enc.Encode(d)); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "*.tmp") // 0600
	if err != nil {
		return err
	}
	_, err = f.Write(b.Bytes())
	if err = errors.Join(err, f.Close()); err == nil {
		err = os.Rename(f.Name(), filepath.Join(dir, name))
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// savedNames lists the files of one request, oldest first.
func savedNames(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

// trimSaved removes all but the newest limit files.
func trimSaved(dir string, limit int) {
	names := savedNames(dir)
	for _, n := range names[:max(len(names)-limit, 0)] {
		os.Remove(filepath.Join(dir, n))
	}
}

func readSavedMeta(path string) (savedMeta, error) {
	var m savedMeta
	f, err := os.Open(path)
	if err != nil {
		return m, err
	}
	defer f.Close()
	line, err := bufio.NewReader(io.LimitReader(f, maxMetaLine)).ReadBytes('\n')
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return m, err
	}
	if m.At.IsZero() {
		return m, errors.New("not a saved response")
	}
	return m, nil
}

func readSaved(path string) (*runner.Result, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxSavedFile))
	if err != nil {
		return nil, err
	}
	first, rest, _ := bytes.Cut(b, []byte("\n"))
	var m savedMeta
	var d savedData
	if err := errors.Join(json.Unmarshal(first, &m), json.Unmarshal(rest, &d)); err != nil {
		return nil, err
	}
	return m.result(d), nil
}

// moveSavedDir follows a rename. Whatever is at the destination belonged to another item.
func moveSavedDir(from, to string) error {
	a, errA := os.Stat(from)
	if b, errB := os.Stat(to); errB == nil && !(errA == nil && os.SameFile(a, b)) {
		if err := os.RemoveAll(to); err != nil {
			return err
		}
	}
	if errA != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return err
	}
	return os.Rename(from, to)
}
