package tasks

import (
	"context"
	"net/http"
	"net/url"
)

// TaskChanges reads GET /v1/tasks/{id}/changes.
func (c *Client) TaskChanges(ctx context.Context, id string) (TaskChanges, error) {
	var body struct {
		Changes TaskChanges `json:"changes"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/changes", nil, &body); err != nil {
		return TaskChanges{}, err
	}
	if body.Changes.Files == nil {
		body.Changes.Files = []ChangeFile{}
	}
	if body.Changes.Commits == nil {
		body.Changes.Commits = []ChangeCommit{}
	}
	return body.Changes, nil
}

// TaskPatch reads GET /v1/tasks/{id}/patch?path= for one changed file.
func (c *Client) TaskPatch(ctx context.Context, id, path string) (string, error) {
	q := url.Values{}
	q.Set("path", path)
	var body struct {
		Patch string `json:"patch"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/tasks/"+url.PathEscape(id)+"/patch?"+q.Encode(), nil, &body); err != nil {
		return "", err
	}
	return body.Patch, nil
}
