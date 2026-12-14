// Package ui is the Gio front-end. It only redraws on input, while a run is in flight,
// or when a run finishes.
package ui

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/config"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

type (
	C = layout.Context
	D = layout.Dimensions
)

type Tab int

const (
	TabBody Tab = iota
	TabHeaders
	TabLog
	TabVars
	TabTimeline
	TabTests
	TabHistory
)

var (
	monoFont   = font.Font{Typeface: codeFaces}
	boldFont   = font.Font{Weight: font.Bold}
	cjkFontsAt = []string{
		"~/.local/share/fonts/NotoSansKR.ttf",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/nanum/NanumGothic.ttf",
		"/mnt/c/Windows/Fonts/malgun.ttf",
		"C:/Windows/Fonts/malgun.ttf",
	}
)

func rgb(c uint32) color.NRGBA {
	return color.NRGBA{R: uint8(c >> 16), G: uint8(c >> 8), B: uint8(c), A: 0xff}
}

func methodColor(m string) color.NRGBA {
	switch m {
	case "GET":
		return colPass
	case "POST":
		return colWarn
	case "PUT":
		return colPut
	case "PATCH":
		return colPatch
	case "DELETE":
		return colFail
	case "WS":
		return colPatch
	}
	return colCyan
}

func statusColor(s int) color.NRGBA {
	switch {
	case s >= 200 && s < 300:
		return colPass
	case s >= 300 && s < 400:
		return colCyan
	case s >= 400 && s < 500:
		return colWarn
	}
	return colFail
}

// themeFaces are the faces of the last theme made, to make its shaper again from.
var themeFaces []font.FontFace

func newShaper(faces []font.FontFace) *text.Shaper {
	return text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
}

// resetShaper drops the layouts and glyph outlines the shaper has kept; what is drawn again is
// shaped again. It is reset where it is, because editors hold on to the pointer: a new one would
// leave the old alive in every editor that isn't on screen.
func (u *UI) resetShaper() {
	*u.th.Shaper = *newShaper(themeFaces)
	clear(u.extra.find.shaped)
	u.extra.find.shapedBytes = 0
}

// NewTheme builds a theme in the current colours with Go fonts plus a Korean/CJK fallback face if one is installed.
func NewTheme() *material.Theme {
	faces := gofont.Collection()
	win := windowsFonts()
	faces = append(faces, win...)
	home, _ := os.UserHomeDir()
	for _, p := range cjkFontsAt {
		if len(win) > 0 && strings.HasSuffix(p, "malgun.ttf") {
			continue // loaded already
		}
		if extra, err := loadFonts(strings.Replace(p, "~", home, 1)); err == nil {
			faces = append(faces, extra...)
			break
		}
	}
	th := material.NewTheme()
	themeFaces = faces
	th.Shaper = newShaper(faces)
	th.Palette = materialColors()
	th.TextSize = fsBody
	th.Face = uiFaces
	return th
}

type UI struct {
	th         *material.Theme
	cfg        *config.Config
	invalidate func()

	col       *collection.Collection
	openError string

	collapsed map[string]bool
	selected  string
	envIdx    int // -1 = no environment
	results   map[string]*runner.Result
	engine    *runner.Engine
	run       runner.Canceler
	runLabel  string
	runStart  time.Time
	events    chan func()
	pending   int           // file operations in flight
	opTail    chan struct{} // last queued file operation
	modal     *modal
	popup     *popup
	mouse     image.Point // last pointer position in the window
	drag      *dragState
	blankTag  bool

	addItemBtn  widget.Clickable // the sidebar's +
	side        split            // sidebar | open tabs
	engineInfo  engineView
	runtimeVars varsView

	envs      *envScreen    // the environment editor, if open
	runs      *runnerScreen // the Runner screen, kept while closed
	loads     *loadScreen   // the load test screen, kept while closed
	dotEnvBtn widget.Clickable

	pages                      []*page // open tabs
	live                       []*page // tabs with a connection up
	strip, sectionStrip        hstrip  // open tabs, request sections
	respStrip                  hstrip  // response tabs
	bars                       edMap[widget.Scrollbar]
	sectionBtns                [16]widget.Clickable
	saveBtn, layoutBtn, colBtn widget.Clickable
	split                      split
	gqlSplit                   split
	create                     newKind
	spans                      edMap[highlighted]
	resp                       respView
	complete                   completer
	hovers                     edMap[varHover] // {{variables}} of each editor
	tip                        [3]string       // last variable tooltip: name, value, source
	rowHover                   gesture.Hover   // over the response's summary line
	msgHover                   gesture.Hover   // over the status bar's message
	engineWidth                int             // room for the engine's name in the status bar
	winSize                    image.Point
	tokens                     tokenState           // OAuth 2.0 tokens
	gql                        map[string]*gqlState // schemas, by page
	tabDrag                    tabDrag
	frame                      windowFrame
	find                       editorFind
	tabView                    textView  // headers, log and variables of a response
	dotEnv                     bool      // the collection has a .env file
	dotEnvSeen                 time.Time // when that was last looked at
	dotEnvOf                   string    // for which collection
	ctrlDown                   bool      // for Ctrl+wheel zoom
	zoomBtn                    widget.Clickable
	tabMove                    *[2]int // a tab dropped this frame: from, to
	palette                    *palette
	promptValues               map[string]string
	restore                    map[string]sessionPage
	extra                      respExtra
	prettyBtn, rawBtn          widget.Clickable
	treeTag, treeFocused       bool
	runDone                    chan struct{}
	summary                    string
	log                        string
	vars                       map[string]any
	tab                        Tab

	filter widget.Editor
	tagIndex
	filterUI
	sseUI
	tree       widget.List
	rows       map[string]*treeRow
	workspace  string // Bruno workspace providing global environments
	globalEnvs []string
	globalIdx  int // -1 = none
	globalDD   dropdown
	colDD      dropdown
	newBtn     widget.Clickable
	openDlg    widget.Clickable
	dialog     *dialog // the file browser window, if open
	hwnd       uintptr // main window handle (Windows), owner of native dialogs
	picking    bool    // a native folder dialog is up
	gen        int     // bumped on Open so results of an older run are ignored
	runAllBtn  widget.Clickable
	moreBtn    widget.Clickable
	cancelBtn  widget.Clickable
	sendBtn    widget.Clickable
	copyBtn    widget.Clickable
	tabBtns    [7]widget.Clickable
	content    widget.List
	checks     widget.List

	git        gitState                             // the collection's repository (git*.go)
	mgr        manager                              // collections and workspaces
	pathPicker func(folder bool, done func(string)) // replaces the file dialog (tests)
	frameCount int                                  // frames drawn
	rest       rester
	bodies     bodyStore // response bodies, on disk but for the shown one
	tools      toolState // preferences, cookies and devtools
}

