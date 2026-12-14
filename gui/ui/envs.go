package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
)

// The environment editor: collection environments, global (workspace) environments and the
// collection's .env file. Environment files are read and written by the engine.

const (
	envCollection = iota
	envGlobal
	envDotEnv
)

type envScreen struct {
	tab    int
	name   string    // the environment shown, "" = none
	draft  *envDraft // nil while loading or after a failed read
	failed string
	dot    *dotDraft
	dotRaw bool // .env is shown as text

	viewTable, viewRaw widget.Clickable

	tabs                                             [3]widget.Clickable
	items                                            []widget.Clickable
	closeBtn, newBtn, renameBtn, cloneBtn, deleteBtn widget.Clickable
	saveBtn, addBtn                                  widget.Clickable
	names, rows                                      widget.List
	reveal                                           widget.Bool
}

type envDraft struct {
	rows  []*envRow
	hash  string // of the file as read
	saved string // snapshot as read
}

type envRow struct {
	key, val   widget.Editor
	on, secret widget.Bool
	del        widget.Clickable

	was       string // name in the file, "" = new row
	wasSecret bool
	raw       any    // value as read; kept unless the text changes, so numbers stay numbers
	shown     string // raw as the editor holds it
}

// dotDraft is the .env file being edited, as a table or as text. src is what is being edited,
// verbatim; in the table the rows are applied to it, in the raw view the editor replaces it.
type dotDraft struct {
	disk   string // contents on disk
	exists bool
	src    string

	doc   *dotDoc       // the table, nil in the raw view
	text  widget.Editor // the raw view
	shown string        // text as it was filled from src

	state  string // of the rows last rendered
	out    dotOutput
	outErr error
}

