package runner

import (
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/hanmuk-oh/brugo/engine"
)

var brunoCLI atomic.Bool

// UseBrunoCLI chooses the Node sidecar over brugo's own engine. A running Engine takes it up
// when it is restarted.
func UseBrunoCLI(use bool) { brunoCLI.Store(use) }

// EngineForced reports whether BRUGO_ENGINE decides the engine, whatever UseBrunoCLI says.
func EngineForced() bool { return os.Getenv("BRUGO_ENGINE") != "" }

// Native reports whether requests run in brugo's own Go engine, which they do unless the Node
// sidecar is chosen, with UseBrunoCLI or BRUGO_ENGINE=node.
func Native() bool {
	if v := os.Getenv("BRUGO_ENGINE"); v != "" {
		return v != "node"
	}
	return !brunoCLI.Load()
}

// nativeLacks are the auth modes and request types the Go engine does not do.
var nativeLacks = []string{"digest", "ntlm", "awsv4", "wsse", "oauth1", "akamaiEdgegrid", "grpc", "grpc-request"}

// Lacks reports whether the engine in use cannot do feature: an auth mode or a request type.
func Lacks(feature string) bool { return Native() && slices.Contains(nativeLacks, feature) }

// startNative runs the Go engine in this process, spoken to as the sidecar is.
func startNative() (*sidecar, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go func() {
		err := engine.Serve(inR, outW)
		outW.CloseWithError(err)
	}()
	s := &sidecar{stdin: newQueue(inW), calls: map[int]*pending{}, ready: make(chan struct{})}
	go s.read(outR)
	<-s.ready
	got := make(chan reply, 1)
	s.call(map[string]any{"op": "ping"}, nil, func(r reply) { got <- r })
	s.version = (<-got).Version
	return s, nil
}

// queue takes commands without waiting for the engine to read them, as a process's pipe does:
// call writes with the lock held that reading the engine's replies needs.
type queue struct {
	mu      sync.Mutex
	more    *sync.Cond
	waiting [][]byte
	closed  bool
}

func newQueue(to io.WriteCloser) *queue {
	q := &queue{}
	q.more = sync.NewCond(&q.mu)
	go func() {
		defer to.Close()
		for {
			q.mu.Lock()
			for len(q.waiting) == 0 && !q.closed {
				q.more.Wait()
			}
			if len(q.waiting) == 0 {
				q.mu.Unlock()
				return
			}
			b := q.waiting[0]
			q.waiting = q.waiting[1:]
			q.mu.Unlock()
			if _, err := to.Write(b); err != nil {
				q.Close()
				return
			}
		}
	}()
	return q
}

func (q *queue) Write(b []byte) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return 0, io.ErrClosedPipe
	}
	q.waiting = append(q.waiting, slices.Clone(b))
	q.more.Signal()
	return len(b), nil
}

func (q *queue) Close() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.more.Signal()
	return nil
}
