// REST odds and ends for trying a client's body types, redirects, cookies and encodings.
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strconv"
)

// intParam reads a whole number from the query, def when absent or out of [lo, hi].
func intParam(r *http.Request, name string, def, lo, hi int) int {
	n, err := strconv.Atoi(r.URL.Query().Get(name))
	if err != nil || n < lo || n > hi {
		return def
	}
	return n
}

func writeText(w http.ResponseWriter, contentType, body string) {
	w.Header().Set("Content-Type", contentType)
	io.WriteString(w, body)
}

func registerExtra(mux *http.ServeMux, s *Store) {
	mux.HandleFunc("PATCH /users/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		u, ok := s.Get(id)
		if !ok {
			writeError(w, http.StatusNotFound, "user not found")
			return
		}
		// decoding over the current user keeps the fields the client left out
		if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		u.ID = id
		s.Update(u)
		writeJSON(w, http.StatusOK, u)
	})

	mux.HandleFunc("GET /pages", func(w http.ResponseWriter, r *http.Request) {
		const total = 25
		page, limit := intParam(r, "page", 1, 1, 1000), intParam(r, "limit", 10, 1, 100)
		items := []int{}
		for i := (page-1)*limit + 1; i <= min(page*limit, total); i++ {
			items = append(items, i)
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items, "page": page, "limit": limit, "total": total})
	})

	mux.HandleFunc("GET /status/{code}", func(w http.ResponseWriter, r *http.Request) {
		code, err := strconv.Atoi(r.PathValue("code"))
		if err != nil || code < 200 || code > 599 {
			writeError(w, http.StatusBadRequest, "status must be 200-599")
			return
		}
		writeJSON(w, code, map[string]any{"status": code, "text": http.StatusText(code)})
	})

	mux.HandleFunc("GET /redirect/{n}", func(w http.ResponseWriter, r *http.Request) {
		to := "/echo?redirected=true"
		if n, _ := strconv.Atoi(r.PathValue("n")); n > 1 && n <= 20 {
			to = "/redirect/" + strconv.Itoa(n-1)
		}
		http.Redirect(w, r, to, http.StatusFound)
	})

	mux.HandleFunc("GET /cookies", func(w http.ResponseWriter, r *http.Request) {
		cookies := map[string]string{}
		for _, c := range r.Cookies() {
			cookies[c.Name] = c.Value
		}
		writeJSON(w, http.StatusOK, map[string]any{"cookies": cookies})
	})
	mux.HandleFunc("GET /cookies/set", func(w http.ResponseWriter, r *http.Request) {
		for name, values := range r.URL.Query() {
			http.SetCookie(w, &http.Cookie{Name: name, Value: values[0], Path: "/"})
		}
		writeJSON(w, http.StatusOK, map[string]any{"set": r.URL.Query()})
	})

	mux.HandleFunc("POST /form", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			writeError(w, http.StatusBadRequest, "invalid form")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"form": r.PostForm})
	})

	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart body")
			return
		}
		files := []map[string]any{}
		for field, headers := range r.MultipartForm.File {
			for _, h := range headers {
				files = append(files, map[string]any{"field": field, "name": h.Filename, "size": h.Size})
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"fields": r.MultipartForm.Value, "files": files})
	})

	mux.HandleFunc("GET /html", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "text/html; charset=utf-8", "<!doctype html><title>Sample</title><h1>Hello from sample-server</h1>")
	})
	mux.HandleFunc("GET /xml", func(w http.ResponseWriter, _ *http.Request) {
		writeText(w, "application/xml; charset=utf-8", "<?xml version=\"1.0\"?>\n<users><user><name>Alice</name></user><user><name>Bob</name></user></users>")
	})

	var picture bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := range 64 {
		for x := range 64 {
			img.Set(x, y, color.RGBA{uint8(x * 4), uint8(y * 4), 200, 255})
		}
	}
	png.Encode(&picture, img)
	mux.HandleFunc("GET /image", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(picture.Bytes())
	})

	mux.HandleFunc("GET /gzip", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Encoding", "gzip")
		zw := gzip.NewWriter(w)
		defer zw.Close()
		json.NewEncoder(zw).Encode(map[string]bool{"compressed": true})
	})
}
