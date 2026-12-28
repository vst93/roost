package tasks

import (
	"context"
	"net/http"
)

// TaskRuntime reads GET /v1/task-runtime.
func (c *Client) TaskRuntime(ctx context.Context) (RuntimeStatus, error) {
	var body struct {
		Runtime RuntimeStatus `json:"runtime"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-runtime", nil, &body); err != nil {
		return RuntimeStatus{}, err
	}
	return body.Runtime, nil
}
