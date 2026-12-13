package engine

// Variables: what a run can refer to, how a script's writes are merged back and saved, and the
// commands that list and delete the runtime variables.

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// Parts of Session.State this part reads and others write:
//   "jar"     *httpx.Jar
//   "prefs"   json.RawMessage
//   "secrets" envSecretStore: environment file -> the values typed for its secrets
//   "oauth"   *signin: the OAuth 2.0 tokens (tokenStore)

// rnState is what runs keep between commands. Its maps are guarded by Session.mu.
type rnState struct {
	runMu sync.Mutex // one run at a time, as with the sidecar

	cancels     map[int]func() // the run in flight, by command id
	cancelBelow int            // runs sent before this command id are cancelled

	env    rnEnv
	global rnEnv

	streams    map[string]*rnStream
	closeBelow map[string]int
}

// rnEnv is an environment as loaded, plus what scripts have set since.
type rnEnv struct {
	dir, name string
	format    format.Format
	hash      string // of the files and typed secrets it was loaded from
	vars      map[string]any
	secret    map[string]bool // names whose value must not reach the file
	inherited map[string]bool // names that come from a file this one extends
}

func rnStateOf(s *Session) *rnState {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, _ := s.State["run"].(*rnState)
	if st == nil {
		st = &rnState{cancels: map[int]func(){}, streams: map[string]*rnStream{}, closeBelow: map[string]int{}}
		s.State["run"] = st
	}
	return st
}

// rnCopy is a deep enough copy that a script changing a value in place shows as a change.
func rnCopy(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		switch v.(type) {
		case nil, string, bool, int, int64, float64:
			out[k] = v
		default:
			var c any
			b, err := json.Marshal(v)
			if err == nil && json.Unmarshal(b, &c) == nil {
				out[k] = c
			} else {
				out[k] = fmt.Sprint(v)
			}
		}
	}
	return out
}

// rnSafe is v if it can be sent as JSON, else its text.
func rnSafe(v any) any {
	if _, err := json.Marshal(v); err != nil {
		return fmt.Sprint(v)
	}
	return v
}

// rnDiff is what changed between before and after.
func rnDiff(before, after map[string]any) (set map[string]any, gone []string) {
	set = map[string]any{}
	for k, v := range after {
		old, ok := before[k]
		if !ok || !reflect.DeepEqual(old, v) {
			set[k] = rnSafe(v)
		}
	}
	for k := range before {
		if _, ok := after[k]; !ok {
			gone = append(gone, k)
		}
	}
	slices.Sort(gone)
	return
}

func rnMerge(dst, set map[string]any, gone []string) {
	maps.Copy(dst, set)
	for _, k := range gone {
		delete(dst, k)
	}
}

// ---- environment files ----

// rnEnvFiles reads an environment and those it extends, parents first.
func rnEnvFiles(dir, name string, f format.Format, seen map[string]bool) (files []string, envs []*model.Environment, raw []byte, err error) {
	file := filepath.Join(dir, name+"."+string(f))
	if seen[file] {
		return
	}
	seen[file] = true
	b, err := os.ReadFile(file)
	if err != nil {
		if os.IsNotExist(err) {
			err = fmt.Errorf("environment not found: %s", file)
		}
		return
	}
	env, err := format.ParseEnvironment([]byte(strings.ReplaceAll(string(b), "\r\n", "\n")), f)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", file, err)
	}
	for _, parent := range env.Extends {
		pf, pe, pr, err := rnEnvFiles(dir, parent, f, seen)
		if err != nil {
			return nil, nil, nil, err
		}
		files, envs, raw = append(files, pf...), append(envs, pe...), append(raw, pr...)
	}
	return append(files, file), append(envs, env), append(raw, b...), nil
}

// rnStamp reads the files of an environment and the secrets typed for them. Call with
// Session.mu held.
func rnStamp(s *Session, dir, name string, f format.Format) (envs []*model.Environment, typed map[string]string, hash string, err error) {
	files, envs, raw, err := rnEnvFiles(dir, name, f, map[string]bool{})
	if err != nil {
		return nil, nil, "", err
	}
	secrets, _ := s.State["secrets"].(envSecretStore)
	typed = map[string]string{}
	for _, file := range files {
		maps.Copy(typed, secrets[file])
	}
	t, _ := json.Marshal(typed)
	return envs, typed, fmt.Sprintf("%x", sha256.Sum256(append(raw, t...))), nil
}

// rnLoadEnv brings e up to date with the environment dir/name. What scripts set stays until the
// files or the typed secrets change. Call with Session.mu held.
func rnLoadEnv(s *Session, e *rnEnv, dir, name string, f format.Format) error {
	if name == "" {
		*e = rnEnv{vars: map[string]any{}}
		return nil
	}
	envs, typed, hash, err := rnStamp(s, dir, name, f)
	if err != nil {
		return err
	}
	if e.dir == dir && e.name == name && e.format == f && e.hash == hash {
		return nil
	}
	n := rnEnv{dir: dir, name: name, format: f, hash: hash, vars: map[string]any{}, secret: map[string]bool{}, inherited: map[string]bool{}}
	for i, env := range envs {
		for _, v := range env.Variables {
			if !v.Enabled {
				continue
			}
			value := v.Value
			if v.Secret {
				n.secret[v.Name] = true
				value = typed[v.Name]
			}
			// A plain row of a file itself wins over a secret it inherits.
			n.vars[v.Name] = value
			n.inherited[v.Name] = i < len(envs)-1
		}
	}
	*e = n
	return nil
}

