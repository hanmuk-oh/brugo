package report

import (
	_ "embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// LoadInfo is what a load run was of.
type LoadInfo struct {
	Info
	Targets []runner.LoadTarget
}

//go:embed load.html
var loadSource string

var loadView = template.Must(template.New("load").Parse(loadSource))

type loadChart struct {
	W, H, Base       int
	Rate, Time       string // points
	TopRate, TopTime string
	Last             int
}

type loadCount struct {
	Code, Text, Count string
	Bad               bool
}

type loadPage struct {
	Info                               Info
	Targets                            []runner.LoadTarget
	Senders, Elapsed, Note             string
	Requests, RPS, Failed, FailedShare string
	P50, P95, P99, Max, Bytes          string
	AnyFailed                          bool
	Chart                              *loadChart
	Status, Errors                     []loadCount
}

// Count writes a whole number with its thousands apart.
func Count(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// Millis writes a time in milliseconds as short as it reads well.
func Millis(ms float64) string {
	switch {
	case ms >= 10000:
		return fmt.Sprintf("%.1f s", ms/1000)
	case ms >= 100 || ms == float64(int(ms)):
		return fmt.Sprintf("%.0f ms", ms)
	}
	return fmt.Sprintf("%.1f ms", ms)
}

// Bytes writes a size.
func Bytes(n int) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// Span writes how long something ran, to the second.
func Span(d time.Duration) string {
	sec := int(d.Round(time.Second) / time.Second)
	if sec < 60 {
		return fmt.Sprintf("%d s", sec)
	}
	if sec%60 == 0 {
		return fmt.Sprintf("%d min", sec/60)
	}
	return fmt.Sprintf("%d min %d s", sec/60, sec%60)
}

// FailedShare writes how many of the requests failed.
func FailedShare(st runner.LoadStats) string {
	if st.Requests == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(st.Failed)/float64(st.Requests))
}

// Load writes a load run as one HTML page that needs nothing else.
func Load(w io.Writer, info LoadInfo, d runner.LoadDone, secrets []string) error {
	mask := Mask(secrets)
	st := d.Stats
	p := loadPage{Info: info.Info, Senders: fmt.Sprintf("%d at once", d.Senders), Elapsed: Span(st.Elapsed),
		Requests: Count(st.Requests), RPS: Count(int(st.RPS + 0.5)), Failed: Count(st.Failed), FailedShare: FailedShare(st),
		P50: Millis(st.P50), P95: Millis(st.P95), P99: Millis(st.P99), Max: Millis(st.Max), Bytes: Bytes(st.Bytes), AnyFailed: st.Failed > 0}
	switch {
	case d.Error != "":
		p.Note = mask(d.Error)
	case d.Cancelled:
		p.Note = "Stopped early."
	}
	for _, t := range info.Targets {
		p.Targets = append(p.Targets, runner.LoadTarget{Rel: t.Rel, Method: t.Method, URL: mask(t.URL)})
	}
	codes := make([]int, 0, len(d.Status))
	for code := range d.Status {
		codes = append(codes, code)
	}
	slices.Sort(codes)
	for _, code := range codes {
		p.Status = append(p.Status, loadCount{Code: fmt.Sprint(code), Count: Count(d.Status[code]), Bad: code >= 400})
	}
	for _, e := range d.Errors {
		p.Errors = append(p.Errors, loadCount{Text: mask(e.Text), Count: Count(e.Count)})
	}
	if len(d.Series) > 1 {
		const w, h, pad = 900, 220, 14
		c := &loadChart{W: w, H: h, Base: h - 4, Last: d.Series[len(d.Series)-1].T}
		topRate, topTime := 1, 0.001
		for _, pt := range d.Series {
			topRate, topTime = max(topRate, pt.Requests), max(topTime, pt.P95)
		}
		var rate, took strings.Builder
		for i, pt := range d.Series {
			x := pad + float64(i)*float64(w-2*pad)/float64(len(d.Series)-1)
			y := func(share float64) float64 { return float64(h-pad-16) - share*float64(h-2*pad-16) + pad/2 }
			fmt.Fprintf(&rate, "%.1f,%.1f ", x, y(float64(pt.Requests)/float64(topRate)))
			fmt.Fprintf(&took, "%.1f,%.1f ", x, y(pt.P95/topTime))
		}
		c.Rate, c.Time = strings.TrimSpace(rate.String()), strings.TrimSpace(took.String())
		c.TopRate, c.TopTime = Count(topRate), Millis(topTime)
		p.Chart = c
	}
	return loadView.Execute(w, p)
}
