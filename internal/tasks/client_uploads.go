package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// UploadTaskAttachment stages one file on the task service and returns the
// upload metadata used when creating or editing a task. With taskID empty the
// upload stays in staging until a task references it.
func (c *Client) UploadTaskAttachment(ctx context.Context, name string, data []byte, taskID string) (TaskAttachment, error) {
	if len(data) == 0 {
		return TaskAttachment{}, fmt.Errorf("tasks: upload is empty")
	}
	if len(data) > TaskUploadMaxBytes {
		return TaskAttachment{}, fmt.Errorf("tasks: file is too large (limit %d MB)", TaskUploadMaxBytes>>20)
	}
	q := url.Values{}
	q.Set("name", name)
	if taskID != "" {
		q.Set("task_id", taskID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/task-uploads?"+q.Encode(), bytes.NewReader(data))
	if err != nil {
		return TaskAttachment{}, fmt.Errorf("tasks: build upload request: %w", err)
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return TaskAttachment{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return TaskAttachment{}, fmt.Errorf("tasks: read upload response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Status: resp.StatusCode, Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: http.StatusText(resp.StatusCode)}
		var parsed apiErrorBody
		if json.Unmarshal(body, &parsed) == nil && parsed.Error.Code != "" {
			apiErr.Code = parsed.Error.Code
			apiErr.Message = parsed.Error.Message
		}
		return TaskAttachment{}, apiErr
	}
	var out struct {
		Upload TaskAttachment `json:"upload"`
	}
	if err := json.Unmarshal(body, &out); err != nil || out.Upload.ID == "" {
		return TaskAttachment{}, fmt.Errorf("tasks: decode upload response")
	}
	return out.Upload, nil
}

// FetchTaskAttachment reads the bytes of one uploaded task attachment.
func (c *Client) FetchTaskAttachment(ctx context.Context, id string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/task-uploads/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, fmt.Errorf("tasks: build attachment request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, TaskUploadMaxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("tasks: read attachment: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		apiErr := &APIError{Status: resp.StatusCode, Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: http.StatusText(resp.StatusCode)}
		var parsed apiErrorBody
		if json.Unmarshal(data, &parsed) == nil && parsed.Error.Code != "" {
			apiErr.Code = parsed.Error.Code
			apiErr.Message = parsed.Error.Message
		}
		return nil, apiErr
	}
	if len(data) > TaskUploadMaxBytes {
		return nil, fmt.Errorf("tasks: attachment is too large")
	}
	return data, nil
}

// DeleteTaskUpload discards an unattached staged upload.
func (c *Client) DeleteTaskUpload(ctx context.Context, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/v1/task-uploads/"+url.PathEscape(id), nil)
	if err != nil {
		return fmt.Errorf("tasks: build upload delete request: %w", err)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	apiErr := &APIError{Status: resp.StatusCode, Code: fmt.Sprintf("http_%d", resp.StatusCode), Message: http.StatusText(resp.StatusCode)}
	var parsed apiErrorBody
	if json.Unmarshal(body, &parsed) == nil && parsed.Error.Code != "" {
		apiErr.Code = parsed.Error.Code
		apiErr.Message = parsed.Error.Message
	}
	return apiErr
}
