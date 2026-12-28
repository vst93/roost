package tasks

import (
	"context"
	"net/http"
)

// ListInbox reads GET /v1/inbox. onlyOpen filters the returned items to
// unread ones; the counts always reflect the full inbox.
func (c *Client) ListInbox(ctx context.Context, onlyOpen bool) ([]InboxItem, InboxCounts, error) {
	path := "/v1/inbox"
	if onlyOpen {
		path += "?only_open=1"
	}
	var body struct {
		Items  []InboxItem `json:"items"`
		Counts InboxCounts `json:"counts"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &body); err != nil {
		return nil, InboxCounts{}, err
	}
	if body.Items == nil {
		body.Items = []InboxItem{}
	}
	if body.Counts.ByKind == nil {
		body.Counts.ByKind = map[string]int{}
	}
	return body.Items, body.Counts, nil
}

// AckInbox marks one inbox item read via POST /v1/inbox/ack.
func (c *Client) AckInbox(ctx context.Context, id string) (InboxItem, error) {
	var body struct {
		Item InboxItem `json:"item"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/inbox/ack", map[string]string{"id": id}, &body); err != nil {
		return InboxItem{}, err
	}
	return body.Item, nil
}

// AckAllInbox marks every unread inbox item read via POST /v1/inbox/ack-all
// and returns how many items were newly marked.
func (c *Client) AckAllInbox(ctx context.Context) (int, error) {
	var body struct {
		Acked int `json:"acked"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/inbox/ack-all", map[string]any{}, &body); err != nil {
		return 0, err
	}
	return body.Acked, nil
}
