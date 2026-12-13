package ui

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// The token of an OAuth 2.0 configuration: what brugo holds, getting one (for the
// authorization code grant through a sign-in window or the system browser) and dropping it.
// The engine does the work and keeps the tokens in memory.

type tokenState struct {
	rev    int
	key    string         // what status was asked for
	status map[string]any // nil = not known yet
	forKey string         // the page status belongs to
	err    string         // why the last action failed
	errFor string         // the page it was on
	busy   string         // what is being waited for, "" = nothing
	link   string         // the sign-in page, while waiting for the browser
	window bool           // a sign-in window is open
	seq    int            // only the latest operation reports

	get, refresh, clear, cancel, copy widget.Clickable
	show                              widget.Bool

	open func(string) error // replaces the system browser (tests)
}

// resetTokens forgets what was shown, stopping a sign-in that is still waiting.
func (u *UI) resetTokens() {
	if u.tokens.link != "" || u.tokens.window {
		u.engine.Stream("oauthCancel", nil, nil, func(map[string]any, error) {})
	}
	u.tokens = tokenState{seq: u.tokens.seq + 1, rev: u.tokens.rev, open: u.tokens.open}
}

// tokenPath is d's place in the collection; the root's page has a key that is no path.
func tokenPath(d *draft) string {
	if d.kind == kindCollection {
		return ""
	}
	return d.path
}

// tokenArgs is what the engine needs about d's configuration, unsaved edits included.
func (u *UI) tokenArgs(d *draft) map[string]any {
	req := mapOf(d.applyCopy(), "request")
	var vars []any
	for _, r := range d.preVars {
		vars = append(vars, map[string]any{"name": r.key.Text(), "value": r.val.Text(), "enabled": r.on.Value})
	}
	// BRUGO_BROWSER names the program to sign in with, so it wins over the window.
	envBrowser := os.Getenv("BRUGO_BROWSER") != ""
	return map[string]any{"path": tokenPath(d), "config": mapOf(mapOf(req, "auth"), "oauth2"), "vars": vars,
		"window": !envBrowser && u.cfg.Prefs.SignIn != "system", "envBrowser": envBrowser, "profile": u.cfg.File("signin-profile")}
}

// tokenOp runs one token operation in the background.
func (u *UI) tokenOp(op string, args map[string]any, busy string) {
	t := &u.tokens
	t.seq++
	seq := t.seq
	t.busy, t.link, t.window = busy, "", false
	status := op == "oauthStatus" // a look, which leaves the last error on show
	if !status {
		t.err, t.errFor = "", str(args["path"])
	}
	var out map[string]any
	var err error
	done := make(chan struct{})
	u.engine.Stream(op, args, func(_ string, data map[string]any) {
		u.post(func() {
			if seq != u.tokens.seq {
				return
			}
			if name := str(data["window"]); name != "" {
				u.tokens.window, u.tokens.busy = true, "Sign in in the "+name+" window…"
				return
			}
			if note := str(data["note"]); note != "" {
				u.tokens.busy = note + " Waiting for you to sign in there…"
			}
			link := str(data["url"])
			u.tokens.link = link
			open := u.tokens.open
			if open == nil {
				open = openBrowser
			}
			if err := open(link); err != nil {
				u.tokens.err = "Couldn't open a browser (" + err.Error() + "). Copy the sign-in link instead."
			}
		})
	}, func(o map[string]any, e error) {
		out, err = o, e
		close(done)
	})
	u.job(func() { <-done }, func() {
		if seq != u.tokens.seq {
			return
		}
		u.tokens.busy, u.tokens.link, u.tokens.window = "", "", false
		if err != nil {
			u.tokens.err = err.Error()
			return
		}
		u.tokens.status, u.tokens.forKey = out, str(args["path"])
		if !status {
			u.tokens.rev++ // {{$oauth2.…}} changed
			u.tokens.key = ""
		}
	})
}

func float(v any) float64 {
	n, _ := v.(float64)
	return n
}

// tokenSummary describes a status reply in one line.
func tokenSummary(s map[string]any, now time.Time) string {
	var parts []string
	if t := str(s["tokenType"]); t != "" {
		parts = append(parts, t)
	}
	if at := float(s["expiresAt"]); at > 0 {
		left := time.UnixMilli(int64(at)).Sub(now)
		switch {
		case left <= 0:
			parts = append(parts, "expired")
		case left < 2*time.Minute:
			parts = append(parts, fmt.Sprintf("expires in %d s", int(left.Seconds())))
		case left < 2*time.Hour:
			parts = append(parts, fmt.Sprintf("expires in %d min", int(left.Minutes())))
		default:
			parts = append(parts, fmt.Sprintf("expires in %d h", int(left.Hours())))
		}
	} else {
		parts = append(parts, "no expiry given")
	}
	if ok, _ := s["refreshable"].(bool); ok {
		parts = append(parts, "has a refresh token")
	}
	if sc := str(s["scope"]); sc != "" {
		parts = append(parts, "scope: "+sc)
	}
	return strings.Join(parts, " · ")
}

