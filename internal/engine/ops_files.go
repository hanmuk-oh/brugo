package engine

// Collection files: reading, writing and moving requests and folders.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

type filesMsg = map[string]any

func init() {
	register("open", filesOpen)
	register("readItem", filesReadItem)
	register("writeItem", filesWriteItem)
	register("readFolder", filesReadFolder)
	register("writeFolder", filesWriteFolder)
	register("readCollection", filesReadCollection)
	register("writeCollection", filesWriteCollection)
	register("newRequest", filesNewRequest)
	register("newFolder", filesNewFolder)
	register("newCollection", filesNewCollection)
	register("rename", filesRename)
	register("delete", filesDelete)
	register("clone", filesClone)
	register("move", filesMove)
	register("saveExample", filesSaveExample)
}

func (s *Session) filesRoot() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Root == "" {
		return "", errors.New("no collection open")
	}
	return s.Root, nil
}

func filesOpen(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Root, Env string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	if _, err := os.Stat(m.Root); err != nil || m.Root == "" {
		return nil, fmt.Errorf("collection not found: %s", m.Root)
	}
	root, err := filepath.Abs(m.Root)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.Root, s.Runtime = root, map[string]any{}
	s.mu.Unlock()
	return nil, envSelect(s, m.Env)
}

// ---- paths and files ----

func filesFormat(root string) format.Format {
	if _, err := os.Stat(filepath.Join(root, "opencollection.yml")); err == nil {
		return format.YML
	}
	return format.BRU
}

func filesExt(f format.Format) string        { return "." + string(f) }
func filesFolderFile(f format.Format) string { return "folder." + string(f) }

var (
	filesBadChars = regexp.MustCompile(`[\\/:*?"<>|\x00-\x1f]`)
	filesSpaces   = regexp.MustCompile(`\s+`)
	filesReserved = regexp.MustCompile(`^(folder|collection|opencollection)\.`)
)

func filesSafeName(name string) string {
	name = filesSpaces.ReplaceAllString(filesBadChars.ReplaceAllString(strings.TrimSpace(name), "-"), " ")
	if r := []rune(name); len(r) > 120 {
		name = string(r[:120])
	}
	if name == "" {
		return "untitled"
	}
	return name
}

func filesWithin(root, p string) bool {
	return p == root || strings.HasPrefix(p, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator))
}

// filesIn resolves a path of the collection, refusing one that leaves it.
func filesIn(root, rel string) (string, error) {
	p := filepath.FromSlash(rel)
	if !filepath.IsAbs(p) {
		p = filepath.Join(root, p)
	}
	p = filepath.Clean(p)
	if !filesWithin(root, p) {
		return "", fmt.Errorf("path escapes collection: %s", rel)
	}
	return p, nil
}

func filesRel(root, abs string) string {
	r, err := filepath.Rel(root, abs)
	if err != nil || r == "." {
		return ""
	}
	return filepath.ToSlash(r)
}

// On Windows a virus scanner or indexer can hold a just-written file for a moment.
func filesRetry(fn func() error) error {
	for i := 0; ; i++ {
		err := fn()
		var no syscall.Errno
		busy := errors.Is(err, fs.ErrPermission) || (errors.As(err, &no) && (no == 32 || no == 33))
		if err == nil || i >= 10 || !busy {
			return err
		}
		time.Sleep(time.Duration(30*(i+1)) * time.Millisecond)
	}
}

func filesReplace(from, to string) error {
	return filesRetry(func() error { return os.Rename(from, to) })
}

// filesWrite replaces a file in one step, keeping the permissions it had.
func filesWrite(path string, data []byte) error {
	mode := fs.FileMode(0o644)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already after a successful rename
	_, err = tmp.Write(data)
	tmp.Chmod(mode) // best effort: not every file system has permissions
	if e := tmp.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return filesReplace(tmp.Name(), path)
}

func filesExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

