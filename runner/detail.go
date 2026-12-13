package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// What a result says beyond pass/fail: the request as sent and the exact response bytes.

// flexStatus is bru's response.status: a number, or "error"/"skipped" when there was none.
type flexStatus struct {
	code int
	word string
}

func (s *flexStatus) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &s.code) == nil {
		return nil
	}
	return json.Unmarshal(b, &s.word)
}

func (res *Result) detail(r *rawResult) {
	res.Skipped = r.Response.Status.word == "skipped"
	res.Size = r.Response.Size
	if r.StartedAt > 0 {
		res.Started = time.UnixMilli(r.StartedAt)
	}
	res.ReqHeaders = headerList(r.Request.Headers)
	res.ReqBody = requestBody(r.Request.Data)
	switch {
	case r.Response.BodyExact:
		res.Bytes = []byte(res.Raw)
	case r.Response.BodyBase64 != nil:
		res.Bytes = r.Response.BodyBase64
	}
}

func headerList(m map[string]any) []Header {
	var out []Header
	for k, v := range m {
		s, ok := v.(string)
		if !ok {
			b, _ := json.Marshal(v)
			s = string(b)
		}
		out = append(out, Header{k, s})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// requestBody renders request.data as reported. Buffers, streams and multipart forms serialise
// to Node internals, so only say what they are.
func requestBody(data json.RawMessage) string {
	data = bytes.TrimSpace(data)
	var obj map[string]json.RawMessage
	if len(data) > 0 && data[0] == '{' && json.Unmarshal(data, &obj) == nil {
		switch {
		case obj["_streams"] != nil:
			return "(multipart form data — the engine doesn't report its contents)"
		case string(obj["type"]) == `"Buffer"`:
			var buf []json.Number
			if json.Unmarshal(obj["data"], &buf) == nil {
				return fmt.Sprintf("(binary body, %d bytes)", len(buf))
			}
		case obj["_readableState"] != nil:
			return "(streamed file body — the engine doesn't report its contents)"
		}
	}
	return rawBody(data)
}
