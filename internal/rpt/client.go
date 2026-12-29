package rpt

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	defaultRetryDelay = 400 * time.Millisecond
	maxRedirects      = 4

	// Limits on the wire. The largest live files are 0.4 MB, 4.6 MB, and 29.5 MB.
	maxPage             = 2 << 20
	maxMinistryWorkbook = 16 << 20
	maxNationalWorkbook = 40 << 20

	cacheTTL      = 30 * time.Minute
	cacheMaxItems = 48
	cacheMaxBytes = 44 << 20 // both national workbooks and a few small files
)

// nonRetryableError marks failures raised inside the HTTP transport or redirect guard
// so that their message survives http.Client wrapping.
type nonRetryableError struct{ err error }

func (e *nonRetryableError) Error() string { return e.err.Error() }
func (e *nonRetryableError) Unwrap() error { return e.err }

// localDeadlineError marks a failure that only concerns the caller: its deadline is too
// close to wait for the next request. Other callers of the same file must not receive it.
type localDeadlineError struct{ err *UpstreamError }

func (e *localDeadlineError) Error() string { return e.err.Error() }
func (e *localDeadlineError) Unwrap() error { return e.err }

// Client is a hardened read-only HTTP client for the RPT workbooks.
type Client struct {
	baseURL    string
	configErr  error
	httpClient *http.Client
	transport  *http.Transport
	retryDelay time.Duration
	now        func() time.Time
	cache      *bodyCache
	national   chan struct{} // held by the query that uses the national workbooks
}

// ClientOption configures a Client.
type ClientOption func(*Client)

// WithBaseURL points the client at a loopback server. Any other value makes every
// request fail with a ValidationError.
func WithBaseURL(raw string) ClientOption {
	return func(c *Client) { c.baseURL, c.configErr = ValidateLoopbackBaseURL(raw) }
}

// WithRetryDelay overrides the default wait before the single HTTP 503 retry.
func WithRetryDelay(d time.Duration) ClientOption {
	return func(c *Client) { c.retryDelay = max(d, 0) }
}

// WithNowFunc overrides the clock used for cache expiry and Retry-After dates.
func WithNowFunc(fn func() time.Time) ClientOption {
	return func(c *Client) { c.now = fn }
}

// NewClient constructs a hardened read-only client for the official origin, unless
// WithBaseURL selects a loopback server.
func NewClient(opts ...ClientOption) *Client {
	c := &Client{
		baseURL:    DefaultBaseURL,
		retryDelay: defaultRetryDelay,
		now:        time.Now,
		national:   make(chan struct{}, 1),
	}
	for _, opt := range opts {
		opt(c)
	}
	c.cache = newBodyCache(cacheTTL, cacheMaxItems, cacheMaxBytes, func() time.Time { return c.now() })

	tr := http.DefaultTransport.(*http.Transport).Clone()
	// Reused connections and HTTP/2 streams can be replayed silently by net/http, which
	// would bypass the retry policy.
	tr.DisableKeepAlives = true
	tr.ForceAttemptHTTP2 = false
	tr.TLSNextProto = map[string]func(string, *tls.Conn) http.RoundTripper{}
	// The cloned TLS configuration still offers h2, and a server that picks it would answer
	// with frames that this transport cannot read.
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, NextProtos: []string{"http/1.1"}}
	tr.DisableCompression = true
	if c.Loopback() {
		tr.Proxy = nil
		tr.DialContext = makeLoopbackDialContext(tr.DialContext)
	}
	c.transport = tr
	c.httpClient = &http.Client{
		Transport:     &guardedTransport{base: tr},
		CheckRedirect: makeRedirectChecker(c.baseURL),
	}
	return c
}

// Loopback reports whether the client uses a loopback override instead of the official origin.
func (c *Client) Loopback() bool { return c.baseURL != DefaultBaseURL }

// source describes one downloaded file. Workbooks add their snapshot dates.
func (c *Client) source(dataset, path string, p payload, cached bool) Source {
	s := Source{
		Attribution:  AttributionText,
		Dataset:      dataset,
		LegalNotice:  LegalNoticeURL,
		URL:          c.baseURL + path,
		LastModified: formatLastModified(p.lastModified),
		RetrievedAt:  p.fetchedAt.UTC().Format(time.RFC3339),
		ValidatedAt:  p.validatedAt.UTC().Format(time.RFC3339),
		Cached:       cached,
	}
	if c.Loopback() {
		s.Transport = TransportLocalLoopbackOverride
	}
	return s
}

// open performs a GET and returns a 200 response, or a 304 response when stale has
// validators. The caller must close the body. It retries once, and only after an HTTP
// 503 with an acceptable Retry-After.
func (c *Client) open(ctx context.Context, path, label string, stale *payload) (*http.Response, error) {
	if c.configErr != nil {
		return nil, c.configErr
	}
	for attempt := 0; ; attempt++ {
		resp, err := c.send(ctx, path, label, stale)
		if err != nil {
			return nil, err
		}
		conditional := stale != nil && (stale.etag != "" || stale.lastModified != "")
		if resp.StatusCode == http.StatusOK || (resp.StatusCode == http.StatusNotModified && conditional) {
			return resp, nil
		}
		hint, wait, ok, present := parseRetryAfterHeaders(resp.Header.Values("Retry-After"), c.now())
		resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable || !ok || attempt > 0 {
			return nil, statusError(resp.StatusCode, hint, label)
		}
		if !present {
			wait = c.retryDelay
		}
		if dl, has := ctx.Deadline(); has && time.Until(dl) <= wait {
			return nil, &localDeadlineError{statusError(resp.StatusCode, hint, label)}
		}
		timer := time.NewTimer(wait)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		}
	}
}

