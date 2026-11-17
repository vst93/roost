package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/vst93/roost/internal/herdrcore/hctest"
)

// --- discovery -----------------------------------------------------------

func TestDiscoverExplicitSocketWins(t *testing.T) {
	t.Setenv(EnvSocket, "/tmp/explicit.sock")
	t.Setenv(EnvSession, "ignored")
	t.Setenv(EnvRuntime, "/tmp/ignored-runtime")

	ep, err := Discover()
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != "/tmp/explicit.sock" || ep.Source != EnvSocket || !ep.Explicit {
		t.Fatalf("endpoint = %+v, want HC_SOCKET explicit", ep)
	}
}

func TestDiscoverRuntimeDirSession(t *testing.T) {
	dir := t.TempDir()
	core := filepath.Join(dir, "herdr-core")
	if err := os.MkdirAll(core, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(core, "work.sock")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvSocket, "")
	t.Setenv(EnvRuntime, dir)
	t.Setenv(EnvSession, "work")

	ep, err := Discover()
	if err != nil {
		t.Fatalf("Discover: %v", err)
	}
	if ep.Path != path || ep.Session != "work" || ep.Source != EnvRuntime || ep.Explicit {
		t.Fatalf("endpoint = %+v, want %s from XDG_RUNTIME_DIR", ep, path)
	}
}

// A core that is not running is a normal state, and the error has to name the
// path it looked at and the command that fixes it — otherwise "it did not work"
// is the whole message a person gets.
func TestDiscoverMissingSocketNamesThePathAndTheFix(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvSocket, "")
	t.Setenv(EnvRuntime, dir)
	t.Setenv(EnvSession, "")

	_, err := Discover()
	if err == nil {
		t.Fatal("Discover: want ErrUnavailable, got nil")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error %v is not ErrUnavailable", err)
	}
	want := filepath.Join(dir, "herdr-core", "default.sock")
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("error %q does not name %s", err, want)
	}
	if !strings.Contains(err.Error(), "hc server start") {
		t.Fatalf("error %q does not name the fix", err)
	}
}

// --- client --------------------------------------------------------------

func TestClientCallDecodesResult(t *testing.T) {
	f := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		if method != "hello" {
			return nil, &hctest.Error{Code: -32601, Message: "unknown method"}
		}
		return map[string]any{"version": "0.1.21"}, nil
	})
	c := NewClient(f.Path)
	defer c.Close()

	var out struct {
		Version string `json:"version"`
	}
	if err := c.Call(context.Background(), "hello", map[string]any{}, &out); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if out.Version != "0.1.21" {
		t.Fatalf("version = %q", out.Version)
	}
	frames := f.Frames()
	if len(frames) != 1 {
		t.Fatalf("frames = %d, want 1", len(frames))
	}
	// The `jsonrpc` member is required by OpenRPC and present in every frame the
	// core itself sends; a request without it is accepted by the core but is not
	// a well-formed OpenRPC request.
	if !strings.Contains(frames[0], `"jsonrpc":"2.0"`) {
		t.Fatalf("frame %s has no jsonrpc member", frames[0])
	}
}

// The core multiplexes: two calls in flight on one connection must each get
// their own answer, whatever order the core replies in.
func TestClientMultiplexesOutOfOrder(t *testing.T) {
	release := make(chan struct{})
	f := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		if method == "slow" {
			<-release
			return map[string]any{"who": "slow"}, nil
		}
		return map[string]any{"who": "fast"}, nil
	})
	c := NewClient(f.Path)
	defer c.Close()

	type answer struct {
		who string
		err error
	}
	slow := make(chan answer, 1)
	go func() {
		var out struct {
			Who string `json:"who"`
		}
		err := c.Call(context.Background(), "slow", map[string]any{}, &out)
		slow <- answer{out.Who, err}
	}()
	// Give the slow call time to be in flight, then let the fast one through and
	// release the slow one only after the fast answer arrived.
	time.Sleep(50 * time.Millisecond)
	var fast struct {
		Who string `json:"who"`
	}
	if err := c.Call(context.Background(), "fast", map[string]any{}, &fast); err != nil {
		t.Fatalf("fast call: %v", err)
	}
	if fast.Who != "fast" {
		t.Fatalf("fast call got %q", fast.Who)
	}
	close(release)
	got := <-slow
	if got.err != nil {
		t.Fatalf("slow call: %v", got.err)
	}
	if got.who != "slow" {
		t.Fatalf("slow call got %q (answers crossed)", got.who)
	}
}

