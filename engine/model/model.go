// Package model is the data the engine's parts share. The JSON names are those of Bruno's
// filestore, which is also what the UI reads.
package model

import "encoding/json"

// KV is a named entry of a list: header, param, variable, assertion or form field.
type KV struct {
	UID         string `json:"uid,omitempty"`
	Name        string `json:"name"`
	Value       any    `json:"value"` // string, or []string for a multipart file
	Enabled     bool   `json:"enabled"`
	Type        string `json:"type,omitempty"` // params: query|path; multipart: text|file
	Local       bool   `json:"local,omitempty"`
	Secret      bool   `json:"secret,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	Description string `json:"description,omitempty"`
	DataType    string `json:"dataType,omitempty"` // number|boolean|object; string if empty
	// Annotations are a .bru entry's @decorators, kept so rewriting the file does not drop them.
	Annotations []Annotation `json:"annotations,omitempty"`
}

type Annotation struct {
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty"`
}

type FileRef struct {
	UID         string `json:"uid,omitempty"`
	FilePath    string `json:"filePath"`
	ContentType string `json:"contentType,omitempty"`
	Selected    bool   `json:"selected"`
}

type GraphQL struct {
	Query     string `json:"query"`
	Variables string `json:"variables"`
}

type Body struct {
	Mode           string    `json:"mode"` // none|text|json|xml|sparql|formUrlEncoded|multipartForm|graphql|file
	JSON           *string   `json:"json"`
	Text           *string   `json:"text"`
	XML            *string   `json:"xml"`
	Sparql         *string   `json:"sparql"`
	FormURLEncoded []KV      `json:"formUrlEncoded"`
	MultipartForm  []KV      `json:"multipartForm"`
	GraphQL        *GraphQL  `json:"graphql"`
	File           []FileRef `json:"file"`
	// Messages of WebSocket and gRPC requests: name, type, content, selected.
	WS   []map[string]any `json:"ws,omitempty"`
	GRPC []map[string]any `json:"grpc,omitempty"`
}

// Auth keeps each mode's settings as Bruno writes them; Mode says which one applies.
type Auth struct {
	Mode   string         `json:"mode"` // none|inherit|basic|bearer|apikey|oauth2|…
	Basic  map[string]any `json:"basic"`
	Bearer map[string]any `json:"bearer"`
	APIKey map[string]any `json:"apikey"` // key, value, placement: header|queryparams
	OAuth2 map[string]any `json:"oauth2"`
	AWSv4  map[string]any `json:"awsv4"`
	Digest map[string]any `json:"digest"`
	NTLM   map[string]any `json:"ntlm"`
	WSSE   map[string]any `json:"wsse"`
	OAuth1 map[string]any `json:"oauth1,omitempty"`
	Akamai map[string]any `json:"akamaiEdgegrid"`
}

type Script struct {
	Req *string `json:"req"`
	Res *string `json:"res"`
	// gRPC only.
	BeforeCallStart     *string `json:"beforeCallStart,omitempty"`
	BeforeMessageSend   *string `json:"beforeMessageSend,omitempty"`
	AfterMessageReceive *string `json:"afterMessageReceive,omitempty"`
	AfterCallEnd        *string `json:"afterCallEnd,omitempty"`
}

type Vars struct {
	Req []KV `json:"req"`
	Res []KV `json:"res"`
}

type Request struct {
	URL        string  `json:"url"`
	Method     string  `json:"method"`
	Headers    []KV    `json:"headers"`
	Params     []KV    `json:"params"`
	Auth       Auth    `json:"auth"`
	Body       Body    `json:"body"`
	Script     Script  `json:"script"`
	Vars       Vars    `json:"vars"`
	Assertions []KV    `json:"assertions"`
	Tests      *string `json:"tests"`
	Docs       *string `json:"docs"`
	MethodType string  `json:"methodType,omitempty"` // gRPC
	ProtoPath  string  `json:"protoPath,omitempty"`  // gRPC
	// Not used by the format package; WebSocket messages are in Body.WS, as filestore has them.
	Extra map[string]json.RawMessage `json:"-"`
}

// Item is one request file.
type Item struct {
	UID         string            `json:"uid,omitempty"`
	Type        string            `json:"type"` // http-request|graphql-request|ws-request|grpc-request
	Seq         int               `json:"seq"`
	Name        string            `json:"name"`
	Tags        []string          `json:"tags"`
	Request     Request           `json:"request"`
	Settings    map[string]any    `json:"settings"`
	Examples    []json.RawMessage `json:"examples"`
	Description string            `json:"description,omitempty"`
	App         map[string]any    `json:"app,omitempty"` // enabled, code
}

// Root is what a folder.* or the collection file holds.
type Root struct {
	Meta struct {
		Name string   `json:"name,omitempty"`
		Seq  int      `json:"seq,omitempty"`
		Tags []string `json:"tags,omitempty"`
	} `json:"meta"`
	Request struct {
		Headers []KV    `json:"headers"`
		Auth    Auth    `json:"auth"`
		Script  Script  `json:"script"`
		Vars    Vars    `json:"vars"`
		Tests   *string `json:"tests"`
	} `json:"request"`
	Docs *string `json:"docs"`
}

type Environment struct {
	Name      string  `json:"name"`
	Variables []KV    `json:"variables"`
	Color     *string `json:"color"`
	// Extends is a parent's name; more than one where the file lists them.
	Extends         []string       `json:"extends,omitempty"`
	ExternalSecrets map[string]any `json:"externalSecrets,omitempty"`
}
