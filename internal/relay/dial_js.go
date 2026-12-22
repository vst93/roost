//go:build js

package relay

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

// A browser cannot dial through a caller's transport or set WebSocket handshake
// headers. It first mints a short-lived relay ticket over HTTP (where fetch can
// send Authorization), then carries that single-use ticket in the WebSocket URL.
func dialStream(ctx context.Context, rawURL string, _ *http.Transport, _ http.Header, ticketBase, token string) (*websocket.Conn, error) {
	if ticketBase != "" && token != "" {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ticketBase+"/v1/ticket", nil)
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
		q.Set("ticket", answer.Ticket)
		u.RawQuery = q.Encode()
		rawURL = u.String()
	}
	ws, _, err := websocket.Dial(ctx, rawURL, nil)
	if err != nil {
		return nil, &relayDialStatusError{err: err}
	}
	return ws, nil
}
