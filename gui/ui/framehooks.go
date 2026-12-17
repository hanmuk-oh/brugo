package ui

import "gioui.org/io/event"

// FrameHooks are set by the program on the platforms where a window can lose its system frame.
// The file browser, a window of its own, uses them to do the same as the main window.
var FrameHooks struct {
	// X11 returns the controls of an X11 window, with its frame removed, from its handle.
	X11 func(event.Event) WindowControls
	// Wayland tells that an event is the handle of a Wayland window.
	Wayland func(event.Event) bool
}
