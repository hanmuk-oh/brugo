package engine

// Environments, .env and the values of secret variables.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/engine/format"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

func init() {
	register("env", envOp)
	register("globalEnv", envGlobalOp)
	// .env is read each time it is needed, so there is nothing to reload.
	register("dotenv", func(*Session, *Call) (map[string]any, error) { return nil, nil })
	register("envRead", envRead)
	register("envWrite", envWrite)
	register("envCreate", envCreate)
	register("envClone", envClone)
	register("envRename", envRename)
	register("envDelete", envDelete)
}

// ---- secrets ----

// Values typed for secret variables, per environment file. Bruno never writes them to disk, so
// they live as long as this process. They are kept in State["secrets"].
type envSecretStore map[string]map[string]string

func envSecretsOf(s *Session, file string) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, _ := s.State["secrets"].(envSecretStore)
	return maps.Clone(all[file])
}

func envSetSecrets(s *Session, file string, values map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, _ := s.State["secrets"].(envSecretStore)
	if all == nil {
		all = envSecretStore{}
		s.State["secrets"] = all
	}
	if values == nil {
		delete(all, file)
	} else {
		all[file] = values
	}
}

// ---- loading ----

func envParse(file string, f format.Format) (*model.Environment, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	return format.ParseEnvironment(bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")), f)
}

// envLoad is the variables of an environment file as a request sees them: those it inherits and
// its own, with this session's secret values. secret names those to mask. inherit follows
// "extends".
func envLoad(s *Session, file string, f format.Format, inherit bool) (vars map[string]any, secret map[string]bool, err error) {
	own, err := envParse(file, f)
	if err != nil {
		return nil, nil, err
	}
	// The files it extends, farthest first; a missing or repeated one ends the chain.
	seen := map[string]bool{file: true}
	var parents []*model.Environment
	var files []string
	var walk func(*model.Environment)
	walk = func(e *model.Environment) {
		for _, name := range e.Extends {
			p := filepath.Join(filepath.Dir(file), name+filesExt(f))
			if !inherit || seen[p] || strings.ContainsAny(name, `/\`) {
				continue
			}
			seen[p] = true
			parent, err := envParse(p, f)
			if err != nil {
				continue
			}
			walk(parent)
			parents = append(parents, parent)
			files = append(files, p)
		}
	}
	walk(own)

	var plain, hidden []model.KV // inherited, a nearer file winning
	put := func(list []model.KV, v model.KV) []model.KV {
		if i := slices.IndexFunc(list, func(o model.KV) bool { return o.Name == v.Name }); i >= 0 {
			list[i] = v
			return list
		}
		return append(list, v)
	}
	for _, p := range parents {
		for _, v := range p.Variables {
			switch {
			case !v.Enabled:
			case v.Secret:
				hidden = put(hidden, v)
			default:
				plain = put(plain, v)
			}
		}
	}
	for _, v := range own.Variables {
		if !v.Enabled {
			continue
		}
		drop := func(o model.KV) bool { return o.Name == v.Name }
		if v.Secret {
			hidden = slices.DeleteFunc(hidden, drop)
		} else {
			plain = slices.DeleteFunc(plain, drop)
		}
	}
	vars, secret = map[string]any{}, map[string]bool{}
	for _, v := range slices.Concat(plain, hidden, own.Variables) {
		if !v.Enabled || v.Name == "" {
			continue
		}
		if v.Secret {
			secret[v.Name] = true
		} else if secret[v.Name] {
			continue
		}
		vars[v.Name] = v.Value
	}
	for _, p := range append(files, file) {
		for name, value := range envSecretsOf(s, p) {
			// A plain row of the file itself wins over a secret it inherits.
			if _, ok := vars[name]; ok && !slices.ContainsFunc(own.Variables, func(v model.KV) bool {
				return v.Enabled && v.Name == name && !v.Secret
			}) {
				vars[name] = value
			}
		}
	}
	return vars, secret, nil
}

// envActive is the collection's selected environment; nothing when none is selected.
func envActive(s *Session) (map[string]any, map[string]bool, error) {
	s.mu.Lock()
	root, name := s.Root, s.Env
	s.mu.Unlock()
	if root == "" || name == "" {
		return nil, nil, nil
	}
	f := filesFormat(root)
	return envLoad(s, filepath.Join(root, "environments", name+filesExt(f)), f, true)
}

// envGlobal is the selected global environment of the workspace.
func envGlobal(s *Session) (map[string]any, map[string]bool, error) {
	s.mu.Lock()
	workspace, name := s.Workspace, s.GlobalEnv
	s.mu.Unlock()
	if name == "" {
		return nil, nil, nil
	}
	vars, secret, err := envLoad(s, filepath.Join(workspace, "environments", name+".yml"), format.YML, false)
	if err == nil {
		vars["__name__"] = name
	}
	return vars, secret, err
}

// envDotEnv is the collection's .env file.
func envDotEnv(root string) map[string]string {
	b, err := os.ReadFile(filepath.Join(root, ".env"))
	if err != nil {
		return nil
	}
	return format.ParseDotEnv(b)
}

// envProcess is what {{process.env.X}} reads: the process environment, .env winning.
func envProcess(root string) map[string]string {
	out := map[string]string{}
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			out[k] = v
		}
	}
	maps.Copy(out, envDotEnv(root))
	return out
}

// envSelect makes name the collection's environment, "" for none.
func envSelect(s *Session, name string) error {
	s.mu.Lock()
	root := s.Root
	s.Env = ""
	s.mu.Unlock()
	if name == "" {
		return nil
	}
	if root == "" {
		return errors.New("no collection open")
	}
	f := filesFormat(root)
	rel := "environments/" + name + filesExt(f)
	if strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("bad environment name: %s", name)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
		return fmt.Errorf("environment not found: %s", rel)
	}
	s.mu.Lock()
	s.Env = name
	s.mu.Unlock()
	return nil
}

func envOp(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Env string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	return nil, envSelect(s, m.Env)
}

// Global environments are workspace files: <workspace>/environments/<name>.yml.
func envGlobalOp(s *Session, c *Call) (map[string]any, error) {
	var m struct{ Workspace, Env string }
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	var err error
	if m.Env != "" {
		file := filepath.Join(m.Workspace, "environments", m.Env+".yml")
		if _, e := os.Stat(file); e != nil || strings.ContainsAny(m.Env, `/\`) {
			err, m.Env = fmt.Errorf("global environment not found: %s", file), ""
		}
	}
	s.mu.Lock()
	s.Workspace, s.GlobalEnv = m.Workspace, m.Env
	s.mu.Unlock()
	return nil, err
}

// ---- editing environment files ----

type envMsg struct {
	Scope, Workspace, Name, To string
	Hash                       string
	Force                      bool
	Variables                  []struct {
		Was, Name       string
		Value           any
		Enabled, Secret bool
	}
}

type envFile struct {
	format    format.Format
	dir, file string
}

func envLocate(s *Session, m envMsg, name string) (envFile, error) {
	var out envFile
	var base string
	if m.Scope == "global" {
		if m.Workspace == "" {
			return out, errors.New("no workspace")
		}
		out.format, base = format.YML, m.Workspace
	} else {
		root, err := s.filesRoot()
		if err != nil {
			return out, err
		}
		out.format, base = filesFormat(root), root
	}
	if strings.ContainsAny(name, `/\`) || name == ".." {
		return out, fmt.Errorf("bad environment name: %s", name)
	}
	out.dir = filepath.Join(base, "environments")
	out.file = filepath.Join(out.dir, name+filesExt(out.format))
	return out, nil
}

// envNewFile is the file of a new environment; it must not take the place of another one.
func envNewFile(s *Session, m envMsg, name, current string) (string, envFile, error) {
	name = strings.TrimSpace(name)
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || filesSafeName(name) != name {
		return "", envFile{}, fmt.Errorf("not usable as a file name: %q", name)
	}
	at, err := envLocate(s, m, name)
	if err != nil {
		return "", at, err
	}
	if !(current != "" && strings.EqualFold(at.file, current)) && filesExists(at.file) {
		return "", at, fmt.Errorf("environment %q already exists", name)
	}
	return name, at, nil
}

func envHash(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

func envBind(s *Session, c *Call) (envMsg, envFile, error) {
	var m envMsg
	if err := c.Bind(&m); err != nil {
		return m, envFile{}, err
	}
	at, err := envLocate(s, m, m.Name)
	return m, at, err
}

func envReply(s *Session, at envFile) (map[string]any, error) {
	text, err := os.ReadFile(at.file)
	if err != nil {
		return nil, err
	}
	env, err := format.ParseEnvironment(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")), at.format)
	if err != nil {
		return nil, err
	}
	secrets := envSecretsOf(s, at.file)
	rows := []map[string]any{}
	for _, v := range env.Variables {
		value := v.Value
		if v.Secret {
			value = secrets[v.Name]
		}
		rows = append(rows, map[string]any{"name": v.Name, "value": value, "enabled": v.Enabled, "secret": v.Secret})
	}
	return map[string]any{"variables": rows, "hash": envHash(text)}, nil
}

func envRead(s *Session, c *Call) (map[string]any, error) {
	_, at, err := envBind(s, c)
	if err != nil {
		return nil, err
	}
	return envReply(s, at)
}

// envWrite stores the edited rows; "was" is the name a row had when read ("" = new row).
func envWrite(s *Session, c *Call) (map[string]any, error) {
	m, at, err := envBind(s, c)
	if err != nil {
		return nil, err
	}
	text, err := os.ReadFile(at.file)
	if err != nil {
		return nil, err
	}
	if !m.Force && envHash(text) != m.Hash {
		return map[string]any{"conflict": true}, nil
	}
	env, err := format.ParseEnvironment(bytes.ReplaceAll(text, []byte("\r\n"), []byte("\n")), at.format)
	if err != nil {
		return nil, err
	}
	before := env.Variables
	used := map[int]bool{}
	from := []int{}
	secrets := map[string]string{}
	variables := []model.KV{}
	for _, e := range m.Variables {
		found := -1
		for i, o := range before {
			if !used[i] && e.Was != "" && o.Name == e.Was {
				found = i
				break
			}
		}
		used[found] = true
		from = append(from, found)
		v := model.KV{Type: "text"}
		if found >= 0 {
			v = before[found]
		}
		v.Name, v.Value, v.Enabled, v.Secret = e.Name, e.Value, e.Enabled, e.Secret
		// A disabled secret row must not replace the value of an enabled one of the same name.
		shadowed := false
		if !e.Enabled {
			for _, o := range m.Variables {
				shadowed = shadowed || (o.Name == e.Name && o.Enabled && !o.Secret)
			}
		}
		if e.Secret {
			v.Value = ""
			if value := envText(e.Value); e.Value != nil && value != "" && !shadowed {
				secrets[e.Name] = value
			}
		}
		variables = append(variables, v)
	}
	env.Variables = variables
	out, err := format.StringifyEnvironment(env, at.format)
	if err != nil {
		return nil, err
	}
	if at.format == format.YML {
		if out, err = envPatch(text, out, variables, before, from); err != nil {
			return nil, err
		}
	} else if bytes.Contains(text, []byte("\r\n")) {
		out = bytes.ReplaceAll(bytes.ReplaceAll(out, []byte("\r\n"), []byte("\n")), []byte("\n"), []byte("\r\n"))
	}
	if err := filesWrite(at.file, out); err != nil {
		return nil, err
	}
	envSetSecrets(s, at.file, secrets)
	return envReply(s, at)
}

// envText is a value as text: strings as they are, others as JSON.
func envText(v any) string {
	if text, ok := v.(string); ok {
		return text
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func envCreate(s *Session, c *Call) (map[string]any, error) {
	var m envMsg
	if err := c.Bind(&m); err != nil {
		return nil, err
	}
	name, at, err := envNewFile(s, m, m.Name, "")
	if err != nil {
		return nil, err
	}
	text, err := format.StringifyEnvironment(&model.Environment{Name: name, Variables: []model.KV{}}, at.format)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(at.dir, 0o755); err != nil {
		return nil, err
	}
	return map[string]any{"name": name}, filesWrite(at.file, text)
}

// envCopyText is the source file's text, carrying the new name where the file holds one.
func envCopyText(source envFile, name string) (old, out []byte, err error) {
	if old, err = os.ReadFile(source.file); err != nil {
		return nil, nil, err
	}
	out = old
	if source.format == format.YML {
		out, err = envRenamed(old, name)
	}
	return old, out, err
}

func envClone(s *Session, c *Call) (map[string]any, error) {
	m, source, err := envBind(s, c)
	if err != nil {
		return nil, err
	}
	name, at, err := envNewFile(s, m, m.To, "")
	if err != nil {
		return nil, err
	}
	_, out, err := envCopyText(source, name)
	if err != nil {
		return nil, err
	}
	if err := filesWrite(at.file, out); err != nil {
		return nil, err
	}
	if secrets := envSecretsOf(s, source.file); secrets != nil {
		envSetSecrets(s, at.file, secrets)
	}
	return map[string]any{"name": name}, nil
}

func envRename(s *Session, c *Call) (map[string]any, error) {
	m, source, err := envBind(s, c)
	if err != nil {
		return nil, err
	}
	name, at, err := envNewFile(s, m, m.To, source.file)
	if err != nil {
		return nil, err
	}
	old, out, err := envCopyText(source, name)
	if err != nil {
		return nil, err
	}
	if err := filesReplace(source.file, at.file); err != nil {
		return nil, err
	}
	if !bytes.Equal(old, out) {
		if err := filesWrite(at.file, out); err != nil {
			return nil, err
		}
	}
	secrets := envSecretsOf(s, source.file)
	envSetSecrets(s, source.file, nil)
	if secrets != nil {
		envSetSecrets(s, at.file, secrets)
	}
	return map[string]any{"name": name}, nil
}

func envDelete(s *Session, c *Call) (map[string]any, error) {
	_, at, err := envBind(s, c)
	if err != nil {
		return nil, err
	}
	if err := os.Remove(at.file); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	envSetSecrets(s, at.file, nil)
	return nil, nil
}
