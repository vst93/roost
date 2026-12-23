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

// The REST listing has no live status. A remote gateway's active session
// snapshot names the stored conversation and its own status word, so a session
// running or waiting elsewhere shows up as working/blocked in the list and as a
// live notice — and returning to idle is reported when it stops.
func TestActiveListStatusesReachListAndWatch(t *testing.T) {
	prev := activeListInterval
	activeListInterval = 20 * time.Millisecond
	t.Cleanup(func() { activeListInterval = prev })

	var mu sync.Mutex
	statuses := map[string]string{"s1": "working", "s2": "waiting", "s3": "idle"}
	g := &roomsGateway{answer: func(method string, _ map[string]any) any {
		if method != "session.active_list" {
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		return map[string]any{"sessions": []map[string]any{
			{"id": "rt1", "session_key": "s1", "status": statuses["s1"]},
			{"id": "rt2", "session_key": "s2", "status": statuses["s2"]},
			{"id": "rt3", "session_key": "s3", "status": statuses["s3"]},
		}}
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
	notes := make(chan core.Notice, 32)
	go func() { _ = a.Watch(ctx, func(n core.Notice) { notes <- n }) }()

	seen := map[string]core.Status{}
	waitStatus := func(id string, want core.Status) {
		t.Helper()
		if seen[id] == want {
			return
		}
		deadline := time.After(2 * time.Second)
		for {
			select {
			case n := <-notes:
				if n.Session != "" && n.Status != "" {
					seen[n.Session] = n.Status
				}
				if seen[id] == want {
					return
				}
			case <-deadline:
				t.Fatalf("no %s status %q notice arrived (seen %v)", id, want, seen)
			}
		}
	}
	waitStatus("s1", core.StatusWorking)
	waitStatus("s2", core.StatusBlocked)

	sessions, err := a.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]core.Status{}
	for _, s := range sessions {
		got[s.ID] = s.Status
	}
	if got["s1"] != core.StatusWorking || got["s2"] != core.StatusBlocked || got["s3"] != core.StatusIdle {
		t.Fatalf("listed statuses = %v", got)
	}
	a.mu.Lock()
	w := a.ws
	a.mu.Unlock()
	if w == nil {
		t.Fatal("watch did not open a runtime connection")
	}
	w.stMu.Lock()
	mapped := w.stored["rt1"]
	w.stMu.Unlock()
	if mapped != "s1" {
		t.Fatalf("runtime mapping after active list = %q, want s1", mapped)
	}

	mu.Lock()
	statuses["s1"], statuses["s2"] = "idle", "working"
	mu.Unlock()
	waitStatus("s1", core.StatusIdle)
	waitStatus("s2", core.StatusWorking)
}
