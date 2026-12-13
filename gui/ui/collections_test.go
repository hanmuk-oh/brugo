package ui

import (
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/hanmuk-oh/brugo/collection"
	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/runner"
)

// Tests must not see, let alone change, the Bruno app's own workspace.
func init() { defaultWorkspaces = func() []string { return nil } }

// manyHarness is a live UI on a fresh collection "Alpha", with a second one "Beta" beside it,
// and settings in a temp directory.
func manyHarness(t *testing.T) (*harness, string) {
	t.Helper()
	if _, err := runner.LocateCLI(runner.BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	dir := t.TempDir()
	t.Setenv("BRUGO_CONFIG_DIR", filepath.Join(dir, "config"))
	t.Setenv("BRUGO_WORKSPACE", "")
	e := runner.NewEngine(runner.BruBin())
	t.Cleanup(e.Close)
	for _, name := range []string{"Alpha", "Beta"} {
		if _, err := e.Call("newCollection", map[string]any{"parent": dir, "name": name}); err != nil {
			t.Fatal(err)
		}
	}
	h := &harness{u: New(NewTheme(), e, filepath.Join(dir, "Alpha"), nil, config.Load(config.Dir()))}
	h.frame()
	return h, dir
}

func (h *harness) names() []string {
	h.u.relist()
	var out []string
	for _, r := range h.u.listed() {
		out = append(out, r.name)
	}
	return out
}

// submit presses the dialog's primary button and waits for what it started.
func (h *harness) submit(t *testing.T) {
	t.Helper()
	h.u.submitModal()
	h.u.waitJobs()
	h.frame()
}

// type_ fills field i of the open form.
func (h *harness) type_(t *testing.T, i int, value string) {
	t.Helper()
	if h.u.mgr.form == nil || h.u.modal != h.u.mgr.form.modal {
		t.Fatalf("no form open: %+v", h.u.modal)
	}
	h.u.mgr.form.fields[i].ed.SetText(value)
}

func TestCollectionsKeepTheirState(t *testing.T) {
	h, dir := manyHarness(t)
	u := h.u
	alpha, beta := filepath.Join(dir, "Alpha"), filepath.Join(dir, "Beta")
	u.newFolder("")
	h.answer("Users")
	u.newRequest("Users")
	h.answer("Get user")
	h.frame()
	u.waitOps()
	p := u.pageFor(u.selected)
	p.draft.url.SetText("http://unsaved")
	u.vars = map[string]any{"token": "from alpha"}
	u.collapsed["Users"] = true
	u.filter.SetText("get")

	u.openGuarded(beta)
	if u.modal != nil {
		t.Fatal("switching must not ask: nothing is lost")
	}
	if u.col.Root != beta || len(u.pages) != 0 || u.filter.Text() != "" || u.vars != nil {
		t.Fatalf("beta starts clean: %s pages=%d vars=%v", u.col.Root, len(u.pages), u.vars)
	}
	if got := h.names(); !slices.Equal(got, []string{"Alpha", "Beta"}) {
		t.Fatalf("listed %v", got)
	}
	if u.unsavedIn(alpha) != 1 {
		t.Fatal("the edit in alpha is still unsaved")
	}
	h.shot(t, "collections-two")

	u.switchTo(alpha)
	u.waitOps()
	h.frame()
	if !u.collapsed["Users"] || u.filter.Text() != "get" || u.selected != "Users/Get user.yml" {
		t.Fatalf("state: %v %q %q", u.collapsed, u.filter.Text(), u.selected)
	}
	if p := u.pageFor(u.selected); p == nil || p.draft.url.Text() != "http://unsaved" || u.unsaved() != 1 {
		t.Fatal("the unsaved edit was dropped")
	}
	if u.vars != nil {
		t.Fatal("runtime variables came back although the engine forgot them")
	}
	if got := config.Load(config.Dir()).Collections; !slices.Equal(got, []string{alpha, beta}) {
		t.Fatalf("remembered %v", got)
	}

	// A save still in flight must not land in the collection switched to.
	u.save(u.pageFor(u.selected))
	u.switchTo(beta)
	b, _ := os.ReadFile(filepath.Join(alpha, "Users", "Get user.yml"))
	if !strings.Contains(string(b), "http://unsaved") {
		t.Fatalf("save lost: %s", b)
	}
	if _, err := os.Stat(filepath.Join(beta, "Users")); err == nil {
		t.Fatal("the save went into beta")
	}
}

func TestRenameCloneRemoveDelete(t *testing.T) {
	h, dir := manyHarness(t)
	u := h.u
	alpha, beta := filepath.Join(dir, "Alpha"), filepath.Join(dir, "Beta")
	u.join(beta)

	u.renameCollection(alpha)
	u.modal.field.SetText("Alpha API")
	h.submit(t)
	if u.col.Name != "Alpha API" || !slices.Equal(h.names(), []string{"Alpha API", "Beta"}) {
		t.Fatalf("rename: %q %v %s", u.col.Name, h.names(), u.summary)
	}

	u.collectionMenu(u.listed()[0])
	h.frame()
	h.shot(t, "collection-menu")
	u.popup = nil

	u.cloneCollection(alpha)
	h.frame()
	h.shot(t, "clone")
	h.submit(t)
	clone := filepath.Join(dir, "Alpha API copy")
	if u.col == nil || u.col.Root != clone || u.col.Name != "Alpha API copy" {
		t.Fatalf("clone: %+v %s", u.col, u.summary)
	}

	u.removeCollection(clone)
	h.frame()
	if _, err := os.Stat(clone); err != nil {
		t.Fatal("Remove must leave the files")
	}
	if u.col == nil || u.col.Root != alpha || len(h.names()) != 2 {
		t.Fatalf("after remove: %v", h.names())
	}

	u.deleteCollection(beta)
	h.frame()
	h.shot(t, "delete")
	if u.modal == nil || !u.modal.danger || !strings.Contains(u.modal.message, beta) {
		t.Fatalf("delete must name the folder: %+v", u.modal)
	}
	u.modal = nil
	if _, err := os.Stat(beta); err != nil {
		t.Fatal("cancel must not delete")
	}
	u.deleteCollection(beta)
	h.submit(t)
	if _, err := os.Stat(beta); !os.IsNotExist(err) {
		t.Fatal("not deleted:", u.summary)
	}
	if !slices.Equal(h.names(), []string{"Alpha API"}) {
		t.Fatalf("list: %v", h.names())
	}

	t.Setenv("HOME", alpha)
	t.Setenv("USERPROFILE", alpha)
	u.deleteCollection(alpha)
	if u.modal == nil || u.modal.ok != "" {
		t.Fatal("the home directory must be refused")
	}
	u.modal = nil

	// Removing the last one leaves the welcome screen.
	u.removeCollection(alpha)
	h.frame()
	if u.col != nil || len(h.names()) != 0 {
		t.Fatal("expected nothing open")
	}
	h.shot(t, "welcome")
}

func TestImportAndExportDialogs(t *testing.T) {
	h, dir := manyHarness(t)
	u := h.u
	src := filepath.Join(dir, "shop.postman_collection.json")
	os.WriteFile(src, []byte(`{"info":{"name":"Shop","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
		"item":[{"name":"List","request":{"method":"GET","url":"http://x"}},{"name":"Bad","nonsense":true}]}`), 0o644)

	u.importCollection()
	h.frame()
	h.shot(t, "import")
	h.submit(t)
	if u.modal == nil {
		t.Fatal("an empty form must stay open")
	}
	h.type_(t, 0, src)
	h.submit(t)
	if u.col.Name != "Shop" || u.node("List.yml") == nil {
		t.Fatalf("import: %q %s", u.col.Name, u.summary)
	}
	if got := h.names(); !slices.Contains(got, "Shop") {
		t.Fatalf("listed %v", got)
	}
	u.modal = nil

	// A file that isn't an export brings the form back with the reason.
	bad := filepath.Join(dir, "bad.json")
	os.WriteFile(bad, []byte(`{"a":1}`), 0o644)
	u.importCollection()
	h.frame()
	h.type_(t, 0, bad)
	h.submit(t)
	if u.modal == nil || u.modal.title != "Import Collection" {
		t.Fatalf("form gone: %+v", u.modal)
	}
	h.shot(t, "import-error")
	u.modal = nil

	u.exportCollection(u.col.Root)
	h.frame()
	h.shot(t, "export")
	h.submit(t)
	out := filepath.Join(dir, "Shop.json")
	if _, err := os.Stat(out); err != nil {
		t.Fatal(err, u.summary)
	}
	u.exportCollection(u.col.Root)
	h.submit(t)
	if u.modal == nil || u.modal.title != "Replace file?" {
		t.Fatalf("overwrite must ask: %+v", u.modal)
	}
	h.submit(t)
	if !strings.HasPrefix(u.summary, "Exported to") {
		t.Fatal(u.summary)
	}
}

func TestGitCloneDialog(t *testing.T) {
	h, dir := manyHarness(t)
	u := h.u
	repo := filepath.Join(dir, "Beta")
	for _, args := range [][]string{{"init", "-q"}, {"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "x"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Skipf("git %v: %s", args, out)
		}
	}
	u.gitClone()
	h.frame()
	h.type_(t, 0, "--upload-pack=x")
	h.submit(t)
	if u.modal == nil || u.modal.title != "Clone Git Repository" {
		t.Fatal("a URL starting with - must be refused")
	}
	h.type_(t, 0, repo)
	h.type_(t, 2, "cloned")
	h.frame()
	h.shot(t, "git-form")
	h.submit(t)
	if u.col == nil || u.col.Root != filepath.Join(dir, "cloned") || u.modal != nil {
		t.Fatalf("clone: %+v %s", u.col, u.summary)
	}

	u.gitClone()
	h.frame()
	h.type_(t, 0, filepath.Join(dir, "missing"))
	h.submit(t)
	if u.modal == nil || u.modal.title != "Clone Git Repository" {
		t.Fatalf("errors come back to the form: %+v", u.modal)
	}
	h.shot(t, "git-error")
}

func TestWorkspaces(t *testing.T) {
	h, dir := manyHarness(t)
	u := h.u
	alpha, beta := filepath.Join(dir, "Alpha"), filepath.Join(dir, "Beta")
	u.join(beta)

	u.newWorkspace()
	h.frame()
	h.type_(t, 0, "Team")
	h.type_(t, 1, dir)
	h.frame()
	h.shot(t, "workspace-new")
	h.submit(t)
	ws := filepath.Join(dir, "Team")
	if u.workspaceDir() != ws || u.col != nil || len(h.names()) != 0 {
		t.Fatalf("new workspace: %q %v %s", u.workspaceDir(), h.names(), u.summary)
	}
	h.frame()
	h.shot(t, "workspace-empty")

	u.openGuarded(beta)
	b, _ := os.ReadFile(filepath.Join(ws, "workspace.yml"))
	if !strings.Contains(string(b), "Beta") || !slices.Equal(h.names(), []string{"Beta"}) {
		t.Fatalf("add: %v\n%s", h.names(), b)
	}
	if u.workspace != ws {
		t.Errorf("global environments come from %q", u.workspace)
	}
	h.frame()

	u.useWorkspace("")
	if !slices.Equal(h.names(), []string{"Alpha", "Beta"}) {
		t.Fatalf("own list: %v", h.names())
	}
	u.switchTo(alpha)
	u.useWorkspace(ws)
	if u.col == nil || u.col.Root != beta {
		t.Fatalf("switching workspace shows its collection: %+v", u.col)
	}

	u.showWorkspaces()
	h.frame()
	h.shot(t, "workspaces")
	u.modal = nil
	u.workspaceMenu()
	h.frame()
	h.shot(t, "workspace-menu")
	u.popup = nil

	u.removeCollection(beta)
	if m, err := collection.Members(ws); err != nil || len(m) != 0 {
		t.Fatal(m, err)
	}
	if _, err := os.Stat(beta); err != nil {
		t.Fatal("files must stay")
	}
	if got := config.Load(config.Dir()); got.Workspace != ws || !slices.Contains(got.Workspaces, ws) {
		t.Fatalf("remembered %q %v", got.Workspace, got.Workspaces)
	}
}

func TestFileAndFolderPickers(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"api.yaml", "shop.postman_collection.json", "notes.txt", "sub/x.wsdl"} {
		p := filepath.Join(dir, f)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
	}
	p := newPicker(pickFile, dir, nil)
	var names []string
	for _, e := range p.entries {
		names = append(names, e.name)
	}
	if !slices.Equal(names, []string{"sub", "api.yaml", "shop.postman_collection.json"}) {
		t.Fatalf("listed %v", names)
	}
	p.selected = 0
	p.accept() // enters the folder
	if p.result != "" || p.dir != filepath.Join(dir, "sub") {
		t.Fatalf("dir %q result %q", p.dir, p.result)
	}
	p.selected = 0
	p.accept()
	if p.result != filepath.Join(dir, "sub", "x.wsdl") {
		t.Fatal(p.result)
	}

	folders := newPicker(pickFolder, dir, nil)
	if len(folders.entries) != 1 || folders.okLabel() != "Choose folder" {
		t.Fatalf("%v %q", folders.entries, folders.okLabel())
	}
	folders.accept()
	if folders.result != dir {
		t.Fatal(folders.result)
	}

	view := newPickerView(newPicker(pickFile, dir, nil))
	view.p.selected = 1
	shotWidget(t, "pick-file", view.layout)
}

