// Package convert imports and exports collections with Bruno's own converters, run in the
// same JavaScript engine that runs request scripts, so neither Node nor bru is needed.
//
// js/ is the source of bundle.js.gz. The script does the conversions; the files are read and
// written here. LICENSES-bundled.txt lists what the bundle is made of.
package convert

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/dop251/goja"

	"github.com/hanmuk-oh/brugo/internal/engine"
	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

//go:embed bundle.js.gz
var bundle []byte

// Result is what a conversion reports back.
type Result struct {
	Root   string   // import: the new collection's folder
	Kind   string   // import: the source format
	File   string   // export: the written file
	Issues []string // things that were left out
}

const (
	maxSchemaSize = 10 << 20
	timeLimit     = 2 * time.Minute
)

// Run does one operation and blocks until it is over:
//
//	import  source, parent, name (optional)
//	export  root, format (bruno or postman), file, overwrite
//	rename  root, name
func Run(op string, args map[string]any) (Result, error) {
	str := func(key string) string { s, _ := args[key].(string); return s }
	switch op {
	case "import":
		return importCollection(str("source"), str("parent"), str("name"))
	case "export":
		overwrite, _ := args["overwrite"].(bool)
		return exportCollection(str("root"), str("format"), str("file"), overwrite)
	case "rename":
		return Result{}, engine.RenameCollection(str("root"), str("name"))
	}
	return Result{}, fmt.Errorf("unknown operation %q", op)
}

// call runs one of the script's operations. The script's memory is given back afterwards.
func call(op string, message, reply any, host map[string]any) error {
	defer debug.FreeOSMemory()
	z, err := gzip.NewReader(bytes.NewReader(bundle))
	if err != nil {
		return err
	}
	src, err := io.ReadAll(z)
	if err != nil {
		return err
	}
	in, err := json.Marshal(message)
	if err != nil {
		return err
	}

	vm := goja.New()
	timer := time.AfterFunc(timeLimit, func() { vm.Interrupt(op + " timed out") })
	defer timer.Stop()
	// The converters report what they skip on the console; what matters comes back as issues.
	quiet := func(goja.FunctionCall) goja.Value { return goja.Undefined() }
	console := map[string]any{}
	for _, k := range []string{"log", "info", "warn", "error", "debug", "trace"} {
		console[k] = quiet
	}
	vm.Set("console", console)
	if _, err := vm.RunScript("bundle.js", string(src)); err != nil {
		return fmt.Errorf("loading the converters: %w", err)
	}
	run, ok := goja.AssertFunction(vm.Get("brugoConvert"))
	if !ok {
		return errors.New("loading the converters: no entry point")
	}
	v, err := run(goja.Undefined(), vm.ToValue(op), vm.ToValue(string(in)), vm.ToValue(host))
	if err != nil {
		return err
	}
	p, ok := v.Export().(*goja.Promise)
	if !ok {
		return errors.New("the converter returned nothing")
	}
	switch p.State() {
	case goja.PromiseStateRejected:
		return errors.New(jsMessage(p.Result()))
	case goja.PromiseStatePending:
		return fmt.Errorf("%s did not finish", op)
	}
	return json.Unmarshal([]byte(p.Result().String()), reply)
}

func jsMessage(v goja.Value) string {
	if o, ok := v.(*goja.Object); ok {
		if m := o.Get("message"); m != nil {
			return m.String()
		}
	}
	return v.String()
}

