package httpapi

import (
	"net/http"
	"testing"
)

// The document routes must coexist: a wildcard {id} next to the literal
// /documents/expiring is legal (the literal wins), but a conflict would panic at
// start-up, not at compile time.
func TestDocumentRoutesDoNotConflict(t *testing.T) {
	noop := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
	mux := http.NewServeMux()
	for _, p := range []string{
		"GET /api/v1/documents",
		"POST /api/v1/documents",
		"GET /api/v1/documents/expiring",
		"GET /api/v1/documents/{id}",
		"GET /api/v1/documents/{id}/versions",
		"DELETE /api/v1/documents/{id}/versions",
		"DELETE /api/v1/documents/{id}/versions/{version}",
		"PUT /api/v1/documents/{id}",
	} {
		mux.Handle(p, noop)
	}
	for path, want := range map[string]string{
		"/api/v1/documents/expiring": "GET /api/v1/documents/expiring",
		"/api/v1/documents/abc":      "GET /api/v1/documents/{id}",
	} {
		req, err := http.NewRequest(http.MethodGet, path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, got := mux.Handler(req); got != want {
			t.Errorf("GET %s matched %q, want %q", path, got, want)
		}
	}
}
