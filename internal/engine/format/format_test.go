package format

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"fmt"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
	"io/fs"
	"slices"
)

// parsed is a file's content as model types, with the collection's config.
type parsed struct {
	Config map[string]any `json:"config,omitempty"`
	Value  any            `json:"value"`
}

func parseKind(kind string, b []byte, f Format) (p parsed, err error) {
	switch kind {
	case "request":
		p.Value, err = ParseRequest(b, f)
	case "folder":
		p.Value, err = ParseFolder(b, f)
	case "env":
		p.Value, err = ParseEnvironment(b, f)
	case "collection":
		p.Config, p.Value, err = ParseCollection(b, f)
	}
	return
}

func stringify(p parsed, f Format) ([]byte, error) {
	switch v := p.Value.(type) {
	case *model.Item:
		return StringifyRequest(v, f)
	case *model.Environment:
		return StringifyEnvironment(v, f)
	case *model.Root:
		if p.Config != nil || v.Meta.Name == "" {
			return StringifyCollection(p.Config, v, f)
		}
		return StringifyFolder(v, f)
	}
	panic("kind")
}

// expected reads filestore's JSON into the model, dropping what the model has no field for.
func expected(t *testing.T, kind string, raw json.RawMessage) parsed {
	t.Helper()
	var p parsed
	var target any
	switch kind {
	case "request":
		target = &model.Item{}
	case "env":
		target = &model.Environment{}
	default:
		target = &model.Root{}
	}
	if kind == "collection" {
		var c struct {
			Config map[string]any
			Root   json.RawMessage
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			t.Fatal(err)
		}
		p.Config, raw = c.Config, c.Root
	}
	if kind == "env" { // filestore gives a single parent as a string, the model always a list
		var m map[string]any
		json.Unmarshal(raw, &m)
		if s, ok := m["extends"].(string); ok {
			m["extends"] = []any{s}
			raw, _ = json.Marshal(m)
		}
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatal(err)
	}
	p.Value = target
	return p
}

// clean drops uids and empty values, which filestore and the model write differently.
func clean(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, e := range x {
			if k != "uid" && k != "itemUid" {
				if c := clean(e); c != nil {
					out[k] = c
				}
			}
		}
		if len(out) > 0 {
			return out
		}
	case []any:
		out := []any{}
		for _, e := range x {
			out = append(out, clean(e))
		}
		if len(out) > 0 {
			return out
		}
	case string:
		if x != "" {
			return x
		}
	default:
		return v
	}
	return nil
}

func same(t *testing.T, what string, got, want parsed) {
	t.Helper()
	norm := func(p parsed) any {
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		json.Unmarshal(b, &v)
		return clean(v)
	}
	g, w := norm(got), norm(want)
	if !reflect.DeepEqual(g, w) {
		gj, _ := json.Marshal(g)
		wj, _ := json.Marshal(w)
		t.Errorf("%s differs\n got %s\nwant %s", what, gj, wj)
	}
}

func golden(t *testing.T) []string {
	files, _ := filepath.Glob("testdata/*_*.*")
	var out []string
	for _, f := range files {
		if ext := filepath.Ext(f); ext == ".yml" || ext == ".bru" {
			out = append(out, f)
		}
	}
	if len(out) < 40 {
		t.Fatalf("only %d golden files", len(out))
	}
	return out
}

func slurp(t *testing.T, path string) []byte {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func kindOf(path string) string {
	k, _, _ := strings.Cut(filepath.Base(path), "_")
	return k
}

func TestGolden(t *testing.T) {
	for _, file := range golden(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			kind, f := kindOf(file), Format(filepath.Ext(file)[1:])
			got, err := parseKind(kind, slurp(t, file), f)
			if err != nil {
				t.Fatal(err)
			}
			same(t, "parse", got, expected(t, kind, slurp(t, file+".json")))
			out, err := stringify(got, f)
			if err != nil {
				t.Fatal(err)
			}
			again, err := parseKind(kind, out, f)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			same(t, "round trip", again, got)
			if t.Failed() {
				t.Logf("written:\n%s", out)
			}
		})
	}
}

func TestSampleAPI(t *testing.T) {
	var want map[string]struct {
		Kind   string
		Parsed json.RawMessage
	}
	if err := json.Unmarshal(slurp(t, "testdata/sample-api.json"), &want); err != nil {
		t.Fatal(err)
	}
	for name, w := range want {
		got, err := parseKind(w.Kind, slurp(t, "../../testdata/sample-api/"+name), YML)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		same(t, name, got, expected(t, w.Kind, w.Parsed))
	}
}

// Bruno's library must read what is written here as it read the original.
func TestFilestoreReadsOurOutput(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	dir := t.TempDir()
	for _, file := range golden(t) {
		got, err := parseKind(kindOf(file), slurp(t, file), Format(filepath.Ext(file)[1:]))
		if err != nil {
			t.Fatal(err)
		}
		out, err := stringify(got, Format(filepath.Ext(file)[1:]))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(dir, filepath.Base(file)), out, 0o600)
	}
	out, err := exec.Command("node", "testdata/gen.js", "parse", dir).Output()
	if err != nil {
		t.Skipf("filestore unavailable: %v", err)
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(out, &all); err != nil {
		t.Fatal(err)
	}
	for _, file := range golden(t) {
		name, kind := filepath.Base(file), kindOf(file)
		same(t, name, expected(t, kind, all[name]), expected(t, kind, slurp(t, file+".json")))
	}
}

