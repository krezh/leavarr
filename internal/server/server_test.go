package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	handler, err := New(Options{Assets: fstest.MapFS{
		"index.html":      {Data: []byte("<title>Leavarr</title>")},
		"favicon.svg":     {Data: []byte("<svg/>")},
		"assets/index.js": {Data: []byte("app")},
	}})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name, method, path string
		status             int
		body, cache        string
	}{
		{"health", http.MethodGet, "/healthz", http.StatusNoContent, "", ""},
		{"index", http.MethodGet, "/", http.StatusOK, "Leavarr", "no-cache"},
		{"index by name", http.MethodGet, "/index.html", http.StatusOK, "Leavarr", "no-cache"},
		{"frontend route", http.MethodGet, "/rules/1", http.StatusOK, "Leavarr", "no-cache"},
		{"file", http.MethodGet, "/favicon.svg", http.StatusOK, "<svg/>", ""},
		{"hashed file", http.MethodGet, "/assets/index.js", http.StatusOK, "app", "public, max-age=31536000, immutable"},
		{"missing hashed file", http.MethodGet, "/assets/old.js", http.StatusNotFound, "", ""},
		{"hashed directory", http.MethodGet, "/assets/", http.StatusNotFound, "", ""},
		{"unknown API path", http.MethodGet, "/api/nope", http.StatusNotFound, "", ""},
		{"unknown API path with POST", http.MethodPost, "/api/nope", http.StatusNotFound, "", ""},
		{"wrong method", http.MethodPost, "/", http.StatusMethodNotAllowed, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			if !strings.Contains(rec.Body.String(), tt.body) {
				t.Errorf("body = %q, want it to contain %q", rec.Body, tt.body)
			}
			if got := rec.Header().Get("Cache-Control"); got != tt.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tt.cache)
			}
			if rec.Header().Get("Content-Security-Policy") == "" {
				t.Error("Content-Security-Policy is missing")
			}
		})
	}
}

func TestNewWithoutFrontend(t *testing.T) {
	if _, err := New(Options{Assets: fstest.MapFS{}}); err == nil {
		t.Fatal("New succeeded without index.html")
	}
}
