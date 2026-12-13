package ui

import (
	"os"
	"path/filepath"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"

	"github.com/hanmuk-oh/brugo/internal/desktop"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Handing a response body to the program the system has for it: brugo itself only draws images.

func openExtension(r *runner.Result) string {
	return desktop.Extension(contentType(r), isBinary(r))
}

func openLabel() string {
	if desktop.OnWSL() {
		return "Open in Windows"
	}
	return "Open in default app"
}

// openFile is replaced by tests.
var openFile = func(path string) error {
	cmd, err := desktop.OpenCommand(path)
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait() // explorer.exe reports failure even when it worked
	return nil
}

// openBody writes the body to a temporary file and opens that.
func (u *UI) openBody(r *runner.Result, key string) {
	u.whole(r)
	data, _, err := downloadBytes(r)
	if err != nil {
		u.summary = "Couldn't open: " + err.Error()
		return
	}
	name := "response"
	if n := u.node(key); n != nil {
		name = fileName(n.Name)
	}
	dir, err := os.MkdirTemp("", "brugo-open-")
	if err == nil {
		path := filepath.Join(dir, name+"."+openExtension(r))
		if err = os.WriteFile(path, data, 0o600); err == nil {
			if err = openFile(path); err == nil {
				u.summary = "Opened " + path
				return
			}
			u.summary = "Couldn't open it: " + err.Error() + " · the file is at " + path
			return
		}
	}
	u.summary = "Couldn't open: " + err.Error()
}

// kindName says what a binary body is, for people.
func kindName(ct string) string {
	switch {
	case ct == "application/pdf":
		return "PDF document"
	case strings.HasPrefix(ct, "audio/"):
		return "Audio"
	case strings.HasPrefix(ct, "video/"):
		return "Video"
	case desktop.Openable[ct] == "zip" || desktop.Openable[ct] == "gz":
		return "Compressed archive"
	}
	return "Binary data"
}

// binaryCard stands for a body that brugo can't draw.
func (u *UI) binaryCard(gtx C, r *runner.Result, key string) D {
	x := &u.extra
	if x.openCardBtn.Clicked(gtx) {
		u.openBody(r, key)
	}
	ct := contentType(r)
	what := humanBytes(len(r.Bytes))
	if ct != "" {
		what = ct + " · " + what
	}
	return boxed(gtx, func(gtx C) D {
		return layout.Center.Layout(gtx, func(gtx C) D {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(u.label(fsTitle, kindName(ct), colFg, boldFont)),
				layout.Rigid(vgap(4)),
				layout.Rigid(u.para(fsSmall, what, colMuted, font.Font{})),
				layout.Rigid(vgap(14)),
				layout.Rigid(u.button(&x.openCardBtn, openLabel(), true, true)),
				layout.Rigid(vgap(10)),
				layout.Rigid(u.para(fsSmall, "brugo doesn't play or render this itself. Download saves it; Hex shows the bytes.", colMuted, font.Font{})),
			)
		})
	})
}