func lfOnly(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// current is the file as it would be saved.
func (d *dotDraft) current() (string, error) {
	if d.doc == nil {
		t := d.text.Text()
		if t == d.shown {
			return d.src, nil
		}
		t = lfOnly(t)
		if strings.Contains(d.src, "\r\n") || strings.Contains(d.disk, "\r\n") {
			t = strings.ReplaceAll(t, "\n", "\r\n")
		}
		return t, nil
	}
	if state := d.doc.state(); state != d.state {
		d.state = state
		d.out, d.outErr = d.doc.render()
	}
	return d.out.text, d.outErr
}

func (d *dotDraft) table() {
	d.doc, d.state = parseDot(d.src), "?"
}

func (d *dotDraft) raw() {
	d.doc = nil
	d.text.SetText(lfOnly(d.src))
	d.shown = d.text.Text()
}

// setRaw switches between the table and the raw view, carrying the edits over.
func (u *UI) setRaw(raw bool) {
	s := u.envs
	d := s.dot
	if d == nil || raw == (d.doc == nil) {
		s.dotRaw = raw
		return
	}
	text, err := d.current()
	if err != nil {
		u.summary = "Fix this first: " + err.Error()
		return
	}
	d.src, s.dotRaw = text, raw
	s.rows.Position = layout.Position{}
	if raw {
		d.raw()
	} else {
		d.table()
	}
}

func newEnvRow(name string, value any, on, secret bool) *envRow {
	r := &envRow{was: name, wasSecret: secret, raw: value}
	switch v := value.(type) {
	case nil:
	case string:
		r.shown = v
	default:
		b, _ := json.Marshal(v)
		r.shown = string(b)
	}
	r.key.SingleLine = true
	r.key.SetText(name)
	// A single-line editor would turn newlines into spaces.
	r.val.SingleLine = !strings.Contains(r.shown, "\n")
	r.val.SetText(r.shown)
	r.shown = r.val.Text()
	r.on.Value, r.secret.Value = on, secret
	return r
}

func (r *envRow) value() any {
	if r.val.Text() == r.shown && r.raw != nil {
		return r.raw
	}
	return r.val.Text()
}

func (d *envDraft) snapshot() string {
	var b strings.Builder
	for _, r := range d.rows {
		fmt.Fprintf(&b, "%q %q %v %v\n", r.key.Text(), r.val.Text(), r.on.Value, r.secret.Value)
	}
	return b.String()
}

func (s *envScreen) dirty() bool {
	if s.tab == envDotEnv {
		if s.dot == nil {
			return false
		}
		text, err := s.dot.current()
		return err != nil || text != s.dot.disk
	}
	return s.draft != nil && s.draft.snapshot() != s.draft.saved
}

// envGuard runs then, asking first if that would drop unsaved edits.
func (u *UI) envGuard(then func()) {
	if u.envs == nil || !u.envs.dirty() {
		then()
		return
	}
	what := ".env"
	if u.envs.tab != envDotEnv {
		what = "the environment \"" + u.envs.name + "\""
	}
	u.confirm("Unsaved changes", "Discard the changes to "+what+"?", "Discard", true, func() {
		if s := u.envs; s != nil {
			s.draft, s.dot = nil, nil
			u.showEnvTab(s.tab, s.name)
		}
		then()
	})
}

func (u *UI) openEnvs() {
	if u.col == nil {
		return
	}
	u.uncover() // even when already open: something may be on top of it
	u.hideLoad()
	if u.envs != nil {
		return
	}
	u.envs = &envScreen{}
	u.envs.names.Axis, u.envs.rows.Axis = layout.Vertical, layout.Vertical
	u.globalDD.open, u.colDD.open = false, false
	u.showEnvTab(envCollection, u.env())
}

func (u *UI) closeEnvs() {
	u.envGuard(func() {
		u.envs = nil
		u.treeFocused = false // give the keyboard back to the sidebar
	})
}

func (u *UI) envNames(tab int) []string {
	if tab == envGlobal {
		return u.globalEnvs
	}
	return u.col.Envs
}

// showEnvTab switches tabs and opens name, or the first environment if there is no such one.
// Unsaved edits are the caller's business.
func (u *UI) showEnvTab(tab int, name string) {
	s := u.envs
	s.tab, s.name, s.draft, s.dot, s.failed = tab, "", nil, nil, ""
	s.rows.Position = layout.Position{}
	if tab == envDotEnv {
		u.loadDotEnv()
		return
	}
	names := u.envNames(tab)
	if !slices.Contains(names, name) {
		if len(names) == 0 {
			return
		}
		name = names[0]
		if active := u.activeEnv(tab); slices.Contains(names, active) {
			name = active
		}
	}
	s.name = name
	u.loadEnv()
}

func (u *UI) activeEnv(tab int) string {
	if tab == envGlobal {
		return u.globalEnv()
	}
	return u.env()
}

func (u *UI) envArgs(tab int, name string) map[string]any {
	scope := "collection"
	if tab == envGlobal {
		scope = "global"
	}
	return map[string]any{"scope": scope, "workspace": u.workspace, "name": name}
}

// envCall is u.call for callers that show the error themselves.
func (u *UI) envCall(op string, args map[string]any, then func(map[string]any, error)) {
	u.pending++
	gen := u.gen
	u.inOrder(func() {
		out, err := u.engine.Call(op, args)
		u.post(func() {
			u.pending--
			if gen == u.gen {
				then(out, err)
			}
		})
	})
}

func (u *UI) loadEnv() {
	s := u.envs
	tab, name := s.tab, s.name
	u.envCall("envRead", u.envArgs(tab, name), func(out map[string]any, err error) {
		if u.envs != s || s.tab != tab || s.name != name || s.dirty() {
			return
		}
		if err != nil {
			s.draft, s.failed = nil, err.Error()
			return
		}
		s.draft, s.failed = draftFromEnv(out), ""
	})
}

func draftFromEnv(out map[string]any) *envDraft {
	d := &envDraft{hash: str(out["hash"])}
	list, _ := out["variables"].([]any)
	for _, item := range list {
		m, _ := item.(map[string]any)
		on, _ := m["enabled"].(bool)
		secret, _ := m["secret"].(bool)
		d.rows = append(d.rows, newEnvRow(str(m["name"]), m["value"], on, secret))
	}
	d.saved = d.snapshot()
	return d
}

// checkEnvDisk re-reads what is shown, unless it has unsaved edits (saving then asks).
func (u *UI) checkEnvDisk() {
	s := u.envs
	switch {
	case s == nil || s.dirty():
	case s.tab == envDotEnv:
		u.loadDotEnv()
	case !slices.Contains(u.envNames(s.tab), s.name):
		u.showEnvTab(s.tab, "")
	default:
		u.loadEnv()
	}
}

// envsChanged re-reads the environment lists and hands the engine the current values. The
// selections are kept by name; from/to follow a rename or delete (to "").
func (u *UI) envsChanged(tab int, from, to string) {
	follow := func(name string) string {
		if from != "" && name == from {
			return to
		}
		return name
	}
	if tab == envGlobal {
		name := follow(u.globalEnv())
		u.globalEnvs = collection.GlobalEnvs(u.workspace)
		u.globalIdx = slices.Index(u.globalEnvs, name)
		u.engine.SetGlobalEnv(u.workspace, u.globalEnv())
		if from != "" && u.cfg.GlobalEnv == from {
			u.cfg.GlobalEnv = to
			u.saveConfig()
		}
		return
	}
	name := follow(u.env())
	u.refresh("")
	u.envIdx = slices.Index(u.col.Envs, name)
	u.engine.SetEnv(u.env())
	if saved, ok := u.cfg.Envs[u.col.Root]; ok && from != "" && saved == from {
		u.cfg.Envs[u.col.Root] = to
		u.saveConfig()
	}
}

func (u *UI) saveEnv() {
	s := u.envs
	if s.tab == envDotEnv {
		u.saveDotEnv(false)
		return
	}
	if s.draft == nil || !s.dirty() {
		return
	}
	var exposed []string // plain values on disk that saving would remove
	secrets := map[string]bool{}
	for _, r := range s.draft.rows {
		name := strings.TrimSpace(r.key.Text())
		if name == "" && r.val.Text() != "" {
			u.summary = "Not saved: every variable needs a name"
			return
		}
		if r.secret.Value && secrets[name] {
			u.summary = "Not saved: two secret variables are called " + name
			return
		}
		secrets[name] = r.secret.Value
		if r.secret.Value && !r.wasSecret && r.was != "" && r.shown != "" {
			exposed = append(exposed, name)
		}
	}
	if len(exposed) > 0 {
		u.confirm("Make secret?", "The value of "+strings.Join(exposed, ", ")+" will be removed from the file. "+
			"brugo remembers it only until it closes; to keep it, enter it in the Bruno app.",
			"Remove from file", true, func() { u.writeEnv(false) })
		return
	}
	u.writeEnv(false)
}

func (u *UI) writeEnv(force bool) {
	s := u.envs
	if s == nil || s.draft == nil {
		return
	}
	d, tab, name := s.draft, s.tab, s.name
	variables := []any{}
	for _, r := range d.rows {
		k := strings.TrimSpace(r.key.Text())
		if k == "" {
			continue
		}
		variables = append(variables, map[string]any{
			"was": r.was, "name": k, "value": r.value(), "enabled": r.on.Value, "secret": r.secret.Value,
		})
	}
	snapshot := d.snapshot()
	args := u.envArgs(tab, name)
	args["variables"], args["hash"], args["force"] = variables, d.hash, force
	u.envCall("envWrite", args, func(out map[string]any, err error) {
		if err != nil {
			u.summary = "Not saved: " + err.Error()
			return
		}
		current := u.envs == s && s.draft == d
		if out["conflict"] == true {
			if current {
				u.confirm("File changed on disk", "\""+name+"\" was changed by another program or a script since you opened it.",
					"Overwrite", true, func() { u.writeEnv(true) })
			}
			return
		}
		u.envsChanged(tab, "", "")
		u.summary = "Saved environment " + name
		switch {
		case !current:
		case d.snapshot() == snapshot:
			s.draft = draftFromEnv(out)
		default: // typed during the write: keep the edits, on top of the new file
			d.hash, d.saved = str(out["hash"]), snapshot
		}
	})
}

// envOp creates, renames, clones or deletes, then shows the environment it ends up with.
func (u *UI) envOp(op string, tab int, name, to, done string) {
	args := u.envArgs(tab, name)
	args["to"] = to
	u.envCall(op, args, func(out map[string]any, err error) {
		if err != nil {
			u.summary = "Error: " + err.Error()
			return
		}
		show := str(out["name"])
		switch op {
		case "envRename":
			u.envsChanged(tab, name, show)
		case "envDelete":
			u.envsChanged(tab, name, "")
		default:
			u.envsChanged(tab, "", "")
		}
		u.summary = done
		if s := u.envs; s != nil && s.tab == tab && (s.name == name || !s.dirty()) {
			u.showEnvTab(tab, show)
		}
	})
}

func (u *UI) newEnv() {
	tab := u.envs.tab
	u.envGuard(func() {
		u.prompt("New environment", "", "Create", func(name string) {
			u.envOp("envCreate", tab, name, "", "Created environment "+name)
		})
	})
}

func (u *UI) renameEnv() {
	tab, name := u.envs.tab, u.envs.name
	u.prompt("Rename environment", name, "Rename", func(to string) {
		if to != name {
			u.envOp("envRename", tab, name, to, "Renamed to "+to)
		}
	})
	if d := u.envs.draft; d != nil && slices.ContainsFunc(d.rows, func(r *envRow) bool { return r.wasSecret }) {
		u.modal.message = "The Bruno app stores secret values by environment name; you may have to enter them there again."
	}
}

func (u *UI) cloneEnv() {
	tab, name := u.envs.tab, u.envs.name
	u.prompt("Clone environment", name+" copy", "Clone", func(to string) {
		u.envOp("envClone", tab, name, to, "Cloned to "+to)
	})
}

func (u *UI) deleteEnv() {
	tab, name := u.envs.tab, u.envs.name
	u.confirm("Delete environment", "Delete \""+name+"\" and its variables?", "Delete", true, func() {
		u.envOp("envDelete", tab, name, "", "Deleted environment "+name)
	})
}

// ---------------------------------------------------------------- .env

func (u *UI) dotEnvPath() string { return filepath.Join(u.col.Root, ".env") }

func (u *UI) loadDotEnv() {
	s := u.envs
	b, err := os.ReadFile(u.dotEnvPath())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.dot, s.failed = nil, err.Error()
		return
	}
	// Unchanged on disk: keep the view, and any blank rows in it.
	if old := s.dot; old != nil && old.disk == string(b) && old.exists == (err == nil) {
		return
	}
	d := &dotDraft{disk: string(b), exists: err == nil, src: string(b)}
	if s.dotRaw {
		d.raw()
	} else {
		d.table()
	}
	s.dot, s.failed = d, ""
}

