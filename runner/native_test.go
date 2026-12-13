package runner

import "testing"

func TestLacksOnlyWithTheGoEngine(t *testing.T) {
	t.Setenv("BRUGO_ENGINE", "node")
	if Lacks("digest") {
		t.Error("the Node engine does digest")
	}
	t.Setenv("BRUGO_ENGINE", "")
	if !Lacks("digest") || !Lacks("grpc-request") || Lacks("bearer") {
		t.Error("wrong list")
	}
}

func TestNativeEngineStarts(t *testing.T) {
	t.Setenv("BRUGO_ENGINE", "")
	e := NewEngine("bru")
	defer e.Close()
	<-e.ready
	if !e.Resident() || e.Info().CLIVersion != "go-1" {
		t.Fatalf("%+v", e.Info())
	}
}
