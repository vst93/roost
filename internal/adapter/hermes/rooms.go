package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Group chats.
//
// A room is not a session. The service keeps it in its own log with its own
// sequence numbers, its own members and its own id, and it hands all of that
// out through the `groups.*` JSON-RPC family on the socket this adapter already
// holds. Nothing here goes through `/api/sessions`.
//
// The shapes were read off a live gateway, and three of them are not what the
// method names suggest:
//
//   - `groups.context` is a *writer* (it takes an event_id and sets the room's
//     purpose/notes). Reading the room's context is a field of `groups.state`,
//     which is why nothing here calls `groups.context`.
//   - `groups.log` pages by `since_seq`, not by an offset, and its answer
//     carries `cursor` (the newest seq returned) with `has_more`.
//   - `groups.capabilities` reports `seatable_profiles`, which is the only
//     authoritative list of who may be seated; `groups.list` alone does not
//     say.
//
// A gateway that predates the family answers `-32601`, which is reported as
// adapter.Unsupported so the sidebar draws no room section at all instead of an
// error. Any other failure is real and is returned.

// rpcMethodUnavailable is the JSON-RPC error code for "no such method".
const rpcMethodUnavailable = -32601

// groupCapabilities is the subset of `groups.capabilities` this client reads.
type groupCapabilities struct {
	Methods []string `json:"methods"`
	// SeatableProfiles is who may be seated in a room. It is kept so a future
	// writer can offer exactly the profiles the service would accept.
	SeatableProfiles []string `json:"seatable_profiles"`
}

// groupRoom is one room as `groups.list` and `groups.state` report it.
type groupRoom struct {
	RoomID     string        `json:"room_id"`
	Name       string        `json:"name"`
	Members    []groupMember `json:"members"`
	Revision   int64         `json:"revision"`
	CreatedAt  float64       `json:"created_at"`
	UpdatedAt  float64       `json:"updated_at"`
	LatestSeq  int64         `json:"latest_seq"`
	Disbanded  bool          `json:"disbanded"`
	DisbandedA float64       `json:"disbanded_at"`
}

type groupMember struct {
	Handle      string `json:"handle"`
	MemberID    string `json:"member_id"`
	Profile     string `json:"profile"`
	DisplayName string `json:"display_name"`
}

// groupState is the subset of `groups.state` this client reads.
type groupState struct {
	Room        groupRoom `json:"room"`
	ChangeEvent bool      `json:"change_events"`
	Context     *struct {
		Purpose      string `json:"purpose"`
		Notes        string `json:"notes"`
		Routing      string `json:"routing"`
		LeadMemberID string `json:"lead_member_id"`
	} `json:"context"`
	DriverStatus *struct {
		Running  bool           `json:"running"`
		Working  bool           `json:"working"`
		Blocked  bool           `json:"blocked"`
		Counts   map[string]int `json:"counts"`
		Activity []struct {
			MemberID   string  `json:"member_id"`
			Status     string  `json:"status"`
			Tool       string  `json:"tool"`
			RoundIndex int     `json:"round_index"`
			StartedAt  float64 `json:"started_at"`
			ProgressAt float64 `json:"progress_at"`
		} `json:"member_activity"`
	} `json:"driver_status"`
}

