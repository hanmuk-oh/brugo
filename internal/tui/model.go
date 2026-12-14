// Package tui is brugo's terminal interface: the same engine as the desktop app, drawn with
// Bubble Tea.
package tui

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	zone "github.com/lrstanley/bubblezone/v2"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

type focus int

const (
	focusTree focus = iota
	focusURL
	focusEditor
	focusResp
	focusCount
)

var (
	methods    = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}
	bodyModes  = []string{"none", "json", "text", "xml", "sparql", "formUrlEncoded", "multipartForm", "file"}
	respTabs   = []string{"Body", "Headers", "Tests", "Log"}
	lineBudget = 2000 // lines of a response that are drawn
)

// doc is one opened request; it keeps unsaved edits while another one is shown.
type doc struct {
	item             map[string]any
	f, synced, saved fields
	bodies, auths    map[string]string // text typed per body and auth mode
	disk             fields            // the file as last read or written
	kept             bool              // restored from the last session, not saved since
}

func (d *doc) dirty() bool { return d.f != d.saved || d.kept }

type Model struct {
	eng *runner.Engine
	cfg *config.Config
	col *collection.Collection

	w, h   int
	envIdx int // -1: no environment
	tagIndex
	filter    collection.Filter
	filtering *filterPanel // open
	sel, cur  string
	collapsed map[string]bool
	treeTop   int
	docs      map[string]*doc

	focus  focus
	reqTab string
	resTab int
	url    textinput.Model
	ta     textarea.Model

	modalInput textinput.Model
	resp       viewport.Model

	running string // request being sent
	stop    runner.Canceler
	results map[string]*runner.Result
	logs    map[string]string
	events  chan tea.Msg
	sse     map[string][]runner.ServerEvent // by request, the events of its last send

	modal        *modal
	checkUpdates bool
	drop         *dropdown
	pal          *palette
	screen       screen
	seen         string     // signature of the files as last looked at
	dock         *devScreen // the dev tools under the request, if open
	dockFocus    bool       // it takes the keys
	runState     taskState  // runner, response history

	pane     *settingsPane // settings shown instead of the request; nil: the request
	settings map[string]*settingsPane

	live  map[string]*liveStream // WebSocket connections by request
	conns int

	workspace, global string
	globals           []string
	status            string
	z                 *zone.Manager
	usage             string // memory and CPU, for the status line

	shell // tabs, layout, dragging, other collections

	ed    editor
	comp  *completion
	undos map[string]*edits
	tok   tokens
}

// New opens the collection at or above dir.
func New(eng *runner.Engine, cfg *config.Config, dir string) (*Model, error) {
	root, f, ok := collection.FindRoot(dir)
	if !ok {
		if root, f, ok = collection.FindRoot(cfg.Last); !ok || dir != "." {
			return nil, &noCollection{dir}
		}
	}
	m := &Model{
		eng: eng, cfg: cfg, reqTab: "Body",
		events: make(chan tea.Msg, 64),
		url:    textinput.New(), ta: textarea.New(), resp: viewport.New(),
		z: zone.New(),
	}
	m.url.Prompt = ""
	m.ta.Prompt, m.ta.ShowLineNumbers, m.ta.CharLimit, m.ta.MaxHeight, m.ta.MaxWidth = "", false, 0, 0, 0
	m.resp.SoftWrap = true
	m.applyPrefs()
	m.resize(100, 30)
	m.load(root, f)
	return m, nil
}

