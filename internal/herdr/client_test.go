package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// --- fake herdr server ---------------------------------------------------

// fakeOpts configures the stand-in server. The default (all false) mimics herdr
// 0.9.5: answer one frame, then close the connection.
type fakeOpts struct {
	// keepOpen leaves the connection open after answering, so a client can send
	// more frames on it (the multiplexing shape).
	keepOpen bool
	// silent reads frames and answers nothing (timeout test).
	silent bool
	// closeNoReply reads one frame and closes without answering (a connection
	// that dies before the request is served).
	closeNoReply bool
}

// fakeServer speaks the measured wire protocol: newline-delimited JSON-RPC 2.0,
// one frame per line, no outer envelope (docs/M6-H2.md §2).
type fakeServer struct {
	path   string
	opts   fakeOpts
	handle func(method string, params json.RawMessage) (any, *RPCError)

	mu     sync.Mutex
	frames []string
	conns  []net.Conn
}

func startFakeServer(t *testing.T, opts fakeOpts, handle func(method string, params json.RawMessage) (any, *RPCError)) *fakeServer {
	t.Helper()
	dir, err := os.MkdirTemp("", "hsock")
	if err != nil {
		t.Fatalf("mkdir temp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}

	s := &fakeServer{path: path, opts: opts, handle: handle}
	var wg sync.WaitGroup
	go func() {
		for {
			nc, err := ln.Accept()
			if err != nil {
				return
			}
			s.track(nc)
			wg.Add(1)
			go func(nc net.Conn) {
				defer wg.Done()
				defer nc.Close()
				br := bufio.NewReader(nc)
				for {
					line, readErr := br.ReadBytes('\n')
					if len(line) > 0 {
						s.record(strings.TrimSpace(string(line)))
						if s.opts.closeNoReply {
							return
						}
						s.reply(nc, line)
					}
					if readErr != nil || !s.opts.keepOpen {
						return
					}
				}
			}(nc)
		}
	}()
	t.Cleanup(func() {
		ln.Close()
		s.closeAll() // a keepOpen connection would otherwise outlive the test
		wg.Wait()
	})
	return s
}

func (s *fakeServer) track(nc net.Conn) {
	s.mu.Lock()
	s.conns = append(s.conns, nc)
	s.mu.Unlock()
}

func (s *fakeServer) closeAll() {
	s.mu.Lock()
	conns := s.conns
	s.conns = nil
	s.mu.Unlock()
	for _, nc := range conns {
		_ = nc.Close()
	}
}

func (s *fakeServer) reply(nc net.Conn, line []byte) {
	if s.opts.silent {
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	_ = json.Unmarshal(line, &req)
	// The id must be a JSON string. herdr rejects an integer id with an empty-id
	// error frame; so does the fake, so a regression in the client fails here
	// instead of passing with a shape the real server refuses.
	var id string
	if err := json.Unmarshal(req.ID, &id); err != nil {
		id = ""
		req.Method = ""
	}
	var (
		result any
		rerr   *RPCError
	)
	if id == "" && req.Method == "" {
		rerr = &RPCError{Code: "invalid_request", Message: "invalid request: invalid type: expected a string"}
	} else {
		result, rerr = s.handle(req.Method, req.Params)
	}
	frame := map[string]any{"id": id}
	if rerr != nil {
		frame["error"] = rerr
	} else {
		frame["result"] = result
	}
	out, err := json.Marshal(frame)
	if err != nil {
		return
	}
	_, _ = nc.Write(append(out, '\n'))
}

func (s *fakeServer) record(frame string) {
	s.mu.Lock()
	s.frames = append(s.frames, frame)
	s.mu.Unlock()
}

func (s *fakeServer) seen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.frames))
	copy(out, s.frames)
	return out
}

// --- tests ---------------------------------------------------------------

