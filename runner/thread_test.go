package runner

import (
	"runtime"
	"testing"
	"time"
)

// The engine must not die with the OS thread that happened to start it.
func TestSidecarOutlivesStartingThread(t *testing.T) {
	cli, err := LocateCLI(BruBin())
	if err != nil {
		t.Skip("bru CLI not available:", err)
	}
	const n = 4 // at least one of them lands on a thread that really exits
	ch := make(chan *sidecar, n)
	for range n {
		go func() {
			runtime.LockOSThread() // never unlocked: the thread exits with this goroutine
			s, err := startSidecar(cli)
			if err != nil {
				t.Error(err)
			}
			ch <- s
		}()
	}
	var all []*sidecar
	for range n {
		if s := <-ch; s != nil {
			all = append(all, s)
			defer s.close()
		}
	}
	time.Sleep(500 * time.Millisecond)
	for i, s := range all {
		if s.isDead() {
			t.Errorf("sidecar %d was killed when its starting thread exited", i)
		}
	}
}