func filesUnique(dir, base, ext string) string {
	p := filepath.Join(dir, base+ext)
	// folder.yml and the like are settings, not requests.
	for i := 2; filesExists(p) || filesReserved.MatchString(filepath.Base(p)); i++ {
		p = filepath.Join(dir, fmt.Sprintf("%s %d%s", base, i, ext))
	}
	return p
}

// ---- items as the UI sees them ----

// filesJSONKeys are the request keys the model has fields for; others live in Extra.
var filesJSONKeys = []string{"url", "method", "headers", "params", "auth", "body", "script", "vars", "assertions", "tests", "docs"}

// filesItemJSON is the item with what the model keeps aside (WebSocket, gRPC) put back.
func filesItemJSON(it *model.Item) (map[string]any, error) {
	b, err := json.Marshal(it)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := filesDecode(b, &out); err != nil {
		return nil, err
	}
	if req, ok := out["request"].(map[string]any); ok {
		for k, v := range it.Request.Extra {
			req[k] = v
		}
	}
	return out, nil
}

// filesItem reads an item as the UI sends it.
func filesItem(raw json.RawMessage) (*model.Item, error) {
	var it model.Item
	if err := json.Unmarshal(raw, &it); err != nil {
		return nil, err
	}
	var aside struct{ Request map[string]json.RawMessage }
	if err := json.Unmarshal(raw, &aside); err != nil {
		return nil, err
	}
	extra := map[string]json.RawMessage{}
	for k, v := range aside.Request {
		if !slices.Contains(filesJSONKeys, k) {
			extra[k] = v
		}
	}
	// A body holding messages goes whole, as the model has no place for them.
	var body map[string]json.RawMessage
	if json.Unmarshal(aside.Request["body"], &body) == nil && (body["ws"] != nil || body["grpc"] != nil) {
		extra["body"] = aside.Request["body"]
	}
	if len(extra) > 0 {
		it.Request.Extra = extra
	}
	return &it, nil
}

func filesDecode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(v); err != nil && err != io.EOF {
		return err
	}
	return nil
}

func filesLoadItem(path string, f format.Format) (*model.Item, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return format.ParseRequest(b, f)
}

func filesSaveItem(path string, it *model.Item, f format.Format) error {
	b, err := format.StringifyRequest(it, f)
	if err != nil {
		return err
	}
	return filesWrite(path, b)
}

func filesTemplateFolder(f format.Format) []byte {
	if f == format.YML {
		return []byte("info:\n  name: x\n  type: folder\n")
	}
	return []byte("meta {\n  name: x\n}\n")
}

// filesLoadFolder reads a folder's settings; one without a file gets its own name.
func filesLoadFolder(dir string, f format.Format) (*model.Root, error) {
	b, err := os.ReadFile(filepath.Join(dir, filesFolderFile(f)))
	missing := errors.Is(err, fs.ErrNotExist)
	if missing {
		b = filesTemplateFolder(f)
	} else if err != nil {
		return nil, err
	}
	r, err := format.ParseFolder(b, f)
	if err != nil {
		return nil, err
	}
	if missing {
		r.Meta.Name = filepath.Base(dir)
	}
	return r, nil
}

func filesSaveFolder(dir string, r *model.Root, f format.Format) error {
	b, err := format.StringifyFolder(r, f)
	if err != nil {
		return err
	}
	return filesWrite(filepath.Join(dir, filesFolderFile(f)), b)
}

// filesTarget is the open collection and the path a command names in it.
func filesTarget(s *Session, c *Call, key string) (root, abs string, f format.Format, err error) {
	var m filesMsg
	if err = c.Bind(&m); err != nil {
		return
	}
	if root, err = s.filesRoot(); err != nil {
		return
	}
	rel, _ := m[key].(string)
	abs, err = filesIn(root, rel)
	f = filesFormat(root)
	return
}

func filesReadItem(s *Session, c *Call) (map[string]any, error) {
	_, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	it, err := filesLoadItem(abs, f)
	if err != nil {
		return nil, err
	}
	out, err := filesItemJSON(it)
	if err != nil {
		return nil, err
	}
	return map[string]any{"item": out}, nil
}

