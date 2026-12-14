package report

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
	"time"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

func TestLoadReport(t *testing.T) {
	done := runner.LoadDone{
		Stats:   runner.LoadStats{Elapsed: 3 * time.Second, Requests: 1200, Failed: 12, RPS: 400, Mean: 9.5, P50: 8.1, P95: 21, P99: 44.26, Max: 130, Bytes: 5 << 20},
		Series:  []runner.LoadPoint{{T: 0, Requests: 380, P50: 8, P95: 20}, {T: 1, Requests: 410, Failed: 12, P50: 8, P95: 22}, {T: 2, Requests: 410, P50: 9, P95: 21}},
		Status:  map[int]int{200: 1188, 503: 10},
		Errors:  []runner.LoadFailure{{Text: "connection <reset>", Count: 2}},
		Senders: 20,
	}
	info := LoadInfo{Info: Info{Collection: "Shop <API>", Environment: "staging", Version: "v1"},
		Targets: []runner.LoadTarget{{Rel: "orders/list.yml", Method: "GET", URL: "https://example.test/orders?key=s3cr3t-token"}}}
	var b bytes.Buffer

	if err := Load(&b, info, done, []string{"s3cr3t-token"}); err != nil {
		t.Fatal(err)
	}

	page := b.String()
	for _, want := range []string{"Shop &lt;API&gt;", "staging", "GET", "https://example.test/orders?key=", "1,200", "400", "1.0%", "8.1 ms", "21 ms",
		"44.3 ms", "130 ms", "20 at once", "3 s", "503", "1,188", "connection &lt;reset&gt;", "<svg", "<polyline"} {
		if !strings.Contains(page, want) {
			t.Errorf("%q is not in the report", want)
		}
	}
	if strings.Contains(page, "s3cr3t-token") {
		t.Error("a secret is in the report")
	}
	// One file that needs nothing else.
	for _, no := range []string{"<script", "http://", "<link", "@import"} {
		if strings.Contains(strings.ReplaceAll(page, "http://www.w3.org/2000/svg", ""), no) {
			t.Errorf("the report has %q", no)
		}
	}
	d := xml.NewDecoder(strings.NewReader(page[strings.Index(page, "<svg") : strings.Index(page, "</svg>")+6]))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Errorf("the chart is not well formed: %v", err)
			}
			break
		}
	}
}

// A run stopped before its first second has nothing to draw.
func TestLoadReportWithoutSeries(t *testing.T) {
	var b bytes.Buffer
	if err := Load(&b, LoadInfo{}, runner.LoadDone{Cancelled: true}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Stopped early") || strings.Contains(b.String(), "<polyline") {
		t.Error(b.String())
	}
}
