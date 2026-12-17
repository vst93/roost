//go:build js

package hermes

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
)

// The browser's WebSocket API owns the handshake: headers, Origin and the
// transport are not a page's to set. Direct Hermes uses its ticket query;
// when this connection goes through Roost Relay, first mint a relay ticket
// over HTTP (where fetch can send Authorization) and carry it in relay_ticket.
func dialWebSocket(ctx context.Context, rawURL string, _ http.Header, _ *http.Client, relayBase, token string) (*websocket.Conn, error) {
	if relayBase != "" && token != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(relayBase, "/")+"/v1/ticket", nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
		client := &http.Client{Timeout: 15 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("relay ticket: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(data)))
		}
		var answer struct {
			Ticket string `json:"ticket"`
		}
		if err := json.Unmarshal(data, &answer); err != nil || answer.Ticket == "" {
			return nil, fmt.Errorf("relay ticket: malformed response")
		}
		u, err := url.Parse(rawURL)
		if err != nil {
			return nil, err
		}
		q := u.Query()
		q.Set("relay_ticket", answer.Ticket)
		u.RawQuery = q.Encode()
		rawURL = u.String()
	}
	c, _, err := websocket.Dial(ctx, rawURL, nil)
	return c, err
}
