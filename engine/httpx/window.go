package httpx

// The OAuth 2.0 sign-in window, as runner/sidecar_signin.js does it: the installed Edge or
// Chrome as an app window, with a profile of brugo's own, driven with the DevTools protocol
// over a pipe (the browser's fds 3 and 4), which, unlike a debugging port, no other process
// can join. Nothing here logs an address: the callback carries the code.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type Browser struct{ Exe, Name string }

// FindBrowser is $BRUGO_APP_BROWSER ("none" = there is none), else the usual places.
func FindBrowser() (Browser, bool) {
	if set := os.Getenv("BRUGO_APP_BROWSER"); set != "" {
		return Browser{set, "sign-in"}, set != "none"
	}
	type candidate struct {
		name  string
		files []string
	}
	var list []candidate
	switch runtime.GOOS {
	case "windows":
		under := func(rel ...string) (out []string) {
			for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
				if root := os.Getenv(env); root != "" {
					out = append(out, filepath.Join(append([]string{root}, rel...)...))
				}
			}
			return out
		}
		list = []candidate{
			{"Microsoft Edge", under("Microsoft", "Edge", "Application", "msedge.exe")},
			{"Google Chrome", under("Google", "Chrome", "Application", "chrome.exe")},
			{"Chromium", under("Chromium", "Application", "chrome.exe")},
		}
	case "darwin":
		for _, n := range []string{"Google Chrome", "Microsoft Edge", "Chromium"} {
			list = append(list, candidate{n, []string{"/Applications/" + n + ".app/Contents/MacOS/" + n}})
		}
	default:
		onPath := func(names ...string) (out []string) {
			for _, n := range names {
				if p, err := exec.LookPath(n); err == nil {
					out = append(out, p)
				}
			}
			return out
		}
		list = []candidate{
			{"Google Chrome", onPath("google-chrome", "google-chrome-stable")},
			{"Chromium", onPath("chromium", "chromium-browser")},
			{"Microsoft Edge", onPath("microsoft-edge", "microsoft-edge-stable")},
		}
	}
	for _, c := range list {
		for _, f := range c.files {
			if _, err := os.Stat(f); err == nil {
				return Browser{f, c.name}, true
			}
		}
	}
	return Browser{}, false
}

type WindowOptions struct {
	Profile  string // "" = a throwaway one
	Headless bool   // tests
	Insecure bool   // don't verify certificates
	// Matches says whether an address is the callback. It is never requested.
	Matches func(address string) bool
}

type answer struct {
	address string
	err     error
}

type cdpReply struct {
	result json.RawMessage
	err    error
}

// Window is a sign-in window.
type Window struct {
	o       WindowOptions
	start   string
	answers chan answer   // the first one counts
	gone    chan struct{} // closed once the browser has gone
	input   io.WriteCloser
	kill    func()

	write sync.Mutex // orders the commands
	mu    sync.Mutex
	seq   int
	wait  map[int]chan cdpReply
	pages map[string]string // session -> target id, which is also the id of its main frame
	main  string            // the app window; closing it ends the sign-in
	ended bool
	quit  bool
}

// The profile takes one browser at a time; this is held until the last one has gone.
var windowSlot = make(chan struct{}, 1)

var errGone = errors.New("the browser has gone")

