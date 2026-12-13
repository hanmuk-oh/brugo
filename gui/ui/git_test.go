package ui

// The Git screen against temporary repositories, with a local bare one as the remote.

import (
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"github.com/hanmuk-oh/brugo/config"
	"github.com/hanmuk-oh/brugo/gitdiff"
	"github.com/hanmuk-oh/brugo/runner"
)

func TestDiffLines(t *testing.T) {
	check := func(a, b []string) {
		t.Helper()
		var x, y []string
		for _, l := range gitdiff.Lines(a, b) {
			if l.Op != '+' {
				if x = append(x, l.Text); l.Old != len(x) {
					t.Fatalf("old number %+v", l)
				}
			}
			if l.Op != '-' {
				if y = append(y, l.Text); l.New != len(y) {
					t.Fatalf("new number %+v", l)
				}
			}
		}
		if !slices.Equal(x, a) || !slices.Equal(y, b) {
			t.Fatalf("diff of %q and %q gives %q and %q", a, b, x, y)
		}
	}
	for range 3000 {
		side := func() []string {
			out := make([]string, rand.IntN(12))
			for i := range out {
				out[i] = string(rune('a' + rand.IntN(4)))
			}
			return out
		}
		check(side(), side())
	}
	got := ""
	for _, l := range gitdiff.Lines(gitdiff.TextLines("a\r\nb\r\nc\r\n"), gitdiff.TextLines("a\nB\nc\n")) {
		got += string(l.Op) + l.Text
	}
	if got != " a-b+B c" {
		t.Fatalf("%q", got)
	}
	long := make([]string, 30)
	for i := range long {
		long[i] = string(rune('A' + i))
	}
	other := slices.Clone(long)
	other[2], other[25] = "x", "y"
	var ops []byte
	for _, l := range gitdiff.Hunks(gitdiff.Lines(long, other), 1) {
		ops = append(ops, l.Op)
	}
	if string(ops) != "@ -+ @ -+ @" {
		t.Fatalf("%q", ops)
	}
}

func doc(headers []any, auth, body map[string]any) map[string]any {
	return map[string]any{"name": "R", "request": map[string]any{"method": "GET",
		"url": "https://x.test/a?api_key=QUERYSECRET1", "headers": headers, "auth": auth, "body": body}}
}

func TestSemanticDiffMasksSecrets(t *testing.T) {
	header := func(name, value string, on bool) map[string]any {
		return map[string]any{"uid": name + value, "name": name, "value": value, "enabled": on}
	}
	old := doc([]any{header("Authorization", "Bearer LITERALTOKEN1", true), header("Accept", "text/plain", true), header("X-Ref", "{{token}}", true)},
		map[string]any{"mode": "bearer", "bearer": map[string]any{"token": "LITERALTOKEN2"}},
		map[string]any{"mode": "json", "json": "{\n  \"a\": 1\n}"})
	cur := doc([]any{header("Authorization", "Bearer LITERALTOKEN3", true), header("Accept", "text/plain", false), header("X-New", "n", true)},
		map[string]any{"mode": "basic", "basic": map[string]any{"username": "kim", "password": "LITERALPASS4"}},
		map[string]any{"mode": "json", "json": "{\n  \"a\": 2,\n  \"t\": \"LITERALTOKEN2\"\n}"})
	cur["request"].(map[string]any)["method"] = "POST"

	var r gitdiff.Redactor
	changes, reordered := gitdiff.Docs("request", old, cur, &r, gitAuth)
	if reordered {
		t.Error("reordered")
	}
	got := map[string]gitdiff.Change{}
	all := ""
	for _, c := range changes {
		got[c.Section+"/"+c.Name] = c
		all += c.Before + "\n" + c.After + "\n"
	}
	for _, secret := range []string{"LITERALTOKEN1", "LITERALTOKEN2", "LITERALTOKEN3", "LITERALPASS4", "QUERYSECRET1"} {
		if strings.Contains(all, secret) {
			t.Errorf("%s is shown:\n%s", secret, all)
		}
		if line := r.Lines([]string{"    value: " + secret}, gitdiff.AsParsed)[0]; strings.Contains(line, secret) && secret != "QUERYSECRET1" {
			t.Errorf("text view shows %s", secret)
		}
	}
	for name, kind := range map[string]byte{"Request/Method": '~', "Headers/Authorization": '~', "Headers/Accept": '~',
		"Headers/X-Ref": '-', "Headers/X-New": '+', "Auth/Type": '~', "Auth/Token": '-', "Auth/Password": '+', "Body/JSON": '~'} {
		if got[name].Kind != kind {
			t.Errorf("%s: %q, want %q", name, got[name].Kind, kind)
		}
	}
	if len(changes) != 10 { // and Auth/Username
		t.Errorf("%d changes: %+v", len(changes), changes)
	}
	if c := got["Headers/Accept"]; c.WasOff || !c.IsOff {
		t.Errorf("%+v", c)
	}
	if c := got["Headers/X-Ref"]; c.Before != "{{token}}" {
		t.Errorf("a reference is not a secret: %+v", c)
	}
	if c := got["Auth/Username"]; c.After != "kim" {
		t.Errorf("%+v", c)
	}
}

