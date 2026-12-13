package runner

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// EngineState is where the resident engine stands.
type EngineState int

const (
	EngineStarting EngineState = iota
	EngineResident             // one Node process serves every run
	EnginePerRun               // it isn't available: `bru run` per send
)

// Info is what brugo knows about the engine in use. Unknown values are empty.
type Info struct {
	State       EngineState
	CLIVersion  string
	NodeVersion string
	Bru         string // the bru executable
	CLIDir      string // the @usebruno/cli package
	Node        string // the node executable
	PID         int    // of the resident process
	Error       string // why there is no resident process
}

// Info describes the engine without starting or running anything.
func (e *Engine) Info() Info {
	e.mu.Lock()
	defer e.mu.Unlock()
	select {
	case <-e.ready:
	default:
		return Info{State: EngineStarting, Bru: e.bru}
	}
	if sc := e.sc; sc != nil {
		sc.mu.Lock()
		dead, why := sc.dead, sc.deadErr
		sc.mu.Unlock()
		in := Info{State: EngineResident, CLIVersion: sc.version, NodeVersion: sc.node.version,
			Bru: lookPath(e.bru), CLIDir: e.cliDir, Node: sc.node.path, PID: os.Getpid()}
		if sc.cmd != nil {
			in.PID = sc.cmd.Process.Pid
		}
		if dead {
			in.State, in.PID = EnginePerRun, 0
			if why != nil {
				in.Error = why.Error()
			}
		}
		return in
	}
	in := e.missing
	in.State, in.Error = EnginePerRun, e.fallback
	return in
}

func lookPath(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return name
}

// probe finds out what it can when the sidecar didn't start.
func probe(bru, cliDir string) Info {
	node := os.Getenv("BRU_NODE")
	if node == "" {
		node = "node"
	}
	in := Info{Bru: lookPath(bru), CLIDir: cliDir, Node: lookPath(node), NodeVersion: versionOf(node)}
	var pkg struct{ Version string }
	if b, err := os.ReadFile(filepath.Join(cliDir, "package.json")); cliDir != "" && err == nil && json.Unmarshal(b, &pkg) == nil {
		in.CLIVersion = pkg.Version
	} else {
		in.CLIVersion = versionOf(bru)
	}
	return in
}

// versionOf is the first line of `program --version`, "" if it can't be had.
func versionOf(program string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return line
}
