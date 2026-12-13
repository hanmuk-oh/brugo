package main

import (
	"net/http/httptest"
	"testing"
)

// What Bruno CLI 4.4.0 sent to 127.0.0.1:8099, so that these checks keep agreeing with a real
// client. brugo can't sign these ways yet. The NTLM workstation name is blanked; nothing signs it.
func TestAcceptsWhatBrunoSends(t *testing.T) {
	handler := newHandler()
	for _, c := range []struct {
		name, uri string
		headers   map[string]string
	}{
		{"digest", "/auth/digest", map[string]string{"Authorization": "Digest username=\"kevin\", realm=\"brugo\", nonce=\"brugo-nonce\", uri=\"/auth/digest\", response=\"7722b5bb90fb105e5355075bcfa93708\", qop=\"auth\", algorithm=\"MD5\", nc=\"00000001\", cnonce=\"097291bef53f0ca367433a530ab4b4cbfd17bce9a6179e25\""}},
		{"ntlm", "/auth/ntlm", map[string]string{"Authorization": "NTLM TlRMTVNTUAADAAAAGAAYAEAAAABCAEIAWAAAAAoACgCaAAAACgAKAKQAAAASABIArgAAAAAAAAAAAAAABYKJABWcMbnpLW5m9Ei7jHpK/ftjhWBZwFUlChP2jPGR8F4eMZTMrr4TlikBAQAAAAAAAOBSfkvVit0BY4VgWcBVJQoAAAAAAgAKAEIAUgBVAEcATwAAAAAAAAAAAEIAUgBVAEcATwBrAGUAdgBpAG4AeAB4AHgAeAB4AHgAeAB4AHgA"}},
		{"awsv4", "/auth/awsv4?list=all", map[string]string{"Accept": "application/json, text/plain, */*", "Authorization": "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20261213/us-east-1/execute-api/aws4_request, SignedHeaders=accept;host;x-amz-date;x-client, Signature=914d010a7c3280c75d15e5770f9bc0651c175ebc06b351a7302749afce6750d8", "X-Amz-Date": "20261213T074059Z", "X-Client": "brugo"}},
		{"wsse", "/auth/wsse", map[string]string{"X-Wsse": "UsernameToken Username=\"kevin\", PasswordDigest=\"N2Q2YTc3OTA3MmE0YTE3MmNmYTU3MWFlNjZjNjdjMjQ5YzdmMGVlNA==\", Nonce=\"c0a79b384dd91ff231dd9e54961b1b9a\", Created=\"2026-12-13T07:40:59.044Z\""}},
		{"oauth1", "/auth/oauth1?list=all", map[string]string{"Authorization": "OAuth oauth_consumer_key=\"brugo-consumer\", oauth_nonce=\"ukdf8Pi6RUdWvLllGfXilaDlj3fKcBTZ\", oauth_signature=\"dNCfXu8BFOGBN7PVFcUhwvf%2BAhE%3D\", oauth_signature_method=\"HMAC-SHA1\", oauth_timestamp=\"1797147659\", oauth_token=\"brugo-access\", oauth_version=\"1.0\""}},
		{"edgegrid", "/auth/edgegrid", map[string]string{"Authorization": "EG1-HMAC-SHA256 client_token=brugo-client-token;access_token=brugo-access-token;timestamp=20261213T07:40:59+0000;nonce=26b3b7fa-60c3-480e-800e-e5d90fa3562f;signature=ywJxhXWdXPRnhIy0LznXxJ9yzPimWxuRcKjLN9bA7rI="}},
	} {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", c.uri, nil)
			req.Host = "127.0.0.1:8099"
			for name, value := range c.headers {
				req.Header.Set(name, value)
			}
			res := httptest.NewRecorder()
			handler.ServeHTTP(res, req)
			if res.Code != 200 {
				t.Errorf("got %d %s", res.Code, res.Body)
			}
		})
	}
}
