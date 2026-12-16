// Package runner is what the screens use to run Bruno requests: it talks to the engine in this
// process (internal/engine) and turns its replies into results to show.
package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/hanmuk-oh/brugo/internal/xmlfmt"
	"path/filepath"
	"regexp"
	"sort"
	"time"
	"unsafe"
)

type Check struct {
	Pass      bool
	Msg       string
	Assertion bool // from the Assert tab rather than a test() call
}

type Header struct{ Key, Value string }

type Result struct {
	Passed     bool
	Error      string
	Method     string
	URL        string
	Status     int // 0 when there was no response
	StatusText string
	DurationMs float64
	Checks     []Check
	Headers    []Header
	Body       string
	Raw        string // the body before reindenting

	Skipped    bool      // never sent, or cancelled
	Stopped    string    // why an event stream was cut short: "cancelled" or the timeout; "" if it ended
	Started    time.Time // zero if the engine doesn't say
	Size       int       // response bytes on the wire, after decompression
	Bytes      []byte    // those bytes; nil if the engine doesn't have them
	ReqHeaders []Header
	ReqBody    string

	BodyDropped bool // read back from history, where this body was too large to keep

	Parked string // the file the UI wrote Body, Raw and Bytes to; "" = none
	Slim   bool   // Body is in memory, Raw and Bytes are only in that file
	Away   bool   // they are there and not here
}

type Done struct {
	Results map[string]*Result // keyed by collection-relative path, e.g. "users/get-user.yml"
	Summary string
	Log     string
	Wall    time.Duration
	Vars    map[string]any // runtime variables after the run
	Prompts []string       // nothing was sent: answers for these `{{?name}}`s are needed first
}

// ---- report parsing ----

type rawReport struct {
	Results []rawResult    `json:"results"`
	Summary map[string]int `json:"summary"`
}

type rawCheck struct {
	Description string  `json:"description"`
	Status      string  `json:"status"`
	Error       *string `json:"error"`
	LhsExpr     string  `json:"lhsExpr"`
	RhsExpr     string  `json:"rhsExpr"`
}

type rawResult struct {
	Test struct {
		Filename string `json:"filename"`
	} `json:"test"`
	Status    string  `json:"status"`
	Error     *string `json:"error"`
	StartedAt int64   `json:"startedAt"`
	Request   struct {
		Method  string          `json:"method"`
		URL     string          `json:"url"`
		Headers map[string]any  `json:"headers"`
		Data    json.RawMessage `json:"data"`
	} `json:"request"`
	Response struct {
		Status     flexStatus      `json:"status"`
		StatusText string          `json:"statusText"`
		Headers    map[string]any  `json:"headers"`
		Data       json.RawMessage `json:"data"`
		Size       int             `json:"size"`
		BodyBase64 []byte          `json:"bodyBase64"`
		BodyExact  bool            `json:"bodyExact"` // data is a string holding exactly the bytes
		Stopped    string          `json:"stopped"`
	} `json:"response"`
	RunDuration       float64    `json:"runDuration"`
	PreRequestTests   []rawCheck `json:"preRequestTestResults"`
	PostResponseTests []rawCheck `json:"postResponseTestResults"`
	Tests             []rawCheck `json:"testResults"`
	Assertions        []rawCheck `json:"assertionResults"`
}

// ParseReport parses bru's --reporter-json output (an array of iterations).
func ParseReport(b []byte) (map[string]*Result, string) {
	var iters []rawReport
	if err := json.Unmarshal(b, &iters); err != nil {
		var one rawReport
		if err2 := json.Unmarshal(b, &one); err2 != nil {
			return nil, "Unreadable report: " + err.Error()
		}
		iters = []rawReport{one}
	}
	out := map[string]*Result{}
	summary := ""
	for _, it := range iters {
		for i := range it.Results {
			r := &it.Results[i]
			out[filepath.ToSlash(r.Test.Filename)] = convert(r)
		}
		s := it.Summary
		summary = fmt.Sprintf("%d requests: %d passed, %d failed, %d errors · tests %d/%d · assertions %d/%d",
			s["totalRequests"], s["passedRequests"], s["failedRequests"], s["errorRequests"],
			s["passedTests"], s["totalTests"], s["passedAssertions"], s["totalAssertions"])
	}
	return out, summary
}

