package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/odinscode-dev/the-knowledge/internal/auth"
)

func TestRequiredRESTScope(t *testing.T) {
	cases := []struct {
		method, path, want string
	}{
		{"GET", "/api/v1/documents/expiring", auth.ScopeRead},
		{"GET", "/api/v1/documents", auth.ScopeRead},
		{"GET", "/api/v1/documents/1", auth.ScopeRead},
		{"HEAD", "/api/v1/me", auth.ScopeRead},
		{"POST", "/api/v1/search", auth.ScopeRead},
		{"POST", "/api/v1/graph/explore", auth.ScopeRead},
		{"POST", "/api/v1/documents", auth.ScopeWrite},
		{"PUT", "/api/v1/documents/1", auth.ScopeWrite},
		{"PUT", "/api/v1/documents/1/validity", auth.ScopeWrite},
		{"PATCH", "/api/v1/settings", auth.ScopeWrite},
		{"DELETE", "/api/v1/documents/1", auth.ScopeWrite},
		{"DELETE", "/api/v1/documents/1/versions", auth.ScopeWrite},
	}
	for _, c := range cases {
		if got := requiredRESTScope(c.method, c.path); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

func TestRequiredMCPScope(t *testing.T) {
	if got := requiredMCPScope("initialize", ""); got != "" {
		t.Errorf("handshake must need no scope, got %q", got)
	}
	if got := requiredMCPScope("tools/list", ""); got != "" {
		t.Errorf("tools/list must need no scope, got %q", got)
	}
	for _, method := range []string{"resources/list", "prompts/list"} {
		if got := requiredMCPScope(method, ""); got != "" {
			t.Errorf("%s must need no scope, got %q", method, got)
		}
	}
	for _, method := range []string{"resources/read", "prompts/get"} {
		if got := requiredMCPScope(method, ""); got != auth.ScopeRead {
			t.Errorf("%s returns a document and must need read, got %q", method, got)
		}
	}
	for tool := range readMCPTools {
		if got := requiredMCPScope("tools/call", tool); got != auth.ScopeRead {
			t.Errorf("%s: got %q, want read", tool, got)
		}
	}
	// Fail-closed: mutating and unknown tools need write.
	for _, tool := range []string{"add_knowledge", "delete_knowledge", "purge_document_versions", "set_knowledge_validity", "create_group", "assign_document_to_department", "brand_new_tool"} {
		if got := requiredMCPScope("tools/call", tool); got != auth.ScopeWrite {
			t.Errorf("%s: got %q, want write", tool, got)
		}
	}
}

func TestNormalizeScopes(t *testing.T) {
	cases := []struct {
		name    string
		in      []string
		want    []string
		wantErr bool
	}{
		{"read only", []string{"read"}, []string{"read"}, false},
		{"write only", []string{"write"}, []string{"write"}, false},
		{"both means unrestricted", []string{"write", "read"}, nil, false},
		{"duplicates collapse", []string{"read", "read"}, []string{"read"}, false},
		{"empty is rejected", []string{}, nil, true},
		{"unknown is rejected", []string{"read", "admin"}, nil, true},
	}
	for _, c := range cases {
		got, scopeErr := normalizeScopes(c.in)
		if (scopeErr != nil) != c.wantErr {
			t.Errorf("%s: error %v, wantErr %v", c.name, scopeErr, c.wantErr)
			continue
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestEffectiveScopes(t *testing.T) {
	if got := effectiveScopes(nil); !slices.Equal(got, []string{"read", "write"}) {
		t.Errorf("unrestricted must report both scopes, got %v", got)
	}
	if got := effectiveScopes([]string{"read"}); !slices.Equal(got, []string{"read"}) {
		t.Errorf("got %v", got)
	}
}

func TestScopeMiddleware(t *testing.T) {
	reached := false
	h := scopeMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached = true
		w.WriteHeader(http.StatusNoContent)
	}))
	run := func(method, path string, scopes []string) int {
		reached = false
		r := httptest.NewRequest(method, path, nil)
		ctx := context.WithValue(r.Context(), principalKey, &auth.Principal{UserID: "u", Scopes: scopes})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(ctx))
		return w.Code
	}

	if code := run("POST", "/api/v1/documents", nil); code != http.StatusNoContent || !reached {
		t.Errorf("unrestricted token must pass, got %d", code)
	}
	if code := run("POST", "/api/v1/documents", []string{"read"}); code != http.StatusForbidden || reached {
		t.Errorf("read-only token must not write, got %d (reached=%v)", code, reached)
	}
	if code := run("GET", "/api/v1/me", []string{"read"}); code != http.StatusNoContent {
		t.Errorf("read-only token must read, got %d", code)
	}
	if code := run("POST", "/api/v1/search", []string{"read"}); code != http.StatusNoContent {
		t.Errorf("read-only token must search, got %d", code)
	}
	if code := run("GET", "/api/v1/me", []string{"write"}); code != http.StatusForbidden {
		t.Errorf("write-only token must not read, got %d", code)
	}
	if code := run("POST", "/mcp", []string{"read"}); code != http.StatusNoContent {
		t.Errorf("/mcp is gated per tool in mcpHandler, not here, got %d", code)
	}
}

func TestWriteMCPScopeDenied(t *testing.T) {
	w := httptest.NewRecorder()
	writeMCPScopeDenied(w, json.RawMessage(`7`), auth.ScopeWrite)
	var resp struct {
		ID    int `json:"id"`
		Error struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if resp.ID != 7 || resp.Error.Code != -32001 {
		t.Errorf("unexpected response: %s", w.Body.String())
	}
}

func TestApprovalToolsNeedWriteScope(t *testing.T) {
	for _, tool := range []string{"approve_knowledge", "reject_knowledge"} {
		if got := requiredMCPScope("tools/call", tool); got != auth.ScopeWrite {
			t.Errorf("%s needs %q, want write", tool, got)
		}
	}
}
