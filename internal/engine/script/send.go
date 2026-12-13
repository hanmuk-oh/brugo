package script

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/dop251/goja"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

// sendConfig is the part of Axios's request options bru.sendRequest honours.
type sendConfig struct {
	URL     string         `json:"url"`
	Method  string         `json:"method"`
	Headers map[string]any `json:"headers"`
	Data    any            `json:"data"`
	Params  map[string]any `json:"params"`
	Timeout float64        `json:"timeout"`
}

func buildRequest(config any) (*model.HTTPRequest, error) {
	var cfg sendConfig
	if s, ok := config.(string); ok {
		cfg.URL = s
	} else {
		b, _ := json.Marshal(config)
		if err := json.Unmarshal(b, &cfg); err != nil {
			return nil, fmt.Errorf("sendRequest: %w", err)
		}
	}
	if cfg.URL == "" {
		return nil, fmt.Errorf("sendRequest: no url")
	}
	req := &model.HTTPRequest{Method: strings.ToUpper(cfg.Method), URL: cfg.URL, TimeoutMs: int(cfg.Timeout)}
	if req.Method == "" {
		req.Method = "GET"
	}
	if len(cfg.Params) > 0 {
		q := url.Values{}
		for k, v := range cfg.Params {
			if v != nil {
				q.Set(k, headerValue(v))
			}
		}
		sep := "?"
		if strings.Contains(req.URL, "?") {
			sep = "&"
		}
		req.URL += sep + q.Encode()
	}
	contentType := ""
	names := make([]string, 0, len(cfg.Headers))
	for k := range cfg.Headers {
		names = append(names, k)
	}
	slices.Sort(names)
	for _, k := range names {
		if v := cfg.Headers[k]; v != nil {
			req.Headers = append(req.Headers, model.KV{Name: k, Value: headerValue(v), Enabled: true})
			if strings.EqualFold(k, "content-type") {
				contentType = headerValue(v)
			}
		}
	}
	defaultType := ""
	switch data := cfg.Data.(type) {
	case nil:
	case string:
		req.Body = []byte(data)
		if req.Method == "POST" || req.Method == "PUT" || req.Method == "PATCH" {
			defaultType = "application/x-www-form-urlencoded"
		}
	default:
		if obj, ok := data.(map[string]any); ok && strings.Contains(contentType, "application/x-www-form-urlencoded") {
			q := url.Values{}
			for k, v := range obj {
				q.Set(k, headerValue(v))
			}
			req.Body = []byte(q.Encode())
		} else {
			req.Body, _ = json.Marshal(data)
			defaultType = "application/json"
		}
	}
	if contentType == "" && defaultType != "" {
		req.Headers = append(req.Headers, model.KV{Name: "content-type", Value: defaultType, Enabled: true})
	}
	return req, nil
}

// response is what sendRequest and runRequest resolve with.
func (m *machine) response(r *model.HTTPResponse) *goja.Object {
	o := m.vm.NewObject()
	o.Set("status", r.Status)
	o.Set("statusText", r.StatusText)
	o.Set("headers", m.toJS(headerObject(r.Headers)))
	body := m.vm.ToValue(strings.TrimPrefix(string(r.Body), "\ufeff"))
	if data, err := m.parse(goja.Undefined(), body); err == nil {
		o.Set("data", data)
	} else {
		o.Set("data", body)
	}
	o.Set("duration", r.DurationMs)
	o.Set("responseTime", r.DurationMs)
	o.Set("size", len(r.Body))
	return o
}

// failure is the plain object a rejected request carries, as Axios's error does.
func (m *machine) failure(message, code string) *goja.Object {
	o := m.vm.NewObject()
	o.Set("name", "AxiosError")
	o.Set("message", message)
	o.Set("code", code)
	return o
}

func (m *machine) send(config goja.Value, resolve, reject goja.Callable) {
	undef := goja.Undefined()
	req, err := buildRequest(m.fromJS(config))
	if err == nil && m.c.Send == nil {
		err = fmt.Errorf("sendRequest is not available here")
	}
	if err != nil {
		m.throw("%s", err.Error())
	}
	m.inflight++
	// The goroutine sees only Go values: the runtime belongs to the loop.
	send, ctx, arrived, done := m.c.Send, m.ctx, m.arrived, m.done
	go func() {
		res, err := send(ctx, req)
		finish := func() error {
			if err == nil && res == nil {
				err = fmt.Errorf("sendRequest: no response")
			}
			if err != nil {
				_, e := reject(undef, m.failure(err.Error(), "ERR_NETWORK"))
				return e
			}
			if res.Status >= 200 && res.Status < 300 {
				_, e := resolve(undef, m.response(res))
				return e
			}
			code := "ERR_BAD_REQUEST"
			if res.Status >= 500 {
				code = "ERR_BAD_RESPONSE"
			}
			o := m.failure(fmt.Sprintf("Request failed with status code %d", res.Status), code)
			o.Set("status", res.Status)
			o.Set("response", m.response(res))
			_, e := reject(undef, o)
			return e
		}
		select {
		case arrived <- finish:
		case <-done:
		}
	}()
}

// run runs another request of the collection. It blocks the script, so that the other
// request's scripts have the variables to themselves. A failure resolves with {message}.
func (m *machine) run(path string, resolve goja.Callable) {
	var res *model.HTTPResponse
	err := fmt.Errorf("runRequest is not available here")
	if m.c.Run != nil {
		res, err = m.c.Run(m.ctx, path)
	}
	m.ready = append(m.ready, func() error {
		var out *goja.Object
		switch {
		case err != nil:
			out = m.vm.NewObject()
			out.Set("message", err.Error())
		case res != nil:
			out = m.response(res)
		}
		_, e := resolve(goja.Undefined(), out)
		return e
	})
}
