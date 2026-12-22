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

// sessionWatchServer serves a pane.list whose agent session path a test can
// replace, and pushes one scripted watch event after subscribing.
func sessionWatchServer(t *testing.T, initialPath string, event func(path string) map[string]any, paneRead string) (string, *atomic.Value) {
	t.Helper()
	path := &atomic.Value{}
	path.Store(initialPath)
	dir := t.TempDir()
	socket := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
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
				cur := path.Load().(string)
				switch req.Method {
				case "pane.list":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"panes": []map[string]any{{
						"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "terminal_id": "term1",
						"agent": "pi", "agent_status": "working",
						"agent_session": map[string]any{"source": "herdr:pi", "agent": "pi", "kind": "path", "value": cur},
					}}}})
				case "pane.read":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"read": map[string]any{
						"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "format": "text", "text": paneRead,
					}}})
				case "workspace.list":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"workspaces": []map[string]any{{"workspace_id": "w1", "label": "Work", "number": 1}}}})
				case "tab.list":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"tabs": []map[string]any{{"tab_id": "w1:t1", "label": "Main", "number": 1}}}})
				case "events.subscribe":
					writeJSONLine(conn, map[string]any{"id": req.ID, "result": map[string]any{"type": "subscription_started"}})
					data := event(cur)
					if data != nil {
						writeJSONLine(conn, data)
					}
					_, _ = rd.ReadBytes('\n')
				}
			}(conn)
		}
	}()
	return socket, path
}

func waitNotice(t *testing.T, ch <-chan core.Notice, match func(core.Notice) bool) core.Notice {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case n := <-ch:
			if match(n) {
				return n
			}
		case <-deadline:
			t.Fatal("timed out waiting for notice")
		}
	}
}

// A pane.updated event that names a new session file must be reported as a
// transcript change and invalidate the old file path, so the window reloads
// the new conversation instead of the old one.
func TestPaneUpdatedWithNewSessionPathReloadsTheConversation(t *testing.T) {
	const oldPath = "/remote/old-session.jsonl"
	const newPath = "/remote/new-session.jsonl"
	socket, current := sessionWatchServer(t, oldPath, func(string) map[string]any {
		return map[string]any{
			"event": "pane.updated",
			"data": map[string]any{"pane": map[string]any{
				"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "terminal_id": "term1",
				"agent": "pi", "agent_status": "working",
				"agent_session": map[string]any{"source": "herdr:pi", "agent": "pi", "kind": "path", "value": newPath},
			}},
		}
	}, "new conversation screen")
	a := New(Config{Socket: socket, SourceID: "tui"})
	defer a.Close()
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	if a.files["w1:p1"] != oldPath {
		a.mu.Unlock()
		t.Fatalf("initial pane file = %q, want old path", oldPath)
	}
	a.mu.Unlock()
	notices := make(chan core.Notice, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Watch(ctx, func(n core.Notice) { notices <- n }) }()
	n := waitNotice(t, notices, func(n core.Notice) bool { return n.TranscriptChanged && n.Session == "w1:p1" })
	if n.AgentSession == nil || n.AgentSession.Value != newPath {
		t.Fatalf("notice session reference = %+v, want %q", n.AgentSession, newPath)
	}
	// The old path is no longer trusted: reading the transcript resolves the
	// pane's fresh session reference before saying anything.
	current.Store(newPath)
	a.mu.Lock()
	stale := a.files["w1:p1"]
	a.mu.Unlock()
	if stale != "" {
		t.Fatalf("cached session file %q survived a reference change", stale)
	}
	page, err := a.TranscriptPage(context.Background(), "w1:p1", "", 200)
	if err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	resolved := a.files["w1:p1"]
	a.mu.Unlock()
	if resolved != newPath {
		t.Fatalf("resolved session file = %q, want %q", resolved, newPath)
	}
	if len(page.Events) == 0 || page.Events[0].Text != "new conversation screen" {
		t.Fatalf("transcript after session change = %+v", page.Events)
	}
	cancel()
	<-done
}

// herdr does not always emit pane.updated when an agent replaces its session
// file; a status event is the remaining prompt. It must forget the cached file
// path so the reload discovers the new session instead of replaying the old
// conversation.
func TestStatusEventForgetsTheCachedSessionPath(t *testing.T) {
	const oldPath = "/remote/old-session.jsonl"
	const newPath = "/remote/new-session.jsonl"
	socket, current := sessionWatchServer(t, oldPath, func(string) map[string]any {
		return map[string]any{
			"event": "pane.agent_status_changed",
			"data":  map[string]any{"pane_id": "w1:p1", "workspace_id": "w1", "agent_status": "blocked"},
		}
	}, "new conversation screen")
	a := New(Config{Socket: socket, SourceID: "tui"})
	defer a.Close()
	if _, err := a.List(context.Background()); err != nil {
		t.Fatal(err)
	}
	notices := make(chan core.Notice, 4)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Watch(ctx, func(n core.Notice) { notices <- n }) }()
	waitNotice(t, notices, func(n core.Notice) bool { return n.Session == "w1:p1" && n.Status == core.StatusBlocked })
	a.mu.Lock()
	stale := a.files["w1:p1"]
	a.mu.Unlock()
	if stale != "" {
		t.Fatalf("status event left cached session file %q in place", stale)
	}
	current.Store(newPath)
	reader, resolved := a.historyReader(context.Background(), "w1:p1")
	if reader == nil || resolved != newPath {
		t.Fatalf("historyReader = %v, %q; want session %q", reader, resolved, newPath)
	}
	cancel()
	<-done
}
