// Package codegen writes a prepared request as code, for the desktop app and the terminal one.
package codegen

import (
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

func str(v any) string { s, _ := v.(string); return s }

func mapOf(m map[string]any, k string) map[string]any { v, _ := m[k].(map[string]any); return v }

func enabledOf(m map[string]any) bool {
	on, ok := m["enabled"].(bool)
	return on || !ok
}

// Request is a prepared request: what the engine would send.
type Request struct {
	Method, URL string
	Headers     [][2]string
	Body        string
}

// Langs are what Code can write.
var Langs = []string{"curl", "fetch", "python", "go"}

// From reads the "request" object of the engine's prepare reply.
func From(m map[string]any) Request {
	r := Request{Method: strings.ToUpper(str(m["method"])), URL: str(m["url"])}
	headers := mapOf(m, "headers")
	contentType := ""
	for k, v := range headers {
		if v == nil || v == false {
			continue
		}
		s := fmt.Sprint(v)
		if strings.EqualFold(k, "content-type") {
			contentType = strings.ToLower(s)
		}
		r.Headers = append(r.Headers, [2]string{k, s})
	}
	sort.Slice(r.Headers, func(i, j int) bool { return r.Headers[i][0] < r.Headers[j][0] })

	switch data := m["data"].(type) {
	case nil:
	case string:
		r.Body = data
	default:
		if strings.Contains(contentType, "x-www-form-urlencoded") {
			q := url.Values{}
			if list, ok := data.([]any); ok {
				for _, e := range list {
					if p, ok := e.(map[string]any); ok && enabledOf(p) {
						q.Add(str(p["name"]), str(p["value"]))
					}
				}
			} else if obj, ok := data.(map[string]any); ok {
				for k, v := range obj {
					q.Add(k, fmt.Sprint(v))
				}
			}
			r.Body = q.Encode()
		} else if b, err := json.MarshalIndent(data, "", "  "); err == nil {
			r.Body = string(b)
		}
	}
	if r.Method == "GET" && (r.Body == "" || r.Body == "{}") {
		r.Body = ""
	}
	return r
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// Code is the request as a program or command in lang.
func (r Request) Code(lang string) string {
	var b strings.Builder
	switch lang {
	case "curl":
		fmt.Fprintf(&b, "curl --request %s \\\n  --url %s", r.Method, shellQuote(r.URL))
		for _, h := range r.Headers {
			fmt.Fprintf(&b, " \\\n  --header %s", shellQuote(h[0]+": "+h[1]))
		}
		if r.Body != "" {
			fmt.Fprintf(&b, " \\\n  --data-raw %s", shellQuote(r.Body))
		}
	case "fetch":
		fmt.Fprintf(&b, "const response = await fetch(%s, {\n  method: %s", jsonString(r.URL), jsonString(r.Method))
		if len(r.Headers) > 0 {
			b.WriteString(",\n  headers: {\n")
			for _, h := range r.Headers {
				fmt.Fprintf(&b, "    %s: %s,\n", jsonString(h[0]), jsonString(h[1]))
			}
			b.WriteString("  }")
		}
		if r.Body != "" {
			fmt.Fprintf(&b, ",\n  body: %s", jsonString(r.Body))
		}
		b.WriteString("\n});\nconsole.log(response.status, await response.text());")
	case "python":
		fmt.Fprintf(&b, "import requests\n\nresponse = requests.request(\n    %s,\n    %s,\n", jsonString(r.Method), jsonString(r.URL))
		if len(r.Headers) > 0 {
			b.WriteString("    headers={\n")
			for _, h := range r.Headers {
				fmt.Fprintf(&b, "        %s: %s,\n", jsonString(h[0]), jsonString(h[1]))
			}
			b.WriteString("    },\n")
		}
		if r.Body != "" {
			fmt.Fprintf(&b, "    data=%s.encode(),\n", jsonString(r.Body))
		}
		b.WriteString(")\nprint(response.status_code, response.text)")
	case "go":
		body := "nil"
		imports := "\t\"fmt\"\n\t\"io\"\n\t\"net/http\"\n"
		if r.Body != "" {
			body = "strings.NewReader(" + strconv.Quote(r.Body) + ")"
			imports += "\t\"strings\"\n"
		}
		fmt.Fprintf(&b, "package main\n\nimport (\n%s)\n\nfunc main() {\n\treq, err := http.NewRequest(%q, %q, %s)\n\tif err != nil {\n\t\tpanic(err)\n\t}\n", imports, r.Method, r.URL, body)
		for _, h := range r.Headers {
			fmt.Fprintf(&b, "\treq.Header.Set(%q, %q)\n", h[0], h[1])
		}
		b.WriteString("\tres, err := http.DefaultClient.Do(req)\n\tif err != nil {\n\t\tpanic(err)\n\t}\n\tdefer res.Body.Close()\n\tdata, _ := io.ReadAll(res.Body)\n\tfmt.Println(res.Status, string(data))\n}")
	}
	return b.String()
}

func jsonString(s string) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}
