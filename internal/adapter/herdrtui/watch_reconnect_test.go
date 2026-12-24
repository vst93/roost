package herdrtui

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

// watchReconnectServer scripts the first events.subscribe stream to break and
// serves the re-list before the next subscription.
func watchReconnectServer(t *testing.T, breakFrame map[string]any, paneText *atomic.Value) (string, *[]string, *sync.Mutex, *atomic.Int32) {
	t.Helper()
	dir, err := os.MkdirTemp("", "hr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	socket := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var (
		mu       sync.Mutex
		methods  []string
		subCalls atomic.Int32
	)
	record := func(method string) {
		if method != "pane.list" && method != "events.subscribe" {
			return
		}
		mu.Lock()
		methods = append(methods, method)
		mu.Unlock()
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				rd := bufio.NewReader(conn)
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
				record(req.Method)
				switch req.Method {
				case "pane.list":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"panes": []map[string]any{{
						"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "terminal_id": "term1",
						"agent": "pi", "agent_status": "idle", "terminal_title": "Pi",
						"agent_session": map[string]any{"source": "herdr:pi", "agent": "pi", "kind": "path", "value": "/tmp/none.jsonl"},
					}}}})
				case "workspace.list":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"workspaces": []map[string]any{{"workspace_id": "w1", "label": "Work", "number": 1}}}})
				case "tab.list":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"tabs": []map[string]any{{"tab_id": "w1:t1", "label": "Main", "number": 1}}}})
				case "pane.read":
					text := ""
					if paneText != nil {
						text, _ = paneText.Load().(string)
					}
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"read": map[string]any{
						"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "format": "text", "text": text,
					}}})
				case "events.subscribe":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"type": "subscription_started"}})
					if subCalls.Add(1) == 1 {
						if breakFrame != nil {
							writeJSONLine(conn, breakFrame)
						}
						return
					}
					_, _ = rd.ReadBytes('\n')
				}
			}(conn)
		}
	}()
	return socket, &methods, &mu, &subCalls
}

// A broken events.subscribe stream (lost events, topology change, or a
// transport error) must re-list once and clear its derived caches before it
// subscribes again.
func TestWatchRelistsAndClearsCachesAfterStreamBreak(t *testing.T) {
	for _, tc := range []struct {
		name   string
		break_ map[string]any
	}{
		{"events lost", map[string]any{"error": map[string]any{"code": "events_lost", "message": "lost"}}},
		{"topology changed", map[string]any{"event": "pane.created", "data": map[string]any{}}},
		{"stream closed", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := &atomic.Value{}
			text.Store("initial screen")
			socket, methods, mu, subs := watchReconnectServer(t, tc.break_, text)
			a := New(Config{Socket: socket, SourceID: "src"})
			defer a.Close()
			if _, err := a.List(context.Background()); err != nil {
				t.Fatal(err)
			}
			if screen, err := a.ReadScreen(context.Background(), "w1:p1"); err != nil || screen.Text != "initial screen" {
				t.Fatalf("initial screen = %q, %v", screen.Text, err)
			}
			// Within the switch cache TTL the cached screen would hide this
			// change; only clearing the cache on the stream break reveals it.
			text.Store("fresh after reconnect")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			notices := make(chan core.Notice, 16)
			done := make(chan error, 1)
			go func() { done <- a.Watch(ctx, func(n core.Notice) { notices <- n }) }()
			deadline := time.Now().Add(4 * time.Second)
			for subs.Load() < 2 {
				if time.Now().After(deadline) {
					t.Fatal("Watch did not re-subscribe after the stream break")
				}
				time.Sleep(5 * time.Millisecond)
			}
			mu.Lock()
			got := append([]string(nil), (*methods)...)
			mu.Unlock()
			want := []string{"pane.list", "events.subscribe", "pane.list", "events.subscribe"}
			if len(got) != len(want) {
				t.Fatalf("method order = %v, want %v", got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("method order = %v, want %v", got, want)
				}
			}
			if screen, err := a.ReadScreen(context.Background(), "w1:p1"); err != nil || screen.Text != "fresh after reconnect" {
				t.Fatalf("screen after re-subscribe = %q, %v (cache survived the stream break?)", screen.Text, err)
			}
			cancel()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("Watch did not stop after cancellation")
			}
		})
	}
}
