package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Every address of the app has no file behind it and must answer with
// the app shell, which reads the address and shows the right page — also on a
// reload or a followed link, which ask the server for that very path.
func TestHandlerServesTheAppShellForClientRoutes(t *testing.T) {
	h := Handler()
	shell := get(t, h, "/")
	if !strings.Contains(shell, "<html") {
		t.Fatalf("/ does not serve index.html: %q", shell)
	}
	for _, path := range []string{
		"/search",
		"/search?q=vpd&selected=abc",
		"/documents/3f2b0c9e-1111-4222-8333-444455556666",
		"/documents/3f2b0c9e-1111-4222-8333-444455556666/versions",
		"/departments", "/groups", "/users", "/dashboard", "/tokens",
		"/does/not/exist",
	} {
		if got := get(t, h, path); got != shell {
			t.Errorf("%s: the app shell is expected, got %q", path, got)
		}
	}
}

func get(t *testing.T, h http.Handler, target string) string {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: status %d", target, rec.Code)
	}
	body, err := io.ReadAll(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

// The shell is answered with 200 itself: through the file server a request for
// /index.html is redirected to "/", which would lose a client route's address.
func TestShellIsAnsweredNotRedirected(t *testing.T) {
	h := Handler()
	for _, path := range []string{"/documents/abc", "/search?q=x", "/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" {
			t.Errorf("%s: status %d, location %q", path, rec.Code, rec.Header().Get("Location"))
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("%s: Cache-Control = %q, the shell must not be cached", path, got)
		}
	}
	head := httptest.NewRecorder()
	h.ServeHTTP(head, httptest.NewRequest(http.MethodHead, "/documents/abc", nil))
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD: status %d, %d body bytes", head.Code, head.Body.Len())
	}
}

// A file that does not exist is a 404, not the shell: a stale page asking for
// an asset a newer build no longer has must not be handed HTML.
func TestMissingFilesAre404(t *testing.T) {
	h := Handler()
	for _, path := range []string{"/assets/index-gone.js", "/favicon-missing.png", "/documents/abc.pdf"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", path, rec.Code)
		}
	}
}
