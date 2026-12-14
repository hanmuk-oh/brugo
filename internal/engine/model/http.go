package model

// Scopes are the variables in force, by where they come from. Later fields win over earlier
// ones, Runtime winning over all.
type Scopes struct {
	Process    map[string]string // .env and the process environment: {{process.env.X}}
	Global     map[string]any
	Collection map[string]any
	Env        map[string]any
	Folder     map[string]any
	Request    map[string]any
	Runtime    map[string]any
}

// HTTPRequest is a request with everything resolved, ready to send.
type HTTPRequest struct {
	Method    string
	URL       string
	Headers   []KV
	Body      []byte
	TimeoutMs int

	// Set by pre-request scripts.
	RemovedHeaders []string // req.deleteHeader: default headers not to add either
	MaxRedirects   *int     // req.setMaxRedirects; nil: not said
	NoParseJSON    bool     // req.disableParsingResponseJson
}

type HTTPResponse struct {
	Status     int
	StatusText string
	Headers    []KV   // as received, names lowercased, repeats kept
	Body       []byte // decompressed
	DurationMs float64
	URL        string // after redirects
	// Stopped is why an event stream was cut short ("cancelled" or the timeout), "" if it ended.
	Stopped string
}
