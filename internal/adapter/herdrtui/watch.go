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

	for {
		if ctx.Err() != nil {
			return nil
		}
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
			if session.Agent != "" {
				a.emitNotice(core.Notice{Session: session.ID, Status: session.Status})
			}
		}
		a.mu.Lock()
		paneIDs := make([]string, 0, len(a.agentPanes))
		for paneID := range a.agentPanes {
			paneIDs = append(paneIDs, paneID)
		}
		a.mu.Unlock()
		if len(paneIDs) == 0 {
			if !waitWatch(ctx, time.Second) {
				return nil
			}
			continue
		}

		err := a.watchSubscription(ctx, paneIDs)
		if ctx.Err() != nil {
			return nil
		}
		if adapter.IsUnsupported(err) {
			return err
		}
		if errors.Is(err, errEventsLost) || errors.Is(err, errTopologyChanged) {
			if !waitWatch(ctx, time.Second) {
				return nil
			}
			continue
		}
		return err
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
	// A topology event causes the next loop to list again and subscribe to the
	// new set of pane ids. Without this, a pane created after startup would
	// remain on the five-second polling path forever.
	subscriptions = append(subscriptions,
		map[string]any{"type": "pane.created"},
		map[string]any{"type": "pane.closed"},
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
			Event string `json:"event"`
			Data  struct {
				PaneID      string `json:"pane_id"`
				AgentStatus string `json:"agent_status"`
			} `json:"data"`
			Error *rpcError `json:"error"`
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
		if event.Event == "pane_created" || event.Event == "pane_closed" {
			return errTopologyChanged
		}
		if event.Event != "pane.agent_status_changed" || event.Data.PaneID == "" {
			continue
		}
		a.emitNotice(core.Notice{Session: event.Data.PaneID, Status: statusOf(event.Data.AgentStatus)})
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