func TestSemanticDiffSecretVariables(t *testing.T) {
	env := func(vars ...any) map[string]any { return map[string]any{"name": "local", "variables": vars} }
	v := func(name, value string, secret bool) map[string]any {
		return map[string]any{"name": name, "value": value, "enabled": true, "secret": secret, "type": "text"}
	}
	var r gitdiff.Redactor
	// A plain variable turned secret: its old value must not show either.
	changes, _ := gitdiff.Docs("environment", env(v("key", "OLDPLAINVALUE", false), v("host", "a", false)),
		env(v("key", "", true), v("host", "b", false)), &r, gitAuth)
	all := ""
	for _, c := range changes {
		all += c.Name + "=" + c.Before + ">" + c.After + ";"
	}
	if strings.Contains(all, "OLDPLAINVALUE") || !strings.Contains(all, "host=a>b") || !strings.Contains(all, "key="+masked+">") {
		t.Fatal(all)
	}
}

func TestRedactText(t *testing.T) {
	var r gitdiff.Redactor
	for _, c := range []struct {
		path, kind, line string
		parsed           bool
		hide             string
	}{
		{".env", "", "ANYTHING=plainvalue", false, "plainvalue"},
		{"config/app.yaml", "", "  db_password: hunter22", false, "hunter22"},
		{"deploy.json", "", `  "apiKey": "abc123def",`, false, "abc123def"},
		{"col/environments/x.yml", "environment", "    value: whatever9", false, "whatever9"},
		{"notes.txt", "", "see https://u:pw@host/x", false, "u:pw"},
		{"a.js", "", "h = 'Bearer abcdefghijklmnop'", false, "abcdefghijklmnop"},
		{"a.yml", "request", "url: http://x?token=zzz999", true, "zzz999"},
	} {
		r = gitdiff.Redactor{}
		got := r.Lines([]string{c.line}, gitdiff.MaskingFor(c.path, c.kind, c.parsed))[0]
		if strings.Contains(got, c.hide) {
			t.Errorf("%s: %q", c.path, got)
		}
	}
	for _, line := range []string{"  tokenPlacement: header", "const token = res.body.token;", `  value: "{{token}}"`, "password: {{pw}}"} {
		if got := r.Lines([]string{line}, gitdiff.ByName)[0]; got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
	r.Learn("q7")
	if got := r.Lines([]string{"    value: q7"}, gitdiff.AsParsed)[0]; strings.Contains(got, "q7") {
		t.Error("short secret shown:", got)
	}
	if got := r.Lines([]string{"url: https://example.com?email=a@b.com"}, gitdiff.AsParsed)[0]; !strings.Contains(got, "example.com?email=a@b.com") {
		t.Error("an address in a query is not a login:", got)
	}
	key := r.Lines([]string{"-----BEGIN RSA PRIVATE KEY-----", "MIIEow", "-----END RSA PRIVATE KEY-----"}, gitdiff.ByName)
	if key[1] != masked {
		t.Error(key)
	}
}

func TestBrunoKind(t *testing.T) {
	for _, c := range []struct{ path, content, kind string }{
		{"a/opencollection.yml", "", "collection"},
		{"a/folder.bru", "", "folder"},
		{"a/environments/dev.yml", "name: dev\n", "environment"},
		{"a/get.yml", "info:\n  name: x\nhttp:\n  url: y\n", "request"},
		{"a/get.bru", "meta {\n}\n", "request"},
		{"a/ci.yml", "jobs:\n  build: {}\n", ""},
		{"infra/environments/prod.yml", "- hosts: all\n", ""},
		{"a/bruno.json", "{}", "config"},
		{"a/main.go", "package main", ""},
	} {
		if kind, _ := gitdiff.Kind(c.path, c.content); kind != c.kind {
			t.Errorf("%s: %q, want %q", c.path, kind, c.kind)
		}
	}
}

// ---------------------------------------------------------------- the screen

type gitHarness struct {
	*harness
	t            *testing.T
	repo, remote string
}

func (h *gitHarness) git(args ...string) string {
	h.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = h.repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		h.t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func (h *gitHarness) edit(name, old, new string) {
	h.t.Helper()
	p := filepath.Join(h.repo, filepath.FromSlash(name))
	b, err := os.ReadFile(p)
	if err != nil && old != "" {
		h.t.Fatal(err)
	}
	s := new
	if old != "" {
		if !strings.Contains(string(b), old) {
			h.t.Fatalf("%s has no %q", name, old)
		}
		s = strings.Replace(string(b), old, new, 1)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *gitHarness) settle() {
	h.frame()
	h.u.gitWait()
	h.frame()
}

// newGitHarness copies the sample collection into api/ of a new repository that has a remote.
func newGitHarness(t *testing.T) *gitHarness {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	if _, err := runner.LocateCLI(runner.BruBin()); err != nil {
		t.Skip("bru CLI not available:", err)
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = Tester\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	h := &gitHarness{t: t, repo: filepath.Join(dir, "repo"), remote: filepath.Join(dir, "remote.git")}
	if err := os.CopyFS(filepath.Join(h.repo, "api"), os.DirFS(filepath.Join("..", "..", "examples", "sample-api"))); err != nil {
		t.Fatal(err)
	}
	h.edit("README.md", "", "# Services\n\nThe API collection is in api/.\n")
	exec.Command("git", "init", "-q", "--bare", h.remote).Run()
	h.git("init", "-q")
	h.git("add", ".")
	h.git("commit", "-qm", "Add the sample collection")
	h.git("remote", "add", "origin", h.remote)
	h.git("push", "-q", "-u", "origin", "main")

	e := runner.NewEngine(runner.BruBin())
	t.Cleanup(e.Close)
	h.harness = &harness{u: New(NewTheme(), e, filepath.Join(h.repo, "api"), nil, config.Load(""))}
	h.settle()
	return h
}

// changeThings edits the collection in the ways the diff has to explain.
func (h *gitHarness) changeThings() {
	h.edit("api/users/create-user.yml", "method: POST", "method: PUT")
	h.edit("api/users/create-user.yml", "{{baseUrl}}/users", "{{baseUrl}}/v2/users")
	h.edit("api/environments/local.yml", "value: hunter2", "value: NEWSECRET99")
	h.edit("api/environments/local.yml", "value: kevin", "value: admin")
	h.edit("api/health.yml", "info:", "docs: Liveness probe.\ninfo:")
	h.edit("api/.env", "", "API_KEY=ENVFILESECRET\n")
	h.git("mv", "api/users/delete-user.yml", "api/users/remove-user.yml")
	h.edit("README.md", "in api/.", "in api/, the specs in docs/.")
	h.u.Focus() // coming back from the editor
	h.settle()
}

func rowsText(d *gitDiff) string {
	var b strings.Builder
	for _, rows := range [][]diffRow{d.notes, d.fields, d.text} {
		for _, r := range rows {
			b.WriteString(r.text + " " + r.note + " " + string(r.line.Op) + r.line.Text + "\n")
		}
	}
	return b.String()
}

func (h *gitHarness) show(path string) *gitDiff {
	h.t.Helper()
	h.u.gitSelectFile(gitSel{path: path})
	h.settle()
	if h.u.git.sel.path != path || h.u.git.view.diff == nil {
		h.t.Fatalf("no diff for %s: %+v", path, h.u.git.sel)
	}
	return h.u.git.view.diff
}

func TestGitChangesAndCommit(t *testing.T) {
	h := newGitHarness(t)
	u := h.u
	if u.git.repo == nil || u.git.status.Branch != "main" || len(u.git.status.Files) != 0 {
		t.Fatalf("%+v %q", u.git.status, u.git.probeErr)
	}
	h.changeThings()
	if n := len(u.git.status.Files); n != 6 {
		t.Fatalf("%d files: %+v", n, u.git.status.Files)
	}
	h.shot(t, "git-topbar")
	u.openGit(gitChanges)
	h.settle()

	d := h.show("api/users/create-user.yml")
	got := rowsText(d)
	for _, want := range []string{"Request", "Method", "-POST", "+PUT", "+{{baseUrl}}/v2/users"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	h.shot(t, "git-changes")
	u.git.view.raw = true
	h.shot(t, "git-text")

	for _, p := range []string{"api/environments/local.yml", "api/.env"} {
		got := rowsText(h.show(p))
		for _, secret := range []string{"hunter2", "NEWSECRET99", "ENVFILESECRET"} {
			if strings.Contains(got, secret) {
				t.Errorf("%s shows %s:\n%s", p, secret, got)
			}
		}
		if p == "api/environments/local.yml" {
			h.shot(t, "git-environment")
			if !strings.Contains(got, "+admin") {
				t.Error(got)
			}
		}
	}
	if d := h.show("README.md"); d.fields != nil || !strings.Contains(d.status, "outside the collection") {
		t.Errorf("%+v", d)
	}
	h.shot(t, "git-outside")

	// Staging the collection leaves what is outside alone.
	_, _, unstaged := u.gitFiles()
	u.gitStage(slices.DeleteFunc(unstaged, func(f runner.GitFile) bool { return !u.gitInside(f) }))
	h.settle()
	_, staged, unstaged := u.gitFiles()
	if len(unstaged) != 1 || unstaged[0].Path != "README.md" {
		t.Fatalf("unstaged %+v", unstaged)
	}
	u.gitSelectFile(gitSel{staged: true, path: "api/users/remove-user.yml"})
	h.settle()
	if d := u.git.view.diff; !strings.Contains(rowsText(d), "Renamed") || !strings.Contains(d.title, "delete-user.yml → users/remove-user.yml") {
		t.Errorf("%q %s", d.title, rowsText(d))
	}
	h.shot(t, "git-staged")

	// Committing on main asks first.
	u.git.msg.SetText("Point create-user at v2")
	h.click(200, 690, pointer.ButtonPrimary) // into the message box
	if !h.router.Source().Focused(&u.git.msg) {
		t.Fatal("the message box didn't take the keyboard")
	}
	h.press(key.NameReturn, key.ModShortcut)
	if u.modal == nil || !strings.Contains(u.modal.title, "Commit to main") {
		t.Fatalf("modal %+v", u.modal)
	}
	h.shot(t, "git-commit-main")
	u.submitModal()
	h.settle()
	if u.git.err != "" || u.git.status.Ahead != 1 || u.git.msg.Text() != "" || len(staged) == 0 {
		t.Fatalf("%q %+v", u.git.err, u.git.status)
	}

	// Discard asks, naming the file.
	_, _, unstaged = u.gitFiles()
	u.gitDiscard(unstaged)
	if u.modal == nil || !u.modal.danger {
		t.Fatal("no confirmation")
	}
	h.shot(t, "git-discard")
	u.submitModal()
	h.settle()
	if len(u.git.status.Files) != 0 {
		t.Fatalf("%+v", u.git.status.Files)
	}
}

func TestGitBranchesHistoryStash(t *testing.T) {
	h := newGitHarness(t)
	u := h.u
	u.openGit(gitBranches)
	h.settle()

	u.gitNewBranch("")
	u.modal.field.SetText("feature/v2")
	u.submitModal()
	h.settle()
	if u.git.status.Branch != "feature/v2" {
		t.Fatalf("%q %q", u.git.status.Branch, u.git.err)
	}
	h.edit("api/users/create-user.yml", "method: POST", "method: PUT")
	h.settle()
	u.gitReload(t)
	h.git("commit", "-qam", "Use PUT\n\nThe server wants it idempotent.")
	h.edit("api/users/create-user.yml", "method: PUT", "method: PATCH")
	u.gitReload(t)
	h.frame()
	h.shot(t, "git-branches")

	// Switching with a clashing change is offered as stash-and-switch.
	main := u.git.branches[slices.IndexFunc(u.git.branches, func(b runner.GitBranch) bool { return b.Name == "main" })]
	u.gitSwitch(main)
	h.settle()
	if u.modal == nil || u.modal.title != "Local changes are in the way" || u.git.status.Branch != "feature/v2" {
		t.Fatalf("%+v %q", u.modal, u.git.err)
	}
	h.shot(t, "git-in-the-way")
	u.submitModal()
	h.settle()
	if u.git.status.Branch != "main" || u.git.status.Stashes != 1 {
		t.Fatalf("%+v %q", u.git.status, u.git.err)
	}

	u.gitSetTab(gitStashes)
	h.settle()
	if u.git.rev == nil || len(u.git.rev.files) != 1 || u.git.view.diff == nil {
		t.Fatalf("%+v", u.git.rev)
	}
	h.shot(t, "git-stashes")

	u.gitSwitch(runner.GitBranch{Name: "feature/v2"})
	h.settle()
	u.gitSetTab(gitHistory)
	h.settle()
	if len(u.git.log) != 2 || u.git.rev == nil || u.git.view.diff == nil || !strings.Contains(rowsText(u.git.view.diff), "+PUT") {
		t.Fatalf("%+v", u.git.log)
	}
	h.shot(t, "git-history")

	u.gitReset(u.git.log[1])
	h.settle()
	if u.modal == nil || u.modal.title[:5] != "Reset" {
		t.Fatalf("%+v %q", u.modal, u.git.err)
	}
	h.frame()
	h.shot(t, "git-reset")
	u.modal = nil

	u.gitCheckoutCommit(u.git.log[1])
	u.submitModal()
	h.settle()
	if !u.git.status.Detached() {
		t.Fatalf("%+v %q", u.git.status, u.git.err)
	}
	h.shot(t, "git-detached")

	u.gitDeleteBranch("feature/v2")
	h.settle()
	if u.modal == nil || !strings.Contains(u.modal.message, "1 commit") {
		t.Fatalf("%+v %q", u.modal, u.git.err)
	}
	h.shot(t, "git-delete-branch")
	u.modal = nil

	// Light theme.
	u.cfg.Prefs.Theme = "light"
	u.applyPrefs()
	u.gitSetTab(gitHistory)
	h.settle()
	h.shot(t, "git-light")
	setColors(false)

	// The palette offers Git, and picking a request leaves the Git screen.
	names := ""
	for _, c := range u.commands() {
		names += c.title + "\n"
	}
	if !strings.Contains(names, "Git: Push") {
		t.Error(names)
	}
	h.press(key.NameEscape, 0)
	if u.gitShown() {
		t.Error("Esc did not close the Git screen")
	}
}

// gitReload is F5 and the wait for what it starts.
func (u *UI) gitReload(t *testing.T) {
	t.Helper()
	u.reload()
	u.gitWait()
}

func TestGitPushAndPullRequest(t *testing.T) {
	h := newGitHarness(t)
	u := h.u
	// The remote looks like GitHub but everything still goes to the local bare repository.
	h.git("config", "remote.origin.url", "https://github.com/acme/api.git")
	h.git("config", "remote.origin.pushurl", h.remote)
	opened := ""
	defer func(f func(string) error) { gitBrowse = f }(gitBrowse)
	gitBrowse = func(link string) error { opened = link; return nil }

	h.git("switch", "-q", "-c", "topic")
	h.edit("api/health.yml", "info:", "docs: ok\ninfo:")
	h.git("commit", "-qam", "Document health")
	u.openGit(gitChanges)
	h.settle()

	// Push first, asking, then the host's compare page.
	u.gitPullRequest()
	h.settle()
	if u.modal == nil || u.modal.title != "Push first?" || opened != "" {
		t.Fatalf("%+v %q %q", u.modal, u.git.err, opened)
	}
	u.submitModal()
	h.settle()
	if opened != "https://github.com/acme/api/compare/main...topic?expand=1" || u.git.link != opened || u.modal != nil {
		t.Fatalf("%q %q %+v", opened, u.git.err, u.modal)
	}
	h.shot(t, "git-pr-done")
	if got := h.git("--git-dir", h.remote, "log", "-1", "--format=%s", "topic"); strings.TrimSpace(got) != "Document health" {
		t.Fatal(got)
	}

	// Pushing main asks first.
	h.git("switch", "-q", "main")
	u.gitReload(t)
	u.gitPush()
	h.settle()
	if u.modal == nil || u.modal.title != "Push main?" {
		t.Fatalf("%+v %q", u.modal, u.git.err)
	}
}

func TestGitConflictAndNoEngine(t *testing.T) {
	h := newGitHarness(t)
	u := h.u
	h.git("switch", "-q", "-c", "topic")
	h.edit("api/users/create-user.yml", "method: POST", "method: PUT")
	h.git("commit", "-qam", "put")
	h.edit("api/users/create-user.yml", "method: PUT", "method: PATCH")
	h.git("commit", "-qam", "patch")
	u.Focus()
	h.settle()

	// The button in the top bar opens and closes the screen.
	h.click(440, 24, pointer.ButtonPrimary)
	h.settle()
	if !u.gitShown() {
		t.Fatal("the button did not open the Git screen")
	}
	u.gitSetTab(gitHistory)
	h.settle()
	u.gitRevert(u.git.log[1])
	u.submitModal()
	h.settle()
	if u.git.status.State != "revert" || u.git.err == "" {
		t.Fatalf("%+v %q", u.git.status, u.git.err)
	}
	u.gitSetTab(gitChanges)
	h.settle()
	got := rowsText(h.show("api/users/create-user.yml"))
	if !strings.Contains(got, "couldn't read the new version") || !strings.Contains(got, "<<<<<<<") {
		t.Error(got)
	}
	h.shot(t, "git-conflict")
	u.gitAbort()
	u.submitModal()
	h.settle()
	if u.git.status.State != "" || len(u.git.status.Files) != 0 {
		t.Fatalf("%+v %q", u.git.status, u.git.err)
	}
	h.click(440, 24, pointer.ButtonPrimary)
	h.settle()
	if u.gitShown() {
		t.Fatal("the button did not close the Git screen")
	}

	// Without the resident engine the diff falls back to text.
	h.edit("api/users/create-user.yml", "method: PATCH", "method: HEAD")
	if runner.Native() {
		return // there is no running without the resident engine
	}
	plain := newHarness(t)
	plain.u.Open(filepath.Join(h.repo, "api"))
	plain.frame()
	plain.u.gitWait()
	plain.u.openGit(gitChanges)
	plain.frame()
	plain.u.gitWait()
	d := plain.u.git.view.diff
	if d == nil || d.fields != nil || !strings.Contains(rowsText(d), "resident engine") || !strings.Contains(rowsText(d), "method: HEAD") {
		t.Fatalf("%+v", d)
	}
	plain.shot(t, "git-no-engine")
}

func TestGitNames(t *testing.T) {
	yml := func(name, method string) []byte {
		return []byte("info:\n  name: " + name + "\n  type: http\nhttp:\n  method: " + method + "\n")
	}
	bru := []byte("meta {\r\n  name: Get pet\r\n  type: http\r\n}\r\n\r\nget {\r\n  url: x\r\n}\r\n")
	gql := []byte("meta {\n  name: Query\n  type: graphql\n}\n\npost {\n  url: x\n}\n")
	for _, c := range []struct {
		oldPath, path string
		old, cur      []byte
		label, method string
	}{
		{"a/x.yml", "a/x.yml", yml("One", "get"), yml("One", "put"), "One", "PUT"},
		{"a/x.yml", "a/x.yml", yml("One", "GET"), yml("Two", "GET"), "One → Two", "GET"},
		{"a/x.yml", "a/x.yml", yml("Gone", "DELETE"), nil, "Gone", "DELETE"},
		{"a/x.bru", "a/x.bru", nil, bru, "Get pet", "GET"},
		{"a/q.bru", "a/q.bru", gql, gql, "Query", "GQL"},
		{"a/x.yml", "a/x.yml", yml("Ours", "GET"), []byte("info:\n<<<<<<< HEAD\n  name: A\n=======\n  name: B\n>>>>>>> b\n"), "Ours", "GET"},
		{"a/folder.yml", "a/folder.yml", nil, []byte("info:\n  name: Users\n  type: folder\n"), "Folder: Users", ""},
		{"a/folder.bru", "a/folder.bru", nil, []byte("auth {\n}\n"), "Folder: a", ""},
		{"environments/local.yml", "environments/local.yml", nil, []byte("name: local\n"), "Environment: local", ""},
		{"environments/a.bru", "environments/b.bru", []byte("vars {\n}\n"), []byte("vars {\n}\n"), "Environment: a → b", ""},
		{"opencollection.yml", "opencollection.yml", nil, []byte("info:\n  name: C\n"), "Collection settings", ""},
		{"api/.env", "api/.env", nil, nil, ".env", ""},
		{"ci.yml", "ci.yml", nil, []byte("jobs:\n"), "", ""},
		{"a/big.yml", "a/big.yml", nil, nil, "", ""},
	} {
		if n := gitdiff.NameFile(c.oldPath, c.path, c.old, c.cur); n.Label() != c.label || n.Method != c.method {
			t.Errorf("%s: %q %q, want %q %q", c.path, n.Label(), n.Method, c.label, c.method)
		}
	}
}

func TestGitShowsNamesAndOpens(t *testing.T) {
	h := newGitHarness(t)
	u := h.u
	h.changeThings()
	if err := os.Remove(filepath.Join(h.repo, "api", "users", "get-user.yml")); err != nil {
		t.Fatal(err)
	}
	h.edit("api/users/folder.yml", "info:", "docs: People.\ninfo:")
	h.edit("api/users/new.yml", "", "info:\n  name: Brand new\n  type: http\nhttp:\n  method: GET\n  url: x\n")
	u.Focus()
	h.settle()
	u.openGit(gitChanges)
	h.settle()

	name := func(staged bool, p string) string { return u.git.names[gitSel{staged, "api/" + p}].Label() }
	for _, c := range []struct {
		staged     bool
		path, want string
	}{
		{false, "users/create-user.yml", "Create user"},
		{false, "users/get-user.yml", "Get user"}, // deleted: from the index
		{false, "users/new.yml", "Brand new"},
		{false, "users/folder.yml", "Folder: Users"},
		{false, "environments/local.yml", "Environment: local"},
		{true, "users/remove-user.yml", "Delete user"},
	} {
		if got := name(c.staged, c.path); !strings.EqualFold(got, c.want) {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}
	gtx := layout.Context{Now: time.Now().Add(time.Minute)} // past what hasDotEnv remembers
	for p, want := range map[string]bool{"api/users/create-user.yml": true, "api/users/folder.yml": true,
		"api/environments/local.yml": true, "api/.env": true, "api/opencollection.yml": true,
		"api/users/get-user.yml": false, "api/users/delete-user.yml": false, "README.md": false} {
		if _, ok := u.gitTarget(gtx, p); ok != want {
			t.Errorf("%s: can open %v, want %v", p, ok, want)
		}
	}

	d := h.show("api/users/create-user.yml")
	if d.name.Label() != "Create user" || d.name.Method != "PUT" {
		t.Fatalf("%+v", d.name)
	}
	h.shot(t, "git-names")
	u.collapsed["users"] = true
	u.filter.SetText("health")
	open := func(p string) {
		t.Helper()
		target, ok := u.gitTarget(gtx, p)
		if !ok {
			t.Fatal("can't open " + p)
		}
		u.gitOpen(target)
		h.frame()
		u.waitOps()
		h.frame()
	}
	open("api/users/create-user.yml")
	if u.gitShown() || u.selected != "users/create-user.yml" || u.collapsed["users"] || u.filter.Text() != "" || u.pageFor(u.selected) == nil {
		t.Fatalf("%q %v %q", u.selected, u.collapsed, u.filter.Text())
	}
	h.shot(t, "git-opened")
	u.openGit(u.git.tab)
	h.settle()
	if !u.gitShown() || u.git.sel.path != "api/users/create-user.yml" {
		t.Fatalf("%+v", u.git.sel)
	}
	open("api/environments/local.yml")
	if u.gitShown() || u.envs == nil || u.envs.name != "local" || u.envs.tab != envCollection {
		t.Fatalf("%+v", u.envs)
	}
	u.openGit(u.git.tab)
	h.settle()
	open("api/.env")
	if u.envs == nil || u.envs.tab != envDotEnv {
		t.Fatalf("%+v", u.envs)
	}

	// Clicking the heading of the diff and the row's "open" do the same.
	u.openGit(gitChanges)
	h.settle()
	h.show("api/health.yml")
	for _, what := range []string{"heading", "row"} {
		c := &u.git.view.openBtn
		if what == "row" {
			c = &u.gitRow("file:false:api/users/create-user.yml").open
		}
		c.Click()
		h.frame()
		if u.gitShown() {
			t.Fatalf("the %s did not open the file", what)
		}
		want := map[string]string{"heading": "health.yml", "row": "users/create-user.yml"}[what]
		if u.selected != want {
			t.Fatalf("%s: %q", what, u.selected)
		}
		u.openGit(gitChanges)
		h.settle()
	}

	// Commits and stashes name their files too.
	h.git("add", "-A")
	h.git("commit", "-qm", "Change things")
	u.gitReload(t)
	u.gitSetTab(gitHistory)
	h.settle()
	if u.git.rev == nil || u.git.rev.names["api/users/get-user.yml"].Label() == "" || u.git.rev.names["api/users/create-user.yml"].Method != "PUT" {
		t.Fatalf("%+v", u.git.rev)
	}
	h.shot(t, "git-names-history")
	h.edit("api/users/create-user.yml", "method: PUT", "method: PATCH")
	h.git("stash", "push", "-q")
	u.gitReload(t)
	u.gitSetTab(gitStashes)
	h.settle()
	if u.git.rev == nil || u.git.rev.names["api/users/create-user.yml"].Method != "PATCH" {
		t.Fatalf("%+v", u.git.rev)
	}
	h.shot(t, "git-names-stash")
}