func filesWriteItem(s *Session, c *Call) (map[string]any, error) {
	_, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	var m struct{ Item json.RawMessage }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	it, err := filesItem(m.Item)
	if err != nil {
		return nil, err
	}
	return nil, filesSaveItem(abs, it, f)
}

func filesReadFolder(s *Session, c *Call) (map[string]any, error) {
	_, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	r, err := filesLoadFolder(abs, f)
	if err != nil {
		return nil, err
	}
	return map[string]any{"folder": r}, nil
}

func filesWriteFolder(s *Session, c *Call) (map[string]any, error) {
	_, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	var m struct{ Folder *model.Root }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	if m.Folder == nil {
		return nil, errors.New("no folder settings given")
	}
	return nil, filesSaveFolder(abs, m.Folder, f)
}

// ---- the collection ----

// filesLoadCollection reads the collection's settings and configuration. root is nil for a
// .bru collection without collection.bru.
func filesLoadCollection(dir string) (config map[string]any, root *model.Root, err error) {
	f := filesFormat(dir)
	if f == format.YML {
		b, err := os.ReadFile(filepath.Join(dir, "opencollection.yml"))
		if err != nil {
			return nil, nil, err
		}
		return format.ParseCollection(b, f)
	}
	b, err := os.ReadFile(filepath.Join(dir, "collection.bru"))
	if err == nil {
		if _, root, err = format.ParseCollection(b, f); err != nil {
			return nil, nil, err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	b, err = os.ReadFile(filepath.Join(dir, "bruno.json"))
	if err != nil {
		return nil, nil, err
	}
	err = filesDecode(b, &config)
	return config, root, err
}

func filesReadCollection(s *Session, _ *Call) (map[string]any, error) {
	dir, err := s.filesRoot()
	if err != nil {
		return nil, err
	}
	config, root, err := filesLoadCollection(dir)
	if err != nil {
		return nil, err
	}
	var r any = map[string]any{}
	if root != nil {
		r = root
	}
	return map[string]any{"root": r, "config": config}, nil
}

func filesWriteCollection(s *Session, c *Call) (map[string]any, error) {
	dir, err := s.filesRoot()
	if err != nil {
		return nil, err
	}
	var m struct{ Root, Config json.RawMessage }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	var root model.Root
	var config map[string]any
	if len(m.Root) > 0 {
		if err := json.Unmarshal(m.Root, &root); err != nil {
			return nil, err
		}
	}
	if err := json.Unmarshal(m.Config, &config); err != nil {
		return nil, err
	}
	if config == nil {
		return nil, errors.New("no collection configuration given")
	}
	f := filesFormat(dir)
	text, err := format.StringifyCollection(config, &root, f)
	if err != nil {
		return nil, err
	}
	if f == format.YML {
		file := filepath.Join(dir, "opencollection.yml")
		old, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		out, err := filesPatchCollection(old, text)
		if err != nil {
			return nil, err
		}
		return nil, filesWrite(file, out)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, m.Config, "", "  "); err != nil {
		return nil, err
	}
	pretty.WriteByte('\n')
	if err := filesWrite(filepath.Join(dir, "collection.bru"), text); err != nil {
		return nil, err
	}
	return nil, filesWrite(filepath.Join(dir, "bruno.json"), pretty.Bytes())
}

// ---- order ----

func filesSeqOf(path string, dir bool, f format.Format) int {
	if dir {
		b, err := os.ReadFile(filepath.Join(path, filesFolderFile(f)))
		if err != nil {
			return 0
		}
		if r, err := format.ParseFolder(b, f); err == nil {
			return r.Meta.Seq
		}
		return 0
	}
	if it, err := filesLoadItem(path, f); err == nil {
		return it.Seq
	}
	return 0
}

func filesIsRequest(name string, f format.Format) bool {
	return strings.HasSuffix(name, filesExt(f)) && !filesReserved.MatchString(name)
}

func filesNextSeq(dir string, f format.Format) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	top := 0
	for _, e := range entries {
		if e.IsDir() || filesIsRequest(e.Name(), f) {
			top = max(top, filesSeqOf(filepath.Join(dir, e.Name()), e.IsDir(), f))
		}
	}
	return top + 1, nil
}

type filesEntry struct {
	path, name string
	dir        bool
	seq        int
}

// filesSiblings lists the requests and folders of dir in the order Bruno shows them.
func filesSiblings(root, dir string, f format.Format) ([]filesEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []filesEntry
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() {
			if strings.HasPrefix(n, ".") || n == "node_modules" || (dir == root && (n == "environments" || n == "mocks")) {
				continue
			}
		} else if !filesIsRequest(n, f) {
			continue
		}
		p := filepath.Join(dir, n)
		seq := filesSeqOf(p, e.IsDir(), f)
		if seq <= 0 {
			seq = math.MaxInt
		}
		out = append(out, filesEntry{p, strings.ToLower(n), e.IsDir(), seq})
	}
	slices.SortStableFunc(out, func(a, b filesEntry) int {
		switch {
		case a.dir != b.dir:
			if a.dir {
				return -1
			}
			return 1
		case a.seq != b.seq:
			if a.seq < b.seq {
				return -1
			}
			return 1
		}
		return strings.Compare(a.name, b.name)
	})
	return out, nil
}