// The script's paths are POSIX ones, so a Windows path gets a leading slash: /C:/x.
func jsPath(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func osPath(p string) string {
	if len(p) > 2 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func realPath(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// readRef reads a file an OpenAPI spec refers to, which has to be in the spec's folder.
func readRef(specDir string) func(string) map[string]any {
	return func(file string) map[string]any {
		p := osPath(file)
		if _, err := os.Stat(p); err != nil {
			return map[string]any{}
		}
		rel, err := filepath.Rel(realPath(specDir), realPath(p))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return map[string]any{"outside": true}
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return map[string]any{}
		}
		return map[string]any{"text": string(b)}
	}
}

// resolveSchema reads a schema a WSDL imports: a local .xsd or .wsdl file.
func resolveSchema(base, ref string) (map[string]any, error) {
	from, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	if from.Scheme == "" {
		from = &url.URL{Scheme: "file", Path: base}
	}
	to, err := url.Parse(ref)
	if err != nil {
		return nil, fmt.Errorf("invalid schema reference (%s)", ref)
	}
	target := from.ResolveReference(to)
	if target.Scheme != "file" || target.Host != from.Host {
		return nil, fmt.Errorf("remote schema references are not supported (%s)", ref)
	}
	p := osPath(target.Path)
	if ext := strings.ToLower(filepath.Ext(p)); ext != ".xsd" && ext != ".wsdl" {
		return nil, fmt.Errorf("schema references must point at a .xsd or .wsdl file (%s)", ref)
	}
	st, err := os.Stat(p)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxSchemaSize {
		return nil, fmt.Errorf("schema is not a file of at most %d MB: %s", maxSchemaSize>>20, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	key := url.URL{Scheme: "file", Path: jsPath(realPath(p))}
	return map[string]any{"text": string(b), "uri": target.String(), "key": key.String()}, nil
}

// ---- import ----

type item struct {
	Type     string            `json:"type"`
	Filename string            `json:"filename"`
	Name     string            `json:"name"`
	Root     *model.Root       `json:"root"`
	Items    []json.RawMessage `json:"items"`
}

type imported struct {
	Kind       string
	Folder     string
	Issues     []string
	Collection struct {
		Name         string
		Root         *model.Root
		Items        []json.RawMessage
		Environments []struct {
			model.Environment
			Filename string `json:"filename"`
		}
	}
}

func importCollection(source, parent, name string) (Result, error) {
	var none Result
	file, err := filepath.Abs(source)
	if err != nil {
		return none, err
	}
	if st, err := os.Stat(file); err != nil || !st.Mode().IsRegular() {
		return none, fmt.Errorf("not a file: %s", file)
	}
	parent, err = filepath.Abs(parent)
	if err != nil {
		return none, err
	}
	if st, err := os.Stat(parent); err != nil || !st.IsDir() {
		return none, fmt.Errorf("folder not found: %s", parent)
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return none, err
	}
	var in imported
	err = call("import", map[string]any{
		"text": string(text), "file": jsPath(file), "name": name,
		"fallbackName": strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)),
	}, &in, map[string]any{"readRef": readRef(filepath.Dir(file)), "resolveSchema": resolveSchema})
	if err != nil {
		return none, err
	}

	if err := plainName(in.Folder); err != nil {
		return none, err
	}
	dir := filepath.Join(parent, in.Folder)
	for i := 2; ; i++ {
		err := os.Mkdir(dir, 0o755)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrExist) {
			return none, err
		}
		dir = filepath.Join(parent, fmt.Sprintf("%s %d", in.Folder, i))
	}
	if err := writeCollection(dir, &in); err != nil {
		os.RemoveAll(dir) // ours: it did not exist
		return none, err
	}
	return Result{Root: dir, Kind: in.Kind, Issues: in.Issues}, nil
}

// plainName refuses a file name that would leave its folder.
func plainName(name string) error {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("unusable file name %q", name)
	}
	return nil
}

func writeFile(dir, name string, data []byte, err error) error {
	if err != nil {
		return err
	}
	if err := plainName(name); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), data, 0o644)
}

func writeCollection(dir string, in *imported) error {
	c := &in.Collection
	root := c.Root
	if root == nil {
		root = &model.Root{}
	}
	config := map[string]any{
		"version": "1", "name": c.Name, "type": "collection",
		"ignore": []string{"node_modules", ".git"}, "opencollection": "1.0.0",
	}
	data, err := format.StringifyCollection(config, root, format.YML)
	if err := writeFile(dir, "opencollection.yml", data, err); err != nil {
		return err
	}
	if len(c.Environments) > 0 {
		envs := filepath.Join(dir, "environments")
		if err := os.Mkdir(envs, 0o755); err != nil {
			return err
		}
		for _, e := range c.Environments {
			data, err := format.StringifyEnvironment(&e.Environment, format.YML)
			if err := writeFile(envs, e.Filename, data, err); err != nil {
				return err
			}
		}
	}
	return writeItems(dir, c.Items)
}

func writeItems(dir string, items []json.RawMessage) error {
	for _, raw := range items {
		var it item
		if err := json.Unmarshal(raw, &it); err != nil {
			return fmt.Errorf("converted item: %w", err)
		}
		if err := plainName(it.Filename); err != nil {
			return err
		}
		if it.Type == "folder" {
			sub := filepath.Join(dir, it.Filename)
			if err := os.Mkdir(sub, 0o755); err != nil {
				return err
			}
			if it.Root != nil {
				data, err := format.StringifyFolder(it.Root, format.YML)
				if err := writeFile(sub, "folder.yml", data, err); err != nil {
					return err
				}
			}
			if err := writeItems(sub, it.Items); err != nil {
				return err
			}
			continue
		}
		request, err := engine.ItemFromJSON(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", it.Name, err)
		}
		data, err := format.StringifyRequest(request, format.YML)
		if err := writeFile(dir, it.Filename, data, err); err != nil {
			return err
		}
	}
	return nil
}

// ---- export ----