// OpenWindow shows address in an app window. Every address a page is about to go to, by
// navigation or server redirect, is put to o.Matches; the first that matches ends Wait. The
// caller must Close the window.
func OpenWindow(ctx context.Context, b Browser, address string, o WindowOptions) (*Window, error) {
	select {
	case windowSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, waitError(ctx)
	}
	release := func() { <-windowSlot }
	dir, temporary := o.Profile, o.Profile == ""
	var err error
	if temporary {
		dir, err = os.MkdirTemp("", "brugo-signin-")
	} else if dir, err = filepath.Abs(dir); err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	remove := func() {
		for i := 0; temporary && i < 10 && os.RemoveAll(dir) != nil; i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if err != nil {
		release()
		return nil, fmt.Errorf("can't start the browser: %w", err)
	}
	args := []string{"--remote-debugging-pipe", "--user-data-dir=" + dir, "--no-first-run",
		"--no-default-browser-check", "--disable-background-mode", "--disable-sync"}
	if o.Headless {
		// With no one there to click, popups must not need a click.
		args = append(args, "--headless=new", "--disable-popup-blocking")
	}
	// The sign-in address follows once it is being watched, so no redirect can be missed.
	args = append(args, "--app=data:text/html,<title>Sign in</title>")
	exe := b.Exe
	if strings.HasSuffix(strings.ToLower(exe), ".js") { // the tests' stand-in for a browser
		exe, args = "node", append([]string{b.Exe}, args...)
		if p, err := exec.LookPath(exe); err == nil {
			exe = p
		}
	}

	// commands go to the browser's fd 3, replies come from its fd 4
	childIn, input, err1 := os.Pipe()
	output, childOut, err2 := os.Pipe()
	var kill func()
	var exited func()
	if err = errors.Join(err1, err2); err == nil {
		kill, exited, err = startBrowser(exe, args, childIn, childOut)
	}
	childIn.Close()
	childOut.Close()
	if err != nil {
		input.Close()
		output.Close()
		remove()
		release()
		return nil, fmt.Errorf("can't start the browser: %w", err)
	}
	w := &Window{o: o, start: address, answers: make(chan answer, 1), gone: make(chan struct{}),
		input: input, kill: kill, wait: map[int]chan cdpReply{}, pages: map[string]string{}}
	go w.read(output)
	watchdog := time.AfterFunc(30*time.Second, func() {
		if w.mainPage() == "" {
			w.giveUp("the sign-in window did not open")
		}
	})
	go func() {
		exited()
		watchdog.Stop()
		w.mu.Lock()
		w.ended = true
		main := w.main
		w.mu.Unlock()
		input.Close()
		output.Close()
		remove()
		if main != "" {
			w.fail("the sign-in window was closed")
		} else {
			w.fail("the sign-in window did not open; is another brugo sign-in window still open?")
		}
		release()
		close(w.gone)
	}()
	go func() {
		if _, err := w.call("Target.setAutoAttach", map[string]any{"autoAttach": true, "waitForDebuggerOnStart": true, "flatten": true}, ""); err != nil {
			return
		}
		// The app window is normally there at once.
		select {
		case <-time.After(3 * time.Second):
		case <-w.gone:
			return
		}
		w.mu.Lock()
		none := w.main == "" && !w.quit
		w.mu.Unlock()
		if none {
			w.call("Target.createTarget", map[string]any{"url": "about:blank"}, "")
		}
	}()
	return w, nil
}

func waitError(ctx context.Context) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("gave up waiting for the sign-in")
	}
	return errors.New("cancelled")
}

// Wait returns the callback address the window was about to go to.
func (w *Window) Wait(ctx context.Context) (string, error) {
	select {
	case a := <-w.answers:
		return a.address, a.err
	case <-ctx.Done():
		return "", waitError(ctx)
	}
}

// Close closes the window and returns once the browser has gone.
func (w *Window) Close() {
	w.shut()
	<-w.gone
}

func (w *Window) shut() {
	w.mu.Lock()
	first := !w.quit && !w.ended
	w.quit = true
	w.mu.Unlock()
	if !first {
		return
	}
	go w.call("Browser.close", nil, "")
	go func() {
		select {
		case <-w.gone:
		case <-time.After(5 * time.Second):
			w.kill()
		}
	}()
}

func (w *Window) fail(why string) {
	select {
	case w.answers <- answer{err: errors.New(why)}:
	default:
	}
}

func (w *Window) giveUp(why string) {
	w.fail(why)
	w.shut()
}

func (w *Window) mainPage() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.main
}

// send writes a command; the reply comes on the channel.
func (w *Window) send(method string, params any, session string) <-chan cdpReply {
	got := make(chan cdpReply, 1)
	w.mu.Lock()
	w.seq++
	id := w.seq
	w.wait[id] = got
	w.mu.Unlock()
	if params == nil {
		params = struct{}{}
	}
	msg := map[string]any{"id": id, "method": method, "params": params}
	if session != "" {
		msg["sessionId"] = session
	}
	data, err := json.Marshal(msg)
	if err == nil {
		w.write.Lock()
		_, err = w.input.Write(append(data, 0))
		w.write.Unlock()
	}
	if err != nil {
		got <- cdpReply{err: errGone}
	}
	return got
}

func (w *Window) reply(got <-chan cdpReply) (json.RawMessage, error) {
	select {
	case r := <-got:
		return r.result, r.err
	case <-w.gone:
		return nil, errGone
	}
}

func (w *Window) call(method string, params any, session string) (json.RawMessage, error) {
	return w.reply(w.send(method, params, session))
}

type cdpParams struct {
	SessionID          string `json:"sessionId"`
	WaitingForDebugger bool   `json:"waitingForDebugger"`
	TargetInfo         struct {
		Type     string `json:"type"`
		TargetID string `json:"targetId"`
	} `json:"targetInfo"`
	RequestID string `json:"requestId"`
	FrameID   string `json:"frameId"`
	URL       string `json:"url"`
	Request   struct {
		URL string `json:"url"`
	} `json:"request"`
	ResponseStatusCode *int                           `json:"responseStatusCode"`
	ResponseHeaders    []struct{ Name, Value string } `json:"responseHeaders"`
}

