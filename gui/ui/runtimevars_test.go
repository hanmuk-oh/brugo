package ui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"github.com/hanmuk-oh/brugo/runner"
)

func TestSecretRuntimeVars(t *testing.T) {
	for _, c := range []struct {
		name, value string
		secret      bool
	}{
		{"token", "abc", true},
		{"userId", "42", false},
		{"login", `{"user":"a","access_token":"abc"}`, true},
		{"list", `[{"password":"x"}]`, true},
		{"user", `{"id":1,"name":"Ada"}`, false},
		{"header", "Bearer abc", true},
	} {
		if got := varSecret(c.name, c.value); got != c.secret {
			t.Errorf("varSecret(%q, %q) = %v", c.name, c.value, got)
		}
	}
}

func TestRuntimeVarsWithoutResidentEngine(t *testing.T) {
	if runner.Native() {
		t.Skip("the Go engine is always resident")
	}
	h := newHarness(t)
	h.wait(t, "the fallback", func() bool { return h.u.engine.Status() != "starting engine…" })
	if got := h.u.varsLabel(); got != "Runtime vars (n/a)" {
		t.Errorf("label = %q", got)
	}
	h.u.openVars()
	h.frame()
	h.shot(t, "vars-unavailable")
	h.press(key.NameEscape, 0)
	if h.u.runtimeVars.open {
		t.Error("Esc didn't close the popup")
	}
}

func TestRuntimeVarsPopup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"token":"s3cret","user":{"id":1,"name":"Ada","roles":["admin","dev"]}}`))
	}))
	defer srv.Close()
	h := liveHarness(t)
	u := h.u
	script := "info:\n  name: Set\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \"" + srv.URL + "\"\n\n" +
		"runtime:\n  scripts:\n    - type: after-response\n      code: |-\n" +
		"        bru.setVar(\"token\", res.body.token);\n" +
		"        bru.setVar(\"user\", res.body.user);\n" +
		"        bru.setVar(\"note\", \"one\\ntwo\\nthree\\nfour\\nfive\");\n" +
		"        bru.setVar(\"long\", \"abcdefghij \".repeat(80));\n" +
		"        for (let i = 0; i < 5; i++) bru.setVar(\"item\" + i, i);\n"
	if err := os.WriteFile(filepath.Join(u.col.Root, "set.yml"), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	u.reload()
	count := func(label string) {
		t.Helper()
		h.wait(t, label+", have "+u.varsLabel(), func() bool { return u.varsLabel() == label && u.runtimeVars.busy == 0 })
	}
	count("Runtime vars (0)")
	h.sendNow(t, "set.yml")
	count("Runtime vars (9)")

	u.openVars()
	count("Runtime vars (9)")
	h.frame()
	var names []string
	for _, e := range u.runtimeVars.entries {
		names = append(names, e.Name)
	}
	if got := strings.Join(names, " "); got != "item0 item1 item2 item3 item4 long note token user" {
		t.Errorf("names = %q", got)
	}
	h.shot(t, "vars-popup")
	token := u.runtimeVars.row(u.runtimeVars.entries[7])
	if !token.secret || token.reveal {
		t.Errorf("token not masked: %+v", token)
	}
	u.runtimeVars.filter.SetText("s3cr") // a masked value isn't searched
	if n := len(u.runtimeVars.filteredVars()); n != 0 {
		t.Errorf("filter found a masked value: %d", n)
	}
	u.runtimeVars.filter.SetText("o")
	h.frame()
	h.shot(t, "vars-filtered")
	for _, e := range u.runtimeVars.filteredVars() {
		u.runtimeVars.row(e).expanded, u.runtimeVars.row(e).reveal = true, true
	}
	h.frame()
	h.shot(t, "vars-expanded")

	token.delBtn.Click()
	h.frame()
	count("Runtime vars (8)")
	if _, ok := u.vars["token"]; ok {
		t.Error("the Variables tab still has token")
	}

	u.runtimeVars.clearBtn.Click()
	h.frame()
	if u.modal == nil {
		t.Fatal("clear all didn't ask")
	}
	h.shot(t, "vars-confirm")
	h.press(key.NameEscape, 0) // closes the question only
	if u.modal != nil || !u.runtimeVars.open {
		t.Fatalf("Esc on the question: modal %v, open %v", u.modal, u.runtimeVars.open)
	}
	u.runtimeVars.clearBtn.Click()
	h.frame()
	u.submitModal()
	count("Runtime vars (0)")
	h.shot(t, "vars-empty")

	h.click(20, 100, pointer.ButtonPrimary)
	if u.runtimeVars.open {
		t.Error("a click outside didn't close the popup")
	}
	u.openVars()
	h.frame()
	h.press(key.NameEscape, 0)
	if u.runtimeVars.open {
		t.Error("Esc didn't close the popup")
	}

	// The Runner, Reset from the menu, and another collection.
	h.openRun("")
	u.startPlan(runner.Plan{Paths: []string{"set.yml"}})
	h.finishRun()
	count("Runtime vars (9)")
	u.engine.ResetVars() // as the menu does
	u.vars = nil
	count("Runtime vars (0)")
	h.sendNow(t, "set.yml")
	count("Runtime vars (9)")
	u.Open(filepath.Join("..", "..", "examples", "sample-api"))
	count("Runtime vars (0)")
}
