package engine

// What token operations see and send with: the same as a run does.

import (
	"context"
	"path"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/engine/httpx"
	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

func init() {
	// With no collection open there is only the process's environment to go by.
	bare := signinScopes
	signinScopes = func(s *Session, at string, vars []model.KV) (*model.Scopes, error) {
		if _, err := s.filesRoot(); err != nil {
			return bare(s, at, vars)
		}
		r, err := rnOpen(context.Background(), s, nil)
		if err != nil {
			return nil, err
		}
		at = path.Clean(strings.ReplaceAll(at, `\`, "/"))
		if at == "." {
			at = ""
		}
		n := r.col.byRel[at]
		if n == nil {
			n = r.col.tree
		}
		item := n.item
		if item == nil {
			// A folder or the collection: what a request inside it would inherit.
			item = &model.Item{}
			n = &rnNode{parent: n}
		}
		m := rnMergeItem(r.col, n, item)
		if vars != nil {
			m.vars = map[string]any{}
			for _, kv := range vars {
				if kv.Enabled && kv.Name != "" {
					m.vars[kv.Name] = kv.Value
				}
			}
		}
		return (&rnExec{r: r, m: m}).scopes(), nil
	}
	signinOptions = func(s *Session, _ string, vars *model.Scopes) (httpx.Options, error) {
		if _, err := s.filesRoot(); err != nil {
			return httpx.Options{ProxyMode: "system", Insecure: prefsGet(s).Insecure}, nil
		}
		r, err := rnOpen(context.Background(), s, nil)
		if err != nil {
			return httpx.Options{}, err
		}
		o := r.options(vars, nil)
		o.Jar = nil
		return o, nil
	}
}