func statusError(status int, retryAfter, label string) *UpstreamError {
	e := &UpstreamError{StatusCode: status}
	switch status {
	case http.StatusForbidden, http.StatusTooManyRequests:
		e.Blocked, e.RetryAfter = true, retryAfter
		e.Message = fmt.Sprintf("the Transparency Portal blocked or rate-limited %s (HTTP %d)", label, status)
	case http.StatusServiceUnavailable:
		e.RetryAfter = retryAfter
		e.Message = "the Transparency Portal is unavailable for " + label + " (HTTP 503)"
	default:
		e.Message = fmt.Sprintf("the Transparency Portal returned unexpected HTTP %d for %s", status, label)
	}
	return e
}

func (c *Client) send(ctx context.Context, path, label string, stale *payload) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, &UpstreamError{Message: "failed to build the request for " + label}
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Accept-Encoding", "identity")
	if stale != nil {
		if stale.etag != "" {
			req.Header.Set("If-None-Match", stale.etag)
		}
		if stale.lastModified != "" {
			req.Header.Set("If-Modified-Since", stale.lastModified)
		}
	}
	resp, err := c.httpClient.Do(req)
	if err == nil {
		return resp, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var guard *nonRetryableError
	var netErr net.Error
	switch {
	case errors.As(err, &guard):
		return nil, guard.err
	case isMalformedRedirectError(err):
		return nil, &UpstreamError{Message: "upstream returned a malformed redirect target for " + label}
	case isPermanentTLSError(err):
		return nil, &UpstreamError{Message: "TLS verification failed fetching " + label}
	case errors.As(err, &netErr) && netErr.Timeout():
		return nil, context.DeadlineExceeded
	}
	return nil, &UpstreamError{Message: "network error fetching " + label}
}

// validLastModified returns the raw Last-Modified header if it is a valid HTTP date.
func validLastModified(resp *http.Response) string {
	raw := resp.Header.Get("Last-Modified")
	if _, err := http.ParseTime(raw); err != nil {
		return ""
	}
	return raw
}

// validETag returns the ETag header if it is a well-formed entity tag.
func validETag(resp *http.Response) string {
	raw := resp.Header.Get("ETag")
	tag := strings.TrimPrefix(raw, "W/")
	if len(raw) > 256 || len(tag) < 2 || tag[0] != '"' || strings.IndexByte(tag[1:], '"') != len(tag)-2 || !isPrintableASCIIOnly(raw) {
		return ""
	}
	return raw
}

func formatLastModified(raw string) *string {
	t, err := http.ParseTime(raw)
	if err != nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

// fetch returns a file through the in-process cache. An expired copy is revalidated with a
// conditional request. A body is cached only if check accepts it.
func (c *Client) fetch(ctx context.Context, path, label string, limit int64, check func(context.Context, []byte) error) (payload, bool, error) {
	return c.cache.get(ctx, path, func(ctx context.Context, stale *payload) (payload, error) {
		resp, err := c.open(ctx, path, label, stale)
		if err != nil {
			return payload{}, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotModified {
			fresh := *stale
			fresh.validatedAt = c.now()
			return fresh, nil
		}
		if enc := resp.Header.Get("Content-Encoding"); enc != "" && !strings.EqualFold(enc, "identity") {
			return payload{}, &UpstreamError{Message: "the Transparency Portal returned an unexpected content encoding for " + label}
		}
		body, err := readAllCapped(resp.Body, resp.ContentLength, limit)
		if err != nil {
			return payload{}, readError(ctx, err, label)
		}
		if err := check(ctx, body); err != nil {
			return payload{}, readError(ctx, err, label)
		}
		now := c.now()
		return payload{body: body, lastModified: validLastModified(resp), etag: validETag(resp), fetchedAt: now, validatedAt: now}, nil
	})
}

var errBodyTooLarge = errors.New("body exceeds the safety limit")

// cappedReader fails with errBodyTooLarge, instead of a silent EOF, once the source
// yields more than the cap.
type cappedReader struct{ lr *io.LimitedReader }

func newCappedReader(r io.Reader, limit int64) *cappedReader {
	return &cappedReader{lr: &io.LimitedReader{R: r, N: limit + 1}}
}

func (r *cappedReader) Read(p []byte) (int, error) {
	n, err := r.lr.Read(p)
	if r.lr.N <= 0 {
		return 0, errBodyTooLarge
	}
	return n, err
}

func readAllCapped(r io.Reader, contentLength, limit int64) ([]byte, error) {
	if contentLength > limit {
		return nil, errBodyTooLarge
	}
	var buf bytes.Buffer
	if contentLength > 0 {
		buf.Grow(int(contentLength) + bytes.MinRead) // avoids doubling a 30 MB buffer
	}
	if _, err := buf.ReadFrom(newCappedReader(r, limit)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// formatError reports a workbook that does not have the expected structure.
type formatError struct{ msg string }

func (e *formatError) Error() string { return e.msg }

func formatErrorf(format string, args ...any) error {
	return &formatError{msg: fmt.Sprintf(format, args...)}
}

// readError maps a reading or parsing failure to a public error without echoing details.
func readError(ctx context.Context, err error, label string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var up *UpstreamError
	var bad *formatError
	switch {
	case errors.As(err, &up):
		return up
	case errors.As(err, &bad):
		return &UpstreamError{Message: fmt.Sprintf("unexpected format in %s: %s", label, bad.msg)}
	case errors.Is(err, errBodyTooLarge):
		return &UpstreamError{Message: "the Transparency Portal response exceeded the size safety limit for " + label}
	}
	return &UpstreamError{Message: "truncated or corrupt response reading " + label}
}

func withDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, DefaultTimeout)
}
