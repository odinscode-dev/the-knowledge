package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWithSecurityHeaders(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	t.Run("https deployment", func(t *testing.T) {
		rec := httptest.NewRecorder()
		withSecurityHeaders(true, next).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		h := rec.Header()
		if got := h.Get("Content-Security-Policy"); !strings.Contains(got, "frame-ancestors 'self'") || strings.Contains(got, "script-src 'unsafe") {
			t.Errorf("CSP = %q", got)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || h.Get("X-Frame-Options") != "SAMEORIGIN" || h.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("missing baseline headers: %v", h)
		}
		if h.Get("Strict-Transport-Security") == "" {
			t.Error("HSTS must be sent for an https deployment")
		}
	})

	t.Run("plain http install gets no HSTS", func(t *testing.T) {
		rec := httptest.NewRecorder()
		withSecurityHeaders(false, next).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if rec.Header().Get("Strict-Transport-Security") != "" {
			t.Error("HSTS must not be sent when the deployment is not https")
		}
	})

	t.Run("a handler can replace the CSP", func(t *testing.T) {
		rec := httptest.NewRecorder()
		override := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Security-Policy", fileCSP)
		})
		withSecurityHeaders(true, override).ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
		if got := rec.Header().Get("Content-Security-Policy"); got != fileCSP {
			t.Errorf("CSP = %q, want the handler's", got)
		}
	})
}

func TestIsInlineSafe(t *testing.T) {
	for ct, want := range map[string]bool{
		"application/pdf":           true,
		"text/plain":                true,
		"text/plain; charset=utf-8": true,
		"TEXT/Markdown":             true,
		"text/html":                 false,
		"text/html; charset=utf-8":  false,
		"TEXT/HTML":                 false,
		"text/csv":                  false,
		"image/svg+xml":             false,
		"application/xhtml+xml":     false,
		"application/octet-stream":  false,
		"":                          false,
	} {
		if got := isInlineSafe(ct); got != want {
			t.Errorf("isInlineSafe(%q) = %v, want %v", ct, got, want)
		}
	}
}

func TestSetStoredFileHeaders(t *testing.T) {
	str := func(s string) *string { return &s }

	cases := []struct {
		name        string
		contentType *string
		wantDisp    string
		wantCSP     string
	}{
		{"html is a download and sandboxed", str("text/html"), `attachment; filename="f.bin"`, fileCSP},
		{"plain text stays inline, sandboxed", str("text/plain"), `inline; filename="f.bin"`, fileCSP},
		{"pdf stays inline and may use the viewer", str("application/pdf"), `inline; filename="f.bin"`, pdfCSP},
		{"unknown type is a download", nil, `attachment; filename="f.bin"`, fileCSP},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			setStoredFileHeaders(rec, c.contentType, str("f.bin"))
			h := rec.Header()
			if got := h.Get("Content-Disposition"); got != c.wantDisp {
				t.Errorf("Content-Disposition = %q, want %q", got, c.wantDisp)
			}
			if got := h.Get("Content-Security-Policy"); got != c.wantCSP {
				t.Errorf("CSP = %q, want %q", got, c.wantCSP)
			}
			if h.Get("X-Content-Type-Options") != "nosniff" {
				t.Error("nosniff missing")
			}
		})
	}
}
