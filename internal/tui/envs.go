package tui

// The environment editor: collection and global (workspace) environments, read and written by
// the engine. The .env file has its own screen.

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

const (
	envsCollection = iota
	envsGlobal
)

func init() {
	register(func(m *Model) []command {
		return []command{{title: "Environments…", detail: "edit variables", do: m.openEnvs}}
	})
}

type envVar struct {
	was, name  string // was: the name in the file, "" for a new one
	raw        any    // the value as read, so numbers stay numbers
	value      string
	on, secret bool
	wasSecret  bool
}

func valueText(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (v envVar) written() any {
	if v.raw != nil && v.value == valueText(v.raw) {
		return v.raw
	}
	return v.value
}

type envScreen struct {
	m           *Model
	scope       int
	name        string // the environment shown, "" = none
	vars        []envVar
	hash, saved string
	failed      string
	list, table picker
	inTable     bool // the arrows move in the variables, not in the names
	reveal      bool
	form        *inputForm
}

func (m *Model) openEnvs() tea.Cmd {
	s := &envScreen{m: m, list: picker{id: "envname"}, table: picker{id: "envvar"}}
	m.status = ""
	s.show(envsCollection, m.env())
	m.show(s)
	return nil
}

func (s *envScreen) names() []string {
	if s.scope == envsGlobal {
		return s.m.globals
	}
	return s.m.col.Envs
}

func (s *envScreen) active() string {
	if s.scope == envsGlobal {
		return s.m.global
	}
	return s.m.env()
}

// show reads name, or the active or first environment if there is no such one. Unsaved
// edits are the caller's business.
func (s *envScreen) show(scope int, name string) {
	s.scope, s.form = scope, nil
	names := s.names()
	if !slices.Contains(names, name) {
		name = ""
		if a := s.active(); slices.Contains(names, a) {
			name = a
		} else if len(names) > 0 {
			name = names[0]
		}
	}
	s.name, s.vars, s.failed, s.hash, s.table.at = name, nil, "", "", 0
	s.list.at = max(slices.Index(names, name), 0)
	if name != "" {
		out, err := s.m.eng.Call("envRead", s.args())
		if err != nil {
			s.failed = err.Error()
		} else {
			s.load(out)
		}
	}
	s.saved = s.snapshot()
}

func (s *envScreen) args() map[string]any {
	scope := "collection"
	if s.scope == envsGlobal {
		scope = "global"
	}
	return map[string]any{"scope": scope, "workspace": s.m.workspace, "name": s.name}
}

func (s *envScreen) load(out map[string]any) {
	s.hash, s.vars = str(out["hash"]), nil
	for _, r := range listOf(out["variables"]) {
		on, _ := r["enabled"].(bool)
		secret, _ := r["secret"].(bool)
		s.vars = append(s.vars, envVar{was: str(r["name"]), name: str(r["name"]), raw: r["value"],
			value: valueText(r["value"]), on: on, secret: secret, wasSecret: secret})
	}
	s.saved = s.snapshot()
}

func (s *envScreen) snapshot() string {
	var b strings.Builder
	for _, v := range s.vars {
		b.WriteString(strconv.Quote(v.name) + strconv.Quote(v.value) + strconv.FormatBool(v.on) + strconv.FormatBool(v.secret) + "\n")
	}
	return b.String()
}

func (s *envScreen) dirty() bool {
	return s.snapshot() != s.saved || (s.form != nil && s.form.dirty())
}

// guard runs then, asking first if that would drop unsaved edits.
func (s *envScreen) guard(then func()) {
	if !s.dirty() {
		then()
		return
	}
	s.m.confirm(clean("Discard the changes to \""+s.name+"\"?"), func() tea.Cmd { then(); return nil })
}

// changed re-reads the lists and keeps the selections by name; from/to follow a rename or a
// delete (to "").
func (s *envScreen) changed(from, to string) {
	m := s.m
	follow := func(name string) string {
		if from != "" && name == from {
			return to
		}
		return name
	}
	if s.scope == envsGlobal {
		name := follow(m.global)
		m.globals = collection.GlobalEnvs(m.workspace)
		m.global = name
		m.eng.SetGlobalEnv(m.workspace, name)
		if from != "" && m.cfg.GlobalEnv == from {
			m.cfg.GlobalEnv = to
			m.saveConfig()
		}
		return
	}
	name := follow(m.env())
	m.reload()
	m.envIdx = slices.Index(m.col.Envs, name)
	m.eng.SetEnv(m.env())
	if saved, ok := m.cfg.Envs[m.col.Root]; ok && from != "" && saved == from {
		m.cfg.Envs[m.col.Root] = to
		m.saveConfig()
	}
}

func (s *envScreen) save() {
	if s.name == "" || s.snapshot() == s.saved {
		return
	}
	var exposed []string // plain values in the file that saving would remove
	secrets := map[string]bool{}
	for _, v := range s.vars {
		name := strings.TrimSpace(v.name)
		if name == "" && v.value != "" {
			s.m.status = "Not saved: every variable needs a name"
			return
		}
		if v.secret && secrets[name] {
			s.m.status = "Not saved: two secret variables are called " + name
			return
		}
		secrets[name] = v.secret
		if v.secret && !v.wasSecret && v.was != "" && valueText(v.raw) != "" {
			exposed = append(exposed, name)
		}
	}
	if len(exposed) > 0 {
		s.m.confirm(clean("Secrets are not written: remove the value of "+strings.Join(exposed, ", ")+" from the file?"),
			func() tea.Cmd { s.write(false); return nil })
		return
	}
	s.write(false)
}

func (s *envScreen) write(force bool) {
	variables := []any{}
	for _, v := range s.vars {
		if name := strings.TrimSpace(v.name); name != "" {
			variables = append(variables, map[string]any{"was": v.was, "name": name, "value": v.written(), "enabled": v.on, "secret": v.secret})
		}
	}
	args := s.args()
	args["variables"], args["hash"], args["force"] = variables, s.hash, force
	out, err := s.m.eng.Call("envWrite", args)
	switch {
	case err != nil:
		s.m.status = "Not saved: " + err.Error()
	case out["conflict"] == true:
		s.m.confirm(clean("\""+s.name+"\" was changed by another program. Overwrite it?"),
			func() tea.Cmd { s.write(true); return nil })
	default:
		s.load(out)
		s.changed("", "")
		s.m.status = "Saved environment " + s.name
	}
}

// op creates, duplicates, renames or deletes, then shows what it ends up with.
func (s *envScreen) op(op, to, done string) {
	args := s.args()
	args["to"] = to
	if op == "envCreate" {
		args["name"] = to
	}
	out, err := s.m.eng.Call(op, args)
	if err != nil {
		s.m.status = err.Error()
		return
	}
	show := str(out["name"])
	switch op {
	case "envRename":
		s.changed(s.name, show)
	case "envDelete":
		s.changed(s.name, "")
	default:
		s.changed("", "")
	}
	s.m.status = done
	s.show(s.scope, show)
}

func (s *envScreen) do(action string) tea.Cmd {
	m := s.m
	noWorkspace := s.scope == envsGlobal && m.workspace == ""
	switch action {
	case "close":
		m.closeScreen()
		return nil
	case "dotenv":
		return m.openDotEnv()
	case "save":
		s.save()
		return nil
	case "new":
		if noWorkspace {
			return nil
		}
		var cmd tea.Cmd
		s.guard(func() {
			cmd = m.prompt("New environment", "", func(n string) { s.op("envCreate", n, "Created "+n) })
		})
		return cmd
	}
	if s.name == "" || s.failed != "" {
		return nil
	}
	switch action {
	case "clone":
		var cmd tea.Cmd
		s.guard(func() {
			cmd = m.prompt("Duplicate as", s.name+" copy", func(n string) { s.op("envClone", n, "Duplicated to "+n) })
		})
		return cmd
	case "rename":
		var cmd tea.Cmd
		s.guard(func() {
			cmd = m.prompt("Rename environment", s.name, func(n string) {
				if n != s.name {
					s.op("envRename", n, "Renamed to "+n)
				}
			})
		})
		return cmd
	case "drop":
		m.confirm(clean("Delete environment \""+s.name+"\" and its variables?"), func() tea.Cmd {
			s.op("envDelete", "", "Deleted the environment")
			return nil
		})
	case "add":
		return s.edit(-1)
	case "edit":
		if len(s.vars) > 0 {
			return s.edit(s.table.at)
		}
	case "onoff", "secret", "remove":
		if i := s.table.at; i >= 0 && i < len(s.vars) {
			switch action {
			case "onoff":
				s.vars[i].on = !s.vars[i].on
			case "secret":
				s.vars[i].secret = !s.vars[i].secret
			default:
				s.vars = slices.Delete(s.vars, i, i+1)
				s.table.at = max(min(i, len(s.vars)-1), 0)
			}
			s.inTable = true
		}
	case "reveal":
		s.reveal = !s.reveal
	}
	return nil
}

// edit opens the form for variable i, or for a new one (-1).
func (s *envScreen) edit(i int) tea.Cmd {
	v := envVar{on: true}
	title := "Add variable"
	if i >= 0 {
		v, title = s.vars[i], "Edit variable"
	}
	name, value := textField("Name", v.name), textField("Value", v.value)
	on, secret := tickField("Enabled", v.on), tickField("Secret", v.secret)
	value.secret = v.secret
	f := &inputForm{m: s.m, title: title, fields: []*formField{name, value, on, secret}, reveal: s.reveal,
		note: "Secret values are never written to the file; brugo keeps them until it closes."}
	f.cancel = func() { s.form = nil }
	f.save = func() {
		v.name, v.value, v.on, v.secret = strings.TrimSpace(name.value()), value.value(), on.on, secret.on
		if v.name == "" {
			s.m.status = "A variable needs a name"
			return
		}
		if i < 0 {
			s.vars = append(s.vars, v)
			s.table.at = len(s.vars) - 1
		} else {
			s.vars[i] = v
		}
		s.form, s.inTable = nil, true
	}
	s.form = f
	return f.focus(0)
}

func (s *envScreen) pick(i int) {
	if names := s.names(); i >= 0 && i < len(names) && names[i] != s.name {
		s.guard(func() { s.show(s.scope, names[i]) })
	}
}

func (s *envScreen) setScope(scope int) {
	if scope != s.scope {
		s.guard(func() { s.show(scope, "") })
	}
}

var envKeys = map[string]string{
	"ctrl+s": "save", "n": "new", "c": "clone", "R": "rename", "D": "drop", "a": "add", "space": "onoff",
	"s": "secret", "delete": "remove", "x": "remove", "v": "reveal", "f6": "dotenv", "esc": "close",
}

func (s *envScreen) key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if s.form != nil {
		if k == "ctrl+s" {
			s.form.save()
			if s.form == nil {
				s.save()
			}
			return nil
		}
		return s.form.key(msg)
	}
	if a, ok := envKeys[k]; ok {
		return s.do(a)
	}
	switch k {
	case "alt+1", "alt+2", "1", "2":
		s.setScope(int(k[len(k)-1] - '1'))
	case "[", "]":
		s.setScope(1 - s.scope)
	case "tab", "shift+tab":
		s.inTable = !s.inTable
	case "left":
		s.inTable = false
	case "right":
		s.inTable = true
	case "enter":
		if s.inTable {
			return s.do("edit")
		}
		s.inTable = true
	default:
		if s.inTable {
			s.table.key(k, len(s.vars))
		} else {
			p := picker{at: s.list.at}
			if p.key(k, len(s.names())) {
				s.pick(p.at)
			}
		}
	}
	return nil
}

