package ui

import (
	"slices"
	"strings"
	"testing"
)

func shownNames(u *UI) (out []string) {
	for _, i := range u.visible() {
		out = append(out, u.col.Nodes[i].Name)
	}
	return out
}

func TestFindRequestsByTag(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	u.waitOps()
	h.frame()
	if got := strings.Join(u.tagNames, ","); got != "negative,slowish,smoke" {
		t.Fatalf("tags of the collection: %q", got)
	}
	if got := u.tags["users/list.yml"]; !slices.Equal(got, []string{"smoke"}) {
		t.Fatalf("tags of a request: %v", got)
	}

	u.toggleTag("smoke")
	h.frame()
	if got := strings.Join(shownNames(u), ","); got != "Admin stats,List users" || u.filter.Text() != "#smoke" {
		t.Fatalf("filtered by smoke: %q, box %q", got, u.filter.Text())
	}
	u.toggleTag("smoke")
	h.frame()
	if u.filter.Text() != "" {
		t.Fatalf("a second press leaves %q", u.filter.Text())
	}

	u.filter.SetText("negative") // a plain word finds tags too
	if got := strings.Join(shownNames(u), ","); got != "Get missing user" {
		t.Fatalf("plain word: %q", got)
	}
	u.filter.SetText("")

	u.openPalette(false)
	u.palette.query = "#smoke"
	var found []string
	for _, c := range u.palette.matches() {
		found = append(found, c.title)
	}
	if strings.Join(found, ",") != "Admin stats,List users" {
		t.Errorf("palette: %v", found)
	}
}

// A tag saved on a request shows without opening anything again.
func TestTagsFollowASave(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	p := h.open(t, "health.yml")
	p.draft.tags = append(p.draft.tags, &tagChip{name: "nightly"})
	u.save(p)
	u.waitOps()
	h.frame()
	u.waitOps()
	h.frame()
	if !slices.Contains(u.tagNames, "nightly") || !slices.Equal(u.tags["health.yml"], []string{"nightly"}) {
		t.Errorf("after the save: %v, %v", u.tagNames, u.tags["health.yml"])
	}
}
