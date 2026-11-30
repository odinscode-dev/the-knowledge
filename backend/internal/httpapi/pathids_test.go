package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPathIDMiddleware(t *testing.T) {
	mux := http.NewServeMux()
	mux.Handle("GET /d/{id}/a/{attachmentId}", pathIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})))
	const ok = "35675b2b-81af-47d4-8361-3e041b2ecaf4"
	for path, want := range map[string]int{
		"/d/" + ok + "/a/" + ok:  http.StatusNoContent,
		"/d/abc/a/" + ok:         http.StatusNotFound,
		"/d/" + ok + "/a/abc":    http.StatusNotFound,
		"/d/" + ok + "x/a/" + ok: http.StatusNotFound,
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != want {
			t.Errorf("%s = %d, want %d", path, rec.Code, want)
		}
	}
}
