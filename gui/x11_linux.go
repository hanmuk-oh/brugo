//go:build linux && !android && !nox11

package main

/*
#cgo linux pkg-config: x11
#include <X11/Xlib.h>
#include <X11/Xatom.h>
#include <stdlib.h>

static void undecorate(Display *d, Window w) {
	// _MOTIF_WM_HINTS: flags = MWM_HINTS_DECORATIONS, decorations = none.
	long hints[5] = {2, 0, 0, 0, 0};
	Atom a = XInternAtom(d, "_MOTIF_WM_HINTS", False);
	XChangeProperty(d, w, a, a, 32, PropModeReplace, (unsigned char *)hints, 5);
	XFlush(d);
}

static void clientMessage(Display *d, Window w, Atom type, long a, long b, long c, long e, long f) {
	XEvent ev = {0};
	ev.xclient.type = ClientMessage;
	ev.xclient.window = w;
	ev.xclient.message_type = type;
	ev.xclient.format = 32;
	ev.xclient.data.l[0] = a;
	ev.xclient.data.l[1] = b;
	ev.xclient.data.l[2] = c;
	ev.xclient.data.l[3] = e;
	ev.xclient.data.l[4] = f;
	XSendEvent(d, DefaultRootWindow(d), False, SubstructureRedirectMask | SubstructureNotifyMask, &ev);
	XFlush(d);
}

// _NET_WM_MOVERESIZE: the window manager takes the pointer and moves or sizes the window.
static void moveresize(Display *d, Window w, int dir) {
	Window root, child;
	int rx, ry, wx, wy;
	unsigned int mask;
	XQueryPointer(d, w, &root, &child, &rx, &ry, &wx, &wy, &mask);
	XUngrabPointer(d, CurrentTime);
	clientMessage(d, w, XInternAtom(d, "_NET_WM_MOVERESIZE", False), rx, ry, dir, 1, 1);
}

static void setMaximized(Display *d, Window w, int on) {
	clientMessage(d, w, XInternAtom(d, "_NET_WM_STATE", False), on ? 1 : 0,
		XInternAtom(d, "_NET_WM_STATE_MAXIMIZED_HORZ", False),
		XInternAtom(d, "_NET_WM_STATE_MAXIMIZED_VERT", False), 1, 0);
}

static int isMaximized(Display *d, Window w) {
	Atom type, vert = XInternAtom(d, "_NET_WM_STATE_MAXIMIZED_VERT", False);
	int format, found = 0;
	unsigned long n, after;
	unsigned char *data = NULL;
	if (XGetWindowProperty(d, w, XInternAtom(d, "_NET_WM_STATE", False), 0, 64, False, XA_ATOM,
			&type, &format, &n, &after, &data) == Success && data) {
		for (unsigned long i = 0; i < n; i++)
			if (((Atom *)data)[i] == vert)
				found = 1;
		XFree(data);
	}
	return found;
}

static void iconify(Display *d, Window w) {
	XIconifyWindow(d, w, DefaultScreen(d));
	XFlush(d);
}
*/
import "C"

import (
	"unsafe"

	"gioui.org/app"
	"gioui.org/io/event"

	"github.com/hanmuk-oh/brugo/gui/ui"
)

// x11Window does for an undecorated X11 window what Gio leaves to the window manager's frame:
// moving, sizing, minimizing and maximizing. It uses Gio's own display connection, which Gio
// opens with XInitThreads.
type x11Window struct {
	d *C.Display
	w C.Window
}

// x11Controls returns the controls of the window e is the handle of, with its frame removed.
func x11Controls(e event.Event) ui.WindowControls {
	v, ok := e.(app.X11ViewEvent)
	if !ok || !v.Valid() {
		return nil
	}
	x := &x11Window{(*C.Display)(unsafe.Pointer(v.Display)), C.Window(v.Window)}
	C.undecorate(x.d, x.w)
	return x
}

func (x *x11Window) Move()           { C.moveresize(x.d, x.w, 8) }
func (x *x11Window) Resize(dir int)  { C.moveresize(x.d, x.w, C.int(dir)) }
func (x *x11Window) Minimize()       { C.iconify(x.d, x.w) }
func (x *x11Window) Maximized() bool { return C.isMaximized(x.d, x.w) != 0 }
func (x *x11Window) SetMaximized(on bool) {
	v := C.int(0)
	if on {
		v = 1
	}
	C.setMaximized(x.d, x.w, v)
}
