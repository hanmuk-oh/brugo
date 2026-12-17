package main

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// onWayland tells that e is the window's first handle on a Wayland compositor, where an
// undecorated window is moved and resized by its own edges (X11 gives no such thing).
func onWayland(e event.Event) bool {
	v, ok := e.(app.WaylandViewEvent)
	return ok && v.Valid() // an empty one comes when the window is gone
}
