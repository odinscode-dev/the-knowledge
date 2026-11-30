package httpapi

import (
	"net/http"
	"strings"
)

// The subtrees that belong to the API. Nothing under them is a page of the web
// interface, so a path no endpoint answers there is a mistake of the caller and
// gets a JSON error — never the app shell the "/" catch-all would hand out.
var apiSubtrees = []string{"/api", "/api/", "/mcp/"}

// Patterns of the catch-alls themselves; a probe that lands on one of these
// found no endpoint.
var catchAllPatterns = map[string]bool{"/api": true, "/api/": true, "/mcp/": true, "/": true}

// registerUnknownEndpoints answers what no endpoint under /api or /mcp matched:
// 405 with the allowed methods when the path exists for another method, else a
// 404. The mux itself cannot: its "/" catch-all matches every method, so it
// never reports a wrong method or a missing path on its own.
func registerUnknownEndpoints(mux *http.ServeMux) {
	h := unknownEndpointHandler(mux)
	for _, subtree := range apiSubtrees {
		mux.Handle(subtree, h)
	}
}

func unknownEndpointHandler(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if allowed := methodsFor(mux, r); len(allowed) > 0 {
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			writeError(w, http.StatusMethodNotAllowed, errMethodNotAllowed)
			return
		}
		writeError(w, http.StatusNotFound, errEndpointNotFound)
	})
}

// methodsFor lists the methods for which the mux has an endpoint at the
// request's path, by asking it about each.
func methodsFor(mux *http.ServeMux, r *http.Request) []string {
	var allowed []string
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		probe := r.Clone(r.Context())
		probe.Method = method
		if _, pattern := mux.Handler(probe); pattern != "" && !catchAllPatterns[pattern] {
			allowed = append(allowed, method)
		}
	}
	return allowed
}
