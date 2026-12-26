package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client is the HTTP client for the Tasks API. CLI and desktop UI share it.
type Client struct {
	baseURL string
	hc      *http.Client
	token   string
}

// NewClient builds a Tasks API client. hc nil uses http.DefaultClient; the
// base URL is the relay root (with or without a trailing slash).
func NewClient(baseURL string, hc *http.Client, token string) *Client {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), hc: hc, token: token}
}

// APIError is a non-2xx response from the Tasks API.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("tasks: encode request: %w", err)
		}
		rdr = bytes.NewReader(buf)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return fmt.Errorf("tasks: build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("tasks: read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Status: resp.StatusCode, Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: http.StatusText(resp.StatusCode)}
		var parsed apiErrorBody
		if json.Unmarshal(data, &parsed) == nil && parsed.Error.Code != "" {
			apiErr.Code = parsed.Error.Code
			apiErr.Message = parsed.Error.Message
		}
		return apiErr
	}
	if out != nil && len(data) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("tasks: decode response: %w", err)
		}
	}
	return nil
}

// Capabilities reads GET /v1/capabilities.
func (c *Client) Capabilities(ctx context.Context) (Capabilities, error) {
	var caps Capabilities
	if err := c.do(ctx, http.MethodGet, "/v1/capabilities", nil, &caps); err != nil {
		return Capabilities{}, err
	}
	return caps, nil
}

// ListSpaces reads GET /v1/task-spaces.
func (c *Client) ListSpaces(ctx context.Context) ([]Space, error) {
	var body struct {
		Spaces []Space `json:"spaces"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-spaces", nil, &body); err != nil {
		return nil, err
	}
	if body.Spaces == nil {
		body.Spaces = []Space{}
	}
	return body.Spaces, nil
}

// CreateSpace posts a new space to POST /v1/task-spaces.
func (c *Client) CreateSpace(ctx context.Context, sp Space) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodPost, "/v1/task-spaces", sp, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// GetSpace reads GET /v1/task-spaces/{id}.
func (c *Client) GetSpace(ctx context.Context, id string) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodGet, "/v1/task-spaces/"+url.PathEscape(id), nil, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// UpdateSpace patches a space with PATCH /v1/task-spaces/{id}.
func (c *Client) UpdateSpace(ctx context.Context, sp Space) (Space, error) {
	var body struct {
		Space Space `json:"space"`
	}
	if err := c.do(ctx, http.MethodPatch, "/v1/task-spaces/"+url.PathEscape(sp.ID), sp, &body); err != nil {
		return Space{}, err
	}
	return body.Space, nil
}

// DeleteSpace deletes DELETE /v1/task-spaces/{id}.
func (c *Client) DeleteSpace(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/v1/task-spaces/"+url.PathEscape(id), nil, nil)
}