// A refused call is *not* a transport failure: the core answered "no", and the
// caller must see the core's own kind and hint, because that is the actionable
// half ("see `hc ls --all`").
func TestClientRPCErrorKeepsKindAndHint(t *testing.T) {
	f := hctest.Start(t, func(method string, params json.RawMessage) (any, *hctest.Error) {
		return nil, &hctest.Error{
			Code:    -32000,
			Message: `no terminal "nope"`,
			Kind:    "not_found",
			Hint:    "see `hc ls --all`",
		}
	})
	c := NewClient(f.Path)
	defer c.Close()

	err := c.Call(context.Background(), "terminal.get", map[string]any{"terminal": "nope"}, nil)
	if err == nil {
		t.Fatal("want error, got nil")
	}
	if errors.Is(err, ErrUnavailable) {
		t.Fatalf("RPC error %v was reported as a transport failure", err)
	}
	if KindOf(err) != "not_found" {
		t.Fatalf("kind = %q", KindOf(err))
	}
	if HintOf(err) != "see `hc ls --all`" {
		t.Fatalf("hint = %q", HintOf(err))
	}
	if !strings.Contains(err.Error(), `no terminal "nope"`) {
		t.Fatalf("error %q lost the core's message", err)
	}
}

// A core that is not there must be ErrUnavailable, not an RPC error: the caller
// turns that into "start it with hc server start", and it must not be confused
// with "the core said no".
func TestClientDialFailureIsUnavailable(t *testing.T) {
	c := NewClient(hctest.ErrNoSocket(t))
	defer c.Close()
	err := c.Call(context.Background(), "hello", map[string]any{}, nil)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error %v is not ErrUnavailable", err)
	}
}

// A connection that dies mid-call must fail the waiting caller instead of
// hanging until the timeout: a closed socket is an answer.
func TestClientConnectionCloseFailsPendingCall(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "core.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		buf := make([]byte, 256)
		_, _ = nc.Read(buf) // read the request, answer nothing, hang up
		_ = nc.Close()
	}()

	c := NewClient(path)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	start := time.Now()
	err = c.Call(ctx, "hello", map[string]any{}, nil)
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("error %v is not ErrUnavailable", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("call took %s: it waited for the deadline instead of the close", elapsed)
	}
}

// One client keeps working after the core hangs up between calls (a core
// restart, a holder handover): the next call redials.
func TestClientRedialsAfterClose(t *testing.T) {
	var mu sync.Mutex
	conns := 0
	dir := t.TempDir()
	path := filepath.Join(dir, "core.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns++
			mu.Unlock()
			go func(nc net.Conn) {
				sc := bufio.NewScanner(nc)
				for sc.Scan() {
					var req struct {
						ID string `json:"id"`
					}
					_ = json.Unmarshal(sc.Bytes(), &req)
					frame, _ := json.Marshal(map[string]any{
						"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"version": "0.1.21"},
					})
					_, _ = nc.Write(append(frame, '\n'))
				}
			}(nc)
		}
	}()

	c := NewClient(path)
	defer c.Close()
	for i := 0; i < 2; i++ {
		var out struct {
			Version string `json:"version"`
		}
		if err := c.Call(context.Background(), "hello", map[string]any{}, &out); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if out.Version != "0.1.21" {
			t.Fatalf("call %d: version %q", i, out.Version)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if conns != 1 {
		t.Fatalf("connections = %d, want 1 (the client must reuse a live connection)", conns)
	}
}