func filesSetSeq(path string, dir bool, seq int, f format.Format) error {
	if dir {
		r, err := filesLoadFolder(path, f)
		if err != nil {
			return err
		}
		r.Meta.Seq = seq
		return filesSaveFolder(path, r, f)
	}
	it, err := filesLoadItem(path, f)
	if err != nil {
		return err
	}
	if it.Seq == seq {
		return nil
	}
	it.Seq = seq
	return filesSaveItem(path, it, f)
}

// ---- making, renaming, removing ----

// filesNewSettings are the settings of a request just made.
func filesNewSettings(s *Session) map[string]any {
	return map[string]any{"encodeUrl": true, "timeout": "inherit", "followRedirects": !prefsGet(s).NoFollow, "maxRedirects": 5}
}

func filesNewRequest(s *Session, c *Call) (map[string]any, error) {
	root, dir, f, err := filesTarget(s, c, "dir")
	if err != nil {
		return nil, err
	}
	var m struct {
		Name, Method, Type string
		TypeChosen         bool
	}
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	var presets struct{ RequestType, RequestURL string }
	if config, _, err := filesLoadCollection(root); err == nil {
		if p, ok := config["presets"].(map[string]any); ok {
			presets.RequestType, _ = p["requestType"].(string)
			presets.RequestURL, _ = p["requestUrl"].(string)
		}
	}
	// The collection's preset type applies unless one was picked in the dialog.
	if !m.TypeChosen && (presets.RequestType == "http" || presets.RequestType == "graphql") {
		if preset := presets.RequestType + "-request"; preset != m.Type {
			m.Type, m.Method = preset, "GET"
			if preset == "graphql-request" {
				m.Method = "POST"
			}
		}
	}
	if !m.TypeChosen && (presets.RequestType == "grpc" || presets.RequestType == "ws") {
		m.Type = presets.RequestType + "-request"
	}
	if m.Type == "ws-request" || m.Type == "grpc-request" {
		it := &model.Item{Type: m.Type, Name: strings.TrimSpace(m.Name), Tags: []string{}, Settings: map[string]any{},
			Request: model.Request{URL: presets.RequestURL, Headers: []model.KV{}, Auth: model.Auth{Mode: "inherit"}}}
		if it.Name == "" {
			it.Name = "New Request"
		}
		if m.Type == "ws-request" {
			it.Settings = map[string]any{"timeout": 0, "keepAliveInterval": 0}
			it.Request.Body = model.Body{Mode: "ws", WS: []map[string]any{{"name": "message 1", "type": "json", "content": "{}", "selected": true}}}
		} else {
			it.Request.Body = model.Body{Mode: "grpc", GRPC: []map[string]any{{"name": "message 1", "content": "{}"}}}
		}
		if it.Seq, err = filesNextSeq(dir, f); err != nil {
			return nil, err
		}
		file := filesUnique(dir, filesSafeName(it.Name), filesExt(f))
		if err := filesSaveItem(file, it, f); err != nil {
			return nil, err
		}
		return map[string]any{"path": filesRel(root, file)}, nil
	}
	method := strings.ToUpper(m.Method)
	if method == "" {
		method = "GET"
	}
	if strings.IndexFunc(method, func(r rune) bool { return (r < 'A' || r > 'Z') && r != '-' }) >= 0 {
		return nil, fmt.Errorf("not a method: %s", method)
	}
	var template string
	if f == format.YML {
		template = "info:\n  name: x\n  type: http\n  seq: 1\n\nhttp:\n  method: " + method + "\n  url: \"\"\n"
	} else {
		template = "meta {\n  name: x\n  type: http\n  seq: 1\n}\n\n" + strings.ToLower(method) + " {\n  url: \n  body: none\n  auth: inherit\n}\n"
	}
	it, err := format.ParseRequest([]byte(template), f)
	if err != nil {
		return nil, err
	}
	it.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		it.Name = "New Request"
	}
	if presets.RequestURL != "" {
		it.Request.URL = presets.RequestURL
	}
	if m.Type == "graphql-request" {
		it.Type = m.Type
		it.Request.Body.Mode = "graphql"
		it.Request.Body.GraphQL = &model.GraphQL{}
	}
	if it.Seq, err = filesNextSeq(dir, f); err != nil {
		return nil, err
	}
	it.Settings = filesNewSettings(s)
	file := filesUnique(dir, filesSafeName(it.Name), filesExt(f))
	if err := filesSaveItem(file, it, f); err != nil {
		return nil, err
	}
	return map[string]any{"path": filesRel(root, file)}, nil
}

