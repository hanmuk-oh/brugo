package engine

import "testing"

func TestWindowsCertsFollowThePreferences(t *testing.T) {
	for _, c := range []struct {
		name  string
		prefs rnPrefs
		want  bool
	}{
		{"by default", rnPrefs{}, true},
		{"switched off", rnPrefs{NoWindowsCerts: true}, false},
		{"not needed when nothing is verified", rnPrefs{Insecure: true}, false},
		{"not used when only the file is trusted", rnPrefs{CACert: "ca.pem", CAOnly: true}, false},
		{"used with a file added to the defaults", rnPrefs{CACert: "ca.pem"}, true},
	} {
		r := &rnRun{col: &rnCollection{}, prefs: c.prefs}
		if got := r.options(nil, nil).WindowsCerts; got != c.want {
			t.Errorf("%s: WindowsCerts = %v, want %v", c.name, got, c.want)
		}
	}
}