// New creates the UI and tries to open the collection at or above start.
// invalidate is called from background goroutines to request a redraw.
func New(th *material.Theme, engine *runner.Engine, start string, invalidate func(), cfg *config.Config) *UI {
	if cfg == nil {
		cfg = config.Load("") // in memory only
	}
	u := &UI{
		th:         th,
		cfg:        cfg,
		invalidate: invalidate,
		engine:     engine,
		collapsed:  map[string]bool{},
		results:    map[string]*runner.Result{},
		rows:       map[string]*treeRow{},
		events:     make(chan func(), 4096),
		envIdx:     -1,
		globalIdx:  -1,
	}
	u.filter.SingleLine = true
	u.bars = edMap[widget.Scrollbar]{}
	u.promptValues = map[string]string{}
	u.spans = edMap[highlighted]{}
	u.hovers = edMap[varHover]{}
	u.gql = map[string]*gqlState{}
	u.remember(&u.gqlSplit, "graphql", 0.65)
	u.split.keep = func() {
		u.cfg.Split = u.split.ratio
		u.saveConfig()
	}
	u.side.gap, u.side.width = 1, 320
	if cfg.Sidebar > 0 {
		u.side.width = unit.Dp(cfg.Sidebar)
	}
	u.side.keep = func() {
		u.cfg.Sidebar = int(u.side.width + 0.5)
		u.saveConfig()
	}
	u.tree.Axis = layout.Vertical
	u.content.Axis = layout.Vertical
	u.checks.Axis = layout.Vertical
	u.applyPrefs()
	go removeStaleBodies(os.TempDir())
	// Started from somewhere without a collection: reopen the last one.
	if _, _, here := collection.FindRoot(start); !here && start == "." && cfg.Last != "" {
		u.Open(cfg.Last)
	} else {
		u.Open(start)
	}
	if start == "." {
		u.openError = "" // nothing was asked for, so nothing failed
	}
	return u
}

// Title is the window title for the current state.
func (u *UI) Title() string {
	if u.col == nil {
		return "brugo"
	}
	return u.col.Name + " — brugo"
}

func (u *UI) Open(p string) {
	root, f, ok := collection.FindRoot(p)
	if !ok {
		u.openError = "No opencollection.yml or bruno.json at or above " + p
		u.summary = u.openError // visible when a collection is already open
		return
	}
	u.leave(root)
	if u.run != nil {
		u.run.Cancel()
		u.run = nil
	}
	u.gen++
	u.pages, u.pending, u.modal, u.popup, u.drag = nil, 0, nil, nil, nil
	u.envs, u.runs, u.loads = nil, nil, nil
	clear(u.spans)
	clear(u.hovers)
	u.resetTokens()
	clear(u.gql)
	u.tabDrag, u.tabMove = tabDrag{}, nil
	u.complete.vars, u.complete.secrets, u.complete.loaded, u.complete.key = nil, nil, false, ""
	u.filter.SetText("")
	u.picked.Clear()
	u.col = collection.Load(root, f)
	u.envIdx = defaultEnv(u.col.Envs)
	if name, chosen := u.cfg.Envs[root]; chosen {
		if i := slices.Index(u.col.Envs, name); i >= 0 || name == "" {
			u.envIdx = i
		}
	}
	u.cfg.Last = root
	u.selected = ""
	for _, n := range u.col.Nodes {
		if !n.IsDir {
			u.selected = n.Rel
			break
		}
	}
	u.results = map[string]*runner.Result{}
	u.collapsed = map[string]bool{}
	u.vars = nil
	u.summary, u.log, u.openError = "", "", ""
	u.engine.Open(u.col.Root, u.env())
	u.loadGlobalEnvs()
	u.arrive()
	u.saveConfig()
}

