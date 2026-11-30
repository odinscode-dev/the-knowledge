package links

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestExtract(t *testing.T) {
	text := `Quelle: https://www.gesetze-im-internet.de/kcang/__19.html. Siehe auch
[das Datenblatt](https://revolutionpi.com/connect-5) und (https://example.com/egal),
<https://dsgvo-gesetz.de/art-9-dsgvo/>, die Studie doi:10.3389/fpls.2021.12345, nochmals
https://doi.org/10.1016/J.SCIENTA.2020.109,
http://localhost:8080/{id} als Vorlage, dieselbe Quelle https://www.gesetze-im-internet.de/kcang/__19.html
und im Code ` + "`curl https://knowledge/api/v1/me`" + ` sowie 10.1007/s00425-019-03200-1.`
	got := Extract(text)
	want := []Target{
		{KindURL, "https://www.gesetze-im-internet.de/kcang/__19.html"},
		{KindURL, "https://revolutionpi.com/connect-5"},
		{KindURL, "https://dsgvo-gesetz.de/art-9-dsgvo/"},
		{KindDOI, "10.1016/J.SCIENTA.2020.109"},
		{KindURL, "https://knowledge/api/v1/me"},
		{KindDOI, "10.3389/fpls.2021.12345"},
		{KindDOI, "10.1007/s00425-019-03200-1"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Extract =\n  %v\nwant\n  %v", got, want)
	}
}

func TestInternal(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://git/org/project":              true,
		"https://projects/issues/1456":         true,
		"http://localhost:8080/":               true,
		"http://127.0.0.1:3000/":               true,
		"http://192.168.1.11/":                 true,
		"http://[::1]/":                        true,
		"https://knowledge-pplx.localhost/":    true,
		"http://wt-1.local/":                   true,
		"https://revolutionpi.com/connect-5":   false,
		"https://cloud.example.com/":           false,
		"http://8.8.8.8/":                      false,
		"http://100.64.1.1/ (carrier-grade)":   true,
		"https://www.gesetze-im-internet.de/x": false,
	} {
		raw = strings.Fields(raw)[0]
		if got := Internal(raw); got != want {
			t.Errorf("Internal(%s) = %v, want %v", raw, got, want)
		}
	}
}

// testChecker lets the given test servers through the guard and records waits instead of
// sleeping.
func testChecker(t *testing.T, servers ...*httptest.Server) (*Checker, *[]time.Duration) {
	t.Helper()
	var allow []string
	for _, s := range servers {
		allow = append(allow, strings.TrimPrefix(s.URL, "http://"))
	}
	c := NewChecker(allow...)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	return c, &waits
}

func TestCheckURL_JudgesTheAnswer(t *testing.T) {
	var methods []string
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("/gone", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	mux.HandleFunc("/old", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/new", http.StatusMovedPermanently) })
	mux.HandleFunc("/new", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("/temp", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/new", http.StatusFound) })
	mux.HandleFunc("/slash", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/slash/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("/slash/", func(w http.ResponseWriter, _ *http.Request) {})
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) })
	mux.HandleFunc("/down", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusBadGateway) })
	mux.HandleFunc("/nohead", func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/loop", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/loop", http.StatusFound) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	c, _ := testChecker(t, srv)
	ctx := context.Background()

	for path, want := range map[string]Class{
		"/ok": ClassOK, "/gone": ClassBroken, "/old": ClassMoved, "/temp": ClassOK, "/slash": ClassOK,
		"/login": ClassRestricted, "/down": ClassServerError, "/nohead": ClassOK, "/loop": ClassBroken,
	} {
		if got := c.CheckURL(ctx, srv.URL+path); got.Class != want {
			t.Errorf("%s: %+v, want %s", path, got, want)
		}
	}
	if !slices.Equal(methods, []string{http.MethodHead, http.MethodGet}) {
		t.Errorf("methods on /nohead = %v, want HEAD then GET", methods)
	}
	if r := c.CheckURL(ctx, srv.URL+"/old"); r.Final != srv.URL+"/new" {
		t.Errorf("a moved link names its new place: %+v", r)
	}
}

func TestCheckURL_NeverReachesAPrivateAddress(t *testing.T) {
	hit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { hit = true }))
	defer srv.Close()
	guarded := NewChecker()
	guarded.PerHost = 0
	// A loopback URL is not even tried.
	if r := guarded.CheckURL(context.Background(), srv.URL); r.Class != ClassInternal || hit {
		t.Errorf("a loopback URL: %+v, reached %v", r, hit)
	}
	// Past the name check, as a public name resolving to a private address or a redirect from
	// a public page would be, the dialer itself refuses the connection.
	_, _, err := guarded.fetch(context.Background(), srv.URL)
	if !errors.Is(err, errPrivateAddress) || hit {
		t.Errorf("the dialer let a private address through: %v, reached %v", err, hit)
	}
}

func TestCheckDOI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/10.3389/fpls.2021.12345" {
			http.Redirect(w, r, "https://publisher.example.org/article", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()
	c, _ := testChecker(t, srv)
	c.DOIResolver = srv.URL + "/"
	if r := c.CheckDOI(context.Background(), "10.3389/fpls.2021.12345"); r.Class != ClassOK {
		t.Errorf("registered DOI: %+v", r)
	}
	if r := c.CheckDOI(context.Background(), "10.9999/nothing"); r.Class != ClassBroken {
		t.Errorf("unknown DOI: %+v", r)
	}
}

func TestPace_PerHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	c, waits := testChecker(t, srv)
	c.CheckURL(context.Background(), srv.URL+"/a")
	c.CheckURL(context.Background(), srv.URL+"/b")
	if len(*waits) != 1 || (*waits)[0] < c.PerHost/2 {
		t.Errorf("waits = %v, want one pause of nearly %v before the second request to the host", *waits, c.PerHost)
	}
}

func TestInterleave(t *testing.T) {
	in := []Link{
		{Target: Target{KindURL, "https://a.org/1"}}, {Target: Target{KindURL, "https://a.org/2"}},
		{Target: Target{KindDOI, "10.1/x"}}, {Target: Target{KindURL, "https://b.org/1"}},
	}
	var got []string
	for _, l := range interleave(in) {
		got = append(got, l.Value)
	}
	if want := []string{"https://a.org/1", "10.1/x", "https://b.org/1", "https://a.org/2"}; !slices.Equal(got, want) {
		t.Errorf("interleave = %v, want %v", got, want)
	}
}

// Parentheses inside a link stay, a closing one after it goes (found in production).
func TestExtract_Parentheses(t *testing.T) {
	text := "Datenblatt (https://www.icpdas.com/data_sheet/M-7024U(D)_en.pdf)): und " +
		"[Wiki](https://waveshare.com/wiki/Modbus_RTU_Analog_Output_8CH_(B)), " +
		"Quelle 10.1016/S0960-8524(01)00189-4) sowie (siehe https://revolutionpi.com/connect-5)."
	want := []Target{
		{KindURL, "https://www.icpdas.com/data_sheet/M-7024U(D)_en.pdf"},
		{KindURL, "https://waveshare.com/wiki/Modbus_RTU_Analog_Output_8CH_(B)"},
		{KindURL, "https://revolutionpi.com/connect-5"},
		{KindDOI, "10.1016/S0960-8524(01)00189-4"},
	}
	if got := Extract(text); !slices.Equal(got, want) {
		t.Errorf("Extract =\n  %v\nwant\n  %v", got, want)
	}
}