func (w *Window) read(output io.Reader) {
	r := bufio.NewReader(output)
	for {
		data, err := r.ReadBytes(0)
		if err != nil {
			return
		}
		var m struct {
			ID        int                       `json:"id"`
			Result    json.RawMessage           `json:"result"`
			Error     *struct{ Message string } `json:"error"`
			Method    string                    `json:"method"`
			Params    cdpParams                 `json:"params"`
			SessionID string                    `json:"sessionId"`
		}
		if json.Unmarshal(data[:len(data)-1], &m) != nil {
			continue
		}
		if m.ID != 0 {
			w.mu.Lock()
			got := w.wait[m.ID]
			delete(w.wait, m.ID)
			w.mu.Unlock()
			if got != nil {
				reply := cdpReply{result: m.Result}
				if m.Error != nil {
					reply.err = errors.New(m.Error.Message)
				}
				got <- reply
			}
			continue
		}
		p := m.Params
		switch m.Method {
		case "Target.attachedToTarget":
			page, first := p.TargetInfo.Type == "page", false
			if page {
				w.mu.Lock()
				w.pages[p.SessionID] = p.TargetInfo.TargetID
				if w.main == "" {
					w.main, first = p.TargetInfo.TargetID, true
				}
				w.mu.Unlock()
			}
			go w.attached(p, page, first)
		case "Target.detachedFromTarget":
			w.mu.Lock()
			target := w.pages[p.SessionID]
			delete(w.pages, p.SessionID)
			closed := target != "" && target == w.main
			w.mu.Unlock()
			if closed {
				w.giveUp("the sign-in window was closed")
			}
		case "Fetch.requestPaused":
			go w.paused(p, m.SessionID, w.isMainFrame(m.SessionID, p.FrameID))
		case "Page.frameRequestedNavigation":
			// A script going to an app's own scheme (com.example:/cb) makes no request to pause.
			scheme, _, _ := strings.Cut(strings.ToLower(p.URL), ":")
			if w.isMainFrame(m.SessionID, p.FrameID) && scheme != "http" && scheme != "https" && scheme != "data" &&
				scheme != "about" && w.o.Matches(p.URL) {
				w.found(p.URL)
			}
		}
	}
}

func (w *Window) isMainFrame(session, frame string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	id, ok := w.pages[session]
	return ok && id == frame
}

func (w *Window) found(address string) {
	select {
	case w.answers <- answer{address: address}:
	default:
	}
}

func (w *Window) attached(p cdpParams, page, first bool) {
	var sent []<-chan cdpReply
	send := func(method string, params any) { sent = append(sent, w.send(method, params, p.SessionID)) }
	if page {
		var patterns []map[string]string
		for _, stage := range []string{"Request", "Response"} {
			patterns = append(patterns, map[string]string{"urlPattern": "*", "resourceType": "Document", "requestStage": stage})
		}
		// All queued before a new page (a popup) is let run, so its first request is watched too.
		send("Fetch.enable", map[string]any{"patterns": patterns})
		send("Page.enable", nil)
		// "Verify SSL certificates" off. A CA file in Preferences is not known to the browser.
		if w.o.Insecure {
			send("Security.setIgnoreCertificateErrors", map[string]any{"ignore": true})
		}
	}
	if p.WaitingForDebugger {
		send("Runtime.runIfWaitingForDebugger", nil)
	}
	var err error
	for _, got := range sent {
		if _, e := w.reply(got); e != nil && err == nil {
			err = e
		}
	}
	if err == nil && first {
		_, err = w.call("Page.navigate", map[string]any{"url": w.start}, p.SessionID)
	}
	if err != nil && first {
		w.giveUp("the sign-in window failed: " + err.Error())
	}
}

// paused sees document requests twice: before they are sent (scripts, links, forms) and when
// answered, where a server's redirect is still only a Location header.
func (w *Window) paused(p cdpParams, session string, mainFrame bool) {
	address := p.Request.URL
	if status := p.ResponseStatusCode; status != nil {
		address = ""
		for _, h := range p.ResponseHeaders {
			if strings.EqualFold(h.Name, "location") && h.Value != "" {
				switch *status {
				case 301, 302, 303, 307, 308:
					base, err1 := url.Parse(p.Request.URL)
					to, err2 := url.Parse(h.Value)
					if err1 == nil && err2 == nil {
						address = base.ResolveReference(to).String()
					}
				}
				break
			}
		}
	}
	if mainFrame && address != "" && w.o.Matches(address) {
		w.call("Fetch.failRequest", map[string]any{"requestId": p.RequestID, "errorReason": "Aborted"}, session)
		w.found(address)
	} else {
		w.call("Fetch.continueRequest", map[string]any{"requestId": p.RequestID}, session)
	}
}
