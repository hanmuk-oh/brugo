package httpx

import (
	"bufio"
	"bytes"
	"io"
	"mime"
	"net/http"
	"strings"
)

// SSEEvent is one server-sent event.
type SSEEvent struct{ Event, Data, ID string }

// maxStream is how much of an event stream is kept as the response body. Events past it are
// still reported as they come.
const maxStream = 8 << 20

func isEventStream(h http.Header) bool {
	t, _, _ := mime.ParseMediaType(h.Get("Content-Type"))
	return t == "text/event-stream"
}

// readEvents reads a stream of server-sent events to its end, reporting each as it arrives.
// A stream may never end: when stop closes, what came so far is the body and stopped is true.
func readEvents(resp *http.Response, method string, on func(SSEEvent), stop <-chan struct{}) (body []byte, decoded, stopped bool, err error) {
	r, decoded, done, err := decoder(resp, method)
	if err != nil || r == nil {
		return nil, false, false, err
	}
	defer done()
	var kept bytes.Buffer
	var ev SSEEvent
	var data []string
	hasData := false
	in := bufio.NewReaderSize(r, 64<<10)
	for {
		line, err := in.ReadString('\n')
		if room := maxStream - kept.Len(); room > 0 {
			kept.WriteString(line[:min(len(line), room)])
		}
		if err != nil {
			select {
			case <-stop:
				return kept.Bytes(), decoded, true, nil
			default:
			}
			if err == io.EOF {
				err = nil
			}
			return kept.Bytes(), decoded, false, err
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			if hasData && on != nil {
				ev.Data = strings.Join(data, "\n")
				on(ev)
			}
			ev.Event, data, hasData = "", nil, false // the last id stays, as in a browser
			continue
		}
		name, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch name {
		case "event":
			ev.Event = value
		case "data":
			data, hasData = append(data, value), true
		case "id":
			ev.ID = value
		}
	}
}
