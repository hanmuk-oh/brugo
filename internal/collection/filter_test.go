package collection

import (
	"slices"
	"testing"
)

func TestFilter(t *testing.T) {
	get, post := Node{Method: "GET"}, Node{Method: "POST"}
	var f Filter
	if f.Active() || !f.Match(get, nil) {
		t.Fatal("an empty filter hides nothing")
	}
	f.ToggleMethod("GET")
	f.ToggleMethod("PUT")
	if !f.Match(get, nil) || f.Match(post, nil) {
		t.Error("any of the ticked methods")
	}
	f.ToggleTag("smoke")
	f.ToggleTag("nightly")
	if !f.Match(get, []string{"Nightly", "x"}) || f.Match(get, []string{"x"}) || f.Match(post, []string{"smoke"}) {
		t.Error("a ticked method and one of the ticked tags")
	}
	if got := f.Picked(); !slices.Equal(got, []string{"GET", "PUT", "#nightly", "#smoke"}) {
		t.Errorf("picked %v", got)
	}
	f.Drop("#smoke")
	f.Drop("PUT")
	if got := f.Picked(); !slices.Equal(got, []string{"GET", "#nightly"}) {
		t.Errorf("after dropping two: %v", got)
	}
	f.Keep([]string{"POST"}, []string{"nightly"})
	if got := f.Picked(); !slices.Equal(got, []string{"#nightly"}) {
		t.Errorf("kept what the collection has: %v", got)
	}
	f.Clear()
	if f.Active() {
		t.Error("cleared")
	}
}

func TestMethods(t *testing.T) {
	nodes := []Node{{Method: "WS"}, {Method: "DELETE"}, {IsDir: true}, {Method: "GET"}, {Method: "PURGE"}, {Method: "GET"}, {Method: "POST"}, {}}
	got := Methods(nodes)
	want := []MethodCount{{"GET", 2}, {"POST", 1}, {"DELETE", 1}, {"PURGE", 1}, {"WS", 1}}
	if !slices.Equal(got, want) {
		t.Errorf("methods %v", got)
	}
}
