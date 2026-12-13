package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// Each way of signing a request refuses one that is not signed, and one signed wrongly.
func TestAuthRefuses(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	tests := []struct{ name, path, header, value string }{
		{"basic, nothing", "/auth/basic", "", ""},
		{"basic, wrong password", "/auth/basic", "Authorization", "Basic a2V2aW46d3Jvbmc="},
		{"bearer, wrong token", "/auth/bearer", "Authorization", "Bearer nope"},
		{"apikey, wrong key", "/auth/apikey", "X-API-Key", "nope"},
		{"apikey in query, wrong key", "/auth/apikey?api_key=nope", "", ""},
		{"session without cookie", "/auth/session/me", "", ""},
		{"digest, nothing", "/auth/digest", "", ""},
		{"digest, wrong response", "/auth/digest", "Authorization", `Digest username="kevin", realm="brugo", nonce="brugo-nonce", uri="/auth/digest", qop=auth, nc=00000001, cnonce="x", response="0"`},
		{"wsse, wrong digest", "/auth/wsse", "X-WSSE", `UsernameToken Username="kevin", PasswordDigest="x", Nonce="n", Created="c"`},
		{"awsv4, nothing", "/auth/awsv4", "", ""},
		{"awsv4, wrong signature", "/auth/awsv4", "Authorization", "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20260101/us-east-1/execute-api/aws4_request, SignedHeaders=host, Signature=0"},
		{"oauth1, nothing", "/auth/oauth1", "", ""},
		{"oauth1, wrong signature", "/auth/oauth1", "Authorization", `OAuth oauth_consumer_key="brugo-consumer", oauth_token="brugo-access", oauth_signature_method="HMAC-SHA1", oauth_signature="x"`},
		{"ntlm, nothing", "/auth/ntlm", "", ""},
		{"ntlm, garbage", "/auth/ntlm", "Authorization", "NTLM Z2FyYmFnZQ=="},
		{"edgegrid, nothing", "/auth/edgegrid", "", ""},
		{"edgegrid, wrong signature", "/auth/edgegrid", "Authorization", "EG1-HMAC-SHA256 client_token=brugo-client-token;access_token=brugo-access-token;timestamp=t;nonce=n;signature=x"},
		{"graphql behind bearer", "/auth/graphql", "", ""},
		{"sse behind bearer", "/auth/sse", "", ""},
		{"websocket behind basic", "/auth/ws", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res, body := send(t, "GET", srv.URL+tt.path, "", tt.header, tt.value)
			if res.StatusCode != 401 || !strings.Contains(body, `"error"`) {
				t.Errorf("got %d %s", res.StatusCode, body)
			}
		})
	}
}

// The implicit grant puts the token in the fragment of the redirect.
func TestImplicitGrant(t *testing.T) {
	srv := httptest.NewServer(newHandler())
	defer srv.Close()

	res, body := send(t, "POST", srv.URL+"/sample/oauth/authorize",
		"response_type=token&client_id=brugo-implicit&redirect_uri=http%3A%2F%2Flocalhost%2Fcb&state=s1&username=kevin&password=hunter2&decision=allow",
		"Content-Type", "application/x-www-form-urlencoded")
	to := res.Header.Get("Location")
	if res.StatusCode != 302 || !strings.HasPrefix(to, "http://localhost/cb#access_token=") || !strings.Contains(to, "state=s1") {
		t.Fatalf("%d %q %s", res.StatusCode, to, body)
	}
	token, _, _ := strings.Cut(strings.TrimPrefix(to, "http://localhost/cb#access_token="), "&")
	res, body = send(t, "GET", srv.URL+"/sample/oauth/userinfo", "", "Authorization", "Bearer "+token)
	if res.StatusCode != 200 || !strings.Contains(body, `"grant_type":"implicit"`) {
		t.Errorf("userinfo: %d %s", res.StatusCode, body)
	}
}