// load shows the collection at root, with nothing carried over from another one.
func (m *Model) load(root string, f collection.Format) {
	cfg, eng := m.cfg, m.eng
	m.col = collection.Load(root, f)
	m.envIdx, m.sel, m.cur, m.treeTop, m.status = -1, "", "", 0, ""
	m.collapsed, m.docs, m.live = map[string]bool{}, map[string]*doc{}, map[string]*liveStream{}
	m.results, m.logs = map[string]*runner.Result{}, map[string]string{}
	m.screen, m.drop, m.pane, m.filtering = nil, nil, nil, nil
	m.filter.Clear()
	m.settings = map[string]*settingsPane{}
	for _, want := range []string{"local", "dev", "development"} {
		if i := slices.IndexFunc(m.col.Envs, func(e string) bool { return strings.EqualFold(e, want) }); i >= 0 {
			m.envIdx = i
			break
		}
	}
	if m.envIdx < 0 && len(m.col.Envs) > 0 {
		m.envIdx = 0
	}
	if name, chosen := cfg.Envs[root]; chosen {
		if i := slices.Index(m.col.Envs, name); i >= 0 || name == "" {
			m.envIdx = i
		}
	}
	eng.Open(root, m.env())
	m.loadGlobals()
	cfg.Last = root
	m.recordRecent(root)
	m.saveConfig()
	m.showDoc()
	m.showResult()
	for _, n := range m.col.Nodes {
		if !n.IsDir {
			m.open(n.Rel)
			break
		}
	}
	m.arrive()
}

type noCollection struct{ dir string }

func (e *noCollection) Error() string {
	return "no opencollection.yml or bruno.json at or above " + e.dir
}

func (m *Model) saveConfig() {
	if err := m.cfg.Save(); err != nil {
		m.status = "Couldn't save settings: " + err.Error()
	}
}

func (m *Model) env() string {
	if m.envIdx < 0 || m.envIdx >= len(m.col.Envs) {
		return ""
	}
	return m.col.Envs[m.envIdx]
}

func (m *Model) setEnv(i int) {
	m.envIdx = i
	m.eng.SetEnv(m.env())
	m.cfg.Envs[m.col.Root] = m.env()
	m.saveConfig()
}

// ---------------------------------------------------------------- tree

func (m *Model) node(rel string) *collection.Node {
	for i := range m.col.Nodes {
		if m.col.Nodes[i].Rel == rel {
			return &m.col.Nodes[i]
		}
	}
	return nil
}

func (m *Model) visible() []collection.Node {
	if m.syncTags(); m.filter.Active() {
		return m.filtered()
	}
	var out []collection.Node
	for _, n := range m.col.Nodes {
		hidden := false
		for d := path.Dir(n.Rel); d != "." && d != "/"; d = path.Dir(d) {
			hidden = hidden || m.collapsed[d]
		}
		if !hidden {
			out = append(out, n)
		}
	}
	return out
}

func (m *Model) move(delta int) {
	vis := m.visible()
	if len(vis) == 0 {
		return
	}
	i := slices.IndexFunc(vis, func(n collection.Node) bool { return n.Rel == m.sel })
	// The collection's name sits above the first row.
	if delta < 0 && i <= 0 {
		m.showSettings("")
		return
	}
	i = min(max(i+delta, 0), len(vis)-1)
	m.pick(vis[i].Rel)
}

// pick puts the tree cursor on rel and shows it: a request, or a folder's settings.
func (m *Model) pick(rel string) {
	m.sel = rel
	if n := m.node(rel); n != nil && n.IsDir {
		m.showSettings(rel)
	} else if n != nil {
		m.open(rel)
	}
}

// reloadAll rereads everything, keeping unsaved edits.
func (m *Model) reloadAll() {
	m.commit()
	pane := m.pane
	m.reload()
	m.loadGlobals()
	for rel, d := range m.docs {
		if !d.dirty() {
			delete(m.docs, rel)
		}
	}
	if m.cur != "" {
		m.open(m.cur)
	}
	if pane != nil {
		m.reshowSettings(pane)
	}
	m.status = "Reloaded from disk"
	for rel, d := range m.docs {
		if d.dirty() && m.node(rel) == nil {
			m.status = clean(rel) + " is gone from disk; its unsaved changes are kept"
		}
	}
}

