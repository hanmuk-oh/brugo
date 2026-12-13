package cli

import (
	"net/http"
	"net/http/httptest"
	"runtime/debug"
	"runtime/metrics"
	"slices"
	"strconv"
	"testing"
)

func gogc() uint64 {
	s := []metrics.Sample{{Name: "/gc/gogc:percent"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// Scripts allocate much and keep little: a run of several requests collects less often, and
// puts the setting back.
func TestRunCollectsLessOften(t *testing.T) {
	for _, c := range []struct {
		name     string
		requests int
		env      string
		times    int // --iteration-count
		want     uint64
	}{
		{name: "several requests", requests: 2, want: 200},
		{name: "one request", requests: 1, want: 50},
		{name: "one request, repeated", requests: 1, times: 3, want: 200},
		{name: "GOGC is the user's choice", requests: 2, env: "50", want: 50},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("GOGC", c.env)
			before := debug.SetGCPercent(50)
			t.Cleanup(func() { debug.SetGCPercent(before) })
			var during []uint64
			srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				during = append(during, gogc())
			}))
			t.Cleanup(srv.Close)
			root := t.TempDir()
			put(t, root, "opencollection.yml", "opencollection: 1.0.0\n\ninfo:\n  name: GC\n  version: \"1\"\n")
			for i := range c.requests {
				name := string(rune('a' + i))
				put(t, root, name+".yml", "info:\n  name: "+name+"\n  type: http\n\nhttp:\n  method: GET\n  url: "+srv.URL+"\n")
			}

			times := max(c.times, 1)
			if code, out := run(t, root, "--iteration-count", strconv.Itoa(times)); code != 0 {
				t.Fatalf("exit %d:\n%s", code, out)
			}

			if want := slices.Repeat([]uint64{c.want}, c.requests*times); !slices.Equal(during, want) {
				t.Errorf("GOGC during the run: %v, want %v", during, want)
			}
			if after := gogc(); after != 50 {
				t.Errorf("GOGC after the run: %d, want 50", after)
			}
		})
	}
}
