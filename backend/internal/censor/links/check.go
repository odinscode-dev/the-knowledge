package links

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Class is what the check found.
type Class string

// The classes. Broken, Unreachable, ServerError and Moved are findings; Restricted and Internal
// are not checkable (a login, a bot filter, a private network) and say nothing about the link.
const (
	ClassOK          Class = "ok"
	ClassMoved       Class = "moved"
	ClassBroken      Class = "broken"
	ClassServerError Class = "server_error"
	ClassUnreachable Class = "unreachable"
	ClassRestricted  Class = "restricted"
	ClassInternal    Class = "internal"
)

// Finding reports whether a class is something to fix.
func (c Class) Finding() bool {
	return c == ClassBroken || c == ClassUnreachable || c == ClassServerError || c == ClassMoved
}

// Result is the check of one target.
type Result struct {
	Class  Class `json:"class"`
	Status int   `json:"status,omitempty"`
	// Final is where a redirect chain ended, when it ended elsewhere.
	Final string `json:"final,omitempty"`
	Error string `json:"error,omitempty"`
}

// Checker checks links one at a time, with a pause per host.
type Checker struct {
	// PerHost is the least time between two requests to the same host.
	PerHost time.Duration
	// DOIResolver is where DOIs are looked up; https://doi.org/ unless a test says otherwise.
	DOIResolver string
	// MaxRedirects bounds a redirect chain.
	MaxRedirects int

	// allowed are host:port addresses let through the guard against private addresses: the
	// local server of a test, nothing else.
	allowed map[string]bool
	http    *http.Client
	mu      sync.Mutex
	last    map[string]time.Time
	sleep   func(ctx context.Context, d time.Duration) error
}

// UserAgent says who asks, so a site owner can tell the check from an attack.
const UserAgent = "TK-Censor/1 (link check)"

