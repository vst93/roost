package hermes

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/hermes"
	"github.com/vst93/roost/internal/proto"
)

// Send implements agent.Adapter's write side over the service API:
//
//	session.resume {session_id}   when the caller named an existing session
//	session.create {source, cwd}  for --new (source "roost", falling back to "tool")
//	prompt.submit  {session_id, text}
//	…events…                      until message.complete or an error
//
// There is no child process any more: the turn runs inside the gateway the user
// already has open, so it is the same session they see, it can be interrupted,
// and its approval requests reach roost (M7-H1 §1).
func (a *Adapter) Send(ctx context.Context, req agent.SendRequest) (*agent.SendResult, error) {
	if err := validateSendRequest(req); err != nil {
		return nil, err
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	client, err := a.waitConnected(ctx)
	if err != nil {
		return nil, err
	}
	conn, err := client.Conn()
	if err != nil {
		return nil, err
	}
	sess, err := a.ensureSession(ctx, conn, req)
	if err != nil {
		return nil, a.wrap(err)
	}

	// The sink is per turn: events for this session land here while Send reads
	// them, so a delta cannot be delivered twice and an old turn cannot bleed
	// into a new one. Two concurrent turns in one session would have to share it,
	// and the second would silently starve, so that is refused instead.
	sink := make(chan proto.SendEvent, eventBuffer)
	a.mu.Lock()
	if sess.sink != nil {
		a.mu.Unlock()
		return nil, fmt.Errorf("hermes: a turn is already running in session %s", sess.storedID)
	}
	sess.sink = sink
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		if sess.sink == sink {
			sess.sink = nil
		}
		a.mu.Unlock()
	}()

	started := time.Now()
	var submit struct {
		Status string `json:"status"`
	}
	if err := conn.CallInto(ctx, "prompt.submit", map[string]any{
		"session_id": sess.runtimeID,
		"text":       req.Text,
	}, &submit); err != nil {
		if hermes.IsUnknownSession(err) {
			return nil, &agent.NoSession{Msg: fmt.Sprintf("hermes: unknown session %q: %v", req.SessionID, err), Err: err}
		}
		return nil, a.wrap(err)
	}

	res := &agent.SendResult{
		SessionID:   sess.storedID,
		SessionFrom: "ws",
	}
	var text strings.Builder
	terminal := false

	for !terminal {
		select {
		case <-ctx.Done():
			// Stop the turn instead of leaving it running behind a dead client:
			// the same thing the user's own interrupt button does.
			interruptCtx, cancelInterrupt := context.WithTimeout(context.Background(), 10*time.Second)
			_ = conn.CallInto(interruptCtx, "session.interrupt", map[string]any{"session_id": sess.runtimeID}, nil)
			cancelInterrupt()
			res.Events = append(res.Events, proto.SendEvent{
				Seq:       int(sess.lastSeq) + 1,
				Type:      proto.EventError,
				Frame:     "timeout",
				SessionID: sess.storedID,
				Error:     ctx.Err().Error(),
				Timestamp: time.Now().UTC(),
			})
			res.Text = text.String()
			res.Duration = time.Since(started)
			return res, &TimeoutError{Timeout: timeout, Err: ctx.Err()}
		case out, ok := <-sink:
			if !ok {
				return res, errors.New("hermes: event stream closed mid-turn")
			}
			res.Events = append(res.Events, out)
			switch out.Type {
			case proto.EventAssistantText:
				text.WriteString(out.Text)
			case proto.EventTurnResult:
				terminal = true
				if out.Text != "" {
					text.Reset()
					text.WriteString(out.Text)
				}
				if out.Error != "" {
					res.Events = append(res.Events, proto.SendEvent{
						Seq:       out.Seq + 1,
						Type:      proto.EventError,
						Frame:     "message.complete",
						SessionID: sess.storedID,
						Error:     out.Error,
						Timestamp: time.Now().UTC(),
					})
				}
			}
			if req.OnEvent != nil {
				if err := req.OnEvent(out); err != nil {
					// The caller stopped listening: interrupt rather than leave a
					// turn nobody is watching.
					interruptCtx, cancelInterrupt := context.WithTimeout(context.Background(), 10*time.Second)
					_ = conn.CallInto(interruptCtx, "session.interrupt", map[string]any{"session_id": sess.runtimeID}, nil)
					cancelInterrupt()
					res.Text = text.String()
					res.Duration = time.Since(started)
					return res, err
				}
			}
		}
	}

	res.Text = text.String()
	res.Duration = time.Since(started)
	if last := res.Events[len(res.Events)-1]; last.Error != "" {
		return res, fmt.Errorf("hermes: turn failed: %s", last.Error)
	}
	return res, nil
}

// Interrupt implements agent.Adapter's interrupt: `session.interrupt` stops the
// turn that is running in the gateway (the same button the user has).
func (a *Adapter) Interrupt(ctx context.Context, sessionID string) error {
	if sessionID == "" {
		return errors.New("hermes: interrupt: session id is required")
	}
	client, err := a.waitConnected(ctx)
	if err != nil {
		return err
	}
	conn, err := client.Conn()
	if err != nil {
		return err
	}
	sess := a.lookupStored(sessionID)
	if sess == nil {
		// Not resumed on this connection yet: resume so the interrupt names a
		// runtime session the gateway knows.
		var snap snapshot
		if err := conn.CallInto(ctx, "session.resume", map[string]any{"session_id": sessionID}, &snap); err != nil {
			if hermes.IsUnknownSession(err) {
				return &agent.NoSession{Msg: fmt.Sprintf("hermes: unknown session %q: %v", sessionID, err), Err: err}
			}
			return a.wrap(err)
		}
		sess = a.remember(snap, sessionID)
	}
	var out struct {
		Status string `json:"status"`
	}
	if err := conn.CallInto(ctx, "session.interrupt", map[string]any{"session_id": sess.runtimeID}, &out); err != nil {
		return a.wrap(err)
	}
	return nil
}

// TimeoutError is a turn that ran out of time and was interrupted. It is its own
// type so a caller can map it to "504" without parsing prose.
type TimeoutError struct {
	Timeout time.Duration
	Err     error
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("hermes: turn timed out after %s (interrupted); %v", e.Timeout, e.Err)
}

func (e *TimeoutError) Unwrap() error { return e.Err }

// validateSendRequest enforces the CLI contract at the adapter boundary so no
// caller can smuggle in an ambiguous turn (spec: --id and --new are mutually
// exclusive, --cwd only applies to --new).
func validateSendRequest(req agent.SendRequest) error {
	switch {
	case req.New && req.SessionID != "":
		return errors.New("hermes: --id and --new are mutually exclusive")
	case !req.New && req.SessionID == "":
		return errors.New("hermes: one of --id or --new is required")
	case !req.New && req.Cwd != "":
		return errors.New("hermes: --cwd only applies to --new")
	case strings.TrimSpace(req.Text) == "":
		return errors.New("hermes: --text is required")
	}
	return nil
}
