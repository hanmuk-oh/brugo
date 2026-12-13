package report

import (
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strconv"
)

// JUnit XML is what CI servers read test results from: a suite for each request, a case for
// each of its tests and assertions.

type junitSuites struct {
	XMLName xml.Name `xml:"testsuites"`
	Name    string   `xml:"name,attr"`
	junitCount
	Suites []junitSuite `xml:"testsuite"`
}

type junitCount struct {
	Tests    int    `xml:"tests,attr"`
	Failures int    `xml:"failures,attr"`
	Errors   int    `xml:"errors,attr"`
	Skipped  int    `xml:"skipped,attr"`
	Time     string `xml:"time,attr"` // seconds
}

type junitSuite struct {
	Name string `xml:"name,attr"`
	junitCount
	Cases []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name    string       `xml:"name,attr"`
	Class   string       `xml:"classname,attr"`
	Failure *junitDetail `xml:"failure,omitempty"`
	Error   *junitDetail `xml:"error,omitempty"`
	Skipped *junitDetail `xml:"skipped,omitempty"`
}

type junitDetail struct {
	Message string `xml:"message,attr"`
}

// JUnit writes the run as JUnit XML, the values in secrets blotted out.
func JUnit(w io.Writer, info Info, items []Item, secrets []string) error {
	m := newMasker(secrets)
	seconds := func(ms float64) string { return strconv.FormatFloat(ms/1000, 'f', 3, 64) }
	all := junitSuites{Name: info.Collection}
	iterated := slices.ContainsFunc(items, func(it Item) bool { return it.Iteration > 0 })
	for _, it := range items {
		r := it.Result
		if r == nil {
			continue
		}
		s := junitSuite{Name: it.Path}
		if iterated {
			s.Name += fmt.Sprintf(" #%d", it.Iteration+1)
		}
		add := func(c junitCase) {
			c.Class = s.Name
			s.Tests++
			switch {
			case c.Failure != nil:
				s.Failures++
			case c.Error != nil:
				s.Errors++
			case c.Skipped != nil:
				s.Skipped++
			}
			s.Cases = append(s.Cases, c)
		}
		if r.Skipped {
			add(junitCase{Name: it.Name, Skipped: &junitDetail{m.text(r.StatusText)}})
		} else {
			for _, c := range r.Checks {
				out := junitCase{Name: m.text(c.Msg)}
				if !c.Pass {
					out.Failure = &junitDetail{m.text(c.Msg)}
				}
				add(out)
			}
			switch {
			case r.Error != "":
				add(junitCase{Name: "request", Error: &junitDetail{m.text(r.Error)}})
			case !r.Passed && s.Failures == 0:
				add(junitCase{Name: "request", Failure: &junitDetail{"the request failed"}})
			case len(r.Checks) == 0:
				add(junitCase{Name: "request"})
			}
		}
		s.Time = seconds(r.DurationMs)
		all.Tests += s.Tests
		all.Failures += s.Failures
		all.Errors += s.Errors
		all.Skipped += s.Skipped
		all.Suites = append(all.Suites, s)
	}
	all.Time = seconds(float64(info.Took.Milliseconds()))
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	e := xml.NewEncoder(w)
	e.Indent("", "  ")
	return e.Encode(all)
}
