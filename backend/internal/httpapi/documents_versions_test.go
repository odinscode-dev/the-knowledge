package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestParseVersionNumber(t *testing.T) {
	cases := []struct {
		raw    string
		want   int
		wantOK bool
	}{
		{"1", 1, true},
		{"42", 42, true},
		{"0", 0, false},
		{"-1", 0, false},
		{"abc", 0, false},
		{"", 0, false},
	}
	for _, c := range cases {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/documents/doc-id/versions/"+c.raw, nil)
		req.SetPathValue("version", c.raw)
		got, ok := parseVersionNumber(req)
		if ok != c.wantOK || (ok && got != c.want) {
			t.Errorf("parseVersionNumber(%q) = (%d, %v), want (%d, %v)", c.raw, got, ok, c.want, c.wantOK)
		}
	}
}
