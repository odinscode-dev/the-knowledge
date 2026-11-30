package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRejectNUL(t *testing.T) {
	var reached bool
	h := rejectNUL(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached = true
		if r.Header.Get("Content-Type") == "application/json" {
			if _, err := io.ReadAll(r.Body); err != nil {
				writeError(w, http.StatusBadRequest, errInvalidJSON)
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	cases := []struct {
		name, url, body string
		want            int
	}{
		{"plain query", "/x?q=hello", "", http.StatusNoContent},
		{"NUL in the query", "/x?q=a%00b", "", http.StatusBadRequest},
		{"plain JSON", "/x", `{"q":"hello"}`, http.StatusNoContent},
		{"escaped NUL", "/x", `{"q":"a\u0000b"}`, http.StatusBadRequest},
		{"raw NUL byte", "/x", "{\"q\":\"a\x00b\"}", http.StatusBadRequest},
		{"the text backslash-u0000", "/x", `{"q":"a\\u0000b"}`, http.StatusNoContent},
		{"three backslashes then u0000", "/x", `{"q":"a\\\u0000b"}`, http.StatusBadRequest},
		{"other escape", "/x", `{"q":"a\u0001b ä \n"}`, http.StatusNoContent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reached = false
			req := httptest.NewRequest(http.MethodPost, c.url, strings.NewReader(c.body))
			if c.body != "" {
				req.Header.Set("Content-Type", "application/json")
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != c.want {
				t.Fatalf("got %d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
			if c.want == http.StatusBadRequest && c.body == "" && reached {
				t.Error("a NUL in the query must be refused before the handler")
			}
		})
	}
}

// The escape is found when a read ends inside it.
func TestNULScanner_AcrossReads(t *testing.T) {
	r := &nulScanner{rc: io.NopCloser(&oneByteReader{s: `{"q":"a\u0000"}`})}
	if _, err := io.ReadAll(r); err == nil {
		t.Fatal("an escape split across reads went through")
	}
}

type oneByteReader struct {
	s string
	i int
}

func (o *oneByteReader) Read(p []byte) (int, error) {
	if o.i >= len(o.s) {
		return 0, io.EOF
	}
	p[0] = o.s[o.i]
	o.i++
	return 1, nil
}
