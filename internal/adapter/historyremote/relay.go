package historyremote

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
)

// RelayConfig points the adapter at a Roost relay host on another machine.
type RelayConfig struct {
	Endpoint string
	Token    string
	SourceID core.SourceID
}

type relayBackend struct {
	cfg RelayConfig
}

// NewRelay builds a read-only history source served by a relay host's
// /v1/history API.
func NewRelay(cfg RelayConfig) *Adapter {
	return &Adapter{sourceID: cfg.SourceID, backend: &relayBackend{cfg: cfg}}
}

func (b *relayBackend) do(ctx context.Context, method, path string, query url.Values) (*http.Response, error) {
	hc, base, err := relay.RelayHTTPClient(b.cfg.Endpoint, b.cfg.Token)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(strings.TrimRight(base, "/") + path)
	if err != nil {
		return nil, err
	}
	if query != nil {
		u.RawQuery = query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
	if err != nil {
		return nil, err
	}
	if b.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+b.cfg.Token)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	return resp, nil
}

func relayError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(body))
	if resp.StatusCode == http.StatusNotFound {
		return &adapter.NoSession{ID: "", Err: fmt.Errorf("%s", msg)}
	}
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("history relay %d: %s", resp.StatusCode, msg)
}

func (b *relayBackend) List(ctx context.Context, limit int) ([]core.Session, int, bool, error) {
	var q url.Values
	if limit > 0 {
		q = url.Values{}
		q.Set("limit", strconv.Itoa(limit))
	}
	resp, err := b.do(ctx, http.MethodGet, "/v1/history/list", q)
	if err != nil {
		return nil, 0, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, 0, false, relayError(resp)
	}
	var body struct {
		Sessions []core.Session `json:"sessions"`
		Total    int            `json:"total"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&body); err != nil {
		return nil, 0, false, err
	}
	total := max(body.Total, len(body.Sessions))
	return body.Sessions, total, total > len(body.Sessions), nil
}

func (b *relayBackend) transcriptQuery(agent, path, before string, limit int, all bool) url.Values {
	q := url.Values{}
	q.Set("agent", agent)
	q.Set("id", path)
	if before != "" {
		q.Set("before", before)
	}
	if all {
		q.Set("all", "1")
	} else {
		q.Set("limit", strconv.Itoa(limit))
	}
	return q
}

func (b *relayBackend) TranscriptPage(ctx context.Context, agent, path, before string, limit int) (adapter.TranscriptPage, error) {
	resp, err := b.do(ctx, http.MethodGet, "/v1/history/transcript", b.transcriptQuery(agent, path, before, limit, false))
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		err := relayError(resp)
		if no, ok := err.(*adapter.NoSession); ok {
			no.ID = path
		}
		return adapter.TranscriptPage{}, err
	}
	var page adapter.TranscriptPage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&page); err != nil {
		return adapter.TranscriptPage{}, err
	}
	return page, nil
}

func (b *relayBackend) Transcript(ctx context.Context, agent, path string, limit int) ([]core.Event, error) {
	resp, err := b.do(ctx, http.MethodGet, "/v1/history/transcript", b.transcriptQuery(agent, path, "", limit, true))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		err := relayError(resp)
		if no, ok := err.(*adapter.NoSession); ok {
			no.ID = path
		}
		return nil, err
	}
	var page adapter.TranscriptPage
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32<<20)).Decode(&page); err != nil {
		return nil, err
	}
	events := page.Events
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	return events, nil
}

func (b *relayBackend) SavedSession(ctx context.Context, agent, path string) (adapter.SavedSession, error) {
	q := url.Values{}
	q.Set("agent", agent)
	q.Set("id", path)
	resp, err := b.do(ctx, http.MethodGet, "/v1/history/saved", q)
	if err != nil {
		return adapter.SavedSession{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		err := relayError(resp)
		if no, ok := err.(*adapter.NoSession); ok {
			no.ID = path
		}
		return adapter.SavedSession{}, err
	}
	var saved adapter.SavedSession
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&saved); err != nil {
		return adapter.SavedSession{}, err
	}
	return saved, nil
}

func (b *relayBackend) Close() error { return nil }
