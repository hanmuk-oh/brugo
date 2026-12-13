package ui

import (
	"slices"
	"strings"
	"testing"

	"gioui.org/io/key"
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
	if got := strings.Join(shownNames(u), ","); got != "Admin stats,List users" || u.filter.Text() != "" {
		t.Fatalf("filtered by smoke: %q, box %q", got, u.filter.Text())
	}
	u.filter.SetText("admin") // the box narrows what is ticked
	if got := strings.Join(shownNames(u), ","); got != "Admin stats" {
		t.Fatalf("smoke and admin: %q", got)
	}
	u.filter.SetText("")
	u.toggleTag("negative") // either tag
	if got := len(shownNames(u)); got != 3 {
		t.Fatalf("smoke or negative: %v", shownNames(u))
	}
	u.toggleMethod("POST")
	if got := shownNames(u); len(got) != 0 {
		t.Fatalf("and a method no request has: %v", got)
	}
	u.toggleMethod("POST")
	u.toggleTag("negative")
	u.toggleTag("smoke")
	h.frame()
	if u.filtering() {
		t.Fatalf("a second tick leaves %v", u.picked.Picked())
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

func TestFilterButton(t *testing.T) {
	h := runnerHarness(t)
	u := h.u
	u.waitOps()
	h.frame()
	u.filterBtn.Click()
	h.frame()
	if !u.filterOpen {
		t.Fatal("the button opens nothing")
	}
	u.methodChips["GET"].Click()
	u.tagBoxes["slowish"].Value = true
	u.toggleTag("slowish") // as a click on its box does
	h.frame()
	if got := strings.Join(u.picked.Picked(), " "); got != "GET #slowish" {
		t.Fatalf("picked %q", got)
	}
	h.press(key.NameEscape, 0)
	h.frame()
	if u.filterOpen || !u.filtering() {
		t.Fatalf("escape: open %v, filtering %v", u.filterOpen, u.filtering())
	}
	u.pickedChips["GET"].Click()
	h.frame()
	if got := strings.Join(u.picked.Picked(), " "); got != "#slowish" {
		t.Fatalf("after removing GET: %q", got)
	}
	u.filterBtn.Click()
	h.frame()
	u.filterClear.Click()
	h.frame()
	if u.filtering() {
		t.Errorf("cleared, still %v", u.picked.Picked())
	}
}
