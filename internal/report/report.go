// Package report writes what a run did as one HTML file, to hand to others as evidence.
package report

import (
	"context"
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"os"
	"os/user"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

const (
	maxContent  = 64 << 10 // of each body
	maxHeader   = 4 << 10
	maxDetailed = 50 // failures that carry what was sent and received
)

// Info is what was run, where and by whom.
type Info struct {
	Collection, Environment string
	RunBy, Version          string
	Commit                  string // of the collection's repository, "" = not in one
	Dirty                   bool
	Started                 time.Time
	Took                    time.Duration
	Note                    string // why the run stopped early
}

// Item is one request of the run.
type Item struct {
	Name, Path, Method string
	Iteration          int // from 0
	Result             *runner.Result
}

// Who is the account that runs brugo.
func Who() string {
	if u, err := user.Current(); err == nil {
		if u.Name != "" {
			return u.Name
		}
		return u.Username
	}
	return os.Getenv("USERNAME")
}

// Commit is the commit dir is at and whether there are changes not committed, "" without git.
func Commit(ctx context.Context, dir string) (string, bool) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	repo, err := runner.FindGit(ctx, dir)
	if err != nil || repo == nil {
		return "", false
	}
	st, err := repo.Status(ctx)
	if err != nil {
		return "", false
	}
	return st.Head[:min(len(st.Head), 10)], len(st.Files) > 0
}

type pair struct{ Name, Value string }

type check struct {
	Pass bool
	Text string
}

type content struct {
	ReqHeaders, Headers []pair
	ReqBody, Body       string
}

type row struct {
	Name, Path, Method, URL, Status, State, Time, Error, Why string
	Checks                                                   []check
	Content                                                  *content
}

type page struct {
	Info
	When, Lasted            string
	Passed, Failed, Skipped int
	Iterated                bool
	Rows                    []row
	LeftOut                 int // failures past maxDetailed
}

//go:embed report.html
var source string

var view = template.Must(template.New("report").Parse(source))

// HTML writes the report. The values in secrets are blotted out, as is whatever looks like a
// credential; only failed requests carry their headers and bodies.
func HTML(w io.Writer, info Info, items []Item, secrets []string) error {
	m := newMasker(secrets)
	p := page{Info: info, Lasted: info.Took.Round(time.Millisecond).String()}
	if !info.Started.IsZero() {
		p.When = info.Started.Format("2006-01-02 15:04 MST")
	}
	p.Note = m.text(info.Note)
	for _, it := range items {
		if it.Iteration > 0 {
			p.Iterated = true
		}
	}
	detailed := 0
	for _, it := range items {
		r := it.Result
		if r == nil {
			continue
		}
		out := row{Name: it.Name, Path: it.Path, Method: strings.ToUpper(it.Method)}
		if p.Iterated {
			out.Name = fmt.Sprintf("#%d %s", it.Iteration+1, it.Name)
		}
		if r.Skipped {
			p.Skipped++
			out.State, out.Why = "skip", m.text(r.StatusText)
			p.Rows = append(p.Rows, out)
			continue
		}
		out.URL, out.Error = m.text(r.URL), m.text(r.Error)
		out.Time = fmt.Sprintf("%.0f ms", r.DurationMs)
		out.Status = "no response"
		if r.Status > 0 {
			out.Status = strings.TrimSpace(fmt.Sprintf("%d %s", r.Status, r.StatusText))
		}
		for _, c := range r.Checks {
			out.Checks = append(out.Checks, check{c.Pass, m.text(c.Msg)})
		}
		if r.Passed {
			p.Passed++
			out.State = "pass"
		} else {
			p.Failed++
			out.State = "fail"
			if detailed < maxDetailed {
				detailed++
				out.Content = contentOf(m, r)
			} else {
				p.LeftOut++
			}
		}
		p.Rows = append(p.Rows, out)
	}
	return view.Execute(w, p)
}

func contentOf(m masker, r *runner.Result) *content {
	headers := func(list []runner.Header) (out []pair) {
		for _, h := range list {
			out = append(out, pair{h.Key, cut(m.header(h.Key, h.Value), maxHeader)})
		}
		return out
	}
	body := func(s string) string {
		if !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
			return fmt.Sprintf("(binary, %d bytes)", len(s))
		}
		return cut(m.text(s), maxContent) // masked first: half a secret would not be known
	}
	return &content{headers(r.ReqHeaders), headers(r.Headers), body(r.ReqBody), body(r.Body)}
}

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	at := n
	for at > 0 && !utf8.RuneStart(s[at]) {
		at--
	}
	return s[:at] + fmt.Sprintf("\n… cut: %d more bytes", len(s)-at)
}
