package hermes

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// A Hermes connection proxied through Roost Relay must present the relay
// credential on both the ticket POST and the WebSocket handshake; the backend
// ticket itself is not a relay credential.
func TestHermesRelayDialAuthenticatesTheWebSocket(t *testing.T) {
	const (
		relayToken  = "relay-token"
		hermesToken = "hermes-ticket"
	)
	var wsSeen chan struct{} = make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+relayToken {
			http.Error(w, "missing relay bearer", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/hermes/api/auth/ws-ticket":
			if r.Method != http.MethodPost {
				http.Error(w, "method", http.StatusMethodNotAllowed)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ticket": hermesToken})
		case "/v1/hermes/api/ws":
			if r.URL.Query().Get("ticket") != hermesToken {
				http.Error(w, "missing hermes ticket", http.StatusForbidden)
				return
			}
			ws, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer ws.CloseNow()
			select {
			case <-wsSeen:
			default:
				close(wsSeen)
			}
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// A non-loopback hostname takes the remote credential path; DialContext
	// routes it to the local fake relay as an SSH tunnel or proxy would.
	u, _ := url.Parse(srv.URL)
	relayURL := "http://relay.test:" + u.Port()
	addr := u.Host
	a := New(Config{
		BaseURL:   relayURL + "/v1/hermes",
		RelayBase: relayURL,
		Token:     relayToken,
		SourceID:  "relay-source",
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, network, addr)
		},
	})
	defer a.Close()
	conn, err := a.dial(context.Background())
	if err != nil {
		t.Fatalf("relay dial: %v", err)
	}
	defer conn.close()
	select {
	case <-wsSeen:
	default:
		t.Fatal("websocket was never accepted with the relay credential")
	}
}