func (u *UI) setEnv(i int) {
	if i == u.envIdx {
		return
	}
	u.envIdx = i
	u.engine.SetEnv(u.env())
	if u.col != nil {
		u.cfg.Envs[u.col.Root] = u.env()
		u.saveConfig()
	}
}

// loadGlobalEnvs re-reads the workspace, keeping the selection by name.
func (u *UI) loadGlobalEnvs() {
	name := u.cfg.GlobalEnv
	var fallbacks []string
	ws := os.Getenv("BRUGO_WORKSPACE")
	if ws == "" {
		ws = u.cfg.Workspace
	}
	if ws != "" {
		fallbacks = []string{ws}
		u.workspace = collection.FindWorkspace(ws, nil)
	} else {
		fallbacks = collection.DefaultWorkspaces()
		u.workspace = collection.FindWorkspace(u.col.Root, fallbacks)
	}
	u.globalEnvs = collection.GlobalEnvs(u.workspace)
	u.globalIdx = slices.Index(u.globalEnvs, name)
	u.engine.SetGlobalEnv(u.workspace, u.globalEnv())
}

func (u *UI) globalEnv() string {
	if u.globalIdx < 0 || u.globalIdx >= len(u.globalEnvs) {
		return ""
	}
	return u.globalEnvs[u.globalIdx]
}

func (u *UI) setGlobalEnv(i int) {
	if i == u.globalIdx {
		return
	}
	u.globalIdx = i
	u.engine.SetGlobalEnv(u.workspace, u.globalEnv())
	u.cfg.GlobalEnv = u.globalEnv()
	u.saveConfig()
}

func (u *UI) saveConfig() {
	if err := u.cfg.Save(); err != nil {
		u.summary = "Couldn't save settings: " + err.Error()
	}
}

func defaultEnv(envs []string) int {
	for _, want := range []string{"local", "dev", "development"} {
		for i, e := range envs {
			if strings.EqualFold(e, want) {
				return i
			}
		}
	}
	if len(envs) > 0 {
		return 0
	}
	return -1
}

func (u *UI) env() string {
	if u.col == nil || u.envIdx < 0 || u.envIdx >= len(u.col.Envs) {
		return ""
	}
	return u.col.Envs[u.envIdx]
}

func (u *UI) node(rel string) *collection.Node {
	if u.col == nil {
		return nil
	}
	for i := range u.col.Nodes {
		if u.col.Nodes[i].Rel == rel {
			return &u.col.Nodes[i]
		}
	}
	return nil
}

func (u *UI) Select(rel string) { u.selected = rel }
func (u *UI) SetTab(t Tab)      { u.tab = t }
func (u *UI) Running() bool     { return u.run != nil }

func (u *UI) reload() {
	if u.col == nil {
		return
	}
	u.refresh("")
	if u.envIdx >= len(u.col.Envs) {
		u.envIdx = defaultEnv(u.col.Envs)
	}
	u.engine.SetEnv(u.env())
	u.loadGlobalEnvs()
	u.prunePages()
	u.checkDisk()
	u.checkEnvDisk()
	u.summary = "Reloaded from disk"
}

// Focus picks up edits made in other programs when the window becomes active again.
func (u *UI) Focus() {
	if u.col != nil && u.run == nil && u.drag == nil {
		u.refresh("")
		u.prunePages()
		u.checkDisk()
		u.checkEnvDisk()
	}
}

// openGuarded is Open for user actions: the collection joins the active workspace, and one that
// is already showing is left alone. Each collection keeps its tabs and unsaved edits.
func (u *UI) openGuarded(path string) {
	u.envGuard(func() {
		if root, _, ok := collection.FindRoot(path); ok {
			u.join(root)
			if u.col != nil && u.col.Root == root {
				return
			}
		}
		u.Open(path)
	})
}

// post queues a state change from a background goroutine and wakes the UI.
func (u *UI) post(f func()) {
	u.events <- f
	if u.invalidate != nil {
		u.invalidate()
	}
}

func (u *UI) drain() {
	for {
		select {
		case f := <-u.events:
			f()
		default:
			return
		}
	}
}

// Run starts the request target. A folder, or "" for the whole collection (recursive), opens
// the Runner screen instead.
func (u *UI) Run(target string, recursive bool) {
	if recursive {
		u.openRunner(target)
		return
	}
	if n := u.node(target); n != nil && streamMethod(n.Method) {
		u.streamSend(target)
		return
	}
	u.runWith(target, recursive, nil)
}

func (u *UI) runWith(target string, recursive bool, prompts map[string]string) {
	if u.col == nil || u.run != nil {
		return
	}
	u.runLabel = u.col.Name
	if n := u.node(target); n != nil {
		u.runLabel = n.Name
	}
	u.runStart = time.Now()
	done := make(chan struct{})
	u.runDone = done
	gen := u.gen
	current := func(f func()) func() {
		return func() {
			if gen == u.gen {
				f()
			}
		}
	}
	var draft map[string]any
	if p := u.pageFor(target); !recursive && p != nil && p.draft != nil {
		if p.draft.refreshDirty(); p.draft.dirty {
			draft = p.draft.applyCopy()
		}
	}
	if recursive {
		u.sse = nil
	} else {
		delete(u.sse, target)
		u.sseRaw = false
	}
	u.engine.OnServerEvent(func(rel string, ev runner.ServerEvent) { u.post(current(func() { u.gotEvent(rel, ev) })) })
	u.run = u.engine.RunPrompted(target, recursive, draft, prompts,
		func(rel string, r *runner.Result) { u.post(current(func() { u.gotResult(rel, r) })) },
		func(d runner.Done) {
			u.post(current(func() {
				u.finish(d)
				if len(d.Prompts) > 0 {
					u.summary = ""
					u.askPrompts(d.Prompts, func(v map[string]string) { u.runWith(target, recursive, v) })
				}
			}))
			close(done)
		})
}

