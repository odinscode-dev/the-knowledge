package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// muxWithUnknownEndpoints is a mux the way New builds it: a few endpoints, the
// unknown-endpoint fallbacks, and a "/" that stands for the web interface.
func muxWithUnknownEndpoints() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/v1/things/{id}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("thing")) })
	mux.HandleFunc("PUT /api/v1/things/{id}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("put")) })
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("mcp")) })
	registerUnknownEndpoints(mux)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("app shell")) })
	return mux
}

func serve(mux *http.ServeMux, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

// A path under /api or /mcp that no endpoint answers is a mistake of the
// caller: a JSON 404, never the app shell.
func TestUnknownAPIPathsAreJSON404(t *testing.T) {
	mux := muxWithUnknownEndpoints()
	for _, path := range []string{"/api/v1/health", "/api/v1/nothing/here", "/api/", "/api", "/mcp/x", "/api/v1/things"} {
		rec := serve(mux, http.MethodGet, path)
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
			continue
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
			t.Errorf("%s: Content-Type %q", path, ct)
		}
		if !strings.Contains(rec.Body.String(), `"endpoint_not_found"`) || strings.Contains(rec.Body.String(), "app shell") {
			t.Errorf("%s: body %q", path, rec.Body.String())
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: Cache-Control %q", path, rec.Header().Get("Cache-Control"))
		}
	}
}

// A path that exists for another method is a 405 naming the methods, not a
// 404 and not the shell.
func TestWrongMethodIs405WithAllow(t *testing.T) {
	mux := muxWithUnknownEndpoints()
	rec := serve(mux, http.MethodPost, "/api/v1/things/7")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d, want 405", rec.Code)
	}
	if allow := rec.Header().Get("Allow"); allow != "GET, PUT" {
		t.Errorf("Allow = %q, want GET, PUT", allow)
	}
	if !strings.Contains(rec.Body.String(), `"method_not_allowed"`) {
		t.Errorf("body %q", rec.Body.String())
	}
}

// What is an endpoint, or a page of the web interface, is left alone.
func TestKnownPathsAndPagesAreUntouched(t *testing.T) {
	mux := muxWithUnknownEndpoints()
	cases := map[string]string{
		"/healthz":          "ok",
		"/api/v1/things/7":  "thing",
		"/mcp":              "mcp",
		"/":                 "app shell",
		"/documents/abc":    "app shell",
		"/search?q=vpd":     "app shell",
		"/users":            "app shell",
		"/apiary":           "app shell", // starts like /api, is no path under it
		"/mcp-notes/readme": "app shell",
	}
	for path, want := range cases {
		if got := serve(mux, http.MethodGet, path).Body.String(); got != want {
			t.Errorf("%s: %q, want %q", path, got, want)
		}
	}
	if rec := serve(mux, http.MethodPost, "/mcp"); rec.Body.String() != "mcp" {
		t.Errorf("/mcp answers every method, got %q", rec.Body.String())
	}
}
