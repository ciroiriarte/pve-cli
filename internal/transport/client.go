package transport

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"golang.org/x/time/rate"

	"github.com/ciroiriarte/pve-cli/internal/auth"
	"github.com/ciroiriarte/pve-cli/internal/protocol"
)

// Options configures a Client.
type Options struct {
	BaseURL    string // e.g. https://pve1.example:8006
	Auth       auth.Provider
	TLS        TLSConfig
	Timeout    time.Duration // per-request timeout (default 30s)
	MaxRetries int           // retries for idempotent requests (default 3)
	Debug      bool          // log request/response metadata to stderr
	UserAgent  string
	RateQPS    float64 // client-side rate limit in requests/sec; <=0 disables
	Burst      int     // token-bucket burst; defaults to max(1, ceil(RateQPS))
	Headers    http.Header
}

// Client is the base HTTP client. It is safe for concurrent use.
type Client struct {
	base       *url.URL
	hc         *http.Client
	auth       auth.Provider
	maxRetries int
	debug      bool
	userAgent  string
	headers    http.Header
	limiter    *rate.Limiter
	tlsConf    *tls.Config
}

// Request is a single API call.
type Request struct {
	Method string
	// Path is relative to /api2/json, e.g. "/cluster/resources".
	Path  string
	Query url.Values
	// Form holds application/x-www-form-urlencoded params for write methods,
	// matching how the Proxmox API expects input.
	Form url.Values
	// Body, when set on a write method, is sent as the raw request body with
	// ContentType (overriding Form) — used for multipart file uploads. Because
	// the body is read once, requests with a Body must be non-idempotent (POST),
	// which are never retried.
	Body        io.Reader
	ContentType string
	// ContentLength, when > 0, is set on the request so the body is sent with a
	// Content-Length header instead of chunked transfer-encoding (which Proxmox's
	// pveproxy rejects with HTTP 501). Required for streamed Body uploads.
	ContentLength int64
}

