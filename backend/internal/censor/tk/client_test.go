package tk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/odinscode-dev/the-knowledge/internal/doclist"
)

// The answers below are written in the shape the server sends; TestCensorClient in
// internal/rlstest holds the client to the real handlers.

const docJSON = `{"document_id":"%s","title":"%s","departments":[],"approved":true,"status":"approved","valid":true,"expired":false,"chunk_count":1,"created_at":"2026-10-28T10:00:00Z","updated_at":"2026-10-28T10:00:00Z","rejected":false}`

func doc(id, title string) string { return fmt.Sprintf(docJSON, id, title) }

type fakeTK struct {
	t       *testing.T
	mu      sync.Mutex
	handler func(w http.ResponseWriter, r *http.Request, n int)
	calls   int
	auth    []string
}

func (f *fakeTK) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.calls++
	n := f.calls
	f.auth = append(f.auth, r.Header.Get("Authorization"))
	f.mu.Unlock()
	f.handler(w, r, n)
}

// newClient serves handler and returns a client whose waits are recorded, not slept.
func newClient(t *testing.T, handler func(w http.ResponseWriter, r *http.Request, n int)) (*Client, *fakeTK, *[]time.Duration) {
	t.Helper()
	fake := &fakeTK{t: t, handler: handler}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	c, err := New(Config{Instance: "test", BaseURL: srv.URL, Token: "ks_test"})
	if err != nil {
		t.Fatal(err)
	}
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return c, fake, &waits
}

func TestNew_RefusesAnIncompleteConfig(t *testing.T) {
	for name, cfg := range map[string]Config{
		"no instance":  {BaseURL: "https://knowledge", Token: "x"},
		"bad instance": {Instance: "Prod TK", BaseURL: "https://knowledge", Token: "x"},
		"no URL":       {Instance: "prod", Token: "x"},
		"not http":     {Instance: "prod", BaseURL: "ftp://knowledge", Token: "x"},
		"no token":     {Instance: "prod", BaseURL: "https://knowledge"},
	} {
		if _, err := New(cfg); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDocuments_ReadsEveryPage(t *testing.T) {
	c, fake, _ := newClient(t, func(w http.ResponseWriter, r *http.Request, n int) {
		switch r.URL.Query().Get("after") {
		case "":
			if r.URL.Query().Get("limit") != "200" || r.URL.Query().Get("sort") != "created" {
				t.Errorf("first page asked as %s", r.URL.RawQuery)
			}
			fmt.Fprintf(w, `{"documents":[%s,%s],"total":3,"next_cursor":"c1"}`, doc("a", "A"), doc("b", "B"))
		case "c1":
			fmt.Fprintf(w, `{"documents":[%s],"total":3,"next_cursor":""}`, doc("c", "C"))
		default:
			t.Errorf("unexpected cursor %q", r.URL.Query().Get("after"))
		}
	})
	docs, err := c.Documents(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 3 || docs[2].DocumentID != "c" || docs[0].Title != "A" {
		t.Errorf("documents = %+v", docs)
	}
	for _, a := range fake.auth {
		if a != "Bearer ks_test" {
			t.Errorf("Authorization = %q", a)
		}
	}
}

func TestDocuments_RefusesAListThatChangedWhileRead(t *testing.T) {
	c, _, _ := newClient(t, func(w http.ResponseWriter, r *http.Request, n int) {
		if r.URL.Query().Get("after") == "" {
			fmt.Fprintf(w, `{"documents":[%s],"total":2,"next_cursor":"c1"}`, doc("a", "A"))
			return
		}
		fmt.Fprintf(w, `{"documents":[%s],"total":3,"next_cursor":""}`, doc("b", "B"))
	})
	if _, err := c.Documents(context.Background()); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Errorf("err = %v, want the count change named", err)
	}
}

func TestStrictDecoding(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"an unknown field": {
			`{"documents":[],"total":0,"next_cursor":"","page":1}`, `unknown field "page"`,
		},
		"a missing field": {
			`{"documents":[],"next_cursor":""}`, "$.total: missing",
		},
		"a missing field in a list item": {
			`{"documents":[{"document_id":"a"}],"total":1,"next_cursor":""}`, "$.documents[0].title: missing",
		},
		"a wrong type": {
			`{"documents":{},"total":0,"next_cursor":""}`, "$.documents: want a list",
		},
	}
	for name, c := range cases {
		client, _, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
			fmt.Fprint(w, c.body)
		})
		_, err := client.Documents(context.Background())
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}

	// omitempty fields may be missing, and a field of an embedded struct counts as the outer
	// object's (doclist.Detail embeds doclist.Document).
	var d doclist.Detail
	if err := decodeStrict([]byte(`{"document_id":"a","title":"A","departments":[],"approved":true,"status":"approved","valid":true,"expired":false,"chunk_count":0,"created_at":"2026-10-28T10:00:00Z","updated_at":"2026-10-28T10:00:00Z","rejected":false}`), &d); err == nil {
		t.Error("a detail without its own fields was accepted")
	} else if strings.Contains(err.Error(), "document_id") {
		t.Errorf("the embedded fields were not found: %v", err)
	}
}

