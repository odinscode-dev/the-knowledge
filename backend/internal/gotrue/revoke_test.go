package gotrue

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRevokeAllSessions(t *testing.T) {
	var gotAuth, gotScope, gotMethod string
	status := http.StatusNoContent
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotScope, gotMethod = r.Header.Get("Authorization"), r.URL.Query().Get("scope"), r.Method+" "+r.URL.Path
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := New(srv.URL)

	if err := c.RevokeAllSessions(context.Background(), "tok"); err != nil {
		t.Fatalf("204 must succeed: %v", err)
	}
	if gotMethod != "POST /logout" || gotScope != "global" || gotAuth != "Bearer tok" {
		t.Errorf("request = %q scope=%q auth=%q", gotMethod, gotScope, gotAuth)
	}

	status = http.StatusUnauthorized
	if err := c.RevokeAllSessions(context.Background(), "tok"); err == nil {
		t.Error("a 401 must be reported as an error")
	}
}
