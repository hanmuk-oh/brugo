// One endpoint for each way a request can be signed, under /auth/. Demo only: the credentials
// are these fixed ones, and nonces and timestamps are not checked for freshness.
package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/coder/websocket"
	"golang.org/x/crypto/md4"
)

const (
	authUser, authPassword = "kevin", "hunter2"

	staticToken = "brugo-token"
	apiKey      = "brugo-key"
	realm       = "brugo"
	digestNonce = "brugo-nonce"

	awsKeyID, awsSecret = "AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"

	consumerKey, consumerSecret  = "brugo-consumer", "consumer-secret"
	accessToken, accessSecret    = "brugo-access", "access-secret"
	egClient, egSecret, egAccess = "brugo-client-token", "brugo-client-secret", "brugo-access-token"
)

var ntlmChallenge = []byte("brugo!!!")

func mac(h func() hash.Hash, key []byte, data string) []byte {
	m := hmac.New(h, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func md5Hex(data string) string {
	sum := md5.Sum([]byte(data))
	return hex.EncodeToString(sum[:])
}

// params reads `a="x, y", b=z` as found in Authorization and X-WSSE headers.
func params(s string) map[string]string {
	out := map[string]string{}
	for s != "" {
		name, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		var value string
		if quoted, ok := strings.CutPrefix(rest, `"`); ok {
			value, rest, _ = strings.Cut(quoted, `"`)
			_, rest, _ = strings.Cut(rest, ",")
		} else {
			value, rest, _ = strings.Cut(rest, ",")
		}
		out[strings.TrimSpace(name)] = strings.TrimSpace(value)
		s = rest
	}
	return out
}

// body returns the request body and puts it back for the next reader.
func body(r *http.Request) []byte {
	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	r.Body = io.NopCloser(bytes.NewReader(data))
	return data
}

func basicOK(r *http.Request) bool {
	user, password, ok := r.BasicAuth()
	return ok && user == authUser && password == authPassword
}

func bearerOK(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer "+staticToken }

func apiKeyOK(r *http.Request) bool {
	return r.Header.Get("X-API-Key") == apiKey || r.URL.Query().Get("api_key") == apiKey
}

func digestOK(r *http.Request) bool {
	header, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Digest ")
	p := params(header)
	if !ok || p["username"] != authUser || p["nonce"] != digestNonce || p["uri"] != r.RequestURI {
		return false
	}
	ha1 := md5Hex(authUser + ":" + realm + ":" + authPassword)
	ha2 := md5Hex(r.Method + ":" + p["uri"])
	return p["response"] == md5Hex(strings.Join([]string{ha1, p["nonce"], p["nc"], p["cnonce"], p["qop"], ha2}, ":"))
}

// wsseOK takes the digest as the standard has it, or as Bruno sends it: base64 of the hex.
func wsseOK(r *http.Request) bool {
	header, ok := strings.CutPrefix(r.Header.Get("X-WSSE"), "UsernameToken ")
	p := params(header)
	sum := sha1.Sum([]byte(p["Nonce"] + p["Created"] + authPassword))
	return ok && p["Username"] == authUser && slices.Contains([]string{
		base64.StdEncoding.EncodeToString(sum[:]),
		base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(sum[:]))),
	}, p["PasswordDigest"])
}

// escape is percent-encoding as RFC 3986 has it, which both AWS and OAuth 1.0 sign.
func escape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// encodedPairs sorts name=value pairs the way a signature wants them.
func encodedPairs(values url.Values) string {
	var pairs []string
	for name, all := range values {
		for _, v := range all {
			pairs = append(pairs, escape(name)+"="+escape(v))
		}
	}
	slices.Sort(pairs)
	return strings.Join(pairs, "&")
}

func awsOK(r *http.Request) bool {
	header, ok := strings.CutPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ")
	p := params(header)
	scope := strings.Split(p["Credential"], "/") // key/date/region/service/aws4_request
	if !ok || len(scope) != 5 || scope[0] != awsKeyID {
		return false
	}
	var headers strings.Builder
	for _, name := range strings.Split(p["SignedHeaders"], ";") {
		value := strings.Join(r.Header.Values(name), ",")
		if name == "host" {
			value = r.Host
		}
		if name == "content-length" {
			value = strconv.FormatInt(r.ContentLength, 10)
		}
		headers.WriteString(name + ":" + strings.Join(strings.Fields(value), " ") + "\n")
	}
	canonical := strings.Join([]string{r.Method, r.URL.EscapedPath(), encodedPairs(r.URL.Query()),
		headers.String(), p["SignedHeaders"], sha256Hex(body(r))}, "\n")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", r.Header.Get("X-Amz-Date"), strings.Join(scope[1:], "/"), sha256Hex([]byte(canonical))}, "\n")
	key := []byte("AWS4" + awsSecret)
	for _, part := range scope[1:] {
		key = mac(sha256.New, key, part)
	}
	return p["Signature"] == hex.EncodeToString(mac(sha256.New, key, toSign))
}

// oauth1OK takes HMAC-SHA1 or HMAC-SHA256, with the oauth_ parameters in the header, the query
// or a form body.
func oauth1OK(r *http.Request) bool {
	all := url.Values{}
	for name, values := range r.URL.Query() {
		all[name] = append(all[name], values...)
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		form, _ := url.ParseQuery(string(body(r)))
		for name, values := range form {
			all[name] = append(all[name], values...)
		}
	}
	if header, ok := strings.CutPrefix(r.Header.Get("Authorization"), "OAuth "); ok {
		for name, value := range params(header) {
			if name != "realm" {
				decoded, _ := url.PathUnescape(value)
				all.Add(name, decoded)
			}
		}
	}
	signature := all.Get("oauth_signature")
	all.Del("oauth_signature")
	h := map[string]func() hash.Hash{"HMAC-SHA1": sha1.New, "HMAC-SHA256": sha256.New}[all.Get("oauth_signature_method")]
	if h == nil || all.Get("oauth_consumer_key") != consumerKey || all.Get("oauth_token") != accessToken {
		return false
	}
	base := r.Method + "&" + escape("http://"+r.Host+r.URL.EscapedPath()) + "&" + escape(encodedPairs(all))
	key := []byte(escape(consumerSecret) + "&" + escape(accessSecret))
	return signature == base64.StdEncoding.EncodeToString(mac(h, key, base))
}

func utf16le(s string) []byte {
	out := []byte{}
	for _, u := range utf16.Encode([]rune(s)) {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

// ntlmField reads one of the length-and-offset fields of an NTLM message.
func ntlmField(message []byte, at int) []byte {
	if len(message) < at+8 {
		return nil
	}
	length := int(binary.LittleEndian.Uint16(message[at:]))
	offset := int(binary.LittleEndian.Uint32(message[at+4:]))
	if offset < 0 || offset > len(message) || length > len(message)-offset {
		return nil
	}
	return message[offset : offset+length]
}

// ntlmType2 is the server's challenge, with a domain in the target information so that the
// client answers with NTLMv2.
func ntlmType2() []byte {
	target := utf16le("BRUGO")
	info := binary.LittleEndian.AppendUint16(nil, 2) // domain name
	info = binary.LittleEndian.AppendUint16(info, uint16(len(target)))
	info = append(append(info, target...), 0, 0, 0, 0)

	field := func(m []byte, length, offset int) []byte {
		m = binary.LittleEndian.AppendUint16(m, uint16(length))
		m = binary.LittleEndian.AppendUint16(m, uint16(length))
		return binary.LittleEndian.AppendUint32(m, uint32(offset))
	}
	m := append([]byte("NTLMSSP\x00"), 2, 0, 0, 0)
	m = field(m, len(target), 48)
	m = binary.LittleEndian.AppendUint32(m, 0x00898205) // unicode, NTLM, extended security, target info
	m = append(m, ntlmChallenge...)
	m = append(m, make([]byte, 8)...)
	m = field(m, len(info), 48+len(target))
	return append(append(m, target...), info...)
}

// ntlmHandler runs the three messages of NTLMv2: hello, challenge, answer.
func ntlmHandler(w http.ResponseWriter, r *http.Request) {
	header, _ := strings.CutPrefix(r.Header.Get("Authorization"), "NTLM ")
	m, err := base64.StdEncoding.DecodeString(header)
	if err != nil || len(m) < 12 || string(m[:8]) != "NTLMSSP\x00" {
		refuse(w, "NTLM", "NTLM authentication required")
		return
	}
	switch binary.LittleEndian.Uint32(m[8:]) {
	case 1:
		refuse(w, "NTLM "+base64.StdEncoding.EncodeToString(ntlmType2()), "answer the challenge")
		return
	case 3:
		response, domain, user := ntlmField(m, 20), ntlmField(m, 28), ntlmField(m, 36)
		h := md4.New()
		h.Write(utf16le(authPassword))
		v2 := mac(md5.New, h.Sum(nil), string(utf16le(strings.ToUpper(authUser)))+string(domain))
		if len(response) > 16 && bytes.Equal(user, utf16le(authUser)) &&
			hmac.Equal(response[:16], mac(md5.New, v2, string(ntlmChallenge)+string(response[16:]))) {
			signedIn(w, "ntlm")
			return
		}
	}
	refuse(w, "NTLM", "bad NTLM answer")
}

// edgeGridOK checks Akamai's EG1-HMAC-SHA256, signing no extra headers.
func edgeGridOK(r *http.Request) bool {
	header := r.Header.Get("Authorization")
	unsigned, signature, ok := strings.Cut(header, "signature=")
	rest, isEG := strings.CutPrefix(unsigned, "EG1-HMAC-SHA256 ")
	p := map[string]string{}
	for _, pair := range strings.Split(rest, ";") {
		name, value, _ := strings.Cut(pair, "=")
		p[name] = value
	}
	if !ok || !isEG || p["client_token"] != egClient || p["access_token"] != egAccess {
		return false
	}
	content := ""
	if data := body(r); r.Method == http.MethodPost && len(data) > 0 {
		sum := sha256.Sum256(data)
		content = base64.StdEncoding.EncodeToString(sum[:])
	}
	key := base64.StdEncoding.EncodeToString(mac(sha256.New, []byte(egSecret), p["timestamp"]))
	toSign := strings.Join([]string{r.Method, "http", r.Host, r.URL.RequestURI(), "", content, unsigned}, "\t")
	return signature == base64.StdEncoding.EncodeToString(mac(sha256.New, []byte(key), toSign))
}

// refuse answers 401, telling the client how to authenticate.
func refuse(w http.ResponseWriter, challenge, why string) {
	if challenge != "" {
		w.Header().Set("WWW-Authenticate", challenge)
	}
	writeError(w, http.StatusUnauthorized, why)
}

func signedIn(w http.ResponseWriter, how string) {
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": true, "method": how, "user": authUser})
}

func guarded(check func(*http.Request) bool, challenge string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !check(r) {
			refuse(w, challenge, "not authenticated")
			return
		}
		next(w, r)
	}
}

func registerAuth(mux *http.ServeMux, s *Store) {
	const basicChallenge = `Basic realm="` + realm + `"`
	digestChallenge := `Digest realm="` + realm + `", nonce="` + digestNonce + `", qop="auth", algorithm=MD5`
	for _, a := range []struct {
		name, challenge string
		check           func(*http.Request) bool
	}{
		{"basic", basicChallenge, basicOK},
		{"bearer", "Bearer", bearerOK},
		{"apikey", "", apiKeyOK},
		{"digest", digestChallenge, digestOK},
		{"wsse", `WSSE realm="` + realm + `", profile="UsernameToken"`, wsseOK},
		{"awsv4", "AWS4-HMAC-SHA256", awsOK},
		{"oauth1", "OAuth", oauth1OK},
		{"edgegrid", "EG1-HMAC-SHA256", edgeGridOK},
	} {
		mux.HandleFunc("/auth/"+a.name, guarded(a.check, a.challenge, func(w http.ResponseWriter, _ *http.Request) {
			signedIn(w, a.name)
		}))
	}
	mux.HandleFunc("/auth/ntlm", ntlmHandler)

	// a session cookie
	const session = "brugo-session"
	mux.HandleFunc("POST /auth/session/login", func(w http.ResponseWriter, r *http.Request) {
		if r.PostFormValue("username") != authUser || r.PostFormValue("password") != authPassword {
			refuse(w, "", "bad credentials")
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "session", Value: session, Path: "/", HttpOnly: true})
		signedIn(w, "session")
	})
	mux.HandleFunc("GET /auth/session/me", guarded(func(r *http.Request) bool {
		c, err := r.Cookie("session")
		return err == nil && c.Value == session
	}, "", func(w http.ResponseWriter, _ *http.Request) { signedIn(w, "session") }))
	mux.HandleFunc("POST /auth/session/logout", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "session", Path: "/", MaxAge: -1})
		writeJSON(w, http.StatusOK, map[string]bool{"loggedOut": true})
	})

	// the other protocols behind a sign-in
	mux.Handle("/auth/graphql", guarded(bearerOK, "Bearer", graphqlHandler(s).ServeHTTP))
	mux.HandleFunc("/auth/sse", guarded(bearerOK, "Bearer", sseHandler))
	mux.HandleFunc("/auth/ws", guarded(basicOK, basicChallenge, func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.Write(r.Context(), websocket.MessageText, []byte(`{"welcome":"`+authUser+`"}`))
		echo(r.Context(), c)
	}))
}