// groupEvent is one entry of `groups.log`.
type groupEvent struct {
	RoomID    string          `json:"room_id"`
	Seq       int64           `json:"seq"`
	EventID   string          `json:"event_id"`
	Kind      string          `json:"kind"`
	Actor     groupActor      `json:"actor"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt float64         `json:"created_at"`
}

type groupActor struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Profile string `json:"profile"`
}

// Room support is probed once per connection and remembered, so a gateway
// without groups is asked exactly once rather than on every refresh.
type roomSupport struct {
	mu      sync.Mutex
	checked bool
	ok      bool
}

// Rooms implements adapter.RoomReader.
//
// One call lists the rooms and one call per room reads its state, because the
// list does not carry the driver status or the room's own context — the two
// things the sidebar row shows. The number of rooms is small (a handful per
// gateway), so this is a bounded fan-out rather than a paging problem.
func (a *Adapter) Rooms(ctx context.Context) ([]core.Room, error) {
	if err := a.checkGroups(ctx); err != nil {
		return nil, err
	}
	w, err := a.conn(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := w.call(ctx, "groups.list", map[string]any{})
	if err != nil {
		return nil, groupFailure("groups.list", err)
	}
	var listed struct {
		Rooms []groupRoom `json:"rooms"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return nil, fmt.Errorf("hermes: groups.list: %w", err)
	}
	rooms := make([]core.Room, 0, len(listed.Rooms))
	for _, r := range listed.Rooms {
		if r.Disbanded || r.DisbandedA > 0 {
			continue
		}
		room := core.Room{
			Source:    a.cfg.SourceID,
			ID:        r.RoomID,
			Name:      r.Name,
			LatestSeq: r.LatestSeq,
			Updated:   unixFloat(r.UpdatedAt),
		}
		for _, m := range r.Members {
			room.Members = append(room.Members, core.RoomMember{
				ID: m.MemberID, Handle: m.Handle, Profile: m.Profile, DisplayName: m.DisplayName,
			})
		}
		// The list is authoritative for membership; the state call adds what
		// the room is doing. A state failure must not hide a room that the
		// list just reported, so it is folded in only when it arrives.
		if st, err := a.roomState(ctx, w, r.RoomID); err == nil {
			applyRoomState(&room, st)
		}
		rooms = append(rooms, room)
	}
	sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].Updated.After(rooms[j].Updated) })
	return rooms, nil
}

// roomState reads one room's state. It is a separate call because `groups.list`
// is cheap and `groups.state` carries the live driver.
func (a *Adapter) roomState(ctx context.Context, w *wsConn, roomID string) (groupState, error) {
	raw, err := w.call(ctx, "groups.state", map[string]any{"room_id": roomID})
	if err != nil {
		return groupState{}, groupFailure("groups.state", err)
	}
	var st groupState
	if err := json.Unmarshal(raw, &st); err != nil {
		return groupState{}, fmt.Errorf("hermes: groups.state: %w", err)
	}
	return st, nil
}

// applyRoomState folds the live half of a room into the listed one.
func applyRoomState(r *core.Room, st groupState) {
	if st.Context != nil {
		r.Purpose, r.Notes = st.Context.Purpose, st.Context.Notes
		r.Lead = st.Context.LeadMemberID
	}
	if st.DriverStatus != nil {
		d := st.DriverStatus
		r.Driver = core.RoomDriver{
			Running: d.Running, Working: d.Working, Blocked: d.Blocked,
			Settled: d.Counts["settled"], Cancelled: d.Counts["cancelled"], RunningN: d.Counts["running"],
		}
		for _, act := range d.Activity {
			at := unixFloat(act.ProgressAt)
			if at.IsZero() {
				at = unixFloat(act.StartedAt)
			}
			r.Activity = append(r.Activity, core.RoomActivity{
				MemberID: act.MemberID, Status: act.Status, Tool: act.Tool, Round: act.RoundIndex, At: at,
			})
		}
	}
	if st.Room.LatestSeq > r.LatestSeq {
		r.LatestSeq = st.Room.LatestSeq
	}
	if u := unixFloat(st.Room.UpdatedAt); u.After(r.Updated) {
		r.Updated = u
	}
}

// checkGroups asks the gateway whether it has the groups family, once.
func (a *Adapter) checkGroups(ctx context.Context) error {
	a.rooms.mu.Lock()
	checked, ok := a.rooms.checked, a.rooms.ok
	a.rooms.mu.Unlock()
	if checked {
		if ok {
			return nil
		}
		return &adapter.Unsupported{What: "group chats"}
	}
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	raw, err := w.call(ctx, "groups.capabilities", map[string]any{})
	if err != nil {
		if isMethodUnavailable(err) {
			a.rooms.mu.Lock()
			a.rooms.checked, a.rooms.ok = true, false
			a.rooms.mu.Unlock()
			return &adapter.Unsupported{What: "group chats"}
		}
		return groupFailure("groups.capabilities", err)
	}
	var caps groupCapabilities
	_ = json.Unmarshal(raw, &caps)
	a.rooms.mu.Lock()
	a.rooms.checked, a.rooms.ok = true, true
	a.rooms.mu.Unlock()
	return nil
}

