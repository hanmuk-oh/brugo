package ui

import (
	"bytes"
	"fmt"
	"image"
	"io"
	"mime"
	"net/http"
	"strings"
	"unicode/utf8"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/widget"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// The response panel's second row (view and actions) and the views the body editor can't do.

// respExtra is the panel state beyond the Pretty/Raw editor.
type respExtra struct {
	find                    findState
	history                 map[string][]*sendRecord // collection root + request
	saved                   historyState             // responses
	checksBtn               widget.Clickable         // the pass/fail summary
	checksOf                *runner.Result           // what the Tests list is scrolled for
	timeline                widget.List
	hexList                 widget.List
	hex                     bool // show an image as hex instead of a picture
	image                   imageView
	previewBtn, hexBtn      widget.Clickable
	downloadBtn, exampleBtn widget.Clickable
	openBtn, openCardBtn    widget.Clickable
}

// contentType is the response's media type without parameters, sniffed if the server sent none.
func contentType(r *runner.Result) string {
	for _, h := range r.Headers {
		if strings.EqualFold(h.Key, "content-type") {
			if t, _, err := mime.ParseMediaType(h.Value); err == nil {
				return t
			}
			return strings.ToLower(strings.TrimSpace(h.Value))
		}
	}
	if len(r.Bytes) > 0 {
		t, _, _ := mime.ParseMediaType(http.DetectContentType(r.Bytes))
		return t
	}
	return ""
}

func textualType(ct string) bool {
	if strings.HasPrefix(ct, "text/") {
		return true
	}
	for _, s := range []string{"json", "xml", "javascript", "urlencoded", "yaml", "graphql"} {
		if strings.Contains(ct, s) {
			return true
		}
	}
	return false
}

func isImage(ct string) bool {
	switch ct {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return true
	}
	return false
}

// isBinary reports whether the body can't be shown as text. It needs the bytes: without them
// the decoded text is all there is.
func isBinary(r *runner.Result) bool {
	if r == nil || len(r.Bytes) == 0 {
		return false
	}
	ct := contentType(r)
	if isImage(ct) {
		return true
	}
	return !textualType(ct) && (!utf8.Valid(r.Bytes) || bytes.IndexByte(r.Bytes, 0) >= 0)
}

// hexShown reports whether the Body tab is showing a hex dump.
func (u *UI) hexShown(r *runner.Result) bool {
	return isBinary(r) && u.extra.hex
}

// searchable reports whether the Body tab shows text that can be searched.
func (u *UI) searchable(r *runner.Result) bool {
	return u.tab == TabBody && r != nil && r.Body != "" && !isBinary(r)
}

// responseTools is the row under the tabs: how to show the body and what to do with it.
func (u *UI) responseTools(r *runner.Result, key string) layout.Widget {
	return func(gtx C) D {
		x := &u.extra
		body := u.tab == TabBody && r != nil && r.Body != ""
		if x.previewBtn.Clicked(gtx) {
			x.hex = false
		}
		if x.hexBtn.Clicked(gtx) {
			x.hex = true
		}
		if u.prettyBtn.Clicked(gtx) {
			u.resp.raw = false
		}
		if u.rawBtn.Clicked(gtx) {
			u.resp.raw = true
		}
		if x.downloadBtn.Clicked(gtx) {
			u.download(key)
		}
		if x.exampleBtn.Clicked(gtx) {
			u.saveExample(key)
		}
		if u.copyBtn.Clicked(gtx) {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(u.copyText(r, key)))})
		}

		var views, actions []layout.FlexChild
		if body {
			switch {
			case !isBinary(r):
				views = append(views,
					layout.Rigid(u.tabButton(&u.prettyBtn, "Pretty", !u.resp.raw)),
					layout.Rigid(u.tabButton(&u.rawBtn, "Raw", u.resp.raw)))
			default:
				views = append(views,
					layout.Rigid(u.tabButton(&x.previewBtn, "Preview", !x.hex)),
					layout.Rigid(u.tabButton(&x.hexBtn, "Hex", x.hex)))
			}
		}
		if x.saved.clearBtn.Clicked(gtx) {
			u.clearHistory(key)
		}
		add := func(b *widget.Clickable, label string) {
			if len(actions) > 0 {
				actions = append(actions, layout.Rigid(gap(6)))
			}
			actions = append(actions, layout.Rigid(u.button(b, label, false, true)))
		}
		if x.openBtn.Clicked(gtx) {
			u.openBody(r, key)
		}
		if body && isImage(contentType(r)) && !x.hex { // other binaries have the button in the middle
			add(&x.openBtn, openLabel())
		}
		if u.tab == TabBody && r != nil && r.Status > 0 {
			if body {
				add(&x.downloadBtn, "Download")
			}
			if r == nil || !r.BodyDropped {
				add(&x.exampleBtn, "Save example")
			}
		}
		if u.tab == TabHistory && u.canClear(key) {
			add(&x.saved.clearBtn, "Clear history")
		}
		// A picture has no text to copy, and neither has the history list.
		dropped := u.tab == TabBody && r != nil && r.BodyDropped
		if u.tab != TabHistory && !dropped && !(body && isBinary(r) && !u.hexShown(r)) {
			add(&u.copyBtn, "Copy")
		}

		return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
			children := []layout.FlexChild{layout.Rigid(func(gtx C) D { return toolRow(gtx, views, actions) })}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	}
}