// shotWidget is harness.shot for something that isn't the main window.
func shotWidget(t *testing.T, name string, w func(C) D) {
	t.Helper()
	dir := os.Getenv("BRUGO_SHOT")
	if dir == "" {
		return
	}
	win, err := headless.NewWindow(720, 540)
	if err != nil {
		t.Skip("no GPU for screenshots:", err)
	}
	defer win.Release()
	var ops op.Ops
	w(layout.Context{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(image.Pt(720, 540))})
	img := image.NewRGBA(image.Rect(0, 0, 720, 540))
	if err := win.Frame(&ops); err != nil {
		t.Fatal(err)
	}
	if err := win.Screenshot(img); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestSidebarSwitchesByClick(t *testing.T) {
	h, dir := manyHarness(t)
	h.u.join(filepath.Join(dir, "Beta"))
	h.frame()
	h.frame()
	h.click(100, 128, pointer.ButtonPrimary) // second row of the list
	if h.u.col.Name != "Beta" {
		t.Errorf("click: %s", h.u.col.Name)
	}
	h.click(286, 102, pointer.ButtonPrimary) // the ⋯ of the other row
	if h.u.popup == nil || h.u.col.Name != "Beta" {
		t.Errorf("⋯: popup=%v col=%s", h.u.popup, h.u.col.Name)
	}
	h.u.popup = nil
	h.frame()
	h.click(100, 102, pointer.ButtonSecondary)
	if h.u.popup == nil || h.u.popup.items[0].label != "Rename…" {
		t.Errorf("right-click: %+v", h.u.popup)
	}
}
