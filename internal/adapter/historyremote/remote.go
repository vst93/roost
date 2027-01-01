// Package historyremote reads a saved-conversation archive on a connected
// host. One source gathers all of a host's agent histories so the History
// module can show a single host at a time without dialing every other host.
package historyremote

import (
	"context"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// EncodeID carries the agent family beside a remote session path. A remote
// history source aggregates several agents, while the adapter contract passes
// only the row id to Transcript and SavedSession.
func EncodeID(agent, path string) string {
	return strings.ToLower(strings.TrimSpace(agent)) + ":" + path
}

// DecodeID splits an id produced by EncodeID.
func DecodeID(id string) (agent, path string) {
	if i := strings.IndexByte(id, ':'); i > 0 {
		agent := id[:i]
		path := id[i+1:]
		if path != "" {
			return agent, path
		}
	}
	return "", id
}

// remoteHistoryPage is how many rows a remote host's archive lists by default.
// Each row costs a head and tail probe over the network, so a phone loads the
// newest page first and asks for the rest when it reaches the end of the list.
const remoteHistoryPage = 30

type backend interface {
	List(ctx context.Context, limit int) (sessions []core.Session, total int, hasMore bool, err error)
	TranscriptPage(ctx context.Context, agent, path, before string, limit int) (adapter.TranscriptPage, error)
	Transcript(ctx context.Context, agent, path string, limit int) ([]core.Event, error)
	SavedSession(ctx context.Context, agent, path string) (adapter.SavedSession, error)
	Close() error
}

// Adapter is the read-only adapter a remote host's History source exposes.
type Adapter struct {
	sourceID core.SourceID
	backend  backend

	mu      sync.Mutex
	limit   int
	total   int
	hasMore bool
}

func (a *Adapter) Caps() core.Cap { return core.CapList | core.CapRead }

func (a *Adapter) pageLimit() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.limit <= 0 {
		return remoteHistoryPage
	}
	return a.limit
}

func (a *Adapter) notePage(limit, listed, total int, hasMore bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if limit <= 0 {
		limit = remoteHistoryPage
	}
	a.limit = max(a.limit, limit)
	a.total = max(total, listed)
	a.hasMore = hasMore
}

func (a *Adapter) wrap(sessions []core.Session) []core.Session {
	out := make([]core.Session, 0, len(sessions))
	for _, s := range sessions {
		agent := s.Agent
		if agent == "" {
			agent = string(s.Source)
		}
		s.Source = a.sourceID
		s.ReadOnly = true
		s.Writable = false
		s.ID = EncodeID(agent, s.ID)
		out = append(out, s)
	}
	return out
}

func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	limit := a.pageLimit()
	sessions, total, hasMore, err := a.backend.List(ctx, limit)
	if err != nil {
		return nil, err
	}
	a.notePage(limit, len(sessions), total, hasMore)
	return a.wrap(sessions), nil
}

// ListHasMore reports whether older rows exist beyond the loaded page.
func (a *Adapter) ListHasMore() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.hasMore
}

// ListTotal reports how many rows the remote host has, so the sidebar's count
// can say "there are this many" while only the first page is loaded.
func (a *Adapter) ListTotal() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.total
}

// ListMore widens the page by one step and returns every row read so far.
func (a *Adapter) ListMore(ctx context.Context) ([]core.Session, error) {
	a.mu.Lock()
	limit := a.limit
	if limit <= 0 {
		limit = remoteHistoryPage
	}
	next := limit + remoteHistoryPage
	a.mu.Unlock()
	sessions, total, hasMore, err := a.backend.List(ctx, next)
	if err != nil {
		return nil, err
	}
	a.notePage(next, len(sessions), total, hasMore)
	return a.wrap(sessions), nil
}

func (a *Adapter) Transcript(ctx context.Context, id string, limit int) ([]core.Event, error) {
	agent, path := DecodeID(id)
	return a.backend.Transcript(ctx, agent, path, limit)
}

func (a *Adapter) TranscriptPage(ctx context.Context, id, before string, limit int) (adapter.TranscriptPage, error) {
	agent, path := DecodeID(id)
	return a.backend.TranscriptPage(ctx, agent, path, before, limit)
}

func (a *Adapter) SavedSession(ctx context.Context, id string) (adapter.SavedSession, error) {
	agent, path := DecodeID(id)
	return a.backend.SavedSession(ctx, agent, path)
}

func (a *Adapter) Close() error { return a.backend.Close() }
