// Package historyremote reads a saved-conversation archive on a connected
// host. One source gathers all of a host's agent histories so the History
// module can show a single host at a time without dialing every other host.
package historyremote

import (
	"context"
	"strings"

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

type backend interface {
	List(context.Context) ([]core.Session, error)
	TranscriptPage(ctx context.Context, agent, path, before string, limit int) (adapter.TranscriptPage, error)
	Transcript(ctx context.Context, agent, path string, limit int) ([]core.Event, error)
	SavedSession(ctx context.Context, agent, path string) (adapter.SavedSession, error)
	Close() error
}

// Adapter is the read-only adapter a remote host's History source exposes.
type Adapter struct {
	sourceID core.SourceID
	backend  backend
}

func (a *Adapter) Caps() core.Cap { return core.CapList | core.CapRead }

func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	sessions, err := a.backend.List(ctx)
	if err != nil {
		return nil, err
	}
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
	return out, nil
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
