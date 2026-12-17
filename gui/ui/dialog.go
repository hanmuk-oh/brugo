package ui

import (
	"errors"
	"os"
	"path/filepath"
	"sync"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"
)

// dialog is the file browser's own window. It runs on its own goroutine and only talks to
// the main window through UI.post.
type dialog struct {
	mu sync.Mutex
	w  *app.Window
}

func (d *dialog) raise() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.w.Perform(system.ActionRaise)
}

// Handle remembers the main window's native handle so native dialogs can be modal to it.
func (u *UI) Handle(e event.Event) {
	if h, ok := windowHandle(e); ok {
		u.hwnd = h
	}
	if c, ok := e.(app.ConfigEvent); ok {
		u.frame.maximized = c.Config.Mode == app.Maximized
	}
}

// openNative shows the Explorer folder dialog for Open Collection.
func (u *UI) openNative(start string) {
	if u.picking {
		return
	}
	u.picking = true
	owner := u.hwnd
	go func() {
		path, ok, err := pickFolderNative(owner, "Open Collection", start)
		u.post(func() {
			u.picking = false
			switch {
			case err != nil:
				u.openError = "Folder dialog failed: " + err.Error()
				u.summary = u.openError
			case ok:
				u.openGuarded(path)
			}
		})
	}()
}

// browse opens the file browser window, or raises it if it is already open. On Windows, Open
// uses the Explorer dialog; New keeps our window because it also asks for a name.
func (u *UI) browse(mode pickMode) {
	if u.invalidate == nil { // headless
		return
	}
	if u.dialog != nil {
		u.dialog.raise()
		return
	}
	start, err := os.Getwd()
	if err != nil {
		start = "."
	}
	if u.col != nil {
		start = filepath.Dir(u.col.Root)
	}
	if mode == pickOpen && hasNativePicker {
		u.openNative(start)
		return
	}
	u.showDialog(mode, start, u.openGuarded)
}

// showDialog runs the file browser window and hands a chosen path to done, on the UI goroutine.
func (u *UI) showDialog(mode pickMode, start string, done func(string)) {
	d := &dialog{w: new(app.Window)}
	u.dialog = d
	go func() {
		p := newPicker(mode, start, u.createCollection)
		p.notify = d.w.Invalidate
		v := newPickerView(p)
		d.w.Option(app.Title(v.title()+" — brugo"), app.Size(unit.Dp(720), unit.Dp(540)), app.MinSize(unit.Dp(520), unit.Dp(400)))
		var ops op.Ops
		closing := false
		for {
			switch e := d.w.Event().(type) {
			case app.DestroyEvent:
				result := p.result
				u.post(func() {
					u.dialog = nil
					if result != "" {
						done(result)
					}
				})
				return
			case app.ViewEvent:
				if h, ok := windowHandle(e); ok {
					p.hwnd = h
				}
				v.frameless(d.w, e)
			case app.FrameEvent:
				gtx := app.NewContext(&ops, e)
				v.layout(gtx)
				e.Frame(gtx.Ops)
				if !closing && (p.closed || p.result != "") {
					closing = true
					d.w.Perform(system.ActionClose)
				}
			}
		}
	}()
}

func (u *UI) createCollection(parent, name string) (string, error) {
	out, err := u.engine.Call("newCollection", map[string]any{"parent": parent, "name": name})
	if err != nil {
		return "", err
	}
	root, ok := out["root"].(string)
	if !ok {
		return "", errors.New("the engine did not return the new collection's folder")
	}
	return root, nil
}
