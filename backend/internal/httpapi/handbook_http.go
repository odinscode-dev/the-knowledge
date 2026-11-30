package httpapi

import (
	"net/http"

	"github.com/odinscode-dev/the-knowledge/internal/handbook"
)

// The handbook for the web interface's overlay: its sections in the asked language
// (GET /api/v1/handbook?lang=de) and its pictures.

func handbookHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); !ok {
			unauthorized(w)
			return
		}
		lang := handbook.Lang(r.URL.Query().Get("lang"))
		w.Header().Set("Cache-Control", "private, max-age=300")
		writeJSON(w, http.StatusOK, map[string]any{"lang": lang, "languages": handbook.Languages(), "sections": handbook.Sections(lang)})
	}
}

func handbookImageHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); !ok {
			unauthorized(w)
			return
		}
		b, ok := handbook.Image(r.PathValue("name"), r.URL.Query().Get("lang"))
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/svg+xml")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=3600")
		_, _ = w.Write(b)
	}
}
