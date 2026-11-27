// Package discovery finds only known local runtime endpoints. Finding an
// endpoint is not permission to list sessions, watch, or read history.
package discovery

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/core"
)

const MaxEndpoints = 32

type Endpoint struct {
	Kind core.SourceKind `json:"kind"`
	Addr string          `json:"addr"`
}

type State string

const (
	Reachable    State = "reachable"
	AuthRequired State = "auth"
	Denied       State = "denied"
	Unavailable  State = "unavailable"
	Unrecognized State = "unrecognized"
)

type Result struct {
	Endpoint
	State State
}

// Defaults reuses the adapters' environment/default rules. It does not scan
// ports, enumerate the filesystem, read credentials, or execute anything.
func Defaults() []Endpoint {
	return []Endpoint{
		{core.KindHermes, "http://127.0.0.1:9119"},
		{core.KindHerdrTUI, herdrtui.Discover()},
		{core.KindHerdrCore, herdrcore.Discover()},
	}
}

// Normalize accepts only credential-free local addresses. Exact endpoints are
// deduplicated, not inferred service identities. Different aliases stay separate.
func Normalize(e Endpoint) (Endpoint, bool) {
	e.Addr = strings.TrimSpace(e.Addr)
	switch e.Kind {
	case core.KindHermes:
		if e.Addr == "" {
			e.Addr = "http://127.0.0.1:9119"
		}
		u, err := url.Parse(e.Addr)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return Endpoint{}, false
		}
		host := u.Hostname()
		if host != "localhost" {
			ip := net.ParseIP(host)
			if ip == nil || !ip.IsLoopback() {
				return Endpoint{}, false
			}
		}
		// Pin localhost instead of resolving through user DNS/hosts configuration.
		if host == "localhost" {
			host = "127.0.0.1"
		}
		port := u.Port()
		if port == "" {
			if u.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		u.Host = net.JoinHostPort(host, port)
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawPath = ""
		e.Addr = u.String()
	case core.KindHerdrTUI, core.KindHerdrCore:
		if !filepath.IsAbs(e.Addr) {
			return Endpoint{}, false
		}
		e.Addr = filepath.Clean(e.Addr)
	default:
		return Endpoint{}, false
	}
	return e, true
}

func Key(e Endpoint) string {
	n, ok := Normalize(e)
	if !ok {
		return ""
	}
	return string(n.Kind) + "\x00" + n.Addr
}

// Scan is one bounded pass. Cancel aborts all network work; no background scan
// remains. Results contain no raw errors, response bodies or credentials.
func Scan(ctx context.Context, endpoints []Endpoint) []Result {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	seen := map[string]bool{}
	var out []Result
	for i, e := range endpoints {
		if i >= MaxEndpoints || ctx.Err() != nil {
			break
		}
		e, ok := Normalize(e)
		key := Key(e)
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		probeCtx, done := context.WithTimeout(ctx, 750*time.Millisecond)
		state := probe(probeCtx, e)
		done()
		out = append(out, Result{Endpoint: e, State: state})
	}
	return out
}

func probe(ctx context.Context, e Endpoint) State {
	if e.Kind != core.KindHermes {
		// A socket's presence is not a health check. A zero-payload connection
		// distinguishes a live listener from a stale socket without listing panes.
		st, err := os.Lstat(e.Addr)
		if err != nil || st.Mode()&os.ModeSocket == 0 {
			return Unavailable
		}
		conn, err := (&net.Dialer{}).DialContext(ctx, "unix", e.Addr)
		if err != nil {
			return Unavailable
		}
		conn.Close()
		return Reachable
	}
	tr := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{}).DialContext}
	defer tr.CloseIdleConnections()
	cl := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, e.Addr+"/api/health", nil)
	if err != nil {
		return Unavailable
	}
	res, err := cl.Do(req)
	if err != nil {
		return Unavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return AuthRequired
	case http.StatusForbidden:
		return Denied
	case http.StatusOK:
		var h struct {
			OK           bool `json:"ok"`
			AuthRequired bool `json:"auth_required"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 16<<10)).Decode(&h) != nil || !h.OK {
			return Unrecognized
		}
		if h.AuthRequired {
			return AuthRequired
		}
		return Reachable
	default:
		return Unrecognized
	}
}
