package httpapi

import "net/http"

// appCSP is the policy for the web UI and every API response: the app loads
// only its own scripts, styles, fonts and images, may not be embedded by other
// sites, and cannot be steered to another origin through <base> or a form.
// 'unsafe-inline' is for styles only (style bindings and component styles); scripts stay
// same-origin, so an injected inline script does not run.
const appCSP = "default-src 'self'; " +
	"img-src 'self' data: blob:; " +
	"style-src 'self' 'unsafe-inline'; " +
	"font-src 'self' data:; " +
	"connect-src 'self'; " +
	"object-src 'none'; " +
	"base-uri 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'self'"

// withSecurityHeaders sets the browser-facing protections on every response.
// Handlers that need a different policy (stored files, see files.go) overwrite
// the header afterwards. HSTS is sent only for an HTTPS deployment — the same
// switch as the Secure cookie flag — because a browser ignores it over HTTP
// and a plain-HTTP install must not be locked out of its own address.
func withSecurityHeaders(secure bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", appCSP)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Referrer-Policy", "same-origin")
		if secure {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		next.ServeHTTP(w, r)
	})
}
