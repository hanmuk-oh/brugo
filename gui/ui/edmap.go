package ui

import (
	"weak"

	"gioui.org/widget"
)

// edMap is what the UI knows about editors. It does not keep them alive: tabs are closed and
// lists rebuilt, and their editors, with the text in them, must be able to go.
type edMap[V any] map[weak.Pointer[widget.Editor]]*V

func (m edMap[V]) sweep() {
	for k := range m {
		if k.Value() == nil {
			delete(m, k)
		}
	}
}

// sweepEditors drops, now and then, what belonged to editors that are gone.
func (u *UI) sweepEditors() {
	if u.frameCount++; u.frameCount%256 == 0 {
		u.spans.sweep()
		u.hovers.sweep()
		u.bars.sweep()
	}
}