// NewChecker returns a checker that refuses to connect to a private address, also when a
// public name resolves to one or a redirect points there. allow names host:port addresses
// exempt from that, for a test's local server; the censor itself passes none.
func NewChecker(allow ...string) *Checker {
	allowed := map[string]bool{}
	for _, a := range allow {
		allowed[a] = true
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	dialer.Control = func(_, address string, _ syscall.RawConn) error {
		if allowed[address] {
			return nil
		}
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || !public(ip) {
			return errPrivateAddress
		}
		return nil
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
		MaxIdleConnsPerHost:   1,
	}
	return &Checker{
		PerHost: 2 * time.Second, DOIResolver: "https://doi.org/", MaxRedirects: 10, allowed: allowed,
		http: &http.Client{
			Transport: transport,
			Timeout:   30 * time.Second,
			// Redirects are followed by hand, each hop paced and judged.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		last: map[string]time.Time{}, sleep: sleepCtx,
	}
}

var errPrivateAddress = errors.New("refused: the name resolves to a private address")

// CheckURL fetches a URL as a browser would and judges the answer: HEAD first, GET when the
// server does not answer HEAD properly, redirects followed by hand.
func (c *Checker) CheckURL(ctx context.Context, raw string) Result {
	if Internal(raw) && !c.allowedURL(raw) {
		return Result{Class: ClassInternal}
	}
	current := raw
	permanent := false
	for hop := 0; hop <= c.MaxRedirects; hop++ {
		status, location, err := c.fetch(ctx, current)
		if err != nil {
			if errors.Is(err, errPrivateAddress) {
				return Result{Class: ClassInternal, Error: err.Error()}
			}
			return Result{Class: ClassUnreachable, Error: shortError(err)}
		}
		switch {
		case status >= 300 && status < 400 && location != "":
			next, err := url.Parse(current)
			if err == nil {
				next, err = next.Parse(location)
			}
			if err != nil {
				return Result{Class: ClassBroken, Status: status, Error: "bad redirect: " + location}
			}
			if status == http.StatusMovedPermanently || status == http.StatusPermanentRedirect {
				permanent = permanent || hop == 0
			}
			current = next.String()
			continue
		case status >= 200 && status < 300:
			r := Result{Class: ClassOK, Status: status}
			if current != raw {
				r.Final = current
				// Only a permanent move to another page is worth editing the document for;
				// http to https and a trailing slash are the same page.
				if permanent && !samePage(raw, current) {
					r.Class = ClassMoved
				}
			}
			return r
		case status == http.StatusNotFound || status == http.StatusGone:
			return Result{Class: ClassBroken, Status: status, Final: finalIf(raw, current)}
		case status == http.StatusUnauthorized || status == http.StatusForbidden ||
			status == http.StatusTooManyRequests || status == http.StatusUnavailableForLegalReasons:
			return Result{Class: ClassRestricted, Status: status, Final: finalIf(raw, current)}
		case status >= 500:
			return Result{Class: ClassServerError, Status: status, Final: finalIf(raw, current)}
		default:
			return Result{Class: ClassBroken, Status: status, Final: finalIf(raw, current)}
		}
	}
	return Result{Class: ClassBroken, Error: fmt.Sprintf("more than %d redirects", c.MaxRedirects)}
}

// CheckDOI asks the DOI resolver whether the DOI is registered, without following it to the
// publisher (who often refuses a script): a redirect is a registered DOI, 404 an unknown one.
func (c *Checker) CheckDOI(ctx context.Context, doi string) Result {
	target := c.DOIResolver + escapeDOI(doi)
	status, location, err := c.fetch(ctx, target)
	switch {
	case err != nil:
		return Result{Class: ClassUnreachable, Error: shortError(err)}
	case status >= 300 && status < 400 && location != "":
		return Result{Class: ClassOK, Status: status}
	case status == http.StatusNotFound:
		return Result{Class: ClassBroken, Status: status}
	case status >= 500:
		return Result{Class: ClassServerError, Status: status}
	default:
		return Result{Class: ClassBroken, Status: status}
	}
}

// fetch sends HEAD, and GET when HEAD is refused or answered with an error a GET might not
// get; it returns the status and the Location header.
func (c *Checker) fetch(ctx context.Context, target string) (int, string, error) {
	status, location, err := c.request(ctx, http.MethodHead, target)
	if err == nil && status != http.StatusMethodNotAllowed && status != http.StatusNotImplemented &&
		status != http.StatusForbidden && status != http.StatusBadRequest && status != http.StatusNotFound &&
		status < 500 {
		return status, location, nil
	}
	return c.request(ctx, http.MethodGet, target)
}

func (c *Checker) request(ctx context.Context, method, target string) (int, string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return 0, "", err
	}
	if err := c.pace(ctx, strings.ToLower(u.Host)); err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, nil)
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/pdf,*/*;q=0.8")
	if method == http.MethodGet {
		req.Header.Set("Range", "bytes=0-0")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, "", err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	status := resp.StatusCode
	if status == http.StatusPartialContent || status == http.StatusRequestedRangeNotSatisfiable {
		status = http.StatusOK // the page is there; the range was only to save the download
	}
	return status, resp.Header.Get("Location"), nil
}

// pace waits until PerHost has passed since the last request to host.
func (c *Checker) pace(ctx context.Context, host string) error {
	c.mu.Lock()
	wait := time.Until(c.last[host].Add(c.PerHost))
	c.mu.Unlock()
	if wait > 0 {
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.last[host] = time.Now()
	c.mu.Unlock()
	return nil
}

// allowedURL reports whether raw names an address exempt from the guard.
func (c *Checker) allowedURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && c.allowed[u.Host]
}

// samePage tells whether two URLs differ only in scheme, a leading www. or a trailing slash.
func samePage(a, b string) bool {
	norm := func(s string) string {
		u, err := url.Parse(s)
		if err != nil {
			return s
		}
		host := strings.TrimPrefix(strings.ToLower(u.Host), "www.")
		return host + strings.TrimSuffix(u.EscapedPath(), "/") + "?" + u.RawQuery
	}
	return norm(a) == norm(b)
}

func finalIf(raw, current string) string {
	if current == raw {
		return ""
	}
	return current
}

// escapeDOI escapes a DOI for the resolver's path, keeping its slashes.
func escapeDOI(doi string) string {
	parts := strings.Split(doi, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

func shortError(err error) string {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	text := err.Error()
	if len(text) > 160 {
		text = text[:160]
	}
	return text
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