func (u *UI) saveDotEnv(force bool) {
	s := u.envs
	if s == nil || s.tab != envDotEnv || s.dot == nil || (s.dot.exists && !s.dirty()) {
		return
	}
	d, path := s.dot, u.dotEnvPath()
	if b, err := os.ReadFile(path); !force && (string(b) != d.disk || (err == nil) != d.exists) {
		u.confirm("File changed on disk", ".env was changed by another program since you opened it.",
			"Overwrite", true, func() { u.saveDotEnv(true) })
		return
	}
	out, err := d.current()
	if err != nil {
		u.summary = "Not saved: " + err.Error()
		return
	}
	if err := collection.WriteKeepingMode(path, []byte(out)); err != nil {
		u.summary = "Not saved: " + err.Error()
		return
	}
	d.disk, d.src, d.exists = out, out, true
	if d.doc != nil {
		d.doc.commit(d.out)
		d.state = "?"
	} else {
		d.shown = d.text.Text()
	}
	u.summary = "Saved .env"
	// The engine only reads .env when opening a collection. Without it, bru reads it on every run.
	u.envCall("dotenv", nil, func(map[string]any, error) {})
}

// ---------------------------------------------------------------- layout

func (u *UI) envShortcuts(gtx C) {
	filters := []event.Filter{
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: "S", Required: key.ModShortcut},
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press || u.envs == nil {
			continue
		}
		switch {
		case e.Name == "S":
			u.saveEnv()
		case u.globalDD.open || u.colDD.open:
			u.globalDD.open, u.colDD.open = false, false
		default:
			u.closeEnvs()
		}
	}
}

