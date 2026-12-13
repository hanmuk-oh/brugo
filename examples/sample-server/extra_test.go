package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
)

// send makes one request without following redirects or undoing gzip.
func send(t *testing.T, method, url, body string, headers ...string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] != "" {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DisableCompression: true},
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, string(out)
}

func TestExtraEndpoints(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	var upload bytes.Buffer
	form := multipart.NewWriter(&upload)
	form.WriteField("note", "hello")
	part, _ := form.CreateFormFile("file", "a.txt")
	part.Write([]byte("abc"))
	form.Close()

	soap := func(inner string) string {
		return `<s:Envelope xmlns:s="` + soap11 + `"><s:Body>` + inner + `</s:Body></s:Envelope>`
	}
	graphql := func(q string) string { return `{"query":"` + q + `"}` }

	// in order: later rows see what earlier ones changed
	tests := []struct {
		name, method, path, contentType, body string
		code                                  int
		want                                  string
	}{
		{"patch", "PATCH", "/users/1", "application/json", `{"email":"a@new.test"}`, 200, `"name":"Alice","email":"a@new.test"`},
		{"page", "GET", "/pages?page=3&limit=10", "", "", 200, `"items":[21,22,23,24,25]`},
		{"past the last page", "GET", "/pages?page=9", "", "", 200, `"items":[]`},
		{"status", "GET", "/status/418", "", "", 418, "teapot"},
		{"form", "POST", "/form", "application/x-www-form-urlencoded", "a=1&a=2&b=x+y", 200, `"b":["x y"]`},
		{"upload", "POST", "/upload", form.FormDataContentType(), upload.String(), 200, `"name":"a.txt","size":3`},
		{"html", "GET", "/html", "", "", 200, "<h1>"},
		{"xml", "GET", "/xml", "", "", 200, "<name>Bob</name>"},
		{"cookies", "GET", "/cookies", "", "", 200, `"cookies":{}`},

		{"graphql update", "POST", "/graphql", "application/json", graphql(`mutation{updateUser(id:2,name:\"Bo\"){name email}}`), 200, `"name":"Bo"`},
		{"graphql delete", "POST", "/graphql", "application/json", graphql(`mutation{deleteUser(id:2)}`), 200, `"deleteUser":true`},
		{"graphql delete again", "POST", "/graphql", "application/json", graphql(`mutation{deleteUser(id:2)}`), 200, `"deleteUser":false`},

		{"soap create", "POST", "/soap", "text/xml", soap(`<CreateUser><name>Eve</name><email>e@x.test</email></CreateUser>`), 200, "<name>Eve</name>"},
		{"soap list", "POST", "/soap", "text/xml", soap(`<ListUsers/>`), 200, "<name>Eve</name>"},

		{"sse count and event", "GET", "/sse?count=2&interval=1ms&event=tick", "", "", 200, "event: tick\nid: 2\ndata: {\"seq\":2}\n\n"},

		{"kafka publish", "POST", "/kafka/topics/orders", "application/vnd.kafka.json.v2+json", `{"records":[{"key":"a","value":{"n":1}},{"value":2}]}`, 200, `{"offsets":[{"offset":0,"partition":0},{"offset":1,"partition":0}]}`},
		{"kafka topics", "GET", "/kafka/topics", "", "", 200, `["orders"]`},
		{"kafka topic", "GET", "/kafka/topics/orders", "", "", 200, `"name":"orders","partitions":[{"partition":0,"records":2}]`},
		{"kafka unknown topic", "GET", "/kafka/topics/none", "", "", 404, "topic not found"},
		{"kafka publish nothing", "POST", "/kafka/topics/orders", "application/json", `{"records":[]}`, 422, "records"},
		{"kafka records without consumer", "GET", "/kafka/consumers/g/instances/c1/records", "", "", 404, "consumer instance not found"},
		{"kafka consumer", "POST", "/kafka/consumers/g", "application/json", `{"name":"c1","auto.offset.reset":"earliest"}`, 200, `"instance_id":"c1"`},
		{"kafka subscribe", "POST", "/kafka/consumers/g/instances/c1/subscription", "application/json", `{"topics":["orders"]}`, 204, ""},
		{"kafka subscription", "GET", "/kafka/consumers/g/instances/c1/subscription", "", "", 200, `{"topics":["orders"]}`},
		{"kafka poll", "GET", "/kafka/consumers/g/instances/c1/records", "", "", 200, `"topic":"orders","key":"a","value":{"n":1},"partition":0,"offset":0`},
		{"kafka poll again", "GET", "/kafka/consumers/g/instances/c1/records", "", "", 200, `[]`},
		{"kafka stream", "GET", "/kafka/topics/orders/stream?wait=10ms", "", "", 200, `data: {"topic":"orders","key":null,"value":2,"partition":0,"offset":1}`},
		{"kafka consumer delete", "DELETE", "/kafka/consumers/g/instances/c1", "", "", 204, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, body := send(t, tt.method, srv.URL+tt.path, tt.body, "Content-Type", tt.contentType)
			if res.StatusCode != tt.code || !strings.Contains(body, tt.want) {
				t.Errorf("got %d %s, want %d containing %q", res.StatusCode, body, tt.code, tt.want)
			}
		})
	}
}

func TestRedirectCookiesAndBinary(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	res, _ := send(t, "GET", srv.URL+"/redirect/2", "")
	if res.StatusCode != 302 || res.Header.Get("Location") != "/redirect/1" {
		t.Errorf("redirect: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	res, _ = send(t, "GET", srv.URL+"/redirect/1", "")
	if res.Header.Get("Location") != "/echo?redirected=true" {
		t.Errorf("last redirect goes to %q", res.Header.Get("Location"))
	}

	res, _ = send(t, "GET", srv.URL+"/cookies/set?flavor=oat", "")
	if len(res.Cookies()) != 1 || res.Cookies()[0].Value != "oat" {
		t.Errorf("cookies: %v", res.Cookies())
	}

	res, body := send(t, "GET", srv.URL+"/image", "")
	if res.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(body, "\x89PNG") {
		t.Errorf("image: %q", res.Header.Get("Content-Type"))
	}

	res, body = send(t, "GET", srv.URL+"/gzip", "", "Accept-Encoding", "gzip")
	zr, err := gzip.NewReader(strings.NewReader(body))
	if err != nil || res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("gzip: %v", err)
	}
	if plain, _ := io.ReadAll(zr); !strings.Contains(string(plain), `"compressed":true`) {
		t.Errorf("gzip body: %s", plain)
	}
}

func TestWebSocketTicker(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	ctx := context.Background()
	c, _, err := websocket.Dial(ctx, srv.URL+"/ws/ticker?count=3&interval=1ms", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	var got []string
	for {
		_, msg, err := c.Read(ctx)
		if err != nil {
			if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
				t.Fatal(err)
			}
			break
		}
		got = append(got, string(msg))
	}
	if strings.Join(got, " ") != `{"tick":1} {"tick":2} {"tick":3}` {
		t.Errorf("got %q", got)
	}
}