// WaitRun blocks until the in-flight run finishes (used for headless snapshots).
func (u *UI) WaitRun() {
	// Events are taken while waiting: a long run would otherwise fill the queue and stall.
	for waiting := u.runDone != nil; waiting; {
		select {
		case f := <-u.events:
			f()
		case <-u.runDone:
			waiting = false
		}
	}
	u.drain()
}

func (u *UI) finish(d runner.Done) {
	u.run = nil
	u.summary = fmt.Sprintf("%s · %d ms", d.Summary, d.Wall.Milliseconds())
	u.log = d.Log
	if d.Vars != nil {
		u.vars = d.Vars
	}
	if len(d.Results) == 0 {
		u.tab = TabLog
	} else if u.tab == TabLog {
		u.tab = TabBody
	}
}

func (u *UI) runSelected() {
	if u.selected == collectionSel {
		u.Run("", true)
	} else if n := u.node(u.selected); n != nil {
		u.Run(n.Rel, n.IsDir)
	}
}

// visible returns node indices to show, honouring collapsed folders and the filter.
func (u *UI) visible() []int {
	if u.col == nil {
		return nil
	}
	f := strings.TrimSpace(u.filter.Text())
	query := collection.ParseQuery(f, u.tagNames)
	var out []int
	filtering := u.filtering()
	for i, n := range u.col.Nodes {
		if filtering {
			if !n.IsDir && query.Match(n, u.tags[n.Rel]) && u.picked.Match(n, u.tags[n.Rel]) {
				out = append(out, i)
			}
			continue
		}
		hidden := false
		for d := path.Dir(n.Rel); d != "." && d != "/"; d = path.Dir(d) {
			if u.collapsed[d] {
				hidden = true
				break
			}
		}
		if !hidden {
			out = append(out, i)
		}
	}
	return out
}

func (u *UI) moveSelection(delta int) {
	vis := u.visible()
	if len(vis) == 0 {
		return
	}
	cur := -1
	for i, idx := range vis {
		if u.col.Nodes[idx].Rel == u.selected {
			cur = i
		}
	}
	next := 0
	if cur >= 0 {
		next = min(max(cur+delta, 0), len(vis)-1)
	}
	u.selected = u.col.Nodes[vis[next]].Rel
}

// ---------------------------------------------------------------- layout

func (u *UI) Layout(gtx C) D {
	u.sweepEditors()
	u.rest.drawn()
	u.drain()
	u.manage()
	u.streamSweep()
	u.applyZoom(&gtx)
	scaleText(&gtx)
	if u.run != nil || u.engine.Status() == "starting engine…" {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(100 * time.Millisecond)})
	}
	u.completionKeys(gtx) // first: the open list takes keys away from editors and shortcuts
	u.findKeys(gtx)
	// Global shortcuts aren't listened for under a dialog, so closing one needs another frame.
	covered := u.modal != nil || u.palette != nil
	defer func() {
		if covered != (u.modal != nil || u.palette != nil) {
			gtx.Execute(op.InvalidateCmd{})
		}
	}()
	u.zoomKeys(gtx)
	u.engineKeys(gtx) // before shortcuts: Esc closes the engine popup first
	u.varsKeys(gtx)
	u.shortcuts(gtx)
	// The sidebar can hold the keyboard so arrows and Del act on the tree.
	event.Op(gtx.Ops, &u.treeTag)
	gtx.Event(key.FocusFilter{Target: &u.treeTag})
	if !u.treeFocused {
		u.treeFocused = true
		gtx.Execute(key.FocusCmd{Tag: &u.treeTag})
	}
	fill(gtx, colBg)
	u.trackMouse(gtx)
	defer u.mouseArea(gtx) // deferred first, so it is drawn last
	u.complete.show = false
	defer u.layoutCompletion(gtx) // after every editor, to find the caret of the focused one
	defer u.zoomWheel(gtx)
	defer u.windowButtons(gtx)
	defer u.layoutModal(gtx)
	defer u.layoutPalette(gtx)
	defer u.layoutPopup(gtx)
	defer u.layoutEngine(gtx)
	defer u.layoutVars(gtx)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(u.titleBar),
		layout.Rigid(hline),
		layout.Flexed(1, u.withDevtools(func(gtx C) D {
			if u.tools.screen != screenNone {
				return u.toolScreen(gtx)
			}
			if u.col == nil {
				return u.welcome(gtx)
			}
			if u.loadShown() {
				return u.loadView(gtx)
			}
			if u.gitShown() {
				return u.gitScreen(gtx)
			}
			if u.envs != nil {
				return u.envEditor(gtx)
			}
			if u.runnerShown() {
				return u.runnerView(gtx)
			}
			return u.side.layout(gtx, false, u.sidebar, u.detail)
		})),
		layout.Rigid(hline),
		layout.Rigid(u.statusBar),
	)
}