func (u *UI) envEditor(gtx C) D {
	s := u.envs
	for i := range s.tabs {
		if s.tabs[i].Clicked(gtx) && i != s.tab {
			u.envGuard(func() { u.showEnvTab(i, "") })
		}
	}
	if s.closeBtn.Clicked(gtx) {
		u.closeEnvs()
		if u.envs == nil {
			return D{Size: gtx.Constraints.Max}
		}
	}
	return layout.Inset{Left: 16, Right: 16, Top: 8, Bottom: 8}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(u.tabButton(&s.tabs[envCollection], "Collection environments", s.tab == envCollection)),
					layout.Rigid(u.tabButton(&s.tabs[envGlobal], "Global environments", s.tab == envGlobal)),
					layout.Rigid(u.tabButton(&s.tabs[envDotEnv], ".env file", s.tab == envDotEnv)),
					layout.Flexed(1, func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Min.X, 0)} }),
					layout.Rigid(u.button(&s.closeBtn, "Close", false, true)),
				)
			}),
			layout.Rigid(hline),
			layout.Flexed(1, func(gtx C) D {
				return layout.Inset{Top: 12}.Layout(gtx, func(gtx C) D {
					switch {
					case s.tab == envDotEnv:
						return u.dotEnvPane(gtx)
					case s.tab == envGlobal && u.workspace == "":
						return u.para(fsBody, "No Bruno workspace found, so there are no global environments. "+
							"A workspace is a folder with a workspace.yml: brugo uses BRUGO_WORKSPACE or the \"workspace\" entry "+
							"of its config.json, else the one enclosing the collection, else the Bruno app's default workspace.",
							colMuted, font.Font{})(gtx)
					}
					return layout.Flex{}.Layout(gtx,
						layout.Rigid(func(gtx C) D {
							w := gtx.Dp(220)
							gtx.Constraints = layout.Exact(image.Pt(w, gtx.Constraints.Max.Y))
							return u.envList(gtx)
						}),
						layout.Rigid(gap(12)),
						layout.Rigid(vline),
						layout.Rigid(gap(12)),
						layout.Flexed(1, u.envPane),
					)
				})
			}),
		)
	})
}