func (m *Model) reload() {
	m.col = collection.Load(m.col.Root, m.col.Format)
	m.envIdx = min(m.envIdx, len(m.col.Envs)-1)
	if m.cur != "" && m.node(m.cur) == nil {
		// Unsaved edits wait for the file to come back.
		if d := m.docs[m.cur]; d != nil && d.dirty() {
			m.status = clean(m.cur) + " is gone from disk; its unsaved changes are kept"
		} else {
			delete(m.docs, m.cur)
		}
		m.cur = ""
		m.showDoc()
	}
}

// ---------------------------------------------------------------- documents

func (m *Model) doc() *doc { return m.docs[m.cur] }

func (m *Model) read(rel string) (*doc, error) {
	out, err := m.eng.Call("readItem", map[string]any{"path": rel})
	if err != nil {
		return nil, err
	}
	item := mapOf(out, "item")
	f := loadFields(item)
	return &doc{item: item, f: f, synced: f, saved: f, disk: f, bodies: map[string]string{}, auths: map[string]string{}}, nil
}

func (m *Model) open(rel string) {
	m.commit()
	m.keepPage()
	m.sel, m.pane = rel, nil
	if d := m.docs[rel]; d == nil || !d.dirty() {
		d, err := m.read(rel)
		if err != nil {
			m.status = err.Error()
			return
		}
		m.applyDraft(rel, d)
		m.docs[rel] = d
	}
	m.cur = rel
	m.showDoc()
	m.showResult()
}

func (m *Model) tabs() []string {
	t := []string{"Params", "Headers", "Body", "Auth", "Vars", "Assert", "Pre", "Post", "Tests", "Docs", "Settings"}
	if d := m.doc(); d != nil && d.f.BodyMode == "graphql" {
		t = slices.Insert(t, 3, "GqlVars")
	}
	return t
}

// field is the text the text area edits; nil when the tab is a table, a form or empty.
func (m *Model) field() *string {
	if _, _, ok := m.tableShape(); ok && !m.ed.bulk {
		return nil
	}
	return m.tabText()
}

// showDoc fills the URL box and the editor from the current document.
func (m *Model) showDoc() {
	d := m.doc()
	if d == nil {
		m.url.SetValue("")
		m.ta.SetValue("")
		return
	}
	if !slices.Contains(m.tabs(), m.reqTab) {
		m.reqTab = "Body"
	}
	m.url.SetValue(d.f.URL)
	m.showField()
}

func (m *Model) showField() {
	s := ""
	if p := m.field(); p != nil {
		s = *p
	}
	m.ta.SetValue(clean(s))
	m.ta.MoveToBegin()
}

// commit takes what is in the URL box and the editor into the document.
func (m *Model) commit() {
	d := m.doc()
	if d == nil {
		return
	}
	d.f.URL = m.url.Value()
	// The editor shows tabs as spaces; only a real edit may write that back.
	if p := m.field(); p != nil && m.ta.Value() != clean(*p) {
		*p = m.ta.Value()
	}
	d.f.sync(d.synced)
	d.synced = d.f
}

func (m *Model) setTab(t string) {
	m.commit()
	m.reqTab = t
	m.showDoc()
}

// modes lists what the body or auth type of the current tab can be, and what it is.
func (m *Model) modes() ([]string, string) {
	d := m.doc()
	switch {
	case d == nil:
	case m.reqTab == "Auth":
		return authModes(), d.f.AuthMode
	case m.reqTab == "Body" && d.f.BodyMode != "graphql" && d.f.BodyMode != "ws" && d.f.BodyMode != "grpc":
		return bodyModes, d.f.BodyMode
	case m.reqTab == "Vars" && m.ed.varsPost:
		return varsModes, varsModes[1]
	case m.reqTab == "Vars":
		return varsModes, varsModes[0]
	}
	return nil, ""
}