// The id must be a JSON string: herdr rejects an integer id, and the fake
// rejects it the same way, so a regression fails here.
func TestClientStringID(t *testing.T) {
	srv := startFakeServer(t, fakeOpts{}, func(method string, params json.RawMessage) (any, *RPCError) {
		return map[string]any{"type": "agent_list", "agents": []any{}}, nil
	})

	c := NewClient(srv.path)
	var out struct {
		Type string `json:"type"`
	}
	if err := c.Call(context.Background(), "agent.list", struct{}{}, &out); err != nil {
		t.Fatalf("Call: %v", err)
	}
	if out.Type != "agent_list" {
		t.Fatalf("result not decoded: %+v", out)
	}

	frames := srv.seen()
	if len(frames) != 1 {
		t.Fatalf("want 1 frame, got %d: %v", len(frames), frames)
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal([]byte(frames[0]), &req); err != nil {
		t.Fatalf("frame is not JSON: %v (%s)", err, frames[0])
	}
	if !strings.HasPrefix(strings.TrimSpace(string(req.ID)), `"`) {
		t.Fatalf("id must be a JSON string, got %s", req.ID)
	}
	if req.Method != "agent.list" {
		t.Fatalf("method = %q", req.Method)
	}
	if strings.TrimSpace(string(req.Params)) != "{}" {
		t.Fatalf("params = %s, want {}", req.Params)
	}
}

// Two calls in flight at once must not read each other's result, and their ids
// must stay distinct.
func TestClientConcurrentNoCrosstalk(t *testing.T) {
	srv := startFakeServer(t, fakeOpts{keepOpen: true}, func(method string, params json.RawMessage) (any, *RPCError) {
		var p struct {
			N int `json:"n"`
		}
		_ = json.Unmarshal(params, &p)
		return map[string]any{"method": method, "n": p.N}, nil
	})

	c := NewClient(srv.path)
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var out struct {
				Method string `json:"method"`
				N      int    `json:"n"`
			}
			errs[i] = c.Call(context.Background(), fmt.Sprintf("m%d", i), map[string]any{"n": i}, &out)
			if errs[i] != nil {
				return
			}
			if out.Method != fmt.Sprintf("m%d", i) || out.N != i {
				errs[i] = fmt.Errorf("call %d got %+v (crossed wires)", i, out)
			}
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
	}

	ids := map[string]bool{}
	for _, frame := range srv.seen() {
		var req struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal([]byte(frame), &req); err != nil {
			t.Fatalf("bad frame %s: %v", frame, err)
		}
		if !strings.HasPrefix(strings.TrimSpace(string(req.ID)), `"`) {
			t.Fatalf("non-string id: %s", req.ID)
		}
		if ids[string(req.ID)] {
			t.Fatalf("duplicate id %s", req.ID)
		}
		ids[string(req.ID)] = true
	}
	if len(ids) != n {
		t.Fatalf("want %d distinct ids, got %d", n, len(ids))
	}
}

// An error frame becomes a Go error carrying herdr's code and message.
func TestClientErrorResponse(t *testing.T) {
	srv := startFakeServer(t, fakeOpts{}, func(method string, params json.RawMessage) (any, *RPCError) {
		return nil, &RPCError{Code: "agent_blocked", Message: "agent is blocked"}
	})
	c := NewClient(srv.path)

	err := c.Call(context.Background(), "agent.prompt", struct{}{}, nil)
	if err == nil {
		t.Fatal("want an error")
	}
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("error is not an *RPCError: %T %v", err, err)
	}
	if rpcErr.Code != "agent_blocked" || rpcErr.Message != "agent is blocked" {
		t.Fatalf("rpc error = %+v", rpcErr)
	}
	// An RPC error is not a transport failure: callers must not fall back to the
	// CLI for it (the CLI talks to the same server).
	if errors.Is(err, ErrUnavailable) {
		t.Fatalf("RPC error must not look like an unavailable socket: %v", err)
	}
}

// A numeric error code from another build still decodes.
func TestClientNumericErrorCode(t *testing.T) {
	var code Code
	if err := json.Unmarshal([]byte(`-32601`), &code); err != nil {
		t.Fatalf("numeric code: %v", err)
	}
	if code != "-32601" {
		t.Fatalf("code = %q", code)
	}
	if err := json.Unmarshal([]byte(`"invalid_request"`), &code); err != nil || code != "invalid_request" {
		t.Fatalf("string code: %v %q", err, code)
	}
}