func (s *envScreen) click(msg tea.MouseClickMsg) tea.Cmd {
	m := s.m
	if s.form != nil {
		return s.form.click(msg)
	}
	for _, a := range []string{"new", "clone", "rename", "drop", "add", "edit", "onoff", "secret", "remove", "reveal", "save", "close"} {
		if m.in("envbtn:"+a, msg) {
			return s.do(a)
		}
	}
	switch {
	case m.in("envtab:0", msg):
		s.setScope(envsCollection)
	case m.in("envtab:1", msg):
		s.setScope(envsGlobal)
	case m.in("envtab:2", msg):
		return s.do("dotenv")
	}
	names := s.names()
	for i := s.list.top; i < len(names); i++ {
		if m.in(s.list.id+strconv.Itoa(i), msg) {
			s.inTable = false
			s.pick(i)
			return nil
		}
	}
	if i, ok := s.table.click(m, msg, len(s.vars)); ok {
		s.inTable = true
		if x, _ := m.z.Get(s.table.id + strconv.Itoa(i)).Pos(msg); x < 3 {
			return s.do("onoff")
		}
		if msg.Button == tea.MouseRight {
			return s.do("edit")
		}
	}
	return nil
}

func (s *envScreen) wheel(delta int) {
	if s.form == nil {
		s.table.wheel(delta/3, len(s.vars))
	}
}