func exportCollection(root, kind, file string, overwrite bool) (Result, error) {
	var none Result
	if kind != "bruno" && kind != "postman" {
		return none, fmt.Errorf("unknown export format %q", kind)
	}
	target, err := filepath.Abs(file)
	if err != nil {
		return none, err
	}
	if _, err := os.Stat(target); err == nil && !overwrite {
		return none, fmt.Errorf("file exists: %s", target)
	}
	if root, err = filepath.Abs(root); err != nil {
		return none, err
	}
	tree, issues, err := loadTree(root)
	if err != nil {
		return none, err
	}
	var out struct {
		Text   string
		Issues []string
	}
	if err := call("export", map[string]any{"collection": tree, "format": kind}, &out, nil); err != nil {
		return none, err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_EXCL
	if overwrite {
		flags = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	}
	f, err := os.OpenFile(target, flags, 0o644)
	if err != nil {
		return none, err
	}
	_, err = f.WriteString(out.Text)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return none, err
	}
	return Result{File: target, Issues: append(issues, out.Issues...)}, nil
}

type loader struct {
	root   string
	format format.Format
	ignore []string
	issues []string
}

func (l *loader) leftOut(path string, err error) {
	rel, _ := filepath.Rel(l.root, path)
	l.issues = append(l.issues, fmt.Sprintf("%s: left out, %v", filepath.ToSlash(rel), err))
}

// loadTree is the collection as the Bruno app holds it: the tree plus environments.
func loadTree(root string) (map[string]any, []string, error) {
	config, settings, err := engine.LoadCollection(root)
	if err != nil {
		return nil, nil, err
	}
	l := &loader{root: root, format: engine.CollectionFormat(root)}
	if list, ok := config["ignore"].([]any); ok {
		for _, v := range list {
			s, _ := v.(string)
			l.ignore = append(l.ignore, s)
		}
	}
	items, err := l.items(root)
	if err != nil {
		return nil, nil, err
	}

	ext := "." + string(l.format)
	environments := []*model.Environment{}
	entries, err := os.ReadDir(filepath.Join(root, "environments"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ext {
			continue
		}
		path := filepath.Join(root, "environments", e.Name())
		b, err := os.ReadFile(path)
		var env *model.Environment
		if err == nil {
			env, err = format.ParseEnvironment(b, l.format)
		}
		if err != nil {
			l.leftOut(path, err)
			continue
		}
		env.Name = strings.TrimSuffix(e.Name(), ext)
		environments = append(environments, env)
	}

	name, _ := config["name"].(string)
	if name == "" {
		name = filepath.Base(root)
	}
	if settings != nil && reflect.DeepEqual(settings, &model.Root{}) {
		settings = nil // nothing set
	}
	return map[string]any{
		"name": name, "version": "1", "items": items, "environments": environments,
		"brunoConfig": config, "root": settings,
	}, l.issues, nil
}

// items lists a folder: its folders first, then its requests, each in their own order.
func (l *loader) items(dir string) ([]map[string]any, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ext := "." + string(l.format)
	folders, requests := []map[string]any{}, []map[string]any{}
	seqs := map[string]int{}
	for _, e := range entries {
		name, path := e.Name(), filepath.Join(dir, e.Name())
		rel, _ := filepath.Rel(l.root, path)
		if strings.HasPrefix(name, ".") || slices.Contains(l.ignore, name) || slices.Contains(l.ignore, filepath.ToSlash(rel)) {
			continue
		}
		if e.IsDir() {
			if name == "node_modules" || dir == l.root && name == "environments" {
				continue
			}
			settings, err := engine.LoadFolder(path, l.format)
			if err != nil {
				l.leftOut(path, err)
				continue
			}
			items, err := l.items(path)
			if err != nil {
				return nil, err
			}
			shown := settings.Meta.Name
			if shown == "" {
				shown = name
			}
			seqs[name] = settings.Meta.Seq
			folders = append(folders, map[string]any{
				"type": "folder", "name": shown, "filename": name, "seq": settings.Meta.Seq, "root": settings, "items": items,
			})
			continue
		}
		stem := strings.TrimSuffix(name, ext)
		if filepath.Ext(name) != ext || stem == "folder" || stem == "collection" || stem == "opencollection" || !e.Type().IsRegular() {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			l.leftOut(path, err)
			continue
		}
		it, err := format.ParseRequest(b, l.format)
		if err != nil {
			l.leftOut(path, err)
			continue
		}
		m, err := engine.ItemJSON(it)
		if err != nil {
			return nil, err
		}
		m["filename"] = name
		seqs[name] = it.Seq
		requests = append(requests, m)
	}
	bySeq := func(a, b map[string]any) int {
		x, y := a["filename"].(string), b["filename"].(string)
		if seqs[x] != seqs[y] {
			return seqs[x] - seqs[y]
		}
		return strings.Compare(x, y)
	}
	slices.SortFunc(folders, bySeq)
	slices.SortFunc(requests, bySeq)
	return append(folders, requests...), nil
}