func (u *UI) envList(gtx C) D {
	s := u.envs
	names := u.envNames(s.tab)
	if len(s.items) != len(names) {
		s.items = make([]widget.Clickable, len(names))
	}
	if s.newBtn.Clicked(gtx) {
		u.newEnv()
	}
	for i := range s.items {
		if s.items[i].Clicked(gtx) && names[i] != s.name {
			tab, name := s.tab, names[i]
			u.envGuard(func() { u.showEnvTab(tab, name) })
		}
	}
	active := u.activeEnv(s.tab)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.buttonWith(&s.newBtn, plusIcon, "New environment", false, true)),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			return material.List(u.th, &s.names).Layout(gtx, len(names), func(gtx C, i int) D {
				return row(gtx, &s.items[i], names[i] == s.name, 7, func(gtx C) D {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx C) D {
							l := material.Label(u.th, fsBody, names[i])
							l.MaxLines = 1
							return l.Layout(gtx)
						}),
						layout.Rigid(func(gtx C) D {
							if names[i] != active {
								return D{}
							}
							return u.label(fsCaption, "active", colCyan, boldFont)(gtx)
						}),
					)
				})
			})
		}),
	)
}

func (u *UI) envPane(gtx C) D {
	s := u.envs
	gtx.Constraints.Min = gtx.Constraints.Max
	if s.name == "" {
		return u.para(fsBody, "No environments yet.", colMuted, font.Font{})(gtx)
	}
	if s.renameBtn.Clicked(gtx) {
		u.renameEnv()
	}
	if s.cloneBtn.Clicked(gtx) {
		u.cloneEnv()
	}
	if s.deleteBtn.Clicked(gtx) {
		u.deleteEnv()
	}
	if s.saveBtn.Clicked(gtx) {
		u.saveEnv()
	}
	dirty := s.dirty()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx C) D {
					title := s.name
					if dirty {
						title += "  •"
					}
					l := material.Label(u.th, fsTitle, title)
					l.Font, l.MaxLines = boldFont, 1
					return l.Layout(gtx)
				}),
				// Renaming or cloning acts on the file, so unsaved rows have to be saved first.
				layout.Rigid(u.button(&s.renameBtn, "Rename", false, !dirty)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&s.cloneBtn, "Clone", false, !dirty)),
				layout.Rigid(gap(6)),
				layout.Rigid(u.button(&s.deleteBtn, "Delete", false, true)),
				layout.Rigid(gap(14)),
				layout.Rigid(u.button(&s.saveBtn, "Save", true, dirty)),
			)
		}),
		layout.Rigid(vgap(12)),
		layout.Flexed(1, func(gtx C) D {
			switch {
			case s.failed != "":
				return u.para(fsBody, "Can't read this environment: "+s.failed, colFail, font.Font{})(gtx)
			case s.draft == nil:
				return u.para(fsBody, "Loading…", colMuted, font.Font{})(gtx)
			}
			return u.envTable(gtx, s.draft)
		}),
	)
}

