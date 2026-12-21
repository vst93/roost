package hermes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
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
	// SeatableProfiles is who may be seated in a room. Nothing here reads it
	// yet; it is decoded because a gateway that cannot name the profiles it
	// would seat has not really answered the capability question.
	SeatableProfiles []string `json:"seatable_profiles"`
}

// has reports whether the gateway listed one of its own methods. An answer that
// does not list it is not support, whatever else the frame carried.
func (c groupCapabilities) has(method string) bool {
	for _, m := range c.Methods {
		if m == method {
			return true
		}
	}
	return false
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
//
// The record names the socket it was made on rather than the adapter, because
// the adapter outlives a reconnect: a gateway that gained or lost the groups
// family would otherwise be answered for from a stale probe for the life of the
// process. A new socket is a new question.
type roomSupport struct {
	mu      sync.Mutex
	conn    *wsConn
	checked bool
	ok      bool
}

// checkGroups asks the gateway whether it has the groups family, once per
// connection. The lock is held across the probe so two concurrent refreshes
// cannot both ask, and so the answer they share is one answer.
func (a *Adapter) checkGroups(ctx context.Context) error {
	w, err := a.conn(ctx)
	if err != nil {
		return err
	}
	a.rooms.mu.Lock()
	defer a.rooms.mu.Unlock()
	if a.rooms.conn == w && a.rooms.checked {
		if a.rooms.ok {
			return nil
		}
		return &adapter.Unsupported{What: "group chats"}
	}
	raw, err := w.call(ctx, "groups.capabilities", map[string]any{})
	if err != nil {
		if isMethodUnavailable(err) {
			a.rooms.conn, a.rooms.checked, a.rooms.ok = w, true, false
			return &adapter.Unsupported{What: "group chats"}
		}
		// A real failure says nothing about whether the gateway has groups, so
		// it is not remembered: the next refresh asks again.
		return groupFailure("groups.capabilities", err)
	}
	var caps groupCapabilities
	if err := json.Unmarshal(raw, &caps); err != nil || !caps.has("groups.list") {
		// An answer that does not decode, or that does not list the method this
		// client is about to call, is not support: drawing a section over it
		// would only turn the next request into an error on screen.
		a.rooms.conn, a.rooms.checked, a.rooms.ok = w, true, false
		return &adapter.Unsupported{What: "group chats"}
	}
	a.rooms.conn, a.rooms.checked, a.rooms.ok = w, true, true
	return nil
}

// Rooms implements adapter.RoomReader.
//
// One call lists the rooms and one call per room reads its state, because the
// list does not carry the driver status or the room's own context — the two
// things the sidebar row shows. The state calls run a few at a time rather than
// one after another: a single slow room would otherwise spend the caller's whole
// budget and leave every later room without its state.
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
	rawRooms := make([]groupRoom, 0, len(listed.Rooms))
	listedIDs := make(map[string]bool, len(listed.Rooms))
	for _, r := range listed.Rooms {
		if r.Disbanded || r.DisbandedA > 0 {
			continue
		}
		listedIDs[r.RoomID] = true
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
		rooms = append(rooms, room)
		rawRooms = append(rawRooms, r)
	}

	// The list is authoritative for membership; the state call adds what the
	// room is doing. A room whose revision, sequence and timestamp are unchanged
	// since its last state read keeps the cached state instead of paying another
	// round trip for the same answer. Only state that was actually read is
	// cached, so a failed room is retried on the next refresh.
	const roomStateTTL = 5 * time.Minute
	a.roomCacheMu.Lock()
	if a.roomCacheConn != w {
		a.roomCacheConn = w
		a.roomCache = map[string]cachedRoomState{}
	}
	if a.roomCache == nil {
		a.roomCache = map[string]cachedRoomState{}
	}
	for id := range a.roomCache {
		if !listedIDs[id] {
			delete(a.roomCache, id)
		}
	}
	a.roomCacheMu.Unlock()

	states := make([]*groupState, len(rooms))
	var missing []int
	for i, r := range rawRooms {
		a.roomCacheMu.Lock()
		cached, ok := a.roomCache[r.RoomID]
		a.roomCacheMu.Unlock()
		if ok && cached.revision == r.Revision && cached.latestSeq == r.LatestSeq &&
			cached.updatedAt == r.UpdatedAt && time.Since(cached.at) < roomStateTTL {
			st := cached.state
			states[i] = &st
			continue
		}
		missing = append(missing, i)
	}

	// A state failure must not hide a room that the list just reported, so each
	// answer is folded into its own room as it arrives, and the first real
	// failure is carried out with the rooms: a room drawn without its driver is
	// a smaller loss than a room that silently lost it.
	var stateErr error
	var errMu sync.Mutex
	forEachBounded(len(missing), roomStateConcurrency, func(pos int) {
		i := missing[pos]
		r := rawRooms[i]
		st, err := a.roomState(ctx, w, rooms[i].ID)
		if err == nil {
			states[i] = &st
			a.roomCacheMu.Lock()
			if a.roomCacheConn == w {
				a.roomCache[r.RoomID] = cachedRoomState{
					revision: r.Revision, latestSeq: r.LatestSeq, updatedAt: r.UpdatedAt,
					state: st, at: time.Now(),
				}
			}
			a.roomCacheMu.Unlock()
			return
		}
		if adapter.IsUnsupported(err) {
			return
		}
		errMu.Lock()
		if stateErr == nil {
			stateErr = err
		}
		errMu.Unlock()
	})
	for i := range rooms {
		if states[i] != nil {
			applyRoomState(&rooms[i], *states[i])
		}
	}

	sort.SliceStable(rooms, func(i, j int) bool { return rooms[i].Updated.After(rooms[j].Updated) })
	return rooms, stateErr
}