// Text that YAML or .bru could mistake for something else must survive.
func TestAwkwardStrings(t *testing.T) {
	values := []string{"true", "null", "1", "1.0", "0x1F", "2024-01-01", "yes", "- a", "{{x}}", "a: b # c", "@x", "'q'", `"q"`, "|", "&a",
		"é 漢", "tab\there", "a\n  b\nc", " lead\nx", "x \ny", "trail\n\n", "cr\r\nlf", "}\n{"}
	for _, v := range values {
		text := v
		it := &model.Item{Type: "http-request", Name: "n", Seq: 1, Request: model.Request{Method: "GET", URL: "u",
			Headers: []model.KV{{Name: "h", Value: v, Enabled: true}}, Body: model.Body{Mode: "text", Text: &text}}}
		out, err := StringifyRequest(it, YML)
		if err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		back, err := ParseRequest(out, YML)
		if err != nil {
			t.Fatalf("%q: %v\n%s", v, err, out)
		}
		if back.Request.Headers[0].Value != v || *back.Request.Body.Text != v {
			t.Errorf("yml %q read back as %q, %q\n%s", v, back.Request.Headers[0].Value, *back.Request.Body.Text, out)
		}
	}
}

func TestParseDotEnv(t *testing.T) {
	got := ParseDotEnv([]byte("# c\nA=1\nexport B = two words # c\nC='a#b'\nD=\"x\\ny\"\r\nE=\nF: v\nG=\"multi\nline\"\n"))
	want := map[string]string{"A": "1", "B": "two words", "C": "a#b", "D": "x\ny", "E": "", "F": "v", "G": "multi\nline"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestMalformed(t *testing.T) {
	for _, s := range []string{"meta {", "meta {\n  name", "nonsense {\n}", "[", "body:json {\n"} {
		for _, f := range []Format{YML, BRU} {
			ParseRequest([]byte(s), f) // must not panic
			ParseEnvironment([]byte(s), f)
			ParseFolder([]byte(s), f)
		}
	}
}

func FuzzParse(f *testing.F) {
	files, _ := filepath.Glob("testdata/*_*.*")
	for _, file := range files {
		if b, err := os.ReadFile(file); err == nil && filepath.Ext(file) != ".json" {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		for _, format := range []Format{YML, BRU} {
			for _, kind := range []string{"request", "folder", "env", "collection"} {
				if p, err := parseKind(kind, b, format); err == nil {
					stringify(p, format)
				}
			}
		}
	})
}

// unpadBodies splits a file into lines, emptying the blank lines inside multi-line bodies: Bruno adds to
// their padding on every save, which brugo does not copy.
func unpadBodies(s string) []string {
	lines, body := strings.Split(s, "\n"), false
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if body && t == "" {
			lines[i] = ""
		}
		if strings.HasSuffix(t, "content: '''") {
			body = true
		} else if t == "'''" {
			body = false
		}
	}
	return lines
}

// Saving a file in brugo gives byte for byte what saving it in Bruno gives, so that using both
// on one collection shows no noise in git. gen.js records what Bruno writes (.saved) where that
// differs from the file.
func TestSavesAsBrunoDoes(t *testing.T) {
	for _, file := range golden(t) {
		t.Run(filepath.Base(file), func(t *testing.T) {
			src, f := slurp(t, file), Format(filepath.Ext(file)[1:])
			want, err := os.ReadFile(file + ".saved")
			if errors.Is(err, os.ErrNotExist) {
				want = src
			} else if err != nil {
				t.Fatal(err)
			}
			got, err := parseKind(kindOf(file), src, f)
			if err != nil {
				t.Fatal(err)
			}
			out, err := stringify(got, f)
			if err != nil {
				t.Fatal(err)
			}
			a, b := unpadBodies(string(want)), unpadBodies(string(out))
			i := 0
			for i < len(a) && i < len(b) && a[i] == b[i] {
				i++
			}
			if i < len(a) || i < len(b) {
				from := max(i-3, 0)
				t.Fatalf("line %d\nBruno: %q\nbrugo: %q", i+1, a[min(from, len(a)):min(i+4, len(a))], b[min(from, len(b)):min(i+4, len(b))])
			}
		})
	}
}

// Saving a file of the sample collection, as Bruno wrote it, leaves it as it was.
func TestSampleCollectionSavesUnchanged(t *testing.T) {
	root := filepath.Join("..", "..", "..", "examples", "sample-api")
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		// the files written by hand are not in Bruno's layout; the environment is one
		rel, _ := filepath.Rel(root, file)
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if err != nil || d.IsDir() || !slices.Contains([]string{"rest", "graphql", "soap", "sse", "websocket", "kafka", "auth"}, top) ||
			filepath.Ext(file) != ".yml" || rel == filepath.Join("auth", "login.yml") {
			return err
		}
		src, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		kind := "request"
		if d.Name() == "folder.yml" {
			kind = "folder"
		}
		parsed, err := parseKind(kind, src, YML)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		out, err := stringify(parsed, YML)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		if string(out) != string(src) {
			t.Errorf("%s changes when saved:\n%s", rel, out)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
