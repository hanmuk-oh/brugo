package runner

import (
	_ "embed"
	"encoding/json"
	"errors"
)

// OAuth 2.0 tokens and GraphQL introspection.

// Stream runs an operation that may take as long as a person does, without blocking. onEvent
// gets what it announces on the way; done gets the final reply, once. Both are called from
// background goroutines.
func (e *Engine) Stream(op string, args map[string]any, onEvent func(event string, data map[string]any), done func(map[string]any, error)) {
	go func() {
		e.wait()
		e.mu.Lock()
		sc := e.sc
		e.mu.Unlock()
		if sc == nil || sc.isDead() {
			done(nil, ErrReadOnly)
			return
		}
		msg := map[string]any{"op": op}
		for k, v := range args {
			msg[k] = v
		}
		sc.call(msg,
			func(r reply) {
				var data map[string]any
				if onEvent != nil && json.Unmarshal(r.Result, &data) == nil {
					onEvent(r.Event, data)
				}
			},
			func(r reply) {
				if r.Ok == nil || !*r.Ok {
					done(nil, errors.New(r.Error))
					return
				}
				out := map[string]any{}
				if len(r.raw) > 0 {
					if err := json.Unmarshal(r.raw, &out); err != nil {
						done(nil, err)
						return
					}
				}
				done(out, nil)
			})
	}()
}