// invalidateRoomCache drops cached room states after the gateway says a room
// changed, so the next read asks for fresh driver status.
func (a *Adapter) invalidateRoomCache() {
	a.roomCacheMu.Lock()
	a.roomCache = map[string]cachedRoomState{}
	a.roomCacheMu.Unlock()
}

// roomStateConcurrency is how many rooms are asked for their state at once. The
// fan-out is small on purpose: the point is that one slow room cannot spend the
// whole budget, not that a gateway is flooded.
const roomStateConcurrency = 4

// roomStateTimeout bounds one room's state call. A gateway that answers the
// list but stalls on one room's driver must cost that room, not the rest.
var roomStateTimeout = 5 * time.Second

// forEachBounded runs fn for every index up to n, at most `width` at a time, and
// waits for all of them. It is the smallest fan-out that keeps a slow call from
// serialising the ones behind it.
func forEachBounded(n, width int, fn func(i int)) {
	if n <= 0 {
		return
	}
	if width < 1 {
		width = 1
	}
	sem := make(chan struct{}, width)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		sem <- struct{}{}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			defer func() { <-sem }()
			fn(i)
		}(i)
	}
	wg.Wait()
}

// roomState reads one room's state. It is a separate call because `groups.list`
// is cheap and `groups.state` carries the live driver.
func (a *Adapter) roomState(ctx context.Context, w *wsConn, roomID string) (groupState, error) {
	ctx, cancel := context.WithTimeout(ctx, roomStateTimeout)
	defer cancel()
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

// RoomTranscript implements adapter.RoomReader: a room's log as events.
//
// `groups.log` pages forward by sequence, so the walk starts at zero and reads
// every page it is offered. The newest events are the ones a person is looking
// at, so the answer is the newest `limit` of what was read and HasMore says that
// older readable events were dropped — the same shape a session page has, where
// the pane opens at the tail and scrolls back.
func (a *Adapter) RoomTranscript(ctx context.Context, key core.SessionKey, limit int) (adapter.TranscriptPage, error) {
	roomID, ok := core.RoomIDOf(key)
	if !ok {
		return adapter.TranscriptPage{}, &adapter.NoSession{ID: key.ID}
	}
	if err := a.checkGroups(ctx); err != nil {
		return adapter.TranscriptPage{}, err
	}
	w, err := a.conn(ctx)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	// The page cap is the same kind of bound the session transcript has: a room
	// that keeps answering "there is more" must not turn one read into an
	// unbounded walk.
	const (
		pageSize = 500
		pageCap  = 40
	)
	var events []core.Event
	var since, cursor int64
	capped := false
	for page := 0; page < pageCap; page++ {
		raw, err := w.call(ctx, "groups.log", map[string]any{
			"room_id": roomID, "since_seq": since, "limit": pageSize,
		})
		if err != nil {
			return adapter.TranscriptPage{}, groupFailure("groups.log", err)
		}
		var body struct {
			Events  []groupEvent `json:"events"`
			Cursor  int64        `json:"cursor"`
			HasMore bool         `json:"has_more"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			return adapter.TranscriptPage{}, fmt.Errorf("hermes: groups.log: %w", err)
		}
		if len(body.Events) == 0 {
			break
		}
		next := since
		for _, e := range body.Events {
			if e.Seq > next {
				next = e.Seq
			}
		}
		// A gateway that answers the same page again without advancing would
		// otherwise be appended forty times over. Both the sequence the walk
		// moves on and the cursor the gateway reports have to move, because a
		// cursor that repeats is the same page however the events look. The
		// check comes before the append: a repeated page contributes nothing.
		if next <= since || (body.Cursor > 0 && body.Cursor <= cursor) {
			break
		}
		for _, e := range body.Events {
			if ev, ok := roomEvent(roomID, e); ok {
				events = append(events, ev)
			}
		}
		since, cursor = next, body.Cursor
		if !body.HasMore {
			break
		}
		if page == pageCap-1 {
			capped = true
		}
	}
	page := adapter.TranscriptPage{Events: events}
	if since > 0 {
		page.Cursor = strconv.FormatInt(since, 10)
	}
	// HasMore is about events a person can read, not about the log's length: the
	// cap cutting the walk short is only "more" if readable events may sit past
	// it. The newest events are what the pane shows, so the rest are dropped.
	if limit > 0 && len(events) > limit {
		page.Events = events[len(events)-limit:]
		page.HasMore = true
	} else if capped {
		page.HasMore = true
	}
	return page, nil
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
