package main

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
)

type User struct {
	ID    int    `json:"id" xml:"id"`
	Name  string `json:"name" xml:"name"`
	Email string `json:"email" xml:"email"`
}

// Store is the in-memory data shared by REST, GraphQL and SOAP.
type Store struct {
	mu    sync.Mutex
	users []User
	next  int
}

func newStore() *Store {
	return &Store{
		users: []User{{1, "Alice", "alice@example.com"}, {2, "Bob", "bob@example.com"}},
		next:  3,
	}
}

func (s *Store) List() []User {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.users)
}

func (s *Store) index(id int) int {
	return slices.IndexFunc(s.users, func(u User) bool { return u.ID == id })
}

func (s *Store) Get(id int) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := s.index(id); i >= 0 {
		return s.users[i], true
	}
	return User{}, false
}

func (s *Store) Create(u User) User {
	s.mu.Lock()
	defer s.mu.Unlock()
	u.ID = s.next
	s.next++
	s.users = append(s.users, u)
	return u
}

func (s *Store) Update(u User) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(u.ID)
	if i >= 0 {
		s.users[i] = u
	}
	return i >= 0
}

func (s *Store) Delete(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.index(id)
	if i >= 0 {
		s.users = slices.Delete(s.users, i, i+1)
	}
	return i >= 0
}

func registerREST(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("GET /users", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.List())
	})
	mux.HandleFunc("POST /users", func(w http.ResponseWriter, r *http.Request) {
		var u User
		if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		writeJSON(w, http.StatusCreated, s.Create(u))
	})
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		u, ok := s.Get(id)
		if !ok {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeJSON(w, http.StatusOK, u)
	})
	mux.HandleFunc("PUT /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		var u User
		if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		u.ID, _ = strconv.Atoi(r.PathValue("id"))
		if !s.Update(u) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		writeJSON(w, http.StatusOK, u)
	})
	mux.HandleFunc("DELETE /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		if !s.Delete(id) {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// /echo returns the request as received, for checking what a client sends.
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		writeJSON(w, http.StatusOK, map[string]any{
			"method":  r.Method,
			"query":   r.URL.Query(),
			"headers": r.Header,
			"body":    string(body),
		})
	})
}
