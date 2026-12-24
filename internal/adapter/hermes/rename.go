package hermes

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// RenameSession sets a conversation's title through hermes serve's own session
// mutation — the same write the Hermes dashboard's rename action makes.
//
// The service fences every sidebar mutation behind a revision: the row is read
// from `/api/sessions/{id}/mutation-snapshot`, then a PATCH carries a fresh
// request id and that expected revision (and generation when the row reports
// one). Title lives in hermes's own store, so other clients see it and roost
// keeps no local override. An empty title is refused: a conversation always
// has a name in hermes.
func (a *Adapter) RenameSession(ctx context.Context, s core.Session, title string) error {
	title = strings.TrimSpace(title)
	if s.ID == "" {
		return &adapter.NoSession{ID: s.ID}
	}
	if title == "" {
		return errors.New("a conversation title cannot be empty")
	}
	path := "/api/sessions/" + url.PathEscape(s.ID)
	var snap struct {
		Exists            bool   `json:"exists"`
		RuntimeRevision   *int64 `json:"runtime_revision"`
		RuntimeGeneration *int64 `json:"runtime_generation"`
	}
	if err := a.get(ctx, path+"/mutation-snapshot", nil, &snap); err != nil {
		var httpErr *HTTPError
		if errors.As(err, &httpErr) && httpErr.Status == http.StatusNotFound {
			return &adapter.NoSession{ID: s.ID}
		}
		return err
	}
	if !snap.Exists || snap.RuntimeRevision == nil {
		return &adapter.NoSession{ID: s.ID}
	}
	body := map[string]any{
		"title":             title,
		"request_id":        newRequestID(),
		"expected_revision": *snap.RuntimeRevision,
	}
	if snap.RuntimeGeneration != nil {
		body["expected_generation"] = *snap.RuntimeGeneration
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if err := a.write(ctx, http.MethodPatch, path, payload); err != nil {
		var httpErr *HTTPError
		if errors.As(err, &httpErr) {
			switch httpErr.Status {
			case http.StatusNotFound:
				return &adapter.NoSession{ID: s.ID}
			case http.StatusBadRequest, http.StatusMethodNotAllowed, http.StatusNotImplemented:
				return &adapter.Unsupported{What: "hermes session rename"}
			}
		}
		return err
	}
	return nil
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("roost-error-%d", b[0])
	}
	return hex.EncodeToString(b[:])
}

// write performs one REST mutation, retrying once after a fresh login when the
// credential expired. A non-2xx answer becomes an HTTPError.
func (a *Adapter) write(ctx context.Context, method, path string, payload []byte) error {
	err := a.write1(ctx, method, path, payload)
	if err != nil && a.login != nil && IsUnauthorized(err) {
		a.login.Invalidate()
		return a.write1(ctx, method, path, payload)
	}
	return err
}

func (a *Adapter) write1(ctx context.Context, method, path string, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, method, a.url(path, nil), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	if err := a.authorize(req); err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := a.http.Do(req)
	if err != nil {
		return &adapter.Unavailable{Addr: a.cfg.BaseURL, Err: err}
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return &adapter.Unavailable{Addr: a.cfg.BaseURL, Err: err}
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return httpError(method, path, resp.StatusCode, body)
	}
	return nil
}