func (s *envScreen) update(msg tea.Msg) tea.Cmd {
	if s.form != nil {
		return s.form.update(msg)
	}
	return nil
}

func (s *envScreen) view(w, h int) string {
	if s.form != nil {
		s.form.fields[1].secret = s.form.fields[3].on // the value hides as soon as Secret is ticked
		return s.form.view(w, h)
	}
	m := s.m
	in, rows := w-2, max(h-7, 1)
	left := min(max(in/4, 16), 28)
	right := in - left - 1
	names := s.names()
	active := s.active()
	list := s.list.view(m, len(names), left, rows, func(i int) string {
		if names[i] == active {
			return " " + clean(names[i]) + " ✓"
		}
		return " " + clean(names[i])
	})
	nameW := min(max(right/3, 12), 30)
	table := s.table.view(m, len(s.vars), right, rows, func(i int) string {
		v := s.vars[i]
		mark, value, secret := "[ ]", strings.ReplaceAll(clean(v.value), "\n", "⏎"), ""
		if v.on {
			mark = "[x]"
		}
		if v.secret {
			secret = "secret"
			if !s.reveal && value != "" {
				value = "••••••"
			}
		}
		return mark + " " + pad(clean(v.name), nameW) + " " + pad(value, right-nameW-12) + " " + secret
	})
	if len(s.vars) == 0 {
		empty := " No variables. a adds one."
		switch {
		case s.scope == envsGlobal && m.workspace == "":
			empty = " No Bruno workspace found (set BRUGO_WORKSPACE)."
		case s.failed != "":
			empty = " " + clean(s.failed)
		case s.name == "":
			empty = " No environments yet. n makes one."
		}
		table[0] = muted.Render(pad(empty, right))
	}
	title := accent.Render(" Environments  ")
	out := []string{
		title + m.tabBar([]string{"Collection", "Global", ".env file"}, s.scope, func(i int) string { return "envtab:" + strconv.Itoa(i) }),
		m.buttons("envbtn", "new", "New n", "clone", "Duplicate c", "rename", "Rename R", "drop", "Delete D"),
	}
	head := clean(s.name)
	if s.snapshot() != s.saved {
		head += " ●"
	}
	out = append(out, pad(muted.Render(" environment"), left)+"│"+accent.Render(cut(" "+head, right)))
	for i := range rows {
		out = append(out, list[i]+muted.Render("│")+table[i])
	}
	out = append(out, muted.Render(" Tab switches side · ⏎ edits · [ ] collection/global"),
		m.buttons("envbtn", "add", "Add a", "edit", "Edit ⏎", "onoff", "On ␣", "secret", "Secret s", "remove", "Del", "reveal", "Show v", "save", "Save ^S", "close", "Esc"))
	return box(out, w, h, true)
}
