package ui

import "github.com/hanmuk-oh/brugo/internal/collection"

// File operations run on the engine in the background; the reply is applied on the UI goroutine.

// inOrder runs work off the UI goroutine after everything queued before it, so that a save
// can't be overtaken by the rename or reload that follows it.
func (u *UI) inOrder(work func()) {
	prev, done := u.opTail, make(chan struct{})
	u.opTail = done
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		work()
	}()
}

func (u *UI) call(op string, args map[string]any, then func(map[string]any)) {
	u.pending++
	gen := u.gen
	u.inOrder(func() {
		out, err := u.engine.Call(op, args)
		u.post(func() {
			u.pending--
			if gen != u.gen { // another collection was opened meanwhile
				return
			}
			if err != nil {
				u.summary = "Error: " + err.Error()
				return
			}
			if then != nil {
				then(out)
			}
		})
	})
}

// waitOps blocks until no file operation is in flight (tests).
func (u *UI) waitOps() {
	for u.pending > 0 {
		(<-u.events)()
	}
}

// refresh re-reads the tree from disk and selects rel.
func (u *UI) refresh(rel string) {
	u.col = collection.Load(u.col.Root, u.col.Format)
	u.gitRefresh() // saves, F5 and window focus all come through here
	if rel != "" && u.node(rel) != nil {
		u.selected = rel
		// make sure it is visible
		for d := parentDir(rel); d != ""; d = parentDir(d) {
			delete(u.collapsed, d)
		}
	} else if u.selected != collectionSel && u.node(u.selected) == nil {
		u.selected = ""
	}
}

func pathOf(out map[string]any) string {
	s, _ := out["path"].(string)
	return s
}
