// A loopback-only Hermes-shaped fixture for search/history window observation.
// It never starts an agent or connects to a runtime. All mutations are rejected.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type state struct {
	WSFrames []json.RawMessage `json:"ws_frames"`
	Messages []map[string]any  `json:"messages"`
	Status   map[string]int    `json:"status"`
	DelayMS  map[string]int    `json:"delay_ms"`
	Errors   map[string]string `json:"errors"`
}

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: search-fixture <private-run-directory>")
	}
	root := os.Args[1]
	requests, err := os.OpenFile(filepath.Join(root, "search-rpc.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		log.Fatal(err)
	}
	defer requests.Close()
	var mu sync.Mutex
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "search-url.txt"), []byte("http://"+listener.Addr().String()), 0600); err != nil {
		log.Fatal(err)
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		_ = json.NewEncoder(requests).Encode(map[string]any{"method": r.Method, "path": r.URL.Path, "query": r.URL.Query().Get("q")})
		mu.Unlock()
		st := state{}
		if b, err := os.ReadFile(filepath.Join(root, "search-state.json")); err == nil {
			_ = json.Unmarshal(b, &st)
		}
		q := r.URL.Query().Get("q")
		key := r.URL.Path
		if q != "" {
			key += "?q=" + q
		}
		// Capture the request's state before delaying; later file edits do not
		// rewrite an old response. A closed client is not treated as success.
		time.Sleep(time.Duration(st.DelayMS[key]) * time.Millisecond)
		if msg := st.Errors[key]; msg != "" {
			code := st.Status[key]
			if code == 0 {
				code = 503
			}
			http.Error(w, msg, code)
			return
		}
		if r.URL.Path == "/api/ws" {
			c, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer c.CloseNow()
			// Optional ordered server frames for isolated pending-action/preview
			// observation. A connection sends each appended frame once. Empty
			// state preserves the original silent read-only fixture behavior.
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			go func() {
				ticker := time.NewTicker(100 * time.Millisecond)
				defer ticker.Stop()
				sent := 0
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
					}
					var current state
					b, err := os.ReadFile(filepath.Join(root, "search-state.json"))
					if err != nil || json.Unmarshal(b, &current) != nil {
						continue
					}
					for sent < len(current.WSFrames) {
						frame := current.WSFrames[sent]
						sent++
						if err := c.Write(ctx, websocket.MessageText, frame); err != nil {
							return
						}
					}
				}
			}()
			for {
				_, b, err := c.Read(r.Context())
				if err != nil {
					return
				}
				mu.Lock()
				_ = json.NewEncoder(requests).Encode(map[string]any{"method": "WS", "body": string(b)})
				mu.Unlock()
				// No RPC writes or session creation are supported by this fixture.
			}
		}
		w.Header().Set("Content-Type", "application/json")
		var body any
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/auth/ws-ticket":
			body = map[string]any{"ticket": "isolated-fixture"}
		case r.Method != "GET":
			http.Error(w, "fixture is read-only", 405)
			return
		case r.URL.Path == "/api/health" || r.URL.Path == "/api/status":
			body = map[string]any{"ok": true, "auth_required": false}
		case r.URL.Path == "/api/sessions":
			body = map[string]any{"sessions": []any{
				map[string]any{"id": "h-one", "title": "Needle research", "last_active": 100, "message_count": 18},
				map[string]any{"id": "h-two", "title": "TitleOnly notebook", "last_active": 200, "message_count": 18},
			}}
		case r.URL.Path == "/api/sessions/search":
			id := "4"
			switch q {
			case "fallback":
				id = "missing-id"
			case "textonly":
				id = ""
			case "semantic":
				id = "7"
			}
			hits := []any{}
			if strings.Contains("needle fallback textonly semantic slow", strings.ToLower(q)) {
				hits = append(hits, map[string]any{"session_id": "h-one", "id": id, "snippet": "Isolated search result: " + q})
			}
			if q == "needle" {
				hits = []any{}
				for _, id := range []string{"1", "4", "10", "4"} {
					hits = append(hits, map[string]any{"session_id": "h-one", "id": id, "snippet": "Message " + id + ": needle in the same isolated history"})
				}
			}
			if q == "textonly" {
				hits = append(hits, map[string]any{"session_id": "h-one", "id": "", "snippet": "Another snippet without a verifiable message ID"})
			}
			body = map[string]any{"results": hits}
		case strings.HasSuffix(r.URL.Path, "/messages"):
			if st.Messages != nil {
				body = map[string]any{"messages": st.Messages}
				break
			}
			rows := []any{}
			for i := 1; i <= 18; i++ {
				text := fmt.Sprintf("Message %d: history paragraph for continued reading.\nThis is a controlled local snapshot, not live agent output.", i)
				if i == 1 || i == 4 || i == 10 {
					text += " needle fallback textonly"
				}
				rows = append(rows, map[string]any{"id": i, "role": "assistant", "content": text, "timestamp": 1700000000 + i*600})
			}
			body = map[string]any{"messages": rows}
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	})
	log.Fatal(http.Serve(listener, h))
}
