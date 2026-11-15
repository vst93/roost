//go:build !js

package main

import (
	"context"
	"log"
	"strings"
	"sync"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/hermes"
	hermesapi "github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// newSource is the desktop Source with no hub in between (M7-H1): it talks
// straight to the `hermes serve` on this machine, over the same REST + WS
// transport roostd uses. The app itself picks its source in config_desktop.go
// (ROOST_HUB decides); this constructor is what the opt-in test uses.
//
// M7-H1 deleted the direct read of Hermes' SQLite store this used to be
// (docs/PRINCIPLES.md rule 9). The web build never had it and stays HTTP-only
// (source_web.go), because a browser cannot reach a loopback service.
func newSource() Source { return &hermesSource{} }

// hermesSource keeps one adapter open for the app's lifetime: the adapter owns
// one supervised WebSocket, so Send/List/Transcript share it instead of
// reconnecting per click.
type hermesSource struct {
	cfg *hermesapi.Config // nil means "resolve from flags/env/settings on first use"

	mu sync.Mutex
	a  *hermes.Adapter
}

// adapter opens the connection on first use. Resolving the config reads
// roost's own settings file, so it must not happen on the main thread.
// newHermesSource builds the direct-from-Hermes source.
func newHermesSource(cfg endpoint) (Source, error) {
	hc := hermesConfig(cfg)
	return &hermesSource{cfg: &hc}, nil
}

func (h *hermesSource) adapter() (*hermes.Adapter, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.a != nil {
		return h.a, nil
	}
	cfg := hermesapi.Config{}
	if h.cfg != nil {
		cfg = *h.cfg
	} else {
		resolved, err := hermesapi.LoadConfig("", "")
		if err != nil {
			return nil, err
		}
		cfg = resolved
	}
	a, err := hermes.Open(cfg)
	if err != nil {
		return nil, err
	}
	h.a = a
	log.Printf("roost: hermes service = %s (%s)", a.Endpoint(), cfg.URLSource)
	return a, nil
}

func (h *hermesSource) Sessions(ctx context.Context) ([]proto.Session, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	// Default listing: foreground sources only, newest activity first.
	sessions, err := a.List(ctx, agent.ListOptions{})
	return sessions, hinted(a, err)
}

// ChannelKind implements localChannel (channel.go): this Source talks to the
// Hermes service on this machine, with no roost hub in between.
func (h *hermesSource) ChannelKind() channelKind { return channelDirectHermes }

func (h *hermesSource) Transcript(ctx context.Context, id string) ([]proto.Event, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	events, _, err := a.Transcript(ctx, id, agent.Cursor{}, 0)
	return events, hinted(a, err)
}

// Search asks Hermes' own index (M22-S1's direct half): the same adapter call
// `roostd search` makes, with the source filter left to the adapter. The app's
// field does not filter by source yet, so only query and limit cross over. It
// makes the desktop build searchable without a hub in between, which is what
// the field would otherwise be missing on this channel.
func (h *hermesSource) Search(ctx context.Context, query string, limit int) ([]proto.SearchHit, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	hits, err := a.Search(ctx, query, agent.SearchOptions{Limit: limit})
	return hits, hinted(a, err)
}

// Send runs one turn through the service (session.resume/create +
// prompt.submit). The turn's context is the UI's: cancelling it (the Cancel
// button) interrupts the turn in the gateway instead of killing a child process.
func (h *hermesSource) Send(ctx context.Context, req SendRequest) (SendResult, error) {
	a, err := h.adapter()
	if err != nil {
		return SendResult{}, err
	}
	res, err := a.Send(ctx, agent.SendRequest{
		SessionID: req.SessionID,
		New:       req.New,
		Cwd:       req.Cwd,
		Text:      req.Text,
		OnEvent:   req.OnEvent,
	})
	if err != nil {
		err = hinted(a, err)
		// A turn that failed still names the session it ran in; report the id so
		// the UI keeps pointing at it.
		if res == nil {
			return SendResult{}, err
		}
		return SendResult{SessionID: res.SessionID, Text: res.Text}, err
	}
	return SendResult{SessionID: res.SessionID, Text: res.Text}, nil
}

// Interrupt stops the turn a session is running in the service (M25-I1's
// direct half): the same call `roostd interrupt` makes, and the one the
// composer's Cancel cannot make for a turn this window never started — the
// user's own terminal or Feishu has the agent busy, and there is no local
// child process to cancel. The agent keeps its process; it is asked to stop.
func (h *hermesSource) Interrupt(ctx context.Context, sessionID string) error {
	a, err := h.adapter()
	if err != nil {
		return err
	}
	return hinted(a, a.Interrupt(ctx, sessionID))
}

// Approvals lists what the service is blocked on (M21-A1's direct half): the
// adapter's own pending map, the same one `roostd approvals --hub …` reads
// through a hub. Without this the desktop build could see a task waiting for a
// person and do nothing about it unless a hub was running.
func (h *hermesSource) Approvals(ctx context.Context) ([]proto.Approval, error) {
	a, err := h.adapter()
	if err != nil {
		return nil, err
	}
	return a.Pending(), nil
}

// Approve answers one pending approval with one of the service's choices.
func (h *hermesSource) Approve(ctx context.Context, requestID, choice string) error {
	a, err := h.adapter()
	if err != nil {
		return err
	}
	return hinted(a, a.Approve(requestID, choice))
}

// Answer answers a pending clarify with {question id: text}.
func (h *hermesSource) Answer(ctx context.Context, requestID string, answers map[string]string) error {
	a, err := h.adapter()
	if err != nil {
		return err
	}
	return hinted(a, a.Answer(requestID, answers))
}

// Reply answers a sudo/secret prompt with the one string it asked for (M58-H30).
func (h *hermesSource) Reply(ctx context.Context, requestID, value string) error {
	a, err := h.adapter()
	if err != nil {
		return err
	}
	return hinted(a, a.Reply(requestID, value))
}

// hinted attaches the adapter's explanation of a *refused credential* to the
// error the window shows (M30-H13, M26-H12's blind spot 3).
//
// A 401 from the service is two different problems with two different fixes —
// "this instance wants a browser login, so there is no token to send" versus
// "the token you sent is wrong" — and only the adapter can tell them apart
// (internal/hermes/authmode.go reads the service's own /api/status). The CLI
// has printed that sentence since M26-H12; the desktop build, which shows the
// adapter's error verbatim, printed "HTTP 401" and stopped.
//
// It is a wrapper rather than a rewrite: the original error stays wrapped, so
// errors.As/Is and the connection verdict (conn.go) see exactly what they saw
// before. An adapter with nothing to say returns the error untouched, which is
// every non-401 failure (roost never invents a cause — PRINCIPLES.md rule 9).
func hinted(a *hermes.Adapter, err error) error {
	if a == nil || err == nil {
		return err
	}
	hint := strings.TrimSpace(a.AuthHint(err))
	if hint == "" {
		return err
	}
	return &hintedError{err: err, hint: hint}
}

// hintedError is "the adapter's error, plus the one thing a person can do".
type hintedError struct {
	err  error
	hint string
}

func (e *hintedError) Error() string { return e.err.Error() + " — " + e.hint }

func (e *hintedError) Unwrap() error { return e.err }