func TestRetries_TooManyRequestsWaitsAsTold(t *testing.T) {
	c, fake, waits := newClient(t, func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `{"error":"too many requests","code":"rate_limited"}`)
			return
		}
		fmt.Fprint(w, `{"count":0,"results":[],"truncated":false}`)
	})
	if _, _, err := c.Search(context.Background(), "vpd", 10); err != nil {
		t.Fatal(err)
	}
	if fake.calls != 2 {
		t.Errorf("%d calls, want 2", fake.calls)
	}
	if !containsWait(*waits, 7*time.Second) {
		t.Errorf("waits = %v, want the 7 s TK asked for", *waits)
	}
}

func TestRetries_UnavailableBacksOffThenGivesUp(t *testing.T) {
	c, fake, waits := newClient(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	_, err := c.Me(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable {
		t.Fatalf("err = %v", err)
	}
	if fake.calls != DefaultMaxAttempts {
		t.Errorf("%d calls, want %d", fake.calls, DefaultMaxAttempts)
	}
	for _, want := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second} {
		if !containsWait(*waits, want) {
			t.Errorf("waits = %v, want a back-off of %v", *waits, want)
		}
	}
	if !strings.Contains(err.Error(), "on test") {
		t.Errorf("the error does not name the instance: %v", err)
	}
}

func TestRetries_ARefusalIsNotRepeated(t *testing.T) {
	c, fake, _ := newClient(t, func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"error":"no such document","code":"document_hidden"}`)
	})
	_, err := c.Document(context.Background(), "11111111-1111-1111-1111-111111111111")
	if !IsNotFound(err) || fake.calls != 1 {
		t.Errorf("err = %v after %d calls, want one 404", err, fake.calls)
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code != "document_hidden" {
		t.Errorf("code = %q", apiErr.Code)
	}
}

func TestPace_KeepsTheIntervalPerTier(t *testing.T) {
	c, _, waits := newClient(t, func(w http.ResponseWriter, r *http.Request, _ int) {
		if r.Method == http.MethodPost {
			fmt.Fprint(w, `{"count":0,"results":[],"truncated":false}`)
			return
		}
		fmt.Fprint(w, `{"user_id":"u","display_name":"","first_name":"","last_name":"","role":"admin","language":null}`)
	})
	ctx := context.Background()
	for range 2 {
		if _, _, err := c.Search(ctx, "a", 5); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.Me(ctx); err != nil {
		t.Fatal(err)
	}
	// The second search waits for most of a second; the read after it has its own tier.
	if len(*waits) != 1 || (*waits)[0] < DefaultSearchInterval/2 || (*waits)[0] > DefaultSearchInterval {
		t.Errorf("waits = %v, want one of nearly %v", *waits, DefaultSearchInterval)
	}
}

func containsWait(waits []time.Duration, want time.Duration) bool {
	for _, w := range waits {
		if w == want {
			return true
		}
	}
	return false
}