// setMode changes the body type, auth type or kind of variables, whichever the tab shows.
func (m *Model) setMode(mode string) {
	d := m.doc()
	if d == nil {
		return
	}
	m.commit()
	req := mapOf(d.item, "request")
	switch m.reqTab {
	case "Vars":
		m.ed.varsPost = mode == varsModes[1]
	case "Body":
		d.bodies[d.f.BodyMode] = d.f.Body
		d.f.BodyMode = mode
		text, ok := d.bodies[mode]
		if !ok {
			text = bodyText(mapOf(req, "body"), mode)
		}
		d.f.Body = text
	case "Auth":
		d.auths[d.f.AuthMode] = d.f.Auth
		d.f.AuthMode = mode
		text, ok := d.auths[mode]
		if !ok {
			text = authText(mapOf(req, "auth"), mode)
		}
		d.f.Auth = text
	}
	d.synced = d.f
	m.showDoc()
}

var (
	bruTag = regexp.MustCompile(`^[\p{L}\p{N}_-]+$`)
	ymlTag = regexp.MustCompile(`^[\p{L}\p{N}_-](?:[\p{L}\p{N}_\s-]*[\p{L}\p{N}_-])?$`)
)

func (m *Model) save(rel string) bool {
	m.commit()
	d := m.docs[rel]
	if d == nil || !d.dirty() || m.node(rel) == nil {
		return true
	}
	// A file changed or broken outside is only overwritten after a yes.
	if now, err := m.read(rel); err != nil || now.f != d.disk {
		m.confirm(clean("\""+m.node(rel).Name+"\" changed on disk. Overwrite it with what is here?"), func() tea.Cmd {
			if err == nil {
				d.disk = now.f
				m.save(rel)
				return nil
			}
			m.write(rel, d)
			return nil
		})
		m.status = "Not saved: the file changed on disk"
		return false
	}
	return m.write(rel, d)
}

// write puts the request into its file.
func (m *Model) write(rel string, d *doc) bool {
	if d.f.Tags != d.saved.Tags { // the Bruno app's rules: .bru tags can't hold spaces
		re := ymlTag
		if m.col.Format == collection.Bru {
			re = bruTag
		}
		for _, t := range tagList(d.f.Tags) {
			if !re.MatchString(t) {
				m.status = "Save failed: tags use letters, numbers, - and _ (not \"" + clean(t) + "\")"
				return false
			}
		}
	}
	item := d.f.apply(d.item)
	if _, err := m.eng.Call("writeItem", map[string]any{"path": rel, "item": item}); err != nil {
		m.status = "Save failed: " + err.Error()
		return false
	}
	d.item, d.saved = item, d.f
	m.written(rel, d)
	m.status = "Saved"
	m.reload()
	return true
}

func (m *Model) dirtyCount() int {
	n := 0
	for _, d := range m.docs {
		if d.dirty() {
			n++
		}
	}
	for _, l := range m.live {
		if l.dirty() {
			n++
		}
	}
	return n + m.dirtySettings() + m.stashedDirty()
}

// ---------------------------------------------------------------- file operations

// folder is where a new item goes: the selected folder, or the selected request's.
func (m *Model) folder() string {
	n := m.node(m.sel)
	switch {
	case n == nil:
		return ""
	case n.IsDir:
		return n.Rel
	case path.Dir(n.Rel) == ".":
		return ""
	}
	return path.Dir(n.Rel)
}

func (m *Model) create(op, dir, name string) {
	m.createItem(op, map[string]any{"dir": dir, "name": name})
}

func (m *Model) createItem(op string, args map[string]any) {
	dir := str(args["dir"])
	out, err := m.eng.Call(op, args)
	if err != nil {
		m.status = err.Error()
		return
	}
	delete(m.collapsed, dir)
	m.reload()
	rel := str(out["path"])
	delete(m.docs, rel)
	m.pick(rel)
}

