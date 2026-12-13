package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// A file may keep its query only in the URL; the Params tab shows it all the same.
func TestQueryOnlyInTheURLShowsInParams(t *testing.T) {
	h := liveHarness(t)
	file := "info:\n  name: List\n  type: http\n  seq: 1\n\nhttp:\n  method: GET\n  url: \"{{baseUrl}}/users?limit=10\"\n"
	if err := os.WriteFile(filepath.Join(h.u.col.Root, "list.yml"), []byte(file), 0o644); err != nil {
		t.Fatal(err)
	}
	h.u.reload()
	h.u.waitJobs()
	p := h.open(t, "list.yml")
	d := p.draft
	if len(d.params) != 1 || d.params[0].key.Text() != "limit" || d.params[0].val.Text() != "10" {
		t.Fatalf("params: %d", len(d.params))
	}
	h.frame()
	if d.dirty || d.url.Text() != "{{baseUrl}}/users?limit=10" {
		t.Fatalf("opening changed the request: dirty=%v url=%q", d.dirty, d.url.Text())
	}
}
