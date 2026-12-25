package hermes

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/vst93/roost/internal/core"
)

// The live-work half of a session's state.
//
// `session.active_list` answers "is the turn running", and it answers idle the
// moment the turn writes its reply. A turn that started a background process
// (`terminal(background=true)`) or delegated to a subagent leaves work running
// after it: Hermes keeps that work in a process registry and a subagent
// registry, and its own clients read the second feed, `subagent.roster`, to
// show the conversation as still running. Without it a conversation with a
// background job alive reads as stopped, which is the one thing a person
// watching a long job needs to see.
//
// `subagent.roster` takes no session id and needs no attach: it is the
// gateway's process-wide answer, keyed by stored session id, of how many
// background processes and live subagents each conversation has.

// rosterRow is one entry of `subagent.roster`.
type rosterRow struct {
	SessionID  string `json:"session_id"`
	Subagents  int    `json:"subagents"`
	Background int    `json:"background"`
}

// rosterWork reads `subagent.roster` and returns stored session id -> live
// work. A gateway without the method answers "not found" once and the adapter
// stops asking; a gateway whose roster is empty answers ok with no rows.
func (a *Adapter) rosterWork(ctx context.Context, connect bool) (map[string]core.BackgroundWork, bool) {
	if a.rosterUnsupported.Load() {
		return nil, false
	}
	var w *wsConn
	if connect {
		var err error
		w, err = a.conn(ctx)
		if err != nil {
			return nil, false
		}
	} else {
		a.mu.Lock()
		w = a.ws
		a.mu.Unlock()
		if w == nil {
			return nil, false
		}
		select {
		case <-w.closed:
			return nil, false
		default:
		}
	}
	callCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, err := w.call(callCtx, "subagent.roster", map[string]any{})
	if err != nil {
		if isMethodNotFound(err) || isMethodUnavailable(err) {
			a.rosterUnsupported.Store(true)
		}
		return nil, false
	}
	var payload struct {
		Sessions []rosterRow `json:"sessions"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, false
	}
	out := make(map[string]core.BackgroundWork, len(payload.Sessions))
	for _, row := range payload.Sessions {
		id := strings.TrimSpace(row.SessionID)
		if id == "" {
			continue
		}
		work := core.BackgroundWork{Processes: row.Background, Subagents: row.Subagents}
		if work.Empty() {
			continue
		}
		out[id] = work
	}
	return out, true
}

// statusWithWork folds the roster's live work into the turn's status.
//
// A turn that is working or waiting keeps its word: an approval is louder than
// a background job, and a running turn is already in the running section. Only
// a conversation the turn reports as quiet gains the background word from the
// work still running outside it.
func statusWithWork(status core.Status, work core.BackgroundWork) core.Status {
	return status.WithBackground(work)
}
