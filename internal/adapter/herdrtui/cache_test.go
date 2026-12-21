package herdrtui

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// workspace.list and tab.list are metadata polls, not per-status reads: a
// caching layer keeps a periodic List to one pane.list over SSH or a relay.
func TestListCachesWorkspaceAndTabLabels(t *testing.T) {
	var wsCalls, tabCalls atomic.Int32
	path := fakeHerdrSocket(t, func(method string, _ json.RawMessage) any {
		switch method {
		case "pane.list":
			return map[string]any{"panes": []map[string]any{{
				"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "agent": "pi",
			}}}
		case "workspace.list":
			wsCalls.Add(1)
			return map[string]any{"workspaces": []map[string]any{{"workspace_id": "w1", "label": "Work", "number": 1}}}
		case "tab.list":
			tabCalls.Add(1)
			return map[string]any{"tabs": []map[string]any{{"tab_id": "w1:t1", "label": "Main", "number": 1}}}
		}
		return nil
	})
	a := New(Config{Socket: path, SourceID: "src"})
	defer a.Close()
	first, err := a.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].WorkspaceLabel != "Work" || first[0].TabLabel != "Main" {
		t.Fatalf("first list = %+v", first)
	}
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if wsCalls.Load() != 1 || tabCalls.Load() != 1 {
		t.Fatalf("label calls = workspace %d, tab %d; want 1 each inside the cache window", wsCalls.Load(), tabCalls.Load())
	}
	a.invalidateLabels()
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if wsCalls.Load() != 2 || tabCalls.Load() != 2 {
		t.Fatalf("label calls after invalidation = workspace %d, tab %d; want 2 each", wsCalls.Load(), tabCalls.Load())
	}
}

// watchServer serves pane.list plus a long-lived empty event subscription, and
// counts pane.list calls so a test can assert Watch does not re-list at once.
func watchServer(t *testing.T, panes []map[string]any) (string, *atomic.Int32, chan struct{}) {
	t.Helper()
	var paneLists atomic.Int32
	subscribed := make(chan struct{}, 1)
	dir := t.TempDir()
	path := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				rd := bufio.NewReader(c)
				line, err := rd.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID     string `json:"id"`
					Method string `json:"method"`
				}
				if json.Unmarshal(line, &req) != nil {
					return
				}
				switch req.Method {
				case "pane.list":
					paneLists.Add(1)
					out, _ := json.Marshal(map[string]any{"id": req.ID, "result": map[string]any{"panes": panes}})
					_, _ = c.Write(append(out, '\n'))
				case "workspace.list":
					out, _ := json.Marshal(map[string]any{"id": req.ID, "result": map[string]any{"workspaces": []any{}}})
					_, _ = c.Write(append(out, '\n'))
				case "tab.list":
					out, _ := json.Marshal(map[string]any{"id": req.ID, "result": map[string]any{"tabs": []any{}}})
					_, _ = c.Write(append(out, '\n'))
				case "events.subscribe":
					out, _ := json.Marshal(map[string]any{"id": req.ID, "result": map[string]any{"type": "subscription_started"}})
					_, _ = c.Write(append(out, '\n'))
					select {
					case subscribed <- struct{}{}:
					default:
					}
					_, _ = rd.ReadBytes('\n')
				}
			}(c)
		}
	}()
	return path, &paneLists, subscribed
}

// The client lists before starting Watch; Watch must not spend a second full
// pane list right away.
func TestWatchReusesARecentList(t *testing.T) {
	sock, paneLists, subscribed := watchServer(t, []map[string]any{{"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "agent": "pi", "agent_status": "idle"}})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	if paneLists.Load() != 1 {
		t.Fatalf("setup pane.list = %d, want 1", paneLists.Load())
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Watch(ctx, func(core.Notice) {}) }()
	select {
	case <-subscribed:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("Watch never subscribed")
	}
	if got := paneLists.Load(); got != 1 {
		cancel()
		t.Fatalf("Watch listed panes again right after List: pane.list = %d, want 1", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not stop after cancellation")
	}
}

// With no agent panes open, Watch subscribes to topology events instead of
// re-listing the runtime every second.
func TestWatchWithNoAgentPanesSubscribesInsteadOfPolling(t *testing.T) {
	sock, paneLists, subscribed := watchServer(t, []map[string]any{})
	a := New(Config{Socket: sock, SourceID: "src"})
	defer a.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Watch(ctx, func(core.Notice) {}) }()
	select {
	case <-subscribed:
	case <-time.After(2 * time.Second):
		cancel()
		t.Fatal("Watch never subscribed with no panes")
	}
	time.Sleep(150 * time.Millisecond)
	if got := paneLists.Load(); got != 1 {
		cancel()
		t.Fatalf("Watch listed %d times while idle with no panes, want 1", got)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not stop after cancellation")
	}
}

// Once a relayed herdr connection is observed closing after each answer, the
// pool stops reusing dead sockets, so the next request spends one dial rather
// than a failed write plus a retry.
func TestPoolStopsReusingServerClosedConnections(t *testing.T) {
	dials := 0
	p := newPool("herdr.sock", func(context.Context) (net.Conn, error) {
		dials++
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			rd := bufio.NewReader(server)
			line, err := rd.ReadBytes('\n')
			if err != nil {
				return
			}
			var req struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal(line, &req)
			out, _ := json.Marshal(map[string]any{"id": req.ID, "result": map[string]any{"panes": []any{}}})
			_, _ = server.Write(append(out, '\n'))
		}()
		return client, nil
	})
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		var out struct{ Panes []any }
		if err := p.call(ctx, "pane.list", struct{}{}, &out); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	if dials != 3 {
		t.Fatalf("dials = %d for three calls, want 3 (one per call once the server-close pattern is known)", dials)
	}
}
