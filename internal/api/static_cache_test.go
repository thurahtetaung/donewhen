package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/johnreginald/donewhen/internal/config"
	"github.com/johnreginald/donewhen/internal/events"
)

// The HTML page must be revalidated on every load, or a browser keeps an old build
// for hours after a deploy. Hashed build files may be cached for a year.
func TestServeStaticCacheHeaders(t *testing.T) {
	dir := t.TempDir()
	must := func(p, body string) {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	must("index.html", "<html></html>")
	must("sw.js", "//")
	must("_app/immutable/chunks/abc.js", "//")
	s := &Server{staticDir: dir}

	cases := []struct{ path, want string }{
		{"/", "no-cache"},
		{"/issue/DW-1", "no-cache"}, // SPA fallback
		{"/index.html", "no-cache"},
		{"/sw.js", "no-cache"},
		{"/_app/immutable/chunks/abc.js", "public, max-age=31536000, immutable"},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, c.path, nil)
		req.Header.Set("Accept", "text/html")
		s.serveStatic(rec, req)
		if got := rec.Header().Get("Cache-Control"); got != c.want {
			t.Errorf("%s: Cache-Control = %q, want %q", c.path, got, c.want)
		}
	}
}

func TestStaticNavigationFallback(t *testing.T) {
	const index = "<!doctype html><html><body>DoneWhen</body></html>"
	const notFound = "not found"
	const apiNotFound = "{\"error\":\"not found\"}\n"
	const htmlAccept = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
	worker, err := os.ReadFile(filepath.Join("..", "..", "web", "static", "sw.js"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sw.js"), worker, 0o644); err != nil {
		t.Fatal(err)
	}
	s := NewServer(config.Config{}, nil, nil, events.NewBus(), nil)
	t.Cleanup(s.Close)
	s.staticDir = dir
	handler := s.Handler()

	cases := []struct {
		name, path, accept string
		status             int
		mediaType, body    string
	}{
		{"missing chunk", "/_app/immutable/entry/start.DOESNOTEXIST.js", "*/*", http.StatusNotFound, "text/plain", notFound},
		{"missing build path without extension", "/_app/immutable/entry/start", htmlAccept, http.StatusNotFound, "text/plain", notFound},
		{"missing CSS", "/nonexistent.css", htmlAccept, http.StatusNotFound, "text/plain", notFound},
		{"missing legacy worker", "/service-worker.js", "*/*", http.StatusNotFound, "text/plain", notFound},
		{"missing well-known path", "/.well-known/missing", htmlAccept, http.StatusNotFound, "text/plain", notFound},
		{"deep link", "/workspace/example/issue/HRD-1", htmlAccept, http.StatusOK, "text/html", index},
		{"dot outside last segment", "/workspace/example.test/issue/HRD-1", "application/json, text/html;q=0.9", http.StatusOK, "text/html", index},
		{"wildcard accept", "/workspace/example/issue/HRD-1", "*/*", http.StatusNotFound, "text/plain", notFound},
		{"no accept header", "/workspace/example/issue/HRD-1", "", http.StatusNotFound, "text/plain", notFound},
		{"non-HTML media type", "/workspace/example/issue/HRD-1", "text/html-extra", http.StatusNotFound, "text/plain", notFound},
		{"missing API route", "/api/missing", htmlAccept, http.StatusNotFound, "application/json", apiNotFound},
		{"unmounted MCP route", "/mcp", htmlAccept, http.StatusNotFound, "application/json", apiNotFound},
		{"pass-through worker", "/sw.js", "*/*", http.StatusOK, "", string(worker)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			if c.accept != "" {
				req.Header.Set("Accept", c.accept)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != c.status {
				t.Errorf("status = %d, want %d", rec.Code, c.status)
			}
			gotType, _, _ := strings.Cut(rec.Header().Get("Content-Type"), ";")
			if c.mediaType != "" && gotType != c.mediaType {
				t.Errorf("media type = %q, want %q", gotType, c.mediaType)
			}
			if got := rec.Body.String(); got != c.body {
				t.Errorf("body = %q, want %q", got, c.body)
			}
		})
	}
}