func under(rel, dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") }

func (m *Model) rename(rel, name string) {
	for r := range m.docs {
		if under(r, rel) && !m.save(r) {
			return
		}
	}
	if !m.saveSettingsUnder(rel) {
		return
	}
	for r, l := range m.live { // renaming ends a connection; keep what was typed for it
		if under(r, rel) && l.dirty() {
			m.saveMessage(l)
		}
	}
	out, err := m.eng.Call("rename", map[string]any{"path": rel, "name": name})
	if err != nil {
		m.status = err.Error()
		return
	}
	to, cur := str(out["path"]), m.cur
	if to == rel { // the same file: the response and the connection stay
		if d := m.docs[rel]; d != nil && !d.dirty() {
			delete(m.docs, rel)
		}
		m.reload()
		if cur == rel {
			m.open(rel)
		}
		return
	}
	m.moveHistory(rel, to)
	m.renamePages(rel, to)
	m.forget(rel)
	m.reload()
	m.sel = to
	if under(cur, rel) {
		m.open(to + strings.TrimPrefix(cur, rel))
		m.sel = to
	}
	if n := m.node(to); n != nil && n.IsDir {
		m.showSettings(to)
	}
}

func (m *Model) forget(rel string) {
	m.forgetSettings(rel)
	m.dropStreams(rel)
	m.dropPages(rel)
	for r := range m.docs {
		if under(r, rel) {
			delete(m.docs, r)
			delete(m.results, r)
		}
	}
	if under(m.cur, rel) {
		m.cur = ""
		m.showDoc()
		m.showResult()
	}
}

func (m *Model) remove(rel string) {
	if _, err := m.eng.Call("delete", map[string]any{"path": rel}); err != nil {
		m.status = err.Error()
		return
	}
	m.dropHistory(rel)
	m.forget(rel)
	m.reload()
	m.sel = m.cur
}

// ---------------------------------------------------------------- running

type resultMsg struct {
	rel string
	r   *runner.Result
}
type doneMsg struct {
	rel string
	d   runner.Done
}

func (m *Model) listen() tea.Cmd { return func() tea.Msg { return <-m.events } }

func (m *Model) send(prompts map[string]string) {
	if m.running != "" {
		m.status = "Still sending (Esc cancels)"
		return
	}
	d := m.doc()
	if d == nil {
		return
	}
	if m.runState.running() {
		m.status = "A run is in progress"
		return
	}
	m.commit()
	rel := m.cur
	m.pin(rel)
	if m.isStream(rel) {
		m.sendStream()
		return
	}
	var draft map[string]any
	if d.dirty() {
		draft = d.f.apply(d.item)
	}
	m.running, m.status = rel, ""
	events := m.events
	delete(m.sse, rel)
	m.eng.OnServerEvent(func(r string, ev runner.ServerEvent) { events <- sseMsg{r, ev} })
	m.stop = m.eng.RunPrompted(rel, false, draft, prompts,
		func(r string, res *runner.Result) { events <- resultMsg{r, res} },
		func(done runner.Done) { events <- doneMsg{rel, done} })
	m.showResult()
}

func (m *Model) finish(msg doneMsg) {
	m.running, m.stop = "", nil
	m.logs[msg.rel] = msg.d.Log
	if m.results[msg.rel] == nil {
		m.status = msg.d.Summary
	}
	if len(msg.d.Prompts) > 0 && msg.rel == m.cur {
		m.askPrompts(msg.d.Prompts, map[string]string{})
	}
	m.showResult()
}

func (m *Model) got(msg resultMsg) {
	m.keepResponse(msg.rel, msg.r)
	msg.r.Bytes, msg.r.Raw = nil, ""
	m.results[msg.rel] = msg.r
	// Only the response on screen is kept whole.
	for rel, r := range m.results {
		if rel != msg.rel && len(r.Body) > 64<<10 {
			r.Body = strings.Clone(r.Body[:64<<10]) + "\n… (send again for the whole body)"
		}
	}
	m.showResult()
}