func filesNewFolder(s *Session, c *Call) (map[string]any, error) {
	root, dir, f, err := filesTarget(s, c, "dir")
	if err != nil {
		return nil, err
	}
	var m struct{ Name string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	r, err := format.ParseFolder(filesTemplateFolder(f), f)
	if err != nil {
		return nil, err
	}
	r.Meta.Name = strings.TrimSpace(m.Name)
	if m.Name == "" {
		r.Meta.Name = "New Folder"
	}
	if r.Meta.Seq, err = filesNextSeq(dir, f); err != nil {
		return nil, err
	}
	made := filesUnique(dir, filesSafeName(m.Name), "")
	if err := os.Mkdir(made, 0o755); err != nil {
		return nil, err
	}
	if err := filesSaveFolder(made, r, f); err != nil {
		return nil, err
	}
	return map[string]any{"path": filesRel(root, made)}, nil
}

func filesNewCollection(_ *Session, c *Call) (map[string]any, error) {
	var m struct{ Parent, Name string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return nil, errors.New("name is empty")
	}
	parent, err := filepath.Abs(m.Parent)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(parent); err != nil {
		return nil, fmt.Errorf("folder not found: %s", parent)
	}
	config, root, err := format.ParseCollection([]byte("opencollection: 1.0.0\n\ninfo:\n  name: x\n"), format.YML)
	if err != nil {
		return nil, err
	}
	if config == nil {
		config = map[string]any{}
	}
	if root == nil {
		root = &model.Root{}
	}
	config["opencollection"], config["name"], config["type"] = "1.0.0", name, "collection"
	config["ignore"] = []any{"node_modules", ".git"}
	text, err := format.StringifyCollection(config, root, format.YML)
	if err != nil {
		return nil, err
	}
	dir := filesUnique(parent, filesSafeName(name), "")
	if err := os.MkdirAll(filepath.Join(dir, "environments"), 0o755); err != nil {
		return nil, err
	}
	if err := filesWrite(filepath.Join(dir, "opencollection.yml"), text); err != nil {
		return nil, err
	}
	return map[string]any{"root": dir}, nil
}

func filesRename(s *Session, c *Call) (map[string]any, error) {
	root, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	var m struct{ Name string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return nil, errors.New("name is empty")
	}
	if abs == root {
		return nil, errors.New("cannot rename the collection root here")
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	ext := ""
	if st.IsDir() {
		r, err := filesLoadFolder(abs, f)
		if err != nil {
			return nil, err
		}
		r.Meta.Name = name
		if err := filesSaveFolder(abs, r, f); err != nil {
			return nil, err
		}
	} else {
		ext = filesExt(f)
		it, err := filesLoadItem(abs, f)
		if err != nil {
			return nil, err
		}
		it.Name = name
		if err := filesSaveItem(abs, it, f); err != nil {
			return nil, err
		}
	}
	dest := abs
	if filepath.Base(abs) != filesSafeName(name)+ext {
		dest = filesUnique(filepath.Dir(abs), filesSafeName(name), ext)
		if err := filesReplace(abs, dest); err != nil {
			return nil, err
		}
	}
	return map[string]any{"path": filesRel(root, dest)}, nil
}

func filesDelete(s *Session, c *Call) (map[string]any, error) {
	root, abs, _, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	if abs == root {
		return nil, errors.New("refusing to delete the collection root")
	}
	return nil, filesRetry(func() error { return os.RemoveAll(abs) })
}

func filesCopyTree(from, to string) error {
	return filepath.WalkDir(from, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, p)
		if err != nil {
			return err
		}
		dest := filepath.Join(to, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(dest, info.Mode().Perm()|0o700)
		case d.Type()&fs.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, dest)
		case !d.Type().IsRegular():
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if err != nil {
			return err
		}
		_, err = io.Copy(out, in)
		if e := out.Close(); err == nil {
			err = e
		}
		return err
	})
}

