// Sample server to try requests against: REST, GraphQL, SOAP, WebSocket, SSE, Kafka over HTTP and the usual ways of
// signing a request, and under
// /sample/ the API that ../sample-api is written for.
package main

import (
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"strconv"
	"time"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	flag.Parse()

	srv := &http.Server{Addr: *addr, Handler: newHandler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("mock server listening on http://%s", *addr)
	log.Fatal(srv.ListenAndServe())
}

func newHandler() http.Handler {
	store := newStore()
	mux := http.NewServeMux()
	registerREST(mux, store)
	registerExtra(mux, store)
	registerKafka(mux)
	registerAuth(mux, store)
	mux.Handle("/sample/", http.StripPrefix("/sample", newSample().handler()))
	mux.Handle("POST /graphql", graphqlHandler(store))
	mux.Handle("POST /soap", soapHandler(store))
	mux.HandleFunc("GET /ws", wsHandler)
	mux.HandleFunc("GET /sse", sseHandler)
	mux.HandleFunc("GET /ws/ticker", tickerHandler)
	return inject(mux)
}

// inject adds ?delay=500ms and ?status=503 to every endpoint.
func inject(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if v := q.Get("delay"); v != "" {
			d, err := time.ParseDuration(v)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid delay")
				return
			}
			select {
			case <-time.After(d):
			case <-r.Context().Done():
				return
			}
		}
		if v := q.Get("status"); v != "" {
			code, err := strconv.Atoi(v)
			if err != nil || code < 200 || code > 599 {
				writeError(w, http.StatusBadRequest, "status must be 200-599")
				return
			}
			writeError(w, code, "injected status")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
