package gitdiff

// Reading and parsing the two versions of a file.

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Side is one version of a file.
type Side struct {
	Exists bool
	Work   bool   // the working tree
	Rev    string // else this revision, "" = the index
	Path   string
}

// Read gets a side's content; one that isn't there is empty.
func Read(ctx context.Context, repo *runner.GitRepo, s Side) (runner.GitContent, error) {
	switch {
	case !s.Exists:
		return runner.GitContent{}, nil
	case s.Work:
		return repo.WorkFile(s.Path)
	}
	return repo.Blob(ctx, s.Rev, s.Path)
}

// Binary reports content that isn't text.
func Binary(b []byte) bool { return bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 }

// Parser is the engine's Bruno parser.
type Parser interface {
	ParseBruno([]runner.BrunoFile) ([]runner.Parsed, error)
}

// ParseSides parses both versions, or says why it can't.
func ParseSides(parser Parser, kind, format string, old, cur runner.GitContent) (a, b map[string]any, problem string) {
	docs := []*map[string]any{&a, &b}
	sides := []runner.GitContent{old, cur}
	which := []string{"old", "new"}
	if kind == "config" {
		for i, s := range sides {
			if s.Exists && json.Unmarshal(s.Data, docs[i]) != nil {
				return nil, nil, "The " + which[i] + " version isn't valid JSON."
			}
		}
		return a, b, ""
	}
	var files []runner.BrunoFile
	var at []int
	for i, s := range sides {
		if s.Exists {
			files = append(files, runner.BrunoFile{Kind: kind, Format: format, Text: string(s.Data)})
			at = append(at, i)
		}
	}
	parsed, err := parser.ParseBruno(files)
	if err != nil || len(parsed) != len(files) {
		if err == nil {
			return nil, nil, "The parser gave no answer."
		}
		return nil, nil, "The field view needs the resident engine: " + err.Error() + "."
	}
	for i, p := range parsed {
		if p.Doc == nil {
			return nil, nil, "brugo couldn't read the " + which[at[i]] + " version as a Bruno file (a merge conflict?)."
		}
		*docs[at[i]] = p.Doc
	}
	return a, b, ""
}
