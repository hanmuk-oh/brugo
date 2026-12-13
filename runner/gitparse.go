package runner

// Parsing old versions of Bruno files, for the Git diff.

import (
	_ "embed"
	"encoding/json"
	"slices"
)

//go:embed sidecar_git.js
var sidecarGitJS []byte

func init() { sidecarJS = append(slices.Clip(sidecarJS), sidecarGitJS...) }

// BrunoFile is the text of a file to parse. Kind is request, folder, collection or
// environment; Format is yml or bru.
type BrunoFile struct {
	Kind   string `json:"kind"`
	Format string `json:"format"`
	Text   string `json:"text"`
}

// Parsed is what the Bruno parser made of a file: its JSON, or why it couldn't.
type Parsed struct {
	Doc   map[string]any `json:"doc"`
	Error string         `json:"error"`
}

// ParseBruno parses file texts with the parser the Bruno app uses. It needs no open collection.
func (e *Engine) ParseBruno(files []BrunoFile) ([]Parsed, error) {
	out, err := e.Call("gitParse", map[string]any{"files": files})
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(out["docs"])
	if err != nil {
		return nil, err
	}
	docs := make([]Parsed, 0, len(files))
	err = json.Unmarshal(b, &docs)
	return docs, err
}