// tokenPanel is the TOKEN block under the OAuth 2.0 fields.
func (u *UI) tokenPanel(d *draft) layout.Widget {
	return func(gtx C) D {
		t := &u.tokens
		grant := d.authText("oauth2.grantType")
		if grant != "client_credentials" && grant != "password" && grant != "authorization_code" {
			return u.note("brugo can't fetch tokens for the " + grant + " grant.")(gtx)
		}
		if !u.engine.Resident() {
			return u.note("Tokens need the resident engine.")(gtx)
		}
		if t.get.Clicked(gtx) && t.busy == "" {
			busy := "Fetching a token…"
			if grant == "authorization_code" {
				busy = "Waiting for you to sign in…"
			}
			u.tokenOp("oauthToken", u.tokenArgs(d), busy)
		}
		if t.refresh.Clicked(gtx) && t.busy == "" {
			u.tokenOp("oauthRefresh", u.tokenArgs(d), "Refreshing…")
		}
		if t.clear.Clicked(gtx) && t.busy == "" {
			u.tokenOp("oauthClear", u.tokenArgs(d), "Clearing…")
		}
		if t.copy.Clicked(gtx) && t.link != "" {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(t.link))})
		}
		if t.cancel.Clicked(gtx) {
			u.resetTokens()
		}
		// Ask what is held whenever the request, its settings or the variables may have changed.
		key := u.varsKey() + "|" + tokenPath(d) + "|" + d.authSnapshot()
		if t.forKey != tokenPath(d) {
			t.show.Value = false // never carried over to another page's token
		}
		if t.busy == "" && key != t.key && u.run == nil {
			t.key, t.status = key, nil
			u.tokenOp("oauthStatus", u.tokenArgs(d), "")
		}
		if at := float(t.status["expiresAt"]); at > 0 && time.UnixMilli(int64(at)).After(gtx.Now) {
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second * 10)}) // the countdown
		}

		known := t.status != nil && t.forKey == tokenPath(d)
		var status map[string]any
		if known {
			status = t.status
		}
		has, _ := status["has"].(bool)
		small := func(b *widget.Clickable, label string, primary, enabled bool) layout.FlexChild {
			return layout.Rigid(func(gtx C) D {
				return layout.Inset{Right: 6}.Layout(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = 0
					return u.button(b, label, primary, enabled)(gtx)
				})
			})
		}
		items := []layout.FlexChild{
			layout.Rigid(vgap(6)),
			layout.Rigid(hline),
			layout.Rigid(vgap(10)),
			layout.Rigid(u.label(fsSmall, "TOKEN", colMuted, boldFont)),
			layout.Rigid(vgap(6)),
		}
		switch {
		case has:
			token := str(status["accessToken"])
			items = append(items, layout.Rigid(func(gtx C) D {
				shown, lines := masked+masked, 1
				if t.show.Value {
					shown, lines = token, 6
				}
				return area(gtx, func(gtx C) D {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					l := material.Label(u.th, codeSp(12), shown)
					l.Font, l.Color, l.MaxLines = monoFont, colCyan, lines
					return l.Layout(gtx)
				})
			}),
				layout.Rigid(vgap(4)),
				layout.Rigid(u.para(fsSmall, tokenSummary(status, gtx.Now), colMuted, font.Font{})),
				layout.Rigid(u.check(&t.show, "Show token")))
		case known:
			items = append(items, layout.Rigid(u.para(fsBody, "No token yet.", colMuted, font.Font{})))
		}
		if t.busy != "" {
			items = append(items, layout.Rigid(vgap(6)), layout.Rigid(u.para(fsBody, t.busy, colWarn, font.Font{})))
		}
		if t.err != "" && t.errFor == tokenPath(d) {
			items = append(items, layout.Rigid(vgap(6)), layout.Rigid(u.para(fsBody, t.err, colFail, font.Font{})))
		}
		items = append(items, layout.Rigid(vgap(8)), layout.Rigid(func(gtx C) D {
			var row []layout.FlexChild
			switch {
			case t.link != "":
				row = append(row, small(&t.copy, "Copy sign-in link", false, true), small(&t.cancel, "Cancel", false, true))
			case t.window:
				row = append(row, small(&t.cancel, "Cancel", false, true))
			default:
				label := "Get token"
				if has {
					label = "Get new token"
				}
				row = append(row, small(&t.get, label, !has, t.busy == ""))
				if ok, _ := status["refreshable"].(bool); ok {
					row = append(row, small(&t.refresh, "Refresh", false, t.busy == ""))
				}
				if has {
					row = append(row, small(&t.clear, "Clear", false, t.busy == ""))
				}
			}
			return layout.Flex{}.Layout(gtx, row...)
		}))
		items = append(items, layout.Rigid(vgap(6)), layout.Rigid(u.note("Kept in memory until brugo closes; never written to the collection.")))
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
	}
}

// openBrowser shows a web page in the system browser.
func openBrowser(link string) error {
	if u, err := url.Parse(link); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("not a web address")
	}
	var commands [][]string
	switch {
	case os.Getenv("BRUGO_BROWSER") != "":
		commands = [][]string{{os.Getenv("BRUGO_BROWSER")}}
	case runtime.GOOS == "windows":
		commands = [][]string{{"rundll32", "url.dll,FileProtocolHandler"}}
	case runtime.GOOS == "darwin":
		commands = [][]string{{"open"}}
	default:
		// The last one is the Windows browser, for WSL without xdg-open set up.
		commands = [][]string{{"wslview"}, {"xdg-open"}, {"/mnt/c/Windows/System32/rundll32.exe", "url.dll,FileProtocolHandler"}}
	}
	err := errors.New("no browser found")
	for _, c := range commands {
		cmd := exec.Command(c[0], append(c[1:], link)...)
		if e := cmd.Start(); e != nil {
			err = e
			continue
		}
		go cmd.Wait()
		return nil
	}
	return err
}
