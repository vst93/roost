// Package hctest is a stand-in herdr-core for tests: newline-delimited JSON-RPC
// 2.0 over a unix socket, several requests multiplexed on one connection,
// answers in whatever order they finish.
//
// It is a normal (non-test) package so both the transport tests
// (internal/herdrcore) and the adapter tests (internal/agent/herdrcore) can use
// one fake instead of two that drift. Nothing in roost's build imports it.
//
// The wire shape it speaks is the one measured on hc 0.1.21
// (docs/M149-C1.md §2):
//
//	request   {"jsonrpc":"2.0","id":"r1","method":"terminal.list","params":{"all":false}}
//	response  {"jsonrpc":"2.0","id":"r1","result":{…}}
//	error     {"jsonrpc":"2.0","id":"r1","error":{"code":-32601,"message":"…",
//	                        "data":{"kind":"unknown_method","hint":"see `hc schema`"}}}
package hctest

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"
)

// Error is a refused call, in the core's own shape (message + data.kind/hint).
type Error struct {
	Code    int
	Message string
	Kind    string
	Hint    string
}

// Handler answers one method. A nil error is a result; a non-nil one is the
// core saying no.
type Handler func(method string, params json.RawMessage) (any, *Error)

// Stream marks a result that turns its connection into a notifications-only
// stream, the way `events.subscribe` does on a real core (SubscribeResult
// .channel is null in plain mode): the answer is written, and from then on the
// connection carries only frames the test pushes with Push.
type Stream struct {
	// Result is what the subscribe answer says ({"seq":…,"terminals":[…]}).
	Result any
}

// Core is one fake core listening on a unix socket.
type Core struct {
	// Path is the socket the fake listens on.
	Path string

	handle Handler

	mu      sync.Mutex
	frames  []string
	streams []net.Conn
	ln      net.Listener
}

// Start listens on a socket in the test's temp dir and serves until the test
// ends.
func Start(t *testing.T, handle Handler) *Core {
	t.Helper()
	path := t.TempDir() + "/core.sock"
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("hctest: listen unix: %v", err)
	}
	c := &Core{Path: path, handle: handle, ln: ln}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go c.serve(nc)
		}
	}()
	return c
}

// Frames returns every request line the fake received, in arrival order.
func (c *Core) Frames() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.frames...)
}

func (c *Core) serve(nc net.Conn) {
	var inflight sync.WaitGroup
	defer func() {
		inflight.Wait()
		_ = nc.Close()
	}()
	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		c.mu.Lock()
		c.frames = append(c.frames, line)
		c.mu.Unlock()

		var req struct {
			ID     string          `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		// Each request is answered on its own goroutine: the real core
		// multiplexes, and a fake that answered strictly in order would hide a
		// client that routes by position instead of by id.
		inflight.Add(1)
		go func(id, method string, params json.RawMessage) {
			defer inflight.Done()
			result, rerr := c.handle(method, params)
			if stream, ok := result.(Stream); ok {
				// Answer, then stop being a request/response connection: the
				// real core says so by handing back channel:null.
				out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": stream.Result})
				c.mu.Lock()
				_, _ = nc.Write(append(out, '\n'))
				c.streams = append(c.streams, nc)
				c.mu.Unlock()
				return
			}
			frame := map[string]any{"jsonrpc": "2.0", "id": id}
			if rerr != nil {
				frame["error"] = map[string]any{
					"code":    rerr.Code,
					"message": rerr.Message,
					"data":    map[string]any{"kind": rerr.Kind, "hint": rerr.Hint},
				}
			} else {
				frame["result"] = result
			}
			out, _ := json.Marshal(frame)
			c.mu.Lock()
			defer c.mu.Unlock()
			_, _ = nc.Write(append(out, '\n'))
		}(req.ID, req.Method, req.Params)
	}
}

// Push writes one notification to every streaming connection and reports how
// many it reached. A zero is "nothing subscribed yet", which a test can assert
// instead of waiting for a frame that will never come.
func (c *Core) Push(method string, params any) int {
	out, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, nc := range c.streams {
		if _, err := nc.Write(append(out, '\n')); err == nil {
			n++
		}
	}
	return n
}

// CloseStreams closes every streaming connection, which is what a core that
// died looks like from the client's side.
func (c *Core) CloseStreams() {
	c.mu.Lock()
	streams := c.streams
	c.streams = nil
	c.mu.Unlock()
	for _, nc := range streams {
		_ = nc.Close()
	}
}

// Streams reports how many connections turned into notification streams.
func (c *Core) Streams() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.streams)
}

// Silent listens and never answers: the caller is testing a deadline.
func Silent(t *testing.T) string {
	t.Helper()
	path := t.TempDir() + "/core.sock"
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("hctest: listen unix: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			go func(nc net.Conn) {
				buf := make([]byte, 256)
				_, _ = nc.Read(buf)
				_ = nc.Close()
			}(nc)
		}
	}()
	return path
}

// ErrNoSocket is a path nothing listens on.
func ErrNoSocket(t *testing.T) string {
	t.Helper()
	return t.TempDir() + "/nothing.sock"
}

// ErrClosed reports whether err is a plain closed-connection error. It exists so
// tests in other packages need no net import for that one check.
func ErrClosed(err error) bool {
	return err != nil && errors.Is(err, net.ErrClosed)
}
