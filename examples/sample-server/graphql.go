package main

import (
	"encoding/json"
	"net/http"

	"github.com/graphql-go/graphql"
)

func graphqlHandler(s *Store) http.Handler {
	user := graphql.NewObject(graphql.ObjectConfig{Name: "User", Fields: graphql.Fields{
		"id":    {Type: graphql.Int},
		"name":  {Type: graphql.String},
		"email": {Type: graphql.String},
	}})
	schema, err := graphql.NewSchema(graphql.SchemaConfig{
		Query: graphql.NewObject(graphql.ObjectConfig{Name: "Query", Fields: graphql.Fields{
			"users": {
				Type:    graphql.NewList(user),
				Resolve: func(graphql.ResolveParams) (any, error) { return s.List(), nil },
			},
			"user": {
				Type: user,
				Args: graphql.FieldConfigArgument{"id": {Type: graphql.NewNonNull(graphql.Int)}},
				Resolve: func(p graphql.ResolveParams) (any, error) {
					if u, ok := s.Get(p.Args["id"].(int)); ok {
						return u, nil
					}
					return nil, nil
				},
			},
		}}),
		Mutation: graphql.NewObject(graphql.ObjectConfig{Name: "Mutation", Fields: graphql.Fields{
			"createUser": {
				Type: user,
				Args: graphql.FieldConfigArgument{
					"name":  {Type: graphql.NewNonNull(graphql.String)},
					"email": {Type: graphql.NewNonNull(graphql.String)},
				},
				Resolve: func(p graphql.ResolveParams) (any, error) {
					return s.Create(User{Name: p.Args["name"].(string), Email: p.Args["email"].(string)}), nil
				},
			},
			"updateUser": {
				Type: user,
				Args: graphql.FieldConfigArgument{
					"id":    {Type: graphql.NewNonNull(graphql.Int)},
					"name":  {Type: graphql.String},
					"email": {Type: graphql.String},
				},
				Resolve: func(p graphql.ResolveParams) (any, error) {
					u, ok := s.Get(p.Args["id"].(int))
					if !ok {
						return nil, nil
					}
					if name, ok := p.Args["name"].(string); ok {
						u.Name = name
					}
					if email, ok := p.Args["email"].(string); ok {
						u.Email = email
					}
					s.Update(u)
					return u, nil
				},
			},
			"deleteUser": {
				Type: graphql.Boolean,
				Args: graphql.FieldConfigArgument{"id": {Type: graphql.NewNonNull(graphql.Int)}},
				Resolve: func(p graphql.ResolveParams) (any, error) {
					return s.Delete(p.Args["id"].(int)), nil
				},
			},
		}}),
	})
	if err != nil {
		panic(err) // the schema is static, so this is a programming error
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Query         string         `json:"query"`
			OperationName string         `json:"operationName"`
			Variables     map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		writeJSON(w, http.StatusOK, graphql.Do(graphql.Params{
			Schema:         schema,
			RequestString:  req.Query,
			OperationName:  req.OperationName,
			VariableValues: req.Variables,
			Context:        r.Context(),
		}))
	})
}