// RoomTranscript implements adapter.RoomReader: a room's log as events.
//
// `groups.log` pages by sequence, so a full read walks forward from zero. The
// cap is the same kind of bound the session transcript has: a room that keeps
// answering "there is more" must not turn one read into an unbounded walk.
func (a *Adapter) RoomTranscript(ctx context.Context, key core.SessionKey, limit int) ([]core.Event, error) {
	roomID, ok := core.RoomIDOf(key)
	if !ok {
		return nil, &adapter.NoSession{ID: key.ID}
	}
	if err := a.checkGroups(ctx); err != nil {
		return nil, err
	}
	w, err := a.conn(ctx)
	if err != nil {
		return nil, err
	}
	const pageSize = 500
	var events []core.Event
	since := int64(0)
	for page := 0; page < 40; page++ {
		raw, err := w.call(ctx, "groups.log", map[string]any{
			"room_id": roomID, "since_seq": since, "limit": pageSize,
		})
		if err != nil {
			return nil, groupFailure("groups.log", err)
		}
		var body struct {
			Events  []groupEvent `json:"events"`
			Cursor  int64        `json:"cursor"`
			HasMore bool         `json:"has_more"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return nil, fmt.Errorf("hermes: groups.log: %w", err)
		}
		if len(body.Events) == 0 {
			break
		}
		for _, e := range body.Events {
			if ev, ok := roomEvent(roomID, e); ok {
				events = append(events, ev)
			}
			if e.Seq > since {
				since = e.Seq
			}
		}
		if !body.HasMore {
			break
		}
		if limit > 0 && len(events) >= limit {
			break
		}
	}
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	return events, nil
}

// roomEvent maps one room-log entry onto a transcript event.
//
// Only what a person reads becomes an event: a member's message and the user's
// own. Turn bookkeeping (assignments, settlements, tool summaries) is not
// conversation, and drawing it as prose would put machine bookkeeping in the
// middle of a discussion — the same reason a pane capture is not drawn as a
// message.
func roomEvent(roomID string, e groupEvent) (core.Event, bool) {
	at := unixFloat(e.CreatedAt)
	switch e.Kind {
	case "message.user":
		var p struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || strings.TrimSpace(p.Text) == "" {
			return core.Event{}, false
		}
		return core.Event{
			ID: e.EventID, Kind: core.EventMessage, Role: core.RoleUser,
			Text: p.Text, At: at,
		}, true
	case "message.member":
		var p struct {
			Text      string `json:"text"`
			MemberID  string `json:"member_id"`
			Round     int    `json:"round_index"`
			TurnID    string `json:"turn_id"`
			ThreadID  string `json:"thread_id"`
			TaskID    string `json:"task_id"`
			Passed    *bool  `json:"passed"`
			Discussed string `json:"discussion_event_id"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || strings.TrimSpace(p.Text) == "" {
			return core.Event{}, false
		}
		// A member's turn is an assistant reply from that member. The actor
		// carries the profile; the payload carries the room member id, which is
		// what the sidebar's member list is keyed by.
		who := e.Actor.Profile
		if who == "" {
			who = p.MemberID
		}
		return core.Event{
			ID: e.EventID, Kind: core.EventMessage, Role: core.RoleAssistant,
			Text: p.Text, At: at, Speaker: who,
		}, true
	}
	return core.Event{}, false
}

// isMethodUnavailable reports whether an RPC failure means "no such method".
func isMethodUnavailable(err error) bool {
	var e *rpcFailureError
	return errors.As(err, &e) && e.code == rpcMethodUnavailable
}

// groupFailure turns a groups.* failure into an Unsupported when the method is
// missing, so a caller can degrade quietly, and leaves anything else as it is.
func groupFailure(method string, err error) error {
	if isMethodUnavailable(err) {
		return &adapter.Unsupported{What: "group chats"}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return err
}

// unixFloat reads the service's float seconds.
func unixFloat(v float64) time.Time {
	if v <= 0 {
		return time.Time{}
	}
	sec := int64(v)
	nsec := int64((v - float64(sec)) * 1e9)
	return time.Unix(sec, nsec)
}
