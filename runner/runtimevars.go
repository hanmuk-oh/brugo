package runner

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
)

// The runtime variables of the resident engine: what bru.setVar and post-response vars left.
// `bru run` keeps none between runs, so without the resident engine these return ErrReadOnly.

//go:embed sidecar_vars.js
var sidecarVarsJS []byte

func init() { sidecarJS = append(slices.Clip(sidecarJS), sidecarVarsJS...) }

// RuntimeVar is one runtime variable. Value is the text of a string, else its JSON.
type RuntimeVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	Kind  string `json:"kind"` // JavaScript's typeof, or "null"
	Cut   bool   `json:"cut"`  // Value was too long to send whole
}

// RuntimeVars lists the runtime variables. It blocks: don't call it on the UI goroutine.
func (e *Engine) RuntimeVars() ([]RuntimeVar, error) { return e.varsOp("varList", nil) }

// DeleteRuntimeVar removes one variable and returns the ones left.
func (e *Engine) DeleteRuntimeVar(name string) ([]RuntimeVar, error) {
	return e.varsOp("varDelete", map[string]any{"name": name})
}

// ClearRuntimeVars removes all of them, at once even while a run is in flight.
func (e *Engine) ClearRuntimeVars() ([]RuntimeVar, error) { return e.varsOp("varClear", nil) }

func (e *Engine) varsOp(op string, args map[string]any) ([]RuntimeVar, error) {
	out, err := e.Call(op, args)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(out["entries"])
	if err != nil {
		return nil, err
	}
	var vars []RuntimeVar
	return vars, json.Unmarshal(b, &vars)
}

// VarsStamp changes when the variables may have without the caller knowing: another engine
// process or collection, or a request that was sent.
func (e *Engine) VarsStamp() string {
	e.mu.Lock()
	sc, root := e.sc, e.root
	e.mu.Unlock()
	e.session.mu.Lock()
	defer e.session.mu.Unlock()
	return fmt.Sprintf("%p|%s|%d", sc, root, e.session.netRev)
}