func (u *UI) copyText(r *runner.Result, key string) string {
	switch {
	case u.tab == TabTimeline:
		return u.timelineText(key)
	case u.tab == TabBody && u.hexShown(r):
		return hexDump(r.Bytes, 16, 4096)
	}
	return u.tabText(r)
}

// toolRow puts views on the left and actions on the right, on two lines when one is too narrow.
func toolRow(gtx C, views, actions []layout.FlexChild) D {
	row := func(items []layout.FlexChild) layout.Widget {
		return func(gtx C) D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
		}
	}
	free := gtx
	free.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
	// Recorded and dropped: only the sizes are wanted.
	_, left := record(free, row(views))
	_, right := record(free, row(actions))
	if left.Size.X+gtx.Dp(12)+right.Size.X <= gtx.Constraints.Max.X {
		items := append(views[:len(views):len(views)], layout.Flexed(1, func(gtx C) D { return D{Size: gtx.Constraints.Min} }))
		return row(append(items, actions...))(gtx)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(row(views)),
		layout.Rigid(vgap(4)),
		layout.Rigid(row(actions)),
	)
}

// responseContent is the area under the toolbar, with the search panel floating over it when open.
func (u *UI) responseContent(r *runner.Result, key string) layout.Widget {
	content := u.responseBody(r, key)
	return func(gtx C) D {
		if !u.extra.find.open || !u.searchable(r) {
			return content(gtx)
		}
		f := &u.extra.find
		panel, size := record(gtx, func(gtx C) D { return u.findBar(gtx, r) })
		f.panel, f.drop = size.Size, 0
		dims := content(gtx) // says how far the panel has to give way
		at(gtx, image.Pt(max(dims.Size.X-size.Size.X-gtx.Dp(14), 0), gtx.Dp(8)+f.drop), panel)
		return dims
	}
}

func (u *UI) responseBody(r *runner.Result, key string) layout.Widget {
	plain := u.plainBody(r, key)
	return func(gtx C) D {
		if l := u.sse[key]; u.tab == TabBody && l != nil && len(l.log) > 0 && !u.runnerShown() {
			return u.eventsOrBody(gtx, key, plain)
		}
		return plain(gtx)
	}
}

func (u *UI) plainBody(r *runner.Result, key string) layout.Widget {
	return func(gtx C) D {
		switch {
		case u.tab == TabTimeline:
			return u.timelineView(gtx, key)
		case u.tab == TabHistory:
			return u.historyView(gtx, key)
		case u.tab == TabTests:
			return u.testsView(gtx, r)
		case u.tab == TabBody && r != nil && r.BodyDropped:
			return boxed(gtx, u.para(fsBody, fmt.Sprintf("The body (%s) was not kept: history stores bodies up to %s. Send again to see it.",
				humanBytes(r.Size), humanBytes(maxSavedBody)), colMuted, font.Font{}))
		case u.tab != TabBody || r == nil || r.Body == "":
		case u.hexShown(r):
			return u.hexView(gtx, r)
		case isBinary(r) && isImage(contentType(r)):
			return u.imagePreview(gtx, r)
		case isBinary(r):
			return u.binaryCard(gtx, r, key)
		case len(r.Body) > maxHighlight:
			return u.largeBody(gtx, r)
		}
		return u.body(r)(gtx)
	}
}
