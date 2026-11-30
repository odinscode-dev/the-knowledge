package httpapi

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
)

// PostgreSQL text cannot hold a NUL character: a query string, a search term or a JSON string
// with one ended in a database error and a 500 for what is a caller's malformed input. The
// middleware answers 400 before a handler runs (query string) or as soon as the body is read
// (JSON). Binary uploads (multipart) are not touched, a file may hold any byte.

var errNULInBody = errors.New("NUL character in the request body")

// rejectNUL refuses a request with a NUL character in its query string or JSON body.
func rejectNUL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.ContainsRune(r.URL.RawQuery, 0) {
			writeError(w, http.StatusBadRequest, errNULCharacter)
			return
		}
		for _, values := range r.URL.Query() {
			for _, v := range values {
				if strings.ContainsRune(v, 0) {
					writeError(w, http.StatusBadRequest, errNULCharacter)
					return
				}
			}
		}
		if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt == "application/json" && r.Body != nil {
			r.Body = &nulScanner{rc: r.Body}
		}
		next.ServeHTTP(w, r)
	})
}

// nulScanner passes a JSON body through and fails the read that would deliver a raw NUL byte or
// the escape \u0000. A backslash that is itself escaped (\\u0000, the text "\u0000") is no NUL;
// the scan follows the escapes byte by byte, across read boundaries.
type nulScanner struct {
	rc    io.ReadCloser
	esc   bool // the previous byte was an unescaped backslash
	match int  // how many bytes of "u0000" followed an unescaped backslash
}

const nulEscapeTail = "u0000"

func (s *nulScanner) Read(p []byte) (int, error) {
	n, err := s.rc.Read(p)
	for _, b := range p[:n] {
		if b == 0 {
			return 0, errNULInBody
		}
		if s.match > 0 {
			if b == nulEscapeTail[s.match] {
				s.match++
				if s.match == len(nulEscapeTail) {
					return 0, errNULInBody
				}
				continue
			}
			s.match = 0
		}
		switch {
		case s.esc:
			s.esc = false
			if b == nulEscapeTail[0] {
				s.match = 1
			}
		case b == '\\':
			s.esc = true
		}
	}
	return n, err
}

func (s *nulScanner) Close() error { return s.rc.Close() }
