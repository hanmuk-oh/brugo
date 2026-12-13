package engine

// The schema of a GraphQL endpoint, asked for the way the request itself would be sent (URL,
// headers, auth, variables), with none of its scripts run.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/hanmuk-oh/brugo/internal/engine/model"
)

const rnIntrospection = `query IntrospectionQuery {
  __schema {
    queryType { name }
    mutationType { name }
    subscriptionType { name }
    types { ...FullType }
    directives { name description locations args { ...InputValue } }
  }
}
fragment FullType on __Type {
  kind
  name
  description
  fields(includeDeprecated: true) {
    name
    description
    args { ...InputValue }
    type { ...TypeRef }
    isDeprecated
    deprecationReason
  }
  inputFields { ...InputValue }
  interfaces { ...TypeRef }
  enumValues(includeDeprecated: true) { name description isDeprecated deprecationReason }
  possibleTypes { ...TypeRef }
}
fragment InputValue on __InputValue { name description type { ...TypeRef } defaultValue }
fragment TypeRef on __Type {
  kind name
  ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name ofType { kind name } } } } } } }
}`

func rnGQLSchema(s *Session, c *Call) (map[string]any, error) {
	var msg struct {
		Path  string
		Draft *rnDraft
	}
	if err := c.Bind(&msg); err != nil {
		return nil, err
	}
	r, err := rnOpen(context.Background(), s, c)
	if err != nil {
		return nil, err
	}
	n := r.col.byRel[path.Clean(strings.ReplaceAll(msg.Path, `\`, "/"))]
	if n == nil || n.folder {
		return nil, fmt.Errorf("not a request: %s", msg.Path)
	}
	item := n.item
	if msg.Draft != nil {
		if item, err = msg.Draft.apply(item); err != nil {
			return nil, err
		}
	}
	m := rnMergeItem(r.col, n, item)
	m.req.Method = "POST"
	m.req.Body = model.Body{Mode: "graphql", GraphQL: &model.GraphQL{Query: rnIntrospection}}
	e := &rnExec{r: r, m: m, log: &rnLog{r: r}, out: &rnResult{}}
	vars := e.scopes()
	req, err := e.build(vars)
	if err != nil {
		return nil, err
	}
	opts := r.options(vars, m.settings)
	if opts.TimeoutMs <= 0 {
		opts.TimeoutMs = 30000
	}
	res, err := rnSend(r.ctx, req, opts)
	if err != nil {
		return nil, err
	}
	var data struct {
		Data struct {
			Schema json.RawMessage `json:"__schema"`
		}
		Errors []struct{ Message string }
	}
	_ = json.Unmarshal(res.Body, &data)
	if len(data.Data.Schema) == 0 || string(data.Data.Schema) == "null" {
		var said []string
		for _, e := range data.Errors {
			said = append(said, e.Message)
		}
		why := strings.Join(said, "; ")
		if why == "" {
			why = "the response is not a GraphQL schema"
		}
		why = fmt.Sprintf("%d %s", res.Status, why)
		if len(why) > 500 {
			why = strings.ToValidUTF8(why[:500], "")
		}
		return nil, errors.New(why)
	}
	return map[string]any{"schema": data.Data.Schema, "url": req.URL}, nil
}

func init() { registerAsync("gqlSchema", rnGQLSchema) }