func (u *UI) shortcuts(gtx C) {
	if u.modal != nil || u.palette != nil { // the dialog has the keyboard
		return
	}
	for {
		ev, ok := gtx.Event(
			key.Filter{Name: "P", Required: key.ModShortcut | key.ModShift},
			key.Filter{Name: "P", Required: key.ModShortcut},
			key.Filter{Name: "K", Required: key.ModShortcut},
		)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			u.openPalette(e.Modifiers.Contain(key.ModShift))
			return
		}
	}
	if u.tools.screen != screenNone {
		u.toolShortcuts(gtx)
		return
	}
	if u.gitShown() {
		u.gitShortcuts(gtx)
		return
	}
	if u.loadShown() {
		u.loadShortcuts(gtx)
		return
	}
	if u.envs != nil {
		u.envShortcuts(gtx)
		return
	}
	if u.runnerShown() {
		u.runnerShortcuts(gtx)
		return
	}
	filters := []event.Filter{
		key.Filter{Name: key.NameReturn, Required: key.ModShortcut, Optional: key.ModShift},
		key.Filter{Name: key.NameEscape},
		key.Filter{Name: key.NameF5},
		key.Filter{Name: "F", Required: key.ModShortcut},
		key.Filter{Name: "F", Required: key.ModShortcut | key.ModShift},
		key.Filter{Name: "S", Required: key.ModShortcut},
		key.Filter{Name: "W", Required: key.ModShortcut},
	}
	for _, f := range u.treeKeys() {
		filters = append(filters, f)
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		switch {
		case e.Name == key.NameReturn && e.Modifiers.Contain(key.ModShift):
			u.Run("", true)
		case e.Name == key.NameReturn:
			u.runSelected()
		case e.Name == key.NameEscape:
			if u.popup != nil {
				u.popup = nil
			} else if u.extra.find.open {
				u.extra.find.open = false
			} else if u.filterOpen {
				u.filterOpen = false
			} else if u.globalDD.open || u.colDD.open {
				u.globalDD.open, u.colDD.open = false, false
			} else if u.run != nil {
				u.run.Cancel()
			} else {
				u.streamEscape()
			}
		case e.Name == key.NameF2:
			u.renameItem(u.selected)
		case e.Name == key.NameDeleteForward:
			u.deleteItem(u.selected)
		case e.Name == key.NameF5:
			u.reload()
		case e.Name == "S":
			u.save(u.pageFor(u.selected))
		case e.Name == "W":
			if p := u.pageFor(u.selected); p != nil {
				u.closePage(p)
			}
		case e.Name == "F" && e.Modifiers.Contain(key.ModShift):
			u.openFind()
		case e.Name == "F":
			gtx.Execute(key.FocusCmd{Tag: &u.filter})
		case e.Name == key.NameUpArrow:
			u.moveSelection(-1)
		case e.Name == key.NameDownArrow:
			u.moveSelection(1)
		}
	}
}

func (u *UI) topBar(gtx C) D {
	if u.openDlg.Clicked(gtx) {
		u.browse(pickOpen)
	}
	if u.newBtn.Clicked(gtx) {
		u.browse(pickNew)
	}
	if u.runAllBtn.Clicked(gtx) {
		u.Run("", true)
	}
	if u.moreBtn.Clicked(gtx) {
		u.moreMenu()
	}
	if u.cancelBtn.Clicked(gtx) && u.run != nil {
		u.run.Cancel()
	}
	if u.col != nil && u.dotEnvBtn.Clicked(gtx) {
		if u.gitShown() {
			u.closeGit()
		}
		u.openEnvsAt(envDotEnv)
	}
	u.globalDD.footer, u.colDD.footer = "Edit environments…", "Edit environments…"
	u.globalDD.footerDo = func() { u.openEnvsAt(envGlobal) }
	u.colDD.footerDo = func() { u.openEnvsAt(envCollection) }

	// The background is painted to the bar's own height, which is known only after laying it out.
	m := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 9, Bottom: 9, Left: sp3, Right: sp3}.Layout(gtx, func(gtx C) D {
		if u.col == nil {
			gtx.Constraints.Min.Y = gtx.Dp(ctlH)
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(appIconMark),
				layout.Rigid(layout.Spacer{Width: sp2}.Layout), layout.Rigid(u.label(fsTitle, "brugo", colFg, boldFont)))
		}
		// A narrow window has tighter gaps, a shorter name and Run all as its icon alone.
		wide, apart, runAll := unit.Dp(18), unit.Dp(14), "Run all"
		if narrow(gtx, 760) {
			wide, apart, runAll = sp2, sp2, ""
		}
		nameW := unit.Dp(260)
		if runAll == "" {
			nameW = 130
		}
		items := []layout.FlexChild{
			layout.Rigid(appIconMark), layout.Rigid(layout.Spacer{Width: sp2}.Layout),
			layout.Rigid(func(gtx C) D {
				gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(nameW))
				if u.colBtn.Clicked(gtx) {
					u.selected = collectionSel
				}
				return u.colBtn.Layout(gtx, u.label(fsTitle, u.col.Name, colFg, boldFont))
			}),
			layout.Rigid(gap(apart)),
			layout.Rigid(u.button(&u.openDlg, "Open", false, true)),
			layout.Rigid(gap(6)),
			layout.Rigid(u.button(&u.newBtn, "New", false, true)),
			layout.Rigid(gap(wide)),
			layout.Rigid(u.push(&u.runAllBtn, runAll, btnStyle{lead: playIcon, tint: &colAccent}, true)),
			layout.Rigid(gap(6)),
			layout.Rigid(u.iconButton(&u.moreBtn, moreIcon)),
			layout.Rigid(gap(wide)),
			layout.Rigid(u.gitButton),
			layout.Rigid(gap(wide)),
		}
		if u.run != nil {
			items = append(items, layout.Rigid(u.button(&u.cancelBtn, "Cancel", false, true)))
		}
		items = append(items, layout.Flexed(1, u.envGroup))
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
	})
	call := m.Stop()
	paint.FillShape(gtx.Ops, colPanel, clip.Rect{Max: image.Pt(gtx.Constraints.Max.X, dims.Size.Y)}.Op())
	call.Add(gtx.Ops)
	return dims
}