func (u *UI) envTable(gtx C, d *envDraft) D {
	s := u.envs
	if s.addBtn.Clicked(gtx) {
		d.rows = append(d.rows, newEnvRow("", nil, true, false))
		s.rows.ScrollTo(len(d.rows))
	}
	for i, r := range d.rows {
		if r.del.Clicked(gtx) {
			d.rows = slices.Delete(slices.Clone(d.rows), i, i+1)
			break
		}
	}
	secrets := slices.ContainsFunc(d.rows, func(r *envRow) bool { return r.secret.Value })
	head := func(t string) layout.Widget { return u.label(fsCaption, t, colMuted, boldFont) }
	blank := func(C) D { return D{} }
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return varColumns(gtx, head("ON"), head("NAME"), head("VALUE"), head("SECRET"), blank)
		}),
		layout.Rigid(vgap(headGap)),
		layout.Flexed(1, func(gtx C) D {
			return material.List(u.th, &s.rows).Layout(gtx, len(d.rows)+1, func(gtx C, i int) D {
				if i >= len(d.rows) {
					gtx.Constraints.Min = image.Point{}
					return u.addBelow(&s.addBtn, "Add variable")(gtx)
				}
				r := d.rows[i]
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
					r.val.Mask = 0
					if r.secret.Value && !s.reveal.Value {
						r.val.Mask = '•'
					}
					return varColumns(gtx, u.rowBox(&r.on),
						func(gtx C) D { return u.input(gtx, &r.key, "name") },
						func(gtx C) D { return u.input(gtx, &r.val, "value") },
						u.rowBox(&r.secret), u.rowDelete(&r.del))
				})
			})
		}),
		layout.Rigid(func(gtx C) D {
			if !secrets {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(u.check(&s.reveal, "Show secret values")),
					layout.Rigid(vgap(4)),
					layout.Rigid(u.para(fsSmall, "Secret values are never written to the file. The Bruno app keeps them in its own "+
						"encrypted store, which brugo can't read: a value typed here is used until brugo closes.",
						colWarn, font.Font{})),
				)
			})
		}),
	)
}

// varColumns lays out one line of a variable table: enabled, name, value, secret, delete.
// secret == nil leaves that column out.
func varColumns(gtx C, on, name, value, secret, del layout.Widget) D {
	children := []layout.FlexChild{
		layout.Rigid(fixedWidth(34, on)),
		layout.Flexed(0.35, name),
		layout.Rigid(gap(4)),
		layout.Flexed(0.65, value),
		layout.Rigid(gap(8)),
	}
	if secret != nil {
		children = append(children, layout.Rigid(fixedWidth(52, secret)))
	}
	children = append(children, layout.Rigid(fixedWidth(30, del)))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
}

func (u *UI) rowBox(b *widget.Bool) layout.Widget { return u.checkBox(b, "") }

func (u *UI) rowDelete(del *widget.Clickable) layout.Widget {
	return u.smallIcon(del, closeIcon, &colFail, true)
}

