// Package mirror fetches GitHub URLs directly or through public mirrors.
//
// Callers choose how the direct URL and the mirrors are ordered: Auto probes
// the direct URL first and falls back to each mirror in turn, Prefer tries
// mirrors first, DirectOnly uses the direct URL alone, and MirrorsOnly skips
// the direct URL. A Route remembers the last working candidate for a short
// while so later requests (the release feed, then its manifest, then the
// archive) do not probe dead candidates again.
package mirror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Mode decides how a URL's direct address and mirrors are ordered.
type Mode int

const (
	// Auto probes the direct address first and tries each mirror on failure.
	Auto Mode = iota
	// Prefer probes mirrors first and falls back to the direct address.
	Prefer
	// DirectOnly probes only the direct address.
	DirectOnly
	// MirrorsOnly probes only the mirrors.
	MirrorsOnly
)

// DefaultTimeout bounds the connection and response headers of one attempt.
// It is short enough that a dead candidate does not hold up the next one.
const DefaultTimeout = 5 * time.Second

const routeTTL = 30 * time.Minute

// Abort is wrapped by a callback error to stop trying further candidates.
var Abort = errors.New("abort")

// Route remembers the candidate that last answered for a caller. Nil is a
// route without memory: every operation starts from Mode's order. It is safe
// for concurrent use.
type Route struct {
	mu    sync.Mutex
	base  string
	until time.Time
}

// preferred moves the remembered candidate to the front of bases when it is
// still fresh and present.
func (r *Route) preferred(bases []string) ([]string, bool) {
	if r == nil {
		return bases, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.until.IsZero() || !time.Now().Before(r.until) {
		return bases, false
	}
	for i, b := range bases {
		if b != r.base {
			continue
		}
		if i == 0 {
			return bases, true
		}
		out := make([]string, 0, len(bases))
		out = append(out, b)
		out = append(out, bases[:i]...)
		out = append(out, bases[i+1:]...)
		return out, true
	}
	return bases, false
}

func (r *Route) remember(base string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.base, r.until = base, time.Now().Add(routeTTL)
	r.mu.Unlock()
}

func (r *Route) forget() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.base, r.until = "", time.Time{}
	r.mu.Unlock()
}

// Reset forgets the remembered candidate, so the next request starts again
// from Mode's order.
func (r *Route) Reset() { r.forget() }

// Options configures one fetch.
type Options struct {
	// Client makes the requests. Nil uses http.DefaultClient.
	Client *http.Client
	// Timeout bounds the connection and response headers of one candidate.
	// Zero uses DefaultTimeout.
	Timeout time.Duration
	// AttemptTimeout, when positive, bounds the whole attempt including
	// reading the body. Small files such as release feeds set it; large
	// downloads leave it zero so a slow transfer is not cut off.
	AttemptTimeout time.Duration
	// UserAgent is sent with every request.
	UserAgent string
	// Mode orders the direct address and the mirrors.
	Mode Mode
	// Mirrors are URL prefixes that take the original URL appended, such as
	// https://gh-proxy.com. They apply only to GitHub URLs.
	Mirrors []string
	// Route remembers the working candidate across calls. Nil disables it.
	Route *Route
}