// New builds a Client from Options.
func New(opt Options) (*Client, error) {
	if opt.BaseURL == "" {
		return nil, fmt.Errorf("transport: BaseURL is required")
	}
	u, err := url.Parse(strings.TrimRight(opt.BaseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("transport: invalid BaseURL: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("transport: BaseURL must be an absolute https URL, got %q", opt.BaseURL)
	}
	if err := EnsureSecureURL(u); err != nil {
		return nil, err
	}
	timeout := opt.Timeout
	if timeout == 0 {
		timeout = 30 * time.Second
	}
	tlsConf, err := opt.TLS.build()
	if err != nil {
		return nil, err
	}
	hc := &http.Client{Timeout: timeout, Transport: &http.Transport{TLSClientConfig: tlsConf}, CheckRedirect: refuseRedirect}
	retries := opt.MaxRetries
	if retries == 0 {
		retries = 3
	}
	ua := opt.UserAgent
	if ua == "" {
		ua = "pve-cli"
	}
	return &Client{
		base:       u,
		hc:         hc,
		auth:       opt.Auth,
		maxRetries: retries,
		debug:      opt.Debug,
		userAgent:  ua,
		headers:    cloneHeader(opt.Headers),
		limiter:    newLimiter(opt.RateQPS, opt.Burst),
		tlsConf:    tlsConf,
	}, nil
}

// newLimiter builds a token-bucket limiter, or nil when rate limiting is
// disabled (qps <= 0).
func newLimiter(qps float64, burst int) *rate.Limiter {
	if qps <= 0 {
		return nil
	}
	if burst < 1 {
		burst = int(math.Ceil(qps))
		if burst < 1 {
			burst = 1
		}
	}
	return rate.NewLimiter(rate.Limit(qps), burst)
}

// Do executes req, decoding the success envelope's data into out (which may be
// nil). It retries idempotent requests on transient failures.
func (c *Client) Do(ctx context.Context, req *Request, out any) error {
	body, err := c.doRaw(ctx, req)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return protocol.DecodeData(body, out)
}

// DoRaw executes req and returns the raw response body (used by `pc api`).
func (c *Client) DoRaw(ctx context.Context, req *Request) ([]byte, error) {
	return c.doRaw(ctx, req)
}

// doRaw runs the request; on a 401 caused by a stale persisted ticket (the
// auth provider says so via Invalidate), it re-authenticates and replays the
// request once. A request rejected at authentication had no effect, so the
// replay is safe; streamed bodies are excluded because they can't be re-read.
func (c *Client) doRaw(ctx context.Context, req *Request) ([]byte, error) {
	body, err := c.doAttempts(ctx, req)
	var ae *protocol.APIError
	if err != nil && req.Body == nil && !authEndpoint(req.Path) &&
		errors.As(err, &ae) && ae.StatusCode == http.StatusUnauthorized {
		if inv, ok := c.auth.(auth.Invalidator); ok && inv.Invalidate() {
			return c.doAttempts(ctx, req)
		}
	}
	return body, err
}

// authEndpoint reports whether path is a public authentication endpoint whose
// handler itself answers 401 for bad credentials or a rejected TFA code (e.g.
// `pc raw` / `pc api` POST /access/ticket). Such a 401 says nothing about the
// client's ticket, so it must not invalidate it or replay the request.
func authEndpoint(p string) bool {
	p = strings.ToLower(path.Clean("/" + strings.TrimSpace(p)))
	for _, pre := range []string{"/access/ticket", "/access/tfa", "/access/password", "/access/vncticket", "/access/openid"} {
		if p == pre || strings.HasPrefix(p, pre+"/") {
			return true
		}
	}
	return false
}

func (c *Client) doAttempts(ctx context.Context, req *Request) ([]byte, error) {
	idempotent := isIdempotent(req.Method)
	attempts := 1
	if idempotent {
		attempts = c.maxRetries + 1
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}

		if c.limiter != nil {
			if err := c.limiter.Wait(ctx); err != nil {
				return nil, &protocol.APIError{Kind: protocol.KindTransport, Message: err.Error()}
			}
		}

		body, status, transErr := c.attempt(ctx, req)
		if transErr != nil {
			// A decoded ticket-login failure: a rejected login or a missing
			// TFA code is deterministic, and retrying would re-send the
			// password or re-prompt for a code for nothing. Only a server
			// error (5xx) from /access/ticket is retried.
			var ae *protocol.APIError
			if errors.As(transErr, &ae) {
				if ae.Kind != protocol.KindServer {
					return nil, ae
				}
				lastErr = ae
				continue
			}
			lastErr = &protocol.APIError{Kind: protocol.KindTransport, Message: transErr.Error()}
			if errors.Is(transErr, ErrRedirectRefused) {
				return nil, lastErr // deterministic: retrying hits the same redirect
			}
			continue // transport errors are always retryable for idempotent reqs
		}
		if status >= 200 && status < 300 {
			if v, ok := c.auth.(auth.Verifier); ok {
				v.Verified()
			}
			return body, nil
		}
		apiErr := protocol.DecodeError(status, body)
		if idempotent && retryableStatus(status) {
			lastErr = apiErr
			continue
		}
		return nil, apiErr
	}
	return nil, lastErr
}

// attempt performs a single HTTP round-trip.
func (c *Client) attempt(ctx context.Context, req *Request) (body []byte, status int, err error) {
	u := *c.base
	u.Path = "/api2/json" + req.Path

	// Only POST/PUT/PATCH carry a request body; for GET/DELETE/etc. any params
	// go in the query string (PVE rejects a body on DELETE with HTTP 501).
	write := !isIdempotent(req.Method)
	bodyMethod := req.Method == http.MethodPost || req.Method == http.MethodPut || req.Method == http.MethodPatch

	query := url.Values{}
	for k, vs := range req.Query {
		query[k] = append(query[k], vs...)
	}
	if !bodyMethod {
		for k, vs := range req.Form {
			query[k] = append(query[k], vs...)
		}
	}
	if len(query) > 0 {
		u.RawQuery = query.Encode()
	}

	var reqBody io.Reader
	contentType := ""
	switch {
	case bodyMethod && req.Body != nil:
		reqBody = req.Body
		contentType = req.ContentType
	case bodyMethod && len(req.Form) > 0:
		reqBody = strings.NewReader(req.Form.Encode())
		contentType = "application/x-www-form-urlencoded"
	}

	httpReq, err := http.NewRequestWithContext(ctx, req.Method, u.String(), reqBody)
	if err != nil {
		return nil, 0, err
	}
	if req.Body != nil && req.ContentLength > 0 {
		// Send Content-Length (no chunked encoding — pveproxy rejects it).
		httpReq.ContentLength = req.ContentLength
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", c.userAgent)
	if contentType != "" {
		httpReq.Header.Set("Content-Type", contentType)
	}
	for name, values := range c.headers {
		if len(values) == 0 {
			continue
		}
		httpReq.Header.Del(name)
		for i, value := range values {
			if i == 0 {
				httpReq.Header.Set(name, value)
			} else {
				httpReq.Header.Add(name, value)
			}
		}
	}
	if c.auth != nil {
		if err := c.auth.Apply(httpReq, write); err != nil {
			return nil, 0, fmt.Errorf("apply auth: %w", err)
		}
	}

	if c.debug {
		fmt.Fprintf(stderr, "[pc] %s %s\n", httpReq.Method, u.String())
	}

	resp, err := c.hc.Do(httpReq)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if c.debug {
		fmt.Fprintf(stderr, "[pc] -> %d (%d bytes)\n", resp.StatusCode, len(b))
	}
	return b, resp.StatusCode, nil
}

func cloneHeader(src http.Header) http.Header {
	if src == nil {
		return nil
	}
	return src.Clone()
}

// EnsureSecureURL rejects sending credentials over plaintext http to a
// non-loopback host — tokens and ticket passwords would travel in the clear.
// Loopback http stays allowed for local SSH tunnels and the test suite. The
// check lives in auth (which transport imports) so the ticket-login client,
// built outside transport.New, enforces the same rule.
func EnsureSecureURL(u *url.URL) error {
	return auth.EnsureSecureURL(u)
}

// isIdempotent reports whether method may be safely retried.
func isIdempotent(method string) bool {
	switch strings.ToUpper(method) {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

// retryableStatus reports whether an HTTP status warrants a retry.
func retryableStatus(code int) bool {
	switch code {
	case http.StatusTooManyRequests, // 429
		http.StatusBadGateway,         // 502
		http.StatusServiceUnavailable, // 503
		http.StatusGatewayTimeout:     // 504
		return true
	default:
		return false
	}
}

// backoff returns an exponential delay with jitter for the given attempt (>=1).
func backoff(attempt int) time.Duration {
	base := time.Duration(math.Pow(2, float64(attempt-1))) * 200 * time.Millisecond
	if base > 5*time.Second {
		base = 5 * time.Second
	}
	jitter := time.Duration(rand.Int63n(int64(base/2 + 1)))
	return base + jitter
}
