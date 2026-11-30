package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func uploadRequest(length int64) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/x", nil)
	req.ContentLength = length
	return req
}

// Two big uploads do not run at once when the budget holds one; the second waits and, past the
// wait, is told to come back.
func TestUploadBudget(t *testing.T) {
	b := newUploadBudget(300 << 20)
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	h := b.wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-release
		w.WriteHeader(http.StatusNoContent)
	}))
	first := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, uploadRequest(100<<20)) // claims 300 MiB: the whole budget
		first <- rec
	}()
	<-started

	hh := b.wrapWith(10*time.Millisecond, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the second upload ran while the first held the whole budget")
	}))
	rec := httptest.NewRecorder()
	hh.ServeHTTP(rec, uploadRequest(100<<20))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("second upload: %d, want 503 with Retry-After", rec.Code)
	}

	close(release)
	if got := (<-first).Code; got != http.StatusNoContent {
		t.Fatalf("first upload: %d", got)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(100<<20))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("after the first finished: %d", rec.Code)
	}
}

// A body without a declared length is refused before it can claim anything.
func TestUploadBudget_LengthRequired(t *testing.T) {
	b := newUploadBudget(300 << 20)
	h := b.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("ran without a length") }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, uploadRequest(-1))
	if rec.Code != http.StatusLengthRequired {
		t.Fatalf("got %d, want 411", rec.Code)
	}
}

// One person runs at most uploadsPerUser uploads at once, whatever their size.
func TestUploadBudget_PerPerson(t *testing.T) {
	b := newUploadBudget(600 << 20)
	for range uploadsPerUser {
		if !b.enter("ada") {
			t.Fatal("refused before the limit")
		}
	}
	if b.enter("ada") {
		t.Fatal("a person got more than the limit")
	}
	if !b.enter("grace") {
		t.Error("another person is held back by Ada's uploads")
	}
	b.leave("ada")
	if !b.enter("ada") {
		t.Error("a finished upload does not free the place")
	}
}

func TestUploadBudget_Weight(t *testing.T) {
	b := newUploadBudget(600 << 20)
	for _, c := range []struct{ in, want int64 }{
		{0, 1 << 20}, // at least a megabyte
		{1, 1 << 20},
		{10 << 20, 30 << 20}, // three copies
		{500 << 20, 600 << 20},
	} {
		if got := b.weight(c.in); got != c.want {
			t.Errorf("weight(%d) = %d, want %d", c.in, got, c.want)
		}
	}
}