func filesClone(s *Session, c *Call) (map[string]any, error) {
	root, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	if abs == root {
		return nil, errors.New("cannot clone the collection root")
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(abs)
	var dest string
	if st.IsDir() {
		r, err := filesLoadFolder(abs, f)
		if err != nil {
			return nil, err
		}
		if r.Meta.Name == "" {
			r.Meta.Name = filepath.Base(abs)
		}
		r.Meta.Name += " copy"
		dest = filesUnique(dir, filesSafeName(r.Meta.Name), "")
		if err := filesCopyTree(abs, dest); err != nil {
			return nil, err
		}
		if r.Meta.Seq, err = filesNextSeq(dir, f); err != nil {
			return nil, err
		}
		if err := filesSaveFolder(dest, r, f); err != nil {
			return nil, err
		}
	} else {
		it, err := filesLoadItem(abs, f)
		if err != nil {
			return nil, err
		}
		it.Name += " copy"
		if it.Seq, err = filesNextSeq(dir, f); err != nil {
			return nil, err
		}
		dest = filesUnique(dir, filesSafeName(it.Name), filesExt(f))
		if err := filesSaveItem(dest, it, f); err != nil {
			return nil, err
		}
	}
	return map[string]any{"path": filesRel(root, dest)}, nil
}

// filesMove puts path into dir before `before` ("" = at the end) and renumbers that folder.
func filesMove(s *Session, c *Call) (map[string]any, error) {
	root, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	var m struct{ Dir, Before string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	target, err := filesIn(root, m.Dir)
	if err != nil {
		return nil, err
	}
	if abs == root {
		return nil, errors.New("cannot move the collection root")
	}
	if filesWithin(abs, target) {
		return nil, errors.New("cannot move a folder into itself")
	}
	before := ""
	if m.Before != "" {
		if before, err = filesIn(root, m.Before); err != nil {
			return nil, err
		}
	}
	st, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	dest := abs
	if filepath.Dir(abs) != target {
		ext := ""
		if !st.IsDir() {
			ext = filesExt(f)
		}
		dest = filesUnique(target, strings.TrimSuffix(filepath.Base(abs), ext), ext)
		if err := filesReplace(abs, dest); err != nil {
			return nil, err
		}
	}
	// Like Bruno, folders and requests are numbered separately.
	all, err := filesSiblings(root, target, f)
	if err != nil {
		return nil, err
	}
	var order []string
	for _, e := range all {
		if e.path != dest && e.dir == st.IsDir() {
			order = append(order, e.path)
		}
	}
	at := slices.Index(order, before)
	if at < 0 {
		at = len(order)
	}
	order = slices.Insert(order, at, dest)
	for i, p := range order {
		if err := filesSetSeq(p, st.IsDir(), i+1, f); err != nil {
			return nil, err
		}
	}
	return map[string]any{"path": filesRel(root, dest)}, nil
}

// ---- saved examples ----

var filesBlankLine = regexp.MustCompile(`(?m)^[ \t]+$`)

// filesExampleSummary is what of the examples must come back unchanged after writing.
func filesExampleSummary(list []json.RawMessage) string {
	var out []any
	for _, raw := range list {
		var e struct {
			Name     any
			Response struct {
				Status any
				Body   struct{ Content any }
			}
		}
		json.Unmarshal(raw, &e) // a field of another shape stays empty on both sides
		content := e.Response.Body.Content
		if content == nil {
			content = ""
		}
		text, ok := content.(string)
		if !ok {
			b, _ := json.Marshal(content)
			text = string(b)
		}
		text = filesBlankLine.ReplaceAllString(strings.ReplaceAll(text, "\r\n", "\n"), "")
		out = append(out, []any{e.Name, fmt.Sprint(e.Response.Status), text})
	}
	b, _ := json.Marshal(out)
	return string(b)
}

// filesSaveExample appends a response to the request file. request is the unsaved editor state,
// if any; only its shape goes into the example, the file's request is left alone.
func filesSaveExample(s *Session, c *Call) (map[string]any, error) {
	_, abs, f, err := filesTarget(s, c, "path")
	if err != nil {
		return nil, err
	}
	var m struct {
		Name     any
		Request  map[string]json.RawMessage
		Response json.RawMessage
	}
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	it, err := filesLoadItem(abs, f)
	if err != nil {
		return nil, err
	}
	if f == format.YML && it.Type == "graphql-request" {
		return nil, errors.New("this request type cannot store examples")
	}
	if m.Request == nil {
		b, err := json.Marshal(it.Request)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &m.Request); err != nil {
			return nil, err
		}
	}
	shape := map[string]json.RawMessage{}
	for _, k := range []string{"url", "method", "headers", "params", "body"} {
		if v, ok := m.Request[k]; ok {
			shape[k] = v
		}
	}
	example, err := json.Marshal(map[string]any{"name": m.Name, "type": it.Type, "request": shape, "response": m.Response})
	if err != nil {
		return nil, err
	}
	it.Examples = append(it.Examples, example)
	text, err := format.StringifyRequest(it, f)
	if err != nil {
		return nil, err
	}
	// Check what would be read back: GraphQL in .yml drops examples silently, and .bru can't
	// hold a body containing ''' (it would garble it).
	back, err := format.ParseRequest(text, f)
	if err != nil || len(back.Examples) != len(it.Examples) {
		if err == nil && len(back.Examples) < len(it.Examples) {
			return nil, errors.New("this request type cannot store examples")
		}
		return nil, fmt.Errorf("the .%s format cannot store this response body unchanged", f)
	}
	if filesExampleSummary(back.Examples) != filesExampleSummary(it.Examples) {
		return nil, fmt.Errorf("the .%s format cannot store this response body unchanged", f)
	}
	if err := filesWrite(abs, text); err != nil {
		return nil, err
	}
	return map[string]any{"examples": back.Examples}, nil
}
