package secrets

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	good := Input{Name: "youtrack", Value: "perm-abc", InjectKind: "header", InjectName: "Authorization", InjectFormat: "Bearer {secret}", AllowedHosts: []string{"https://YouTrack.Example.com/", "youtrack.example.com", "git.example.com:2222"}}
	in, err := normalize(good, true)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(in.AllowedHosts, ",") != "youtrack.example.com,git.example.com:2222" {
		t.Errorf("hosts = %v", in.AllowedHosts)
	}
	for name, change := range map[string]func(*Input){
		"no value":          func(i *Input) { i.Value = "" },
		"multi-line value":  func(i *Input) { i.Value = "a\nb" },
		"bad name":          func(i *Input) { i.Name = "mit leerzeichen" },
		"bad kind":          func(i *Input) { i.InjectKind = "cookie" },
		"host header":       func(i *Input) { i.InjectName = "Host" },
		"no placeholder":    func(i *Input) { i.InjectFormat = "Bearer" },
		"no hosts":          func(i *Input) { i.AllowedHosts = nil },
		"wildcard host":     func(i *Input) { i.AllowedHosts = []string{"*.example.com"} },
		"host with path":    func(i *Input) { i.AllowedHosts = []string{"youtrack.example.com/api"} },
		"too many hosts":    func(i *Input) { i.AllowedHosts = strings.Split("a,b,c,d,e,f,g,h,i,j,k", ",") },
		"header line break": func(i *Input) { i.InjectFormat = "Bearer {secret}\r\nX: y" },
	} {
		in := good
		in.AllowedHosts = append([]string(nil), good.AllowedHosts...)
		change(&in)
		if _, err := normalize(in, true); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: accepted (%v)", name, err)
		}
	}
}

func TestHostAllowed(t *testing.T) {
	allowed := []string{"youtrack.example.com", "git.example.com:2222", "api.example.com:443"}
	for raw, want := range map[string]bool{
		"https://youtrack.example.com/api/issues":         true,
		"https://YOUTRACK.EXAMPLE.COM:443/x":              true,
		"https://youtrack.example.com:8443/x":             false,
		"https://git.example.com:2222/x":                  true,
		"https://git.example.com/x":                       false,
		"https://api.example.com/x":                       true,
		"https://evil.example.com/x":                      false,
		"https://youtrack.example.com.evil.example.com/x": false,
	} {
		u, _ := url.Parse(raw)
		if got := hostAllowed(u, allowed); got != want {
			t.Errorf("%s: %v, want %v", raw, got, want)
		}
	}
}

func TestReadResponse_RedactsAndLimits(t *testing.T) {
	resp := &http.Response{
		StatusCode: 200,
		Header:     http.Header{"Content-Type": {"application/json"}, "Location": {"https://x/?token=perm-abc"}},
		Body:       io.NopCloser(strings.NewReader(`{"echo":"Bearer perm-abc","raw":"perm-abc"}`)),
	}
	out, err := readResponse(resp, "perm-abc", "Bearer perm-abc")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Body, "perm-abc") || strings.Contains(out.Headers["Location"], "perm-abc") || !strings.Contains(out.Body, redacted) {
		t.Errorf("not redacted: %+v", out)
	}
	bin := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(strings.NewReader("\x89PNG\x00\x01"))}
	if out, _ := readResponse(bin, "perm-abc", "perm-abc"); !out.Binary || out.Body != "" || out.Bytes != 6 {
		t.Errorf("binary: %+v", out)
	}
}

func TestRedact_ShortValuesStay(t *testing.T) {
	if got := redact("abc and more", "abc", "abc"); got != "abc and more" {
		t.Errorf("a value under 4 characters must not black out text: %q", got)
	}
}