// rnSaveEnv writes a script's changes into the environment file. Secrets keep their value out
// of it. only limits which names are written (nil: all of them). Call with Session.mu held.
func rnSaveEnv(s *Session, e *rnEnv, set map[string]any, gone, only []string) error {
	if e.name == "" || len(set)+len(gone) == 0 {
		return nil
	}
	f := e.format
	file := filepath.Join(e.dir, e.name+"."+string(f))
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	env, err := format.ParseEnvironment([]byte(strings.ReplaceAll(string(b), "\r\n", "\n")), f)
	if err != nil {
		return err
	}
	list, changed := rnEditVars(env.Variables, set, gone, only, e.secret)
	if !changed {
		return nil
	}
	env.Variables = list
	out, err := format.StringifyEnvironment(env, f)
	if err != nil {
		return err
	}
	if err := rnWrite(file, out, b); err != nil {
		return err
	}
	// Our own write is no reason to load it again and lose what isn't in the file.
	_, _, e.hash, err = rnStamp(s, e.dir, e.name, f)
	return err
}

// rnEditVars applies a script's changes to a list of variables, leaving disabled rows alone.
func rnEditVars(list []model.KV, set map[string]any, gone, only []string, secret map[string]bool) ([]model.KV, bool) {
	list = slices.Clone(list)
	changed := false
	wanted := func(name string) bool { return name != "" && (only == nil || slices.Contains(only, name)) }
	for _, name := range slices.Sorted(maps.Keys(set)) {
		if !wanted(name) {
			continue
		}
		at := slices.IndexFunc(list, func(v model.KV) bool { return v.Enabled && v.Name == name })
		if at < 0 {
			if slices.ContainsFunc(list, func(v model.KV) bool { return v.Name == name && v.Secret }) {
				continue
			}
			v := model.KV{Name: name, Value: set[name], Enabled: true, Secret: secret[name]}
			if v.Secret {
				v.Value = ""
			}
			list, changed = append(list, v), true
			continue
		}
		v := list[at]
		if v.Secret || secret[name] {
			v.Secret, v.Value = true, ""
		} else {
			v.Value = set[name]
		}
		if !reflect.DeepEqual(v, list[at]) {
			list[at], changed = v, true
		}
	}
	for _, name := range gone {
		if !wanted(name) {
			continue
		}
		n := len(list)
		list = slices.DeleteFunc(list, func(v model.KV) bool { return v.Enabled && v.Name == name })
		changed = changed || len(list) != n
	}
	return list, changed
}

// rnWrite replaces file, keeping the line endings it had.
func rnWrite(file string, text, old []byte) error {
	out := string(text)
	if strings.Contains(string(old), "\r\n") {
		out = strings.ReplaceAll(strings.ReplaceAll(out, "\r\n", "\n"), "\n", "\r\n")
	}
	if out == string(old) {
		return nil
	}
	tmp := fmt.Sprintf("%s.tmp-%d", file, os.Getpid())
	if err := os.WriteFile(tmp, []byte(out), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, file); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// rnProcessEnv is the process environment with the collection's .env on top.
func rnProcessEnv(root string) map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, ".env")); err == nil {
		maps.Copy(out, format.ParseDotEnv(b))
	}
	return out
}

// ---- commands ----

// Longer values are cut in a listing.
const rnMaxVarChars = 1 << 20

type rnVarEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Kind  string `json:"kind"`
	Cut   bool   `json:"cut,omitempty"`
}

// rnList lists the runtime variables. Call with Session.mu held.
func rnList(s *Session) []rnVarEntry {
	out := []rnVarEntry{}
	for _, name := range slices.Sorted(maps.Keys(s.Runtime)) {
		v := s.Runtime[name]
		e := rnVarEntry{Name: name, Kind: "object"}
		switch x := v.(type) {
		case nil:
			e.Kind = "null"
		case string:
			e.Kind, e.Value = "string", x
		case bool:
			e.Kind = "boolean"
		case int, int32, int64, float32, float64, uint, uint32, uint64, json.Number:
			e.Kind = "number"
		}
		if e.Kind != "string" {
			if b, err := json.Marshal(v); err == nil {
				e.Value = string(b)
			} else {
				e.Value = fmt.Sprint(v)
			}
		}
		if len(e.Value) > rnMaxVarChars {
			e.Value, e.Cut = strings.ToValidUTF8(e.Value[:rnMaxVarChars], ""), true
		}
		out = append(out, e)
	}
	return out
}

func init() {
	register("vars", func(s *Session, _ *Call) (map[string]any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return map[string]any{"vars": rnCopy(s.Runtime)}, nil
	})
	register("resetVars", func(s *Session, _ *Call) (map[string]any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		clear(s.Runtime)
		return nil, nil
	})
	register("varList", func(s *Session, _ *Call) (map[string]any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return map[string]any{"entries": rnList(s)}, nil
	})
	register("varDelete", func(s *Session, c *Call) (map[string]any, error) {
		var m struct{ Name string }
		if err := c.Bind(&m); err != nil {
			return nil, err
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.Runtime, m.Name)
		return map[string]any{"entries": rnList(s)}, nil
	})
	register("varClear", func(s *Session, _ *Call) (map[string]any, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		clear(s.Runtime)
		return map[string]any{"entries": rnList(s)}, nil
	})
}
