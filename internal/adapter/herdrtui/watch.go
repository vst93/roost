package herdrtui

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

var (
	errEventsLost      = errors.New("herdr: events lost; resubscribe required")
	errTopologyChanged = errors.New("herdr: pane topology changed; resubscribe required")
)

// Watch consumes Herdr's long-lived events.subscribe stream. The subscription
// is deliberately scoped to the panes returned by List; status events are
// authoritative projections from Herdr and do not require parsing the screen.
// A lost subscription is reconciled by listing again before subscribing.
func (a *Adapter) Watch(ctx context.Context, emit func(core.Notice)) error {
	a.watchMu.Lock()
	a.watchEmit = emit
	a.watchActive = true
	a.watchMu.Unlock()
	defer func() {
		a.watchMu.Lock()
		a.watchEmit = nil
		a.watchActive = false
		a.watchMu.Unlock()
	}()

	// The client lists before starting Watch, so an immediate second List is a
	// duplicate set of RPCs. Reuse that result when it is fresh; a direct
	// Watch call (no prior List) still lists first.
	needList := !a.freshList()
	recovered := false
	delaySubscribe := false
	for {
		if ctx.Err() != nil {
			return nil
		}
		if needList {
			listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
			sessions, listErr := a.List(listCtx)
			cancel()
			if listErr != nil {
				if ctx.Err() != nil {
					return nil
				}
				return listErr
			}
			for _, session := range sessions {
				if session.Agent != "" || recovered {
					a.emitNotice(core.Notice{Session: session.ID, Status: session.Status})
				}
			}
			if recovered {
				// A source-wide notice wakes the open transcript and terminal
				// screen so a missed event stream converges at once.
				a.emitNotice(core.Notice{})
			}
			recovered = false
		}
		if delaySubscribe {
			delaySubscribe = false
			if !waitWatch(ctx, time.Second) {
				return nil
			}
		}
		needList = true
		a.mu.Lock()
		paneIDs := make([]string, 0, len(a.agentPanes))
		for paneID := range a.agentPanes {
			paneIDs = append(paneIDs, paneID)
		}
		a.mu.Unlock()

		// Subscribing with topology events only is valid when no agent pane is
		// open yet. It receives pane.created and wakes this loop instead of
		// re-listing the whole runtime every second waiting for one.
		err := a.watchSubscription(ctx, paneIDs)
		if ctx.Err() != nil {
			return nil
		}
		if adapter.IsUnsupported(err) {
			return err
		}
		if err == nil {
			return nil
		}
		// Any lost or broken event stream must list and clear derived caches
		// before it re-subscribes: errEventsLost, a topology change, or a
		// transport/runtime error all leave the old pane set and screens stale.
		a.resetStreamCaches()
		recovered = true
		needList = true
		delaySubscribe = true
	}
}