// envGroup is the right end of the top bar: the two environment pickers, then .env. The .env
// button keeps its place at the very end; in a narrow window the pickers give way to it.
func (u *UI) envGroup(gtx C) D {
	width, height := gtx.Constraints.Max.X, gtx.Dp(ctlH)
	last := gtx.Dp(ctlH)
	room := max(width-last-gtx.Dp(sp2)-gtx.Dp(sp3), 0)
	// A picker is about 90dp besides the value it shows.
	value := unit.Dp(float32(room-gtx.Dp(sp2))/2/gtx.Metric.PxPerDp) - 90
	u.globalDD.valueWidth = min(max(value, 24), 130)
	// Where even that is too much, the captions go: the value has to stay readable.
	global, env, noGlobal, noEnv := "Global", "Env", "No global environment", "No environment"
	if value < 24 {
		global, env, noGlobal, noEnv = "", "", "No global", "No env"
		u.globalDD.valueWidth = min(max(unit.Dp(float32(room-gtx.Dp(sp2))/2/gtx.Metric.PxPerDp)-40, 24), 130)
	}
	u.colDD.valueWidth = u.globalDD.valueWidth

	g := gtx
	g.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	alone := room < gtx.Dp(150) // then only the collection's environment is offered
	if alone {
		u.colDD.valueWidth = min(max(unit.Dp(float32(room)/gtx.Metric.PxPerDp)-40, 24), 130)
	}
	pickers, dims := record(g, func(gtx C) D {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx C) D {
				if alone {
					return D{}
				}
				d, i, ok := u.dropdown(gtx, &u.globalDD, global, noGlobal, u.globalEnvs, u.globalIdx)
				if ok {
					u.setGlobalEnv(i)
				}
				return d
			}),
			layout.Rigid(func(gtx C) D {
				if alone {
					return D{}
				}
				return gap(sp2)(gtx)
			}),
			layout.Rigid(func(gtx C) D {
				d, i, ok := u.dropdown(gtx, &u.colDD, env, noEnv, u.col.Envs, u.envIdx)
				if ok {
					u.setEnv(i)
				}
				return d
			}),
		)
	})
	shown := min(dims.Size.X, room)
	left := width - last - gtx.Dp(sp2) - shown
	off := op.Offset(image.Pt(left, (height-dims.Size.Y)/2)).Push(gtx.Ops)
	area := clip.Rect{Max: image.Pt(shown, dims.Size.Y)}.Push(gtx.Ops)
	pickers.Add(gtx.Ops)
	area.Pop()
	off.Pop()

	off = op.Offset(image.Pt(width-last, 0)).Push(gtx.Ops)
	u.dotEnvButton(gtx)
	off.Pop()
	return D{Size: image.Pt(width, height)}
}

// dotEnvTint is grey while the collection has no .env, the accent once it has one.
func (u *UI) dotEnvTint(gtx C) color.NRGBA {
	if u.hasDotEnv(gtx) {
		return colAccent
	}
	return colFaint
}

// dotEnvButton opens the .env editor. It is greyed while the collection has no such file, and
// opens it all the same: saving there creates the file.
func (u *UI) dotEnvButton(gtx C) D {
	col := u.dotEnvTint(gtx)
	gtx.Constraints = layout.Constraints{Max: gtx.Constraints.Max}
	dims := u.push(&u.dotEnvBtn, "", btnStyle{lead: dotEnvIcon, tint: &col}, true)(gtx)
	if u.dotEnvBtn.Hovered() {
		u.tooltip(gtx, image.Pt(dims.Size.X, dims.Size.Y), true, ".env")
	}
	return dims
}

