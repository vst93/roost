package herdrtui

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/vst93/roost/internal/core"
)

func TestWatchConsumesHerdrAgentStatusEvents(t *testing.T) {
	dir := t.TempDir()
	socket := filepath.Join(dir, "herdr.sock")
	ln, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveWatchRequest(conn)
		}
	}()

	a := New(Config{Socket: socket, SourceID: "tui"})
	defer a.Close()
	notices := make(chan core.Notice, 1)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- a.Watch(ctx, func(n core.Notice) { notices <- n }) }()

	deadline := time.After(2 * time.Second)
	for {
		select {
		case n := <-notices:
			if n.Source != "tui" || n.Session != "w1:p1" {
				t.Fatalf("notice = %+v", n)
			}
			if n.Status == core.StatusBlocked {
				cancel()
				goto watched
			}
		case <-deadline:
			t.Fatal("timed out waiting for agent status event")
		}
	}
watched:
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Watch: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watch did not stop after cancellation")
	}
}

func serveWatchRequest(conn net.Conn) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	line, err := rd.ReadBytes('\n')
	if err != nil {
		return
	}
	var req struct {
		Method string `json:"method"`
	}
	if json.Unmarshal(line, &req) != nil {
		return
	}
	var result any
	switch req.Method {
	case "pane.list":
		result = map[string]any{"panes": []map[string]any{{
			"pane_id": "w1:p1", "workspace_id": "w1", "tab_id": "w1:t1", "terminal_id": "term1",
			"agent": "pi", "agent_status": "working", "terminal_title": "Pi",
		}}}
	case "workspace.list":
		result = map[string]any{"workspaces": []map[string]any{{"workspace_id": "w1", "label": "Work", "number": 1}}}
	case "tab.list":
		result = map[string]any{"tabs": []map[string]any{{"tab_id": "w1:t1", "label": "Main", "number": 1}}}
	case "events.subscribe":
		writeJSONLine(conn, map[string]any{"id": "roost:agent-status", "result": map[string]any{"type": "subscription_started"}})
		writeJSONLine(conn, map[string]any{
			"event": "pane.agent_status_changed",
			"data":  map[string]any{"pane_id": "w1:p1", "workspace_id": "w1", "agent_status": "blocked"},
		})
		_, _ = rd.ReadBytes('\n')
		return
	default:
		writeJSONLine(conn, map[string]any{"id": "r", "error": map[string]any{"code": "unknown_method", "message": req.Method}})
		return
	}
	writeJSONLine(conn, map[string]any{"id": "r", "result": result})
}

func writeJSONLine(conn net.Conn, v any) {
	body, _ := json.Marshal(v)
	_, _ = conn.Write(append(body, '\n'))
}