// Open returns the first successful response for rawURL. The caller closes
// the response body.
func Open(ctx context.Context, opts Options, rawURL string) (*http.Response, error) {
	var out *http.Response
	err := Do(ctx, opts, rawURL, func(resp *http.Response) error {
		out = resp
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Get reads rawURL into memory (at most limit bytes), falling back to the
// next candidate when a request or its body fails.
func Get(ctx context.Context, opts Options, rawURL string, limit int64) ([]byte, error) {
	var data []byte
	err := Do(ctx, opts, rawURL, func(resp *http.Response) error {
		b, err := io.ReadAll(io.LimitReader(resp.Body, limit))
		if err != nil {
			return err
		}
		data = b
		resp.Body.Close()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Do tries each candidate in order and calls fn with the first response whose
// body fn accepts. When fn returns an error the body is closed and the next
// candidate is tried; when fn succeeds it owns the body. An error wrapping
// Abort stops the walk at once.
func Do(ctx context.Context, opts Options, rawURL string, fn func(*http.Response) error) error {
	client := opts.Client
	if client == nil {
		client = http.DefaultClient
	}
	headerTimeout := opts.Timeout
	if headerTimeout <= 0 {
		headerTimeout = DefaultTimeout
	}
	bases, cached := opts.Route.preferred(orderBases(rawURL, opts.Mirrors, opts.Mode))
	var last error
	for i, base := range bases {
		u := withBase(base, rawURL)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			last = err
			continue
		}
		if opts.UserAgent != "" {
			req.Header.Set("User-Agent", opts.UserAgent)
		}
		resp, err := openOnce(ctx, client, req, headerTimeout, opts.AttemptTimeout)
		if err == nil {
			err = fn(resp)
		}
		if err != nil {
			if resp != nil {
				resp.Body.Close()
			}
			if errors.Is(err, Abort) {
				return err
			}
			last = fmt.Errorf("%s: %w", u, err)
			if i == 0 && cached {
				opts.Route.forget()
			}
			continue
		}
		opts.Route.remember(base)
		return nil
	}
	if last == nil {
		last = errors.New("no source available")
	}
	return last
}

func orderBases(rawURL string, mirrors []string, mode Mode) []string {
	if mode == DirectOnly || !isGitHub(rawURL) {
		return []string{""}
	}
	ms := make([]string, 0, len(mirrors))
	for _, m := range mirrors {
		m = strings.TrimRight(strings.TrimSpace(m), "/")
		if m != "" {
			ms = append(ms, m)
		}
	}
	if len(ms) == 0 {
		if mode == MirrorsOnly {
			return nil
		}
		return []string{""}
	}
	switch mode {
	case Prefer:
		out := make([]string, 0, len(ms)+1)
		out = append(out, ms...)
		out = append(out, "")
		return out
	case MirrorsOnly:
		return ms
	default:
		out := make([]string, 0, len(ms)+1)
		out = append(out, "")
		out = append(out, ms...)
		return out
	}
}

func isGitHub(rawURL string) bool {
	return strings.HasPrefix(rawURL, "https://github.com/")
}

func withBase(base, rawURL string) string {
	if base == "" {
		return rawURL
	}
	return base + "/" + rawURL
}

func openOnce(ctx context.Context, client *http.Client, req *http.Request, headerTimeout, attemptTimeout time.Duration) (*http.Response, error) {
	attemptCtx := ctx
	cancel := context.CancelFunc(func() {})
	if attemptTimeout > 0 {
		attemptCtx, cancel = context.WithTimeout(ctx, attemptTimeout)
	}
	rt := client.Transport
	if rt == nil {
		rt = http.DefaultTransport
	}
	hc := &http.Client{
		Transport:     &headerTimeoutTransport{base: rt, timeout: headerTimeout},
		CheckRedirect: client.CheckRedirect,
		Jar:           client.Jar,
	}
	resp, err := hc.Do(req.WithContext(attemptCtx))
	if err != nil {
		cancel()
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		cancel()
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

// headerTimeoutTransport bounds connect and response headers without cutting
// off a body that keeps arriving after the headers did.
type headerTimeoutTransport struct {
	base    http.RoundTripper
	timeout time.Duration
}

func (t *headerTimeoutTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if t.timeout <= 0 {
		return t.base.RoundTrip(req)
	}
	ctx, cancel := context.WithCancel(req.Context())
	timer := time.AfterFunc(t.timeout, cancel)
	resp, err := t.base.RoundTrip(req.WithContext(ctx))
	if err != nil {
		timer.Stop()
		cancel()
		return nil, err
	}
	if !timer.Stop() {
		resp.Body.Close()
		cancel()
		return nil, context.DeadlineExceeded
	}
	resp.Body = &cancelReadCloser{ReadCloser: resp.Body, cancel: cancel}
	return resp, nil
}

type cancelReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelReadCloser) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}
