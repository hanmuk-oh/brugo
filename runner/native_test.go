package runner

import "testing"

func TestEngineStarts(t *testing.T) {
	e := NewEngine()
	defer e.Close()
	<-e.ready
	if !e.Resident() || e.Info().Version != "go-1" {
		t.Fatalf("%+v", e.Info())
	}
}