// Summarize counts results the same way for both engines.
func Summarize(results map[string]*Result) string {
	pass, fail, errs := 0, 0, 0
	for _, r := range results {
		switch {
		case r.Skipped:
		case r.Error != "" && r.Status == 0:
			errs++
		case r.Passed:
			pass++
		default:
			fail++
		}
	}
	s := fmt.Sprintf("%d requests: %d passed, %d failed", pass+fail+errs, pass, fail)
	if errs > 0 {
		s += fmt.Sprintf(", %d errors", errs)
	}
	return s
}

// ParseResult converts one result object as produced by bru (a result event).
func ParseResult(b []byte) (string, *Result, error) {
	var r rawResult
	if err := json.Unmarshal(b, &r); err != nil {
		return "", nil, err
	}
	return filepath.ToSlash(r.Test.Filename), convert(&r), nil
}

func convert(r *rawResult) *Result {
	res := &Result{
		Method:     r.Request.Method,
		URL:        r.Request.URL,
		Status:     r.Response.Status.code,
		StatusText: r.Response.StatusText,
		DurationMs: r.RunDuration * 1000,
		Stopped:    r.Response.Stopped,
	}
	if r.Error != nil {
		res.Error = *r.Error
	}
	for _, group := range [][]rawCheck{r.PreRequestTests, r.PostResponseTests, r.Tests} {
		for _, t := range group {
			msg := t.Description
			if msg == "" {
				msg = "test"
			}
			if t.Error != nil && *t.Error != "" {
				msg += " — " + *t.Error
			}
			res.Checks = append(res.Checks, Check{Pass: t.Status == "pass", Msg: msg})
		}
	}
	for _, a := range r.Assertions {
		msg := a.LhsExpr + ": " + a.RhsExpr
		if a.Error != nil && *a.Error != "" {
			msg += " — " + *a.Error
		}
		res.Checks = append(res.Checks, Check{Pass: a.Status == "pass", Msg: msg, Assertion: true})
	}
	for k, v := range r.Response.Headers {
		s, ok := v.(string)
		if !ok {
			b, _ := json.Marshal(v)
			s = string(b)
		}
		res.Headers = append(res.Headers, Header{k, s})
	}
	sort.Slice(res.Headers, func(i, j int) bool { return res.Headers[i].Key < res.Headers[j].Key })
	res.Body, res.Raw = prettyBody(r.Response.Data), rawBody(r.Response.Data)
	res.detail(r)
	res.ShareBody()

	// bru reports status "pass" even when assertions fail, so derive it ourselves.
	res.Passed = r.Status == "pass" && res.Error == ""
	for _, c := range res.Checks {
		res.Passed = res.Passed && c.Pass
	}
	return res
}

// ShareBody makes Raw, Body and Bytes use one copy of the text where they are equal: every
// response of a session stays in memory. Bytes is not to be written to afterwards.
func (res *Result) ShareBody() {
	if len(res.Bytes) > 0 && string(res.Bytes) == res.Raw {
		res.Raw = unsafe.String(&res.Bytes[0], len(res.Bytes))
	}
	if res.Body == res.Raw {
		res.Body = res.Raw
	}
}

// rawBody is the body as compact as the wire format: bru reports JSON already parsed.
func rawBody(data json.RawMessage) string {
	data = bytes.TrimSpace(data)
	var s string
	switch {
	case len(data) == 0 || string(data) == "null":
		return ""
	case json.Unmarshal(data, &s) == nil:
		return s
	}
	var buf bytes.Buffer
	if json.Compact(&buf, data) == nil {
		return buf.String()
	}
	return string(data)
}

func prettyBody(data json.RawMessage) string {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || string(data) == "null" {
		return ""
	}
	if data[0] == '"' {
		var s string
		if json.Unmarshal(data, &s) != nil {
			return string(data)
		}
		// A string body may itself be JSON.
		var v any
		if t := bytes.TrimSpace([]byte(s)); len(t) > 0 && (t[0] == '{' || t[0] == '[') && json.Unmarshal(t, &v) == nil {
			if pretty, err := json.MarshalIndent(v, "", "  "); err == nil {
				return string(pretty)
			}
		}
		if x, ok := xmlfmt.Pretty(s); ok {
			return x
		}
		return s
	}
	var buf bytes.Buffer
	if json.Indent(&buf, data, "", "  ") == nil {
		return buf.String()
	}
	return string(data)
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func StripANSI(s string) string { return ansi.ReplaceAllString(s, "") }