// openScreen is the welcome card shown while no collection is open.
func (u *UI) openScreen(gtx C) D {
	if u.openDlg.Clicked(gtx) {
		u.browse(pickOpen)
	}
	if u.newBtn.Clicked(gtx) {
		u.browse(pickNew)
	}
	return layout.Center.Layout(gtx, func(gtx C) D {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(460))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return surface(gtx, radCard, func(gtx C) D {
			pad := unit.Dp(32)
			if narrow(gtx, 400) {
				pad = sp3
			}
			return layout.UniformInset(pad).Layout(gtx, func(gtx C) D {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(centered(icon(56, folderIcon(colAccent)))),
					layout.Rigid(vgap(14)),
					layout.Rigid(centered(u.label(fsDisplay, "Welcome to brugo", colFg, boldFont))),
					layout.Rigid(vgap(6)),
					layout.Rigid(centered(u.para(fsBody, "Open a Bruno collection, or start a new one.", colMuted, font.Font{}))),
					layout.Rigid(vgap(22)),
					layout.Rigid(centered(func(gtx C) D {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(u.button(&u.openDlg, "Open Collection…", true, true)),
							layout.Rigid(gap(10)),
							layout.Rigid(u.button(&u.newBtn, "New Collection…", false, true)),
						)
					})),
					layout.Rigid(vgap(10)),
					layout.Rigid(centered(u.moreWays)),
					layout.Rigid(func(gtx C) D {
						if u.openError == "" {
							return D{}
						}
						return layout.Inset{Top: 14}.Layout(gtx, centered(u.para(fsBody, u.openError, colFail, font.Font{})))
					}),
				)
			})
		})
	})
}

// centered places w in the middle of the available width.
func centered(w layout.Widget) layout.Widget {
	return func(gtx C) D { return layout.Center.Layout(gtx, w) }
}

func (u *UI) tabText(r *runner.Result) string {
	switch {
	case u.tab == TabLog:
		return u.log
	case u.tab == TabVars:
		return strings.Join(u.varLines(), "\n")
	case r == nil:
		return ""
	case u.tab == TabTests:
		return checksText(r.Checks)
	case u.tab == TabHeaders:
		var b strings.Builder
		for _, h := range r.Headers {
			b.WriteString(h.Key + ": " + h.Value + "\n")
		}
		return b.String()
	}
	if !u.resp.raw {
		u.resp.show(r)
		return u.resp.pretty
	}
	u.whole(r)
	return r.Raw
}

// body renders the active tab as a virtualised list of monospace lines (fast for big responses).
func (u *UI) body(r *runner.Result) layout.Widget {
	return func(gtx C) D {
		if u.tab == TabBody && r != nil && r.Body != "" && len(r.Body) <= maxHighlight {
			return u.responseText(gtx, r)
		}
		var lines []string
		empty := "—"
		switch {
		case u.tab == TabLog:
			lines = splitLines(u.log)
			empty = "No log yet"
		case u.tab == TabVars:
			lines = u.varLines()
			empty = "No runtime variables (set by scripts, e.g. bru.setVar)"
		case r == nil:
		case u.tab == TabHeaders:
			for _, h := range r.Headers {
				lines = append(lines, h.Key+": "+h.Value)
			}
		default:
			lines = splitLines(r.Body)
			empty = "(empty body)"
		}
		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
			return area(gtx, func(gtx C) D {
				if len(lines) == 0 {
					return u.para(fsBody, empty, colMuted, font.Font{})(gtx)
				}
				pairs := u.tab == TabHeaders || u.tab == TabVars
				key := fmt.Sprint(u.tab) + "\x00" + strings.Join(lines, "\n")
				return u.textView(gtx, &u.tabView, key, false, func() [][]seg { return plainLines(lines, pairs) })
			})
		})
	}
}

func (u *UI) varLines() []string {
	keys := make([]string, 0, len(u.vars))
	for k := range u.vars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		v := u.vars[k]
		var s string
		if str, ok := v.(string); ok {
			s = str
		} else {
			b, _ := json.Marshal(v)
			s = string(b)
		}
		lines = append(lines, k+": "+s)
	}
	return lines
}

