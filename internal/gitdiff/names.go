package gitdiff

// What the Git screens call a changed file. Names come from the files themselves.

import (
	"bytes"
	"context"
	"path"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/collection"
	"github.com/hanmuk-oh/brugo/internal/runner"
)

// Name is what a file of a collection defines. The zero value is any other file.
type Name struct {
	Kind   string // request, folder, collection, config, environment, dotenv
	Name   string
	Was    string // the name before, when it changed
	Method string
}

// Label is the name as shown, "" for a file that is only known by its path.
func (n Name) Label() string {
	s := n.Name
	if n.Was != "" {
		s = n.Was + " → " + s
	}
	switch n.Kind {
	case "request":
		return s
	case "folder":
		return "Folder: " + s
	case "environment":
		return "Environment: " + s
	case "collection", "config":
		return "Collection settings"
	case "dotenv":
		return ".env"
	}
	return ""
}

// NameFile reads the name from both versions of a file; a version that isn't there is empty.
func NameFile(oldPath, p string, old, cur []byte) Name {
	if path.Base(p) == ".env" {
		return Name{Kind: "dotenv"}
	}
	// A conflicted file holds both sides: go by the committed one.
	if len(old) > 0 && bytes.Contains(cur, []byte("\n<<<<<<< ")) {
		cur = old
	}
	kind, format := Kind(p, string(old), string(cur))
	if kind == "" || kind == "request" && len(old)+len(cur) == 0 {
		return Name{}
	}
	f := collection.OpenCollection
	if format == "bru" {
		f = collection.Bru
	}
	of := func(b []byte, p string) (string, string) {
		name, method := collection.ParseMeta(string(b), f)
		switch {
		case kind == "environment": // known by its file name
			name = strings.TrimSuffix(path.Base(p), path.Ext(p))
		case name != "":
		case kind == "folder":
			name = path.Base(path.Dir(p))
		default:
			name = strings.TrimSuffix(path.Base(p), path.Ext(p))
		}
		return name, method
	}
	n := Name{Kind: kind}
	if len(cur) == 0 && len(old) > 0 { // deleted
		n.Name, n.Method = of(old, oldPath)
		return n
	}
	n.Name, n.Method = of(cur, p)
	if len(old) > 0 {
		if was, method := of(old, oldPath); was != n.Name {
			n.Was = was
		} else if n.Method == "" {
			n.Method = method
		}
	}
	return n
}

// Names names the file of each comparison, reading all old versions in one go.
func Names(ctx context.Context, repo *runner.GitRepo, sides [][2]Side) []Name {
	data := make([][2][]byte, len(sides))
	var revs []string
	var at [][2]int
	for i, pair := range sides {
		for j, s := range pair {
			switch ext := strings.ToLower(path.Ext(s.Path)); {
			case !s.Exists || ext != ".yml" && ext != ".yaml" && ext != ".bru" && ext != ".json":
			case s.Work:
				if c, err := repo.WorkFile(s.Path); err == nil {
					data[i][j] = c.Data
				}
			case !strings.ContainsAny(s.Path, "\r\n"):
				revs = append(revs, s.Rev+":"+s.Path)
				at = append(at, [2]int{i, j})
			}
		}
	}
	if blobs, err := repo.Blobs(ctx, revs); err == nil {
		for k, b := range blobs {
			data[at[k][0]][at[k][1]] = b
		}
	}
	names := make([]Name, len(sides))
	for i, pair := range sides {
		names[i] = NameFile(pair[0].Path, pair[1].Path, data[i][0], data[i][1])
	}
	return names
}
