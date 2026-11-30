// Package tk is the censor's client for one TK instance: it reads
// over the REST API with a personal access token, one request at a time, at a pace below TK's
// rate limits, and decodes every answer strictly (strict.go).
//
// The censor checks TK from the outside, as a reader does: it sees what its token may see and
// nothing else. It only reads. Every client carries the name of its instance, so results from
// the book TK and from production can never be mixed up.
package tk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Config names one instance and how to reach it.
type Config struct {
	// Instance is the name the results carry ("prod", "book"); required.
	Instance string
	// BaseURL is where the instance answers, e.g. https://knowledge.
	BaseURL string
	// Token is a personal access token. It should be limited to read: the censor never writes.
	Token string
	// ReadInterval and SearchInterval are the least time between two requests. TK limits a
	// person's GETs to 600 a minute and the embedding-backed search with the writes to 120;
	// the defaults stay well below, as the token's owner may be working at the same time.
	ReadInterval   time.Duration
	SearchInterval time.Duration
	// MaxAttempts bounds the tries of one request: on 429, on 502 to 504 and on a lost
	// connection the client waits and tries again.
	MaxAttempts int
	// HTTPClient is for tests; nil uses one with a timeout.
	HTTPClient *http.Client
}

// Defaults for the pace and the retries.
const (
	DefaultReadInterval   = 200 * time.Millisecond
	DefaultSearchInterval = time.Second
	DefaultMaxAttempts    = 5
	requestTimeout        = 2 * time.Minute
	maxBody               = 64 << 20
	maxBackoff            = time.Minute
)

var instanceName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

// Client reads one TK instance. It is safe for use by one goroutine at a time; the censor runs
// strictly sequentially.
type Client struct {
	cfg  Config
	base *url.URL
	http *http.Client
	// last is when the last request of each tier went out.
	mu   sync.Mutex
	last map[tier]time.Time
	// sleep waits; tests replace it.
	sleep func(ctx context.Context, d time.Duration) error
}

type tier int

const (
	readTier tier = iota
	searchTier
)

// New checks the configuration and returns a client.
func New(cfg Config) (*Client, error) {
	if !instanceName.MatchString(cfg.Instance) {
		return nil, fmt.Errorf("instance name %q: lowercase letters, digits and dashes, starting with a letter", cfg.Instance)
	}
	base, err := url.Parse(strings.TrimRight(cfg.BaseURL, "/"))
	if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Host == "" {
		return nil, fmt.Errorf("base URL %q: want http(s)://host", cfg.BaseURL)
	}
	if cfg.Token == "" {
		return nil, errors.New("no token")
	}
	if cfg.ReadInterval <= 0 {
		cfg.ReadInterval = DefaultReadInterval
	}
	if cfg.SearchInterval <= 0 {
		cfg.SearchInterval = DefaultSearchInterval
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = DefaultMaxAttempts
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: requestTimeout}
	}
	return &Client{cfg: cfg, base: base, http: hc, last: map[tier]time.Time{}, sleep: sleepCtx}, nil
}

// Instance is the configured instance name.
func (c *Client) Instance() string { return c.cfg.Instance }

// BaseURL is the address the client reads from.
func (c *Client) BaseURL() string { return c.base.String() }

// APIError is an answer TK refused, with its error code.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("TK answered %d %s: %s", e.Status, e.Code, e.Message)
}

// IsNotFound reports whether err is TK's 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// get reads path (with query) into out.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	_, err := c.do(ctx, readTier, http.MethodGet, path, query, nil, out)
	return err
}

// post sends body as JSON to a reading POST route (search), reads the answer into out and
// returns how long the answer took: the attempt that succeeded, without the waits before it.
func (c *Client) post(ctx context.Context, path string, body, out any) (time.Duration, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	return c.do(ctx, searchTier, http.MethodPost, path, nil, raw, out)
}

func (c *Client) do(ctx context.Context, t tier, method, path string, query url.Values, body []byte, out any) (time.Duration, error) {
	target := *c.base
	target.Path = c.base.Path + path
	target.RawQuery = query.Encode()
	var lastErr error
	for attempt := 1; attempt <= c.cfg.MaxAttempts; attempt++ {
		if err := c.pace(ctx, t); err != nil {
			return 0, err
		}
		started := time.Now()
		wait, err := c.once(ctx, method, target.String(), body, out)
		if err == nil {
			return time.Since(started), nil
		}
		lastErr = err
		if wait < 0 || attempt == c.cfg.MaxAttempts {
			break
		}
		if wait == 0 {
			wait = min(time.Duration(1<<(attempt-1))*time.Second, maxBackoff)
		}
		if err := c.sleep(ctx, wait); err != nil {
			return 0, err
		}
	}
	return 0, fmt.Errorf("%s %s on %s: %w", method, path, c.cfg.Instance, lastErr)
}

// once sends one request. wait says what to do on failure: -1 give up, 0 back off, more wait
// that long (the server's Retry-After).
func (c *Client) once(ctx context.Context, method, target string, body []byte, out any) (time.Duration, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return -1, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return -1, ctx.Err()
		}
		return 0, err // a lost connection or a timeout: try again
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, err
	}
	if len(raw) > maxBody {
		return -1, fmt.Errorf("answer larger than %d bytes", maxBody)
	}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		return retryAfter(resp.Header.Get("Retry-After")), apiError(resp.StatusCode, raw)
	case resp.StatusCode == http.StatusBadGateway, resp.StatusCode == http.StatusServiceUnavailable,
		resp.StatusCode == http.StatusGatewayTimeout:
		return 0, apiError(resp.StatusCode, raw)
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return -1, apiError(resp.StatusCode, raw)
	}
	if err := decodeStrict(raw, out); err != nil {
		return -1, err
	}
	return 0, nil
}

// pace waits until the tier's interval since its last request has passed.
func (c *Client) pace(ctx context.Context, t tier) error {
	interval := c.cfg.ReadInterval
	if t == searchTier {
		interval = c.cfg.SearchInterval
	}
	c.mu.Lock()
	wait := time.Until(c.last[t].Add(interval))
	c.mu.Unlock()
	if wait > 0 {
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
	c.mu.Lock()
	c.last[t] = time.Now()
	c.mu.Unlock()
	return nil
}

func retryAfter(header string) time.Duration {
	if s, err := strconv.Atoi(strings.TrimSpace(header)); err == nil && s > 0 {
		return min(time.Duration(s)*time.Second, maxBackoff)
	}
	return 0
}

func apiError(status int, raw []byte) error {
	var body struct {
		Error string `json:"error"`
		Code  string `json:"code"`
	}
	if json.Unmarshal(raw, &body) != nil || body.Code == "" {
		text := strings.TrimSpace(string(raw))
		if len(text) > 200 {
			text = text[:200]
		}
		return &APIError{Status: status, Message: text}
	}
	return &APIError{Status: status, Code: body.Code, Message: body.Error}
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