func splitLines(s string) []string {
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

func humanBytes(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// ---------------------------------------------------------------- widgets

// label is one line of interface text: where there is no room for all of it, it ends in "…".
// Running text that may wrap is a para.
func (u *UI) label(size unit.Sp, txt string, c color.NRGBA, f font.Font) layout.Widget {
	return func(gtx C) D {
		l := material.Label(u.th, size, txt)
		l.Color, l.Font, l.MaxLines, l.WrapPolicy = c, f, 1, text.WrapGraphemes
		return l.Layout(gtx)
	}
}

// monoLine is a label in the code face.
func (u *UI) monoLine(size unit.Sp, txt string, c color.NRGBA) layout.Widget {
	return u.label(size, txt, c, monoFont)
}

// para is body text, wrapped over as many lines as it takes.
func (u *UI) para(size unit.Sp, txt string, c color.NRGBA, f font.Font) layout.Widget {
	return func(gtx C) D {
		l := material.Label(u.th, size, txt)
		l.Color, l.Font = c, f
		return l.Layout(gtx)
	}
}

func (u *UI) monoLabel(txt string, c color.NRGBA) layout.Widget {
	return func(gtx C) D {
		l := material.Label(u.th, codeSp(13), strings.ReplaceAll(txt, "\t", "    "))
		l.Color, l.Font = c, monoFont
		return l.Layout(gtx)
	}
}

func (u *UI) tabButton(b *widget.Clickable, txt string, active bool) layout.Widget {
	return u.badgeTab(b, txt, "", active)
}

// badgeTab is a tab button with an optional count of failures after its name. A name ending in
// " •" or " ✓" gets the mark drawn.
func (u *UI) badgeTab(b *widget.Clickable, txt, badge string, active bool) layout.Widget {
	name, dotted := strings.CutSuffix(txt, " •")
	name, ticked := strings.CutSuffix(name, " ✓")
	return func(gtx C) D {
		return b.Layout(gtx, func(gtx C) D {
			col := colMuted
			if active || b.Hovered() {
				col = colFg
			}
			gtx.Constraints.Min = image.Point{}
			content, dims := record(gtx, func(gtx C) D {
				items := []layout.FlexChild{layout.Rigid(u.label(fsBody, name, col, semiBold))}
				add := func(w layout.Widget) { items = append(items, layout.Rigid(gap(5)), layout.Rigid(w)) }
				if dotted {
					add(icon(5, dotIcon(colMuted)))
				}
				if ticked {
					add(icon(11, checkIcon(colPass)))
				}
				if badge != "" {
					add(u.label(fsCaption, badge, colFail, boldFont))
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
			})
			size := image.Pt(dims.Size.X+2*gtx.Dp(10), max(gtx.Dp(32), dims.Size.Y+gtx.Dp(sp2)))
			at(gtx, size.Sub(dims.Size).Div(2), content)
			if active {
				bar := image.Rect(gtx.Dp(sp2), size.Y-gtx.Dp(2), size.X-gtx.Dp(sp2), size.Y)
				paint.FillShape(gtx.Ops, colAccent, clip.UniformRRect(bar, gtx.Dp(1)).Op(gtx.Ops))
			}
			return D{Size: size}
		})
	}
}

func (u *UI) input(gtx C, ed *widget.Editor, hint string) D {
	return u.box(gtx, ed, func(gtx C) D {
		e := material.Editor(u.th, ed, hint)
		e.TextSize, e.Color, e.HintColor = fsBody, colFg, colMuted
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		u.autoIndent(gtx, ed)
		dims := e.Layout(gtx)
		u.varOverlay(gtx, ed, fsBody, font.Font{Typeface: u.th.Face}, dims)
		u.completion(gtx, ed, langNone)
		return dims
	})
}

func border(gtx C, w layout.Widget) D { return borderIn(gtx, colBorder, w) }

// borderIn frames w with a rounded hairline and keeps what w paints inside the corners.
func borderIn(gtx C, c color.NRGBA, w layout.Widget) D {
	content, dims := record(gtx, w)
	rect, rr := image.Rectangle{Max: dims.Size}, gtx.Dp(radCtl)
	inside := clip.UniformRRect(rect, rr).Push(gtx.Ops)
	content.Add(gtx.Ops)
	inside.Pop()
	ring(gtx.Ops, rect, rr, gtx.Dp(1), c)
	return dims
}

func fill(gtx C, c color.NRGBA) {
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: gtx.Constraints.Max}.Op())
}

func gap(dp unit.Dp) layout.Widget  { return layout.Spacer{Width: dp}.Layout }
func vgap(dp unit.Dp) layout.Widget { return layout.Spacer{Height: dp}.Layout }

func fixedWidth(dp unit.Dp, w layout.Widget) layout.Widget {
	return func(gtx C) D {
		px := gtx.Dp(dp)
		gtx.Constraints.Min.X, gtx.Constraints.Max.X = px, px
		dims := w(gtx)
		dims.Size.X = px
		return dims
	}
}

func hline(gtx C) D {
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(1))
	paint.FillShape(gtx.Ops, colBorder, clip.Rect{Max: size}.Op())
	return D{Size: size}
}

func vline(gtx C) D {
	size := image.Pt(gtx.Dp(1), gtx.Constraints.Max.Y)
	paint.FillShape(gtx.Ops, colBorder, clip.Rect{Max: size}.Op())
	return D{Size: size}
}

// moreMenu holds what is needed too rarely for a button of its own.
func (u *UI) moreMenu() {
	layoutName := "Response below the request"
	if u.cfg.Stacked {
		layoutName = "Response beside the request"
	}
	items := []*menuItem{item("Reload from disk   F5", u.reload), item(layoutName, u.toggleLayout)}
	if u.engine.Resident() {
		items = append(items, item("Reset runtime variables", func() {
			u.engine.ResetVars()
			u.vars = nil
			u.summary = "Runtime variables cleared"
		}))
	}
	u.popupAtMouse(items...)
}

func (u *UI) toggleLayout() {
	u.cfg.Stacked = !u.cfg.Stacked
	u.saveConfig()
}

// openEnvsAt opens the environment editor on one of its tabs.
func (u *UI) openEnvsAt(tab int) {
	u.openEnvs()
	if u.envs == nil || u.envs.tab == tab {
		return
	}
	name := ""
	if tab == envGlobal && u.globalIdx >= 0 && u.globalIdx < len(u.globalEnvs) {
		name = u.globalEnvs[u.globalIdx]
	}
	u.envGuard(func() { u.showEnvTab(tab, name) })
}

// hasDotEnv looks for the file at most once a second.
func (u *UI) hasDotEnv(gtx C) bool {
	if u.col.Root != u.dotEnvOf || gtx.Now.Sub(u.dotEnvSeen) > time.Second {
		_, err := os.Stat(filepath.Join(u.col.Root, ".env"))
		u.dotEnv, u.dotEnvOf, u.dotEnvSeen = err == nil, u.col.Root, gtx.Now
	}
	return u.dotEnv
}
