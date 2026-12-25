package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vst93/roost/internal/core"
)

// A turn that started a background process writes its reply and reports idle,
// while the process keeps running. Hermes's live-work roster is the feed that
// says so; without it the conversation reads as stopped. The watch must turn
// such a session background, keep it listed as background, and return it to
// idle when the process exits.
func TestBackgroundWorkFromRosterReachesWatchAndList(t *testing.T) {
	prev := activeListInterval
	activeListInterval = 20 * time.Millisecond
	t.Cleanup(func() { activeListInterval = prev })

	var mu sync.Mutex
	// The turn is over for s1 (active list says idle) while one process runs.
	// s2 has both a running turn and a live subagent; the turn's word wins.
	// s3 has nothing running outside its turn.
	work := map[string]map[string]any{
		"s1": {"session_id": "s1", "background": 1, "subagents": 0},
		"s2": {"session_id": "s2", "background": 0, "subagents": 2},
	}
	g := &roomsGateway{answer: func(method string, _ map[string]any) any {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "session.active_list":
			return map[string]any{"sessions": []map[string]any{
				{"id": "s1", "session_key": "s1", "status": "idle"},
				{"id": "s2", "session_key": "s2", "status": "working"},
				{"id": "s3", "session_key": "s3", "status": "idle"},
			}}
		case "subagent.roster":
			rows := make([]map[string]any, 0, len(work))
			for _, row := range work {
				rows = append(rows, row)
			}
			return map[string]any{"sessions": rows}
		}
		return nil
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sessions": []map[string]any{
				{"id": "s1", "title": "one", "source": "gui", "last_active": 1700000003.0},
				{"id": "s2", "title": "two", "source": "gui", "last_active": 1700000002.0},
				{"id": "s3", "title": "three", "source": "gui", "last_active": 1700000001.0},
			},
			"total": 3,
		})
	})
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		g.handle(conn)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "t"})
	defer a.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notes := make(chan core.Notice, 64)
	go func() { _ = a.Watch(ctx, func(n core.Notice) { notes <- n }) }()

	seen := map[string]core.Status{}
	seenWork := map[string]core.BackgroundWork{}
	waitFor := func(what string, ready func() bool) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for !ready() {
			select {
			case n := <-notes:
				if n.Session == "" || n.Status == "" {
					continue
				}
				seen[n.Session] = n.Status
				if n.Background != nil {
					seenWork[n.Session] = *n.Background
				}
			case <-deadline:
				t.Fatalf("timed out waiting for %s (statuses %v, work %v)", what, seen, seenWork)
			}
		}
	}
	waitFor("one process for s1", func() bool {
		return seen["s1"] == core.StatusBackground && seenWork["s1"].Processes == 1 && seenWork["s1"].Subagents == 0
	})
	waitFor("two subagents for s2 under a running turn", func() bool {
		return seen["s2"] == core.StatusWorking && seenWork["s2"].Subagents == 2 && seenWork["s2"].Processes == 0
	})

	sessions, err := a.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]core.Status{}
	gotWork := map[string]core.BackgroundWork{}
	for _, s := range sessions {
		got[s.ID] = s.Status
		if s.Background != nil {
			gotWork[s.ID] = *s.Background
		}
	}
	if got["s1"] != core.StatusBackground || got["s2"] != core.StatusWorking || got["s3"] != core.StatusIdle {
		t.Fatalf("listed statuses = %v", got)
	}
	if gotWork["s1"].Processes != 1 {
		t.Fatalf("listed background work = %v, want one process for s1", gotWork)
	}
	if _, had := gotWork["s3"]; had {
		t.Fatalf("s3 has no work running, but the listing carried %v", gotWork["s3"])
	}

	// The process exits: the roster answers with nothing for s1 and s1 returns
	// to a quiet status.
	mu.Lock()
	delete(work, "s1")
	mu.Unlock()
	waitFor("s1 back to idle", func() bool { return seen["s1"] == core.StatusIdle })
}

// The status word alone decides a conversation's section; background work
// joins the running section with a running turn, and the count is kept as its
// own fact so a runtime that cannot report it never invents one.
func TestBackgroundStatusJoinsTheRunningSection(t *testing.T) {
	if got := core.StatusIdle.WithBackground(core.BackgroundWork{Processes: 1}); got != core.StatusBackground {
		t.Errorf("idle + process = %q, want %q", got, core.StatusBackground)
	}
	if got := core.StatusWorking.WithBackground(core.BackgroundWork{Subagents: 2}); got != core.StatusWorking {
		t.Errorf("working + subagent = %q, want the turn's own word", got)
	}
	if got := core.StatusBlocked.WithBackground(core.BackgroundWork{Processes: 1}); got != core.StatusBlocked {
		t.Errorf("blocked + process = %q, want the approval to win", got)
	}
	if got := core.StatusIdle.WithBackground(core.BackgroundWork{}); got != core.StatusIdle {
		t.Errorf("idle + no work = %q, want idle", got)
	}
	if !core.StatusBackground.Running() || !core.StatusWorking.Running() {
		t.Error("running statuses must report Running")
	}
	if core.StatusIdle.Running() || core.StatusBlocked.Running() || core.StatusDone.Running() {
		t.Error("a quiet or waiting status must not report Running")
	}
}