func waitWatch(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func (a *Adapter) watchSubscription(ctx context.Context, paneIDs []string) error {
	conn, err := a.dialSubscription(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	subscriptions := make([]map[string]any, 0, len(paneIDs))
	for _, paneID := range paneIDs {
		subscriptions = append(subscriptions, map[string]any{
			"type": "pane.agent_status_changed", "pane_id": paneID,
		})
	}
	// A topology or agent-detection event causes the next loop to list again
	// and subscribe to the new set of pane ids, so a pane created after startup
	// does not stay on the list interval forever. `pane.updated` carries a pane
	// whose metadata changed (the Pi extension's report, a renamed pane), which
	// is what makes a route or context reading show up without waiting for the
	// next list refresh.
	subscriptions = append(subscriptions,
		map[string]any{"type": "pane.created"},
		map[string]any{"type": "pane.closed"},
		map[string]any{"type": "pane.updated"},
		map[string]any{"type": "pane.agent_detected"},
	)
	request := map[string]any{
		"id": "roost:agent-status", "method": "events.subscribe",
		"params": map[string]any{"subscriptions": subscriptions},
	}
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	if _, err := conn.Write(append(body, '\n')); err != nil {
		return &adapter.Unavailable{Addr: a.socket, Err: err}
	}

	rd := bufio.NewReaderSize(conn, 64<<10)
	line, err := readLine(rd)
	if err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return &adapter.Unavailable{Addr: a.socket, Err: err}
	}
	var ack struct {
		Result *struct {
			Type string `json:"type"`
		} `json:"result"`
		Error *rpcError `json:"error"`
	}
	if err := json.Unmarshal(line, &ack); err != nil {
		return fmt.Errorf("herdr events.subscribe answer: %w", err)
	}
	if ack.Error != nil {
		if ack.Error.Code == "unknown_method" || ack.Error.Code == "method_not_found" {
			return &adapter.Unsupported{What: "herdr events.subscribe"}
		}
		return ack.Error
	}
	if ack.Result == nil || ack.Result.Type != "subscription_started" {
		return errors.New("herdr events.subscribe did not start a subscription")
	}

	for {
		line, err := readLine(rd)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return &adapter.Unavailable{Addr: a.socket, Err: err}
		}
		var event struct {
			Event string          `json:"event"`
			Data  json.RawMessage `json:"data"`
			Error *rpcError       `json:"error"`
		}
		if err := json.Unmarshal(line, &event); err != nil {
			return fmt.Errorf("herdr events.subscribe event: %w", err)
		}
		if event.Error != nil {
			if event.Error.Code == "events_lost" {
				return errEventsLost
			}
			return event.Error
		}
		switch event.Event {
		case "pane_created", "pane.created", "pane_closed", "pane.closed", "pane.agent_detected", "pane.agent.detected":
			return errTopologyChanged
		case "pane.agent_status_changed", "pane.agent.status_changed":
			var d struct {
				PaneID      string `json:"pane_id"`
				AgentStatus string `json:"agent_status"`
			}
			if json.Unmarshal(event.Data, &d) != nil || d.PaneID == "" {
				continue
			}
			// The turn's end is when the session file just gained a response;
			// reading it now puts the new occupancy on the row immediately
			// instead of at the next list refresh. A /new or /clear in the
			// terminal can also replace the session file with a new path while
			// leaving no pane.updated event, so re-resolve the file before the
			// reload rather than trusting the cached path.
			a.forgetSessionFile(d.PaneID)
			a.emitNotice(core.Notice{Session: d.PaneID, Status: statusOf(d.AgentStatus), Usage: a.paneUsage(ctx, d.PaneID, nil, true), TranscriptChanged: true})
		case "pane_updated", "pane.updated":
			var p agentEntry
			if json.Unmarshal(event.Data, &p) != nil || p.PaneID == "" {
				var wrapped struct {
					Pane agentEntry `json:"pane"`
				}
				if json.Unmarshal(event.Data, &wrapped) != nil || wrapped.Pane.PaneID == "" {
					continue
				}
				p = wrapped.Pane
			}
			changed := a.recordPane(p)
			a.forgetScreen(p.PaneID)
			ref := core.SessionRef{}
			if sr := sessionReference(p.AgentSession); sr != nil {
				ref = *sr
			}
			a.emitNotice(core.Notice{Session: p.PaneID, Usage: a.paneUsage(ctx, p.PaneID, &p, true), AgentSession: &ref, TranscriptChanged: changed})
		}
	}
}

func (a *Adapter) dialSubscription(ctx context.Context) (net.Conn, error) {
	if a.cfg.Dial != nil {
		conn, err := a.cfg.Dial(ctx)
		if err != nil {
			return nil, &adapter.Unavailable{Addr: a.socket, Err: err}
		}
		return conn, nil
	}
	if a.socket == "" {
		return nil, &adapter.Unavailable{Err: errors.New("no herdr socket")}
	}
	conn, err := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, "unix", a.socket)
	if err != nil {
		return nil, &adapter.Unavailable{Addr: a.socket, Err: err}
	}
	return conn, nil
}
