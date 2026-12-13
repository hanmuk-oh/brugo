package collection

import "testing"

func TestQueryMatchesTagsAndText(t *testing.T) {
	n := Node{Rel: "auth/basic.yml", Name: "Basic", URL: "{{serverUrl}}/auth/basic"}
	known := []string{"smoke", "smoke-slow", "My Tag"}
	for _, c := range []struct {
		query string
		tags  []string
		want  bool
	}{
		{"", nil, true},
		{"basic", nil, true},
		{"/AUTH/", nil, true},
		{"smoke", []string{"smoke"}, true}, // plain words find tags too
		{"smoke", nil, false},
		{"#smoke", []string{"smoke"}, true},
		{"#SMOKE", []string{"smoke"}, true},
		{"#smoke", []string{"smoke-slow"}, false}, // a whole tag means that tag
		{"#smo", []string{"smoke-slow"}, true},    // part of one, while typing
		{"#basic", []string{"smoke"}, false},      // # looks at tags only
		{"#smoke basic", []string{"smoke"}, true},
		{"#smoke other", []string{"smoke"}, false},
		{"#smoke #my", []string{"smoke", "My Tag"}, true},
		{"#smoke #my", []string{"smoke"}, false},
		{"#my tag", []string{"My Tag"}, true}, // a tag with a space in it
		{"#", nil, true},
	} {
		if got := ParseQuery(c.query, known).Match(n, c.tags); got != c.want {
			t.Errorf("%q against %v: %v", c.query, c.tags, got)
		}
	}
}
