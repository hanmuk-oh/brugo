package ui

// presetKind shows the collection's preset request type in the New Request dialog.
func (u *UI) presetKind() {
	u.call("readCollection", nil, func(out map[string]any) {
		c := &u.create
		if c.picked {
			return
		}
		switch str(mapOf(mapOf(out, "config"), "presets")["requestType"]) {
		case "graphql":
			c.typ, c.method = "graphql-request", "POST"
		case "http":
			c.typ, c.method = "http-request", "GET"
		case "grpc":
			c.typ = typeGRPC
		case "ws":
			c.typ = typeWS
		}
	})
}
