package runner

import (
	"bufio"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed sidecar.js
var sidecarJS []byte

var debug = os.Getenv("BRUGO_DEBUG") != ""

func debugf(format string, args ...any) {
	if debug {
		fmt.Fprintf(os.Stderr, "brugo: "+format+"\n", args...)
	}
}

// LocateCLI finds the @usebruno/cli package directory behind the bru executable:
// $BRU_CLI_DIR, a symlink to .../cli/bin/bru.js (npm), or a shell shim that names it (pnpm).
func LocateCLI(bru string) (string, error) {
	if d := os.Getenv("BRU_CLI_DIR"); d != "" {
		return checkCLI(d)
	}
	bin, err := exec.LookPath(bru)
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(bin); err == nil && strings.HasSuffix(real, ".js") {
		return checkCLI(filepath.Dir(filepath.Dir(real)))
	}
	f, err := os.Open(bin)
	if err != nil {
		return "", err
	}
	defer f.Close()
	head, _ := io.ReadAll(io.LimitReader(f, 64<<10))
	dir := shimTarget(head, filepath.Dir(bin))
	if dir == "" {
		return "", fmt.Errorf("cannot find @usebruno/cli behind %s (set BRU_CLI_DIR)", bin)
	}
	return checkCLI(dir)
}

var shimRE = regexp.MustCompile(`([^\s"']*@usebruno[/\\]cli)[/\\]bin[/\\]bru\.js`)

// shimTarget returns the cli package dir named by a shell (pnpm) or .cmd (npm on Windows) shim
// that lives in binDir, or "" if it names none.
func shimTarget(head []byte, binDir string) string {
	m := shimRE.FindSubmatch(head)
	if m == nil {
		return ""
	}
	dir := strings.ReplaceAll(string(m[1]), `\`, "/")
	for _, v := range []string{"$basedir", "%~dp0", "%dp0%"} {
		dir = strings.ReplaceAll(dir, v, binDir)
	}
	return filepath.Clean(dir)
}

func checkCLI(dir string) (string, error) {
	if _, err := os.Stat(filepath.Join(dir, "src", "runner", "run-single-request.js")); err != nil {
		return "", fmt.Errorf("%s does not look like @usebruno/cli: %w", dir, err)
	}
	return dir, nil
}

type reply struct {
	ID        int             `json:"id"`
	Ok        *bool           `json:"ok"`
	Event     string          `json:"event"`
	Result    json.RawMessage `json:"result"`
	Done      bool            `json:"done"`
	Cancelled bool            `json:"cancelled"`
	Log       string          `json:"log"`
	Error     string          `json:"error"`
	Vars      map[string]any  `json:"vars"`
	Prompts   []string        `json:"prompts"`
	Version   string          `json:"version"`
	NodeVer   string          `json:"nodeVersion"`
	NodePath  string          `json:"nodePath"`
	raw       []byte
}

type pending struct {
	onEvent func(reply)
	onDone  func(reply)
}

// sidecar is the resident Node process speaking line-delimited JSON.
type sidecar struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser

	mu      sync.Mutex
	next    int
	calls   map[int]*pending
	dead    bool
	deadErr error

	ready   chan struct{}
	version string
	node    struct{ version, path string }
	script  string

	onConsole func(line []byte) // guarded by mu
}

func startSidecar(cliDir string) (*sidecar, error) {
	sum := sha256.Sum256(sidecarJS)
	cache, err := os.UserCacheDir()
	if err != nil {
		cache = os.TempDir()
	}
	script := filepath.Join(cache, "brugo", "sidecar-"+hex.EncodeToString(sum[:6])+".js")
	if _, err := os.Stat(script); err != nil {
		if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(script, sidecarJS, 0o644); err != nil {
			return nil, err
		}
	}
	node := os.Getenv("BRU_NODE")
	if node == "" {
		node = "node"
	}
	// --expose-gc: it hands memory back after a large response (see "run" in sidecar.js).
	cmd := exec.Command(node, "--expose-gc", script, cliDir)
	ownGroup(cmd)
	untie(cmd)
	cmd.Stderr = io.Discard
	if debug {
		cmd.Stderr = os.Stderr
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &sidecar{cmd: cmd, stdin: stdin, calls: map[int]*pending{}, ready: make(chan struct{}), script: script}
	go s.read(stdout)

	select {
	case <-s.ready:
	case <-time.After(20 * time.Second):
		s.close()
		return nil, errors.New("sidecar did not start within 20s")
	}
	if s.isDead() {
		return nil, fmt.Errorf("sidecar exited: %v", s.deadErr)
	}
	// Verify the internals we rely on actually load.
	got := make(chan reply, 1)
	s.call(map[string]any{"op": "ping"}, nil, func(r reply) { got <- r })
	r := <-got
	if r.Ok == nil || !*r.Ok {
		s.close()
		return nil, fmt.Errorf("sidecar ping failed: %s", r.Error)
	}
	s.version = r.Version
	s.node.version, s.node.path = r.NodeVer, r.NodePath
	return s, nil
}

func (s *sidecar) read(stdout io.Reader) {
	// A line per message, each in memory of its own: one with a large response in it must not
	// leave a buffer of that size behind for as long as the sidecar runs.
	in := bufio.NewReaderSize(stdout, 64<<10)
	var err error
	for err == nil {
		var line []byte
		line, err = in.ReadBytes('\n')
		var r reply
		if json.Unmarshal(line, &r) != nil {
			continue
		}
		if r.Event == "" {
			r.raw = line
		}
		if r.ID == 0 && r.Event == "console" {
			s.mu.Lock()
			f := s.onConsole
			s.mu.Unlock()
			if f != nil {
				f(line)
			}
			continue
		}
		if r.ID == 0 && r.Event == "ready" {
			close(s.ready)
			continue
		}
		s.mu.Lock()
		p := s.calls[r.ID]
		if p != nil && r.Event == "" && r.Ok != nil {
			delete(s.calls, r.ID)
		}
		s.mu.Unlock()
		switch {
		case p == nil:
		case r.Event != "":
			if p.onEvent != nil {
				p.onEvent(r)
			}
		case r.Ok != nil && p.onDone != nil:
			p.onDone(r)
		}
	}
	if err == io.EOF {
		err = errors.New("sidecar closed its output")
	}
	if s.cmd != nil {
		if werr := s.cmd.Wait(); werr != nil {
			err = fmt.Errorf("%v (%v)", err, werr)
		}
	}
	debugf("sidecar stopped: %v", err)
	s.mu.Lock()
	s.dead, s.deadErr = true, err
	calls := s.calls
	s.calls = map[int]*pending{}
	s.mu.Unlock()
	select {
	case <-s.ready:
	default:
		close(s.ready)
	}
	f := false
	for id, p := range calls {
		if p.onDone != nil {
			p.onDone(reply{ID: id, Ok: &f, Done: true, Error: "engine stopped: " + err.Error()})
		}
	}
}

func (s *sidecar) isDead() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.dead
}

// call sends a command; onEvent gets streamed events, onDone the final reply (always called once).
func (s *sidecar) call(msg map[string]any, onEvent, onDone func(reply)) int {
	s.mu.Lock()
	if s.dead {
		s.mu.Unlock()
		f := false
		if onDone != nil {
			onDone(reply{Ok: &f, Done: true, Error: "engine stopped"})
		}
		return 0
	}
	s.next++
	id := s.next
	s.calls[id] = &pending{onEvent: onEvent, onDone: onDone}
	msg["id"] = id
	b, _ := json.Marshal(msg)
	_, err := s.stdin.Write(append(b, '\n'))
	if err != nil {
		delete(s.calls, id)
	}
	s.mu.Unlock()
	if err != nil && onDone != nil {
		f := false
		onDone(reply{ID: id, Ok: &f, Done: true, Error: err.Error()})
	}
	return id
}

func (s *sidecar) close() {
	_ = s.stdin.Close()
	if s.cmd != nil && s.cmd.Process != nil {
		killTree(s.cmd)
	}
}