// A server that accepts the frame and never answers must not hang the caller.
func TestClientTimeout(t *testing.T) {
	srv := startFakeServer(t, fakeOpts{silent: true, keepOpen: true}, func(method string, params json.RawMessage) (any, *RPCError) {
		return map[string]any{}, nil
	})

	c := NewClient(srv.path)
	defer c.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := c.Call(ctx, "agent.list", struct{}{}, nil)
	if err == nil {
		t.Fatal("want a timeout error")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want DeadlineExceeded, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}
}

// herdr closes the connection after every response; the client must reconnect
// transparently instead of handing back a dead socket.
func TestClientReconnectsAfterServerClose(t *testing.T) {
	var calls int
	srv := startFakeServer(t, fakeOpts{}, func(method string, params json.RawMessage) (any, *RPCError) {
		calls++
		return map[string]any{"n": calls}, nil
	})

	c := NewClient(srv.path)
	for i := 1; i <= 3; i++ {
		var out struct {
			N int `json:"n"`
		}
		if err := c.Call(context.Background(), "agent.list", struct{}{}, &out); err != nil {
			t.Fatalf("call %d: %v", i, err)
		}
		if out.N != i {
			t.Fatalf("call %d got n=%d", i, out.N)
		}
	}
}

// A read that dies before a response is retried once; CallOnce is not, because
// retrying `agent.prompt` would type the text into the pane twice.
func TestClientCallOnceDoesNotRetry(t *testing.T) {
	srv := startFakeServer(t, fakeOpts{closeNoReply: true}, func(method string, params json.RawMessage) (any, *RPCError) {
		return map[string]any{}, nil
	})

	once := NewClient(srv.path)
	once.Timeout = 200 * time.Millisecond
	if err := once.CallOnce(context.Background(), "agent.prompt", struct{}{}, nil); err == nil {
		t.Fatal("want an error")
	}
	if got := len(srv.seen()); got != 1 {
		t.Fatalf("CallOnce sent %d frames, want 1 (a prompt must never be doubled)", got)
	}

	// The same failure through Call is retried exactly once.
	re := NewClient(srv.path)
	re.Timeout = 200 * time.Millisecond
	if err := re.Call(context.Background(), "agent.list", struct{}{}, nil); err == nil {
		t.Fatal("want an error")
	}
	if got := len(srv.seen()); got != 3 {
		t.Fatalf("Call should have retried once (1 + 2 frames), got %d", got)
	}
}

// herdr answers an unparseable request with an empty id; with one request in
// flight that frame must still reach the caller instead of timing out.
func TestClientUnattributedError(t *testing.T) {
	dir, err := os.MkdirTemp("", "hsock")
	if err != nil {
		t.Fatalf("temp: %v", err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "h.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	go func() {
		nc, err := ln.Accept()
		if err != nil {
			return
		}
		defer nc.Close()
		_, _ = bufio.NewReader(nc).ReadBytes('\n')
		_, _ = nc.Write([]byte(`{"id":"","error":{"code":"invalid_request","message":"invalid type: integer"}}` + "\n"))
	}()

	c := NewClient(path)
	err = c.Call(context.Background(), "agent.list", struct{}{}, nil)
	var rpcErr *RPCError
	if !errors.As(err, &rpcErr) {
		t.Fatalf("want the server's own error, got %v", err)
	}
	if rpcErr.Code != "invalid_request" {
		t.Fatalf("code = %q", rpcErr.Code)
	}
}

// No server: ErrUnavailable, so the adapter can fall back to the CLI.
func TestClientUnavailable(t *testing.T) {
	c := NewClient(filepath.Join(t.TempDir(), "no.sock"))
	err := c.Call(context.Background(), "agent.list", struct{}{}, nil)
	if err == nil {
		t.Fatal("want an error")
	}
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("want ErrUnavailable, got %v", err)
	}
}
