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

// A reconnect replays the gateway's buffered events after lastSeq. The replayed
// overlap is dropped and the missed event lands once, so the transcript loses
// nothing and repeats nothing.
func TestHermesReconnectReplaysEventsOnceWithoutLoss(t *testing.T) {
	type wireEvent struct {
		Type        string         `json:"type"`
		SessionID   string         `json:"session_id"`
		Seq         int64          `json:"seq"`
		Payload     map[string]any `json:"payload"`
		ReplayEpoch string         `json:"replay_epoch,omitempty"`
	}
	eventObj := func(seq int64, text string) wireEvent {
		return wireEvent{Type: "message.delta", SessionID: "rt1", Seq: seq,
			Payload: map[string]any{"text": text}, ReplayEpoch: "epoch-1"}
	}
	var writeMu sync.Mutex
	writeFrame := func(conn *websocket.Conn, v any) {
		body, _ := json.Marshal(v)
		writeMu.Lock()
		_ = conn.Write(context.Background(), websocket.MessageText, body)
		writeMu.Unlock()
	}
	writeEvent := func(conn *websocket.Conn, typ string, seq int64, payload any, replay bool) {
		params := map[string]any{"type": typ, "session_id": "rt1", "seq": seq, "payload": payload}
		if replay {
			params["replay_epoch"] = "epoch-1"
			params["session_id"] = "rt1"
		}
		writeFrame(conn, map[string]any{"jsonrpc": "2.0", "method": "event", "params": params})
	}
	writeReady := func(conn *websocket.Conn) {
		writeFrame(conn, map[string]any{"jsonrpc": "2.0", "method": "event", "params": map[string]any{
			"type": "gateway.ready", "session_id": "", "seq": 0,
			"payload": map[string]any{"heartbeat": true, "replay_epoch": "epoch-1"},
		}})
	}

	var mu sync.Mutex
	conns := 0
	replayCalls := 0
	var lastSeen int64
	closeFirst := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		mu.Lock()
		conns++
		n := conns
		mu.Unlock()
		if n == 1 {
			// Wait for the first request so Watch has installed its emitter
			// before the scripted events arrive.
			for {
				_, data, err := conn.Read(context.Background())
				if err != nil {
					return
				}
				var req struct {
					ID     string `json:"id"`
					Method string `json:"method"`
				}
				if json.Unmarshal(data, &req) != nil || req.Method == "" {
					continue
				}
				if req.Method == "client.capabilities" {
					continue
				}
				if req.Method == "session.active_list" {
					writeFrame(conn, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sessions": []any{}}})
				}
				break
			}
			writeReady(conn)
			writeEvent(conn, "message.delta", 1, map[string]any{"text": "one"}, true)
			writeEvent(conn, "message.delta", 2, map[string]any{"text": "two"}, true)
			<-closeFirst
			conn.CloseNow()
			return
		}
		writeReady(conn)
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil || req.Method == "" {
				continue
			}
			switch req.Method {
			case "client.capabilities":
				continue
			case "session.events.since":
				seen, _ := req.Params["last_seen"].(float64)
				mu.Lock()
				replayCalls++
				lastSeen = int64(seen)
				mu.Unlock()
				writeFrame(conn, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
					"events":            []wireEvent{eventObj(2, "two"), eventObj(3, "three")},
					"epoch":             "epoch-1",
					"replay_epoch":      "epoch-1",
					"truncated":         false,
					"snapshot_required": false,
				}})
				// A live duplicate of seq3 and a newer seq4 race the replay;
				// each sequence must still reach the window exactly once.
				writeEvent(conn, "message.delta", 3, map[string]any{"text": "three"}, true)
				writeEvent(conn, "message.delta", 4, map[string]any{"text": "four"}, true)
			case "session.active_list":
				writeFrame(conn, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"sessions": []any{}}})
			}
		}
	}))
	defer srv.Close()

	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "t"})
	defer a.Close()
	var notesMu sync.Mutex
	var texts []string
	emit := func(n core.Notice) {
		if n.Event == nil || n.Event.Text == "" {
			return
		}
		notesMu.Lock()
		texts = append(texts, n.Event.Text)
		notesMu.Unlock()
	}
	waitTexts := func(n int) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			notesMu.Lock()
			got := len(texts)
			notesMu.Unlock()
			if got >= n {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		notesMu.Lock()
		defer notesMu.Unlock()
		t.Fatalf("timed out waiting for %d events, got %v", n, texts)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	done1 := make(chan error, 1)
	go func() { done1 <- a.Watch(ctx1, emit) }()
	waitTexts(2)
	close(closeFirst)
	select {
	case <-done1:
	case <-time.After(3 * time.Second):
		t.Fatal("first Watch did not end after the socket closed")
	}
	cancel1()

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	done2 := make(chan error, 1)
	go func() { done2 <- a.Watch(ctx2, emit) }()
	waitTexts(4)
	time.Sleep(150 * time.Millisecond)
	notesMu.Lock()
	got := append([]string(nil), texts...)
	notesMu.Unlock()
	cancel2()
	select {
	case <-done2:
	case <-time.After(3 * time.Second):
		t.Fatal("second Watch did not stop after cancellation")
	}
	want := []string{"one", "two", "three", "four"}
	if len(got) != len(want) {
		t.Fatalf("replayed events = %v, want %v exactly once", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("replayed events = %v, want %v", got, want)
		}
	}
	mu.Lock()
	calls, seen := replayCalls, lastSeen
	mu.Unlock()
	if calls == 0 {
		t.Fatal("reconnect did not ask session.events.since for missed events")
	}
	if seen != 2 {
		t.Fatalf("session.events.since last_seen = %d, want 2", seen)
	}
}