func (u *UI) dotEnvPane(gtx C) D {
	s := u.envs
	d := s.dot
	if d == nil {
		return u.para(fsBody, "Can't read .env: "+s.failed, colFail, font.Font{})(gtx)
	}
	if s.saveBtn.Clicked(gtx) {
		u.saveDotEnv(false)
	}
	if s.viewTable.Clicked(gtx) {
		u.setRaw(false)
	}
	if s.viewRaw.Clicked(gtx) {
		u.setRaw(true)
	}
	path, label := u.dotEnvPath(), "Save"
	if !d.exists {
		path, label = "No .env file yet. Create writes "+path, "Create"
	}
	title, dirty := ".env", s.dirty()
	if dirty {
		title += "  •"
	}
	gtx.Constraints.Min = gtx.Constraints.Max
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, u.label(fsTitle, title, colFg, boldFont)),
				layout.Rigid(u.tabButton(&s.viewTable, "Table", d.doc != nil)),
				layout.Rigid(u.tabButton(&s.viewRaw, "Raw", d.doc == nil)),
				layout.Rigid(gap(14)),
				layout.Rigid(u.button(&s.saveBtn, label, true, dirty || !d.exists)),
			)
		}),
		layout.Rigid(vgap(4)),
		layout.Rigid(u.label(fsSmall, path, colMuted, font.Font{})),
		layout.Rigid(vgap(8)),
		layout.Flexed(1, func(gtx C) D {
			if d.doc == nil {
				return u.code(gtx, &d.text, "API_KEY=…", langNone)
			}
			return u.dotTable(gtx, d)
		}),
	)
}

func (u *UI) dotTable(gtx C, d *dotDraft) D {
	s := u.envs
	if s.addBtn.Clicked(gtx) {
		d.doc.add()
		s.rows.ScrollTo(len(d.doc.rows()))
	}
	for _, r := range d.doc.rows() {
		if r.del.Clicked(gtx) {
			d.doc.remove(r)
			break
		}
	}
	rows := d.doc.rows()
	secrets, twice := false, false
	seen := map[string]bool{}
	for _, r := range rows {
		name := r.key.Text()
		secrets = secrets || dotSecret(name, r.val.Text())
		if r.on.Value && name != "" {
			twice = twice || seen[name]
			seen[name] = true
		}
	}
	_, problem := d.current()
	head := func(t string) layout.Widget { return u.label(fsCaption, t, colMuted, boldFont) }
	note := func(t string, col color.NRGBA) layout.Widget {
		return func(gtx C) D {
			return layout.Inset{Top: 6}.Layout(gtx, u.para(fsSmall, t, col, font.Font{}))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx C) D {
			return varColumns(gtx, head("ON"), head("NAME"), head("VALUE"), nil, func(C) D { return D{} })
		}),
		layout.Rigid(vgap(headGap)),
		layout.Flexed(1, func(gtx C) D {
			return material.List(u.th, &s.rows).Layout(gtx, len(rows)+1, func(gtx C, i int) D {
				if i >= len(rows) {
					gtx.Constraints.Min = image.Point{}
					return u.addBelow(&s.addBtn, "Add variable")(gtx)
				}
				r := rows[i]
				return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
					r.val.Mask = 0
					if !s.reveal.Value && dotSecret(r.key.Text(), r.val.Text()) {
						r.val.Mask = '•'
					}
					return varColumns(gtx, u.rowBox(&r.on),
						func(gtx C) D { return u.input(gtx, &r.key, "name") },
						func(gtx C) D { return u.input(gtx, &r.val, "value") },
						nil, u.rowDelete(&r.del))
				})
			})
		}),
		layout.Rigid(func(gtx C) D {
			if !secrets {
				return D{}
			}
			return layout.Inset{Top: 8}.Layout(gtx, u.check(&s.reveal, "Show secret values"))
		}),
		layout.Rigid(func(gtx C) D {
			switch {
			case problem != nil:
				return note("Can't save yet: "+problem.Error(), colFail)(gtx)
			case twice:
				return note("A name appears more than once: the last one wins.", colWarn)(gtx)
			}
			return note("A variable that is off is kept in the file as a comment.", colMuted)(gtx)
		}),
	)
}
