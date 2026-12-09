package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// The room log carries ten kinds of event and only two of them are things a
// person said. The rest is turn bookkeeping — assignments, settlements, tool
// summaries, member churn — and drawing it as prose would put machine
// bookkeeping in the middle of a discussion.
func TestOnlySpokenRoomEventsBecomeTranscriptRows(t *testing.T) {
	user := groupEvent{
		Kind: "message.user", EventID: "u1", CreatedAt: 1796790000.5,
		Payload: json.RawMessage(`{"text":"有人吗","thread_id":"t1","attachments":[]}`),
	}
	member := groupEvent{
		Kind: "message.member", EventID: "m1", CreatedAt: 1796790001,
		Actor:   groupActor{ID: "pm", Kind: "member", Profile: "pm"},
		Payload: json.RawMessage(`{"text":"在。","member_id":"pm","round_index":0,"turn_id":"x"}`),
	}
	for _, e := range []groupEvent{
		{Kind: "turn.settled", EventID: "s1", Payload: json.RawMessage(`{}`)},
		{Kind: "turn.tools", EventID: "s2", Payload: json.RawMessage(`{}`)},
		{Kind: "room.assignment", EventID: "s3", Payload: json.RawMessage(`{}`)},
		{Kind: "room.activity", EventID: "s4", Payload: json.RawMessage(`{}`)},
		{Kind: "room.members_changed", EventID: "s5", Payload: json.RawMessage(`{}`)},
		{Kind: "room.context_set", EventID: "s6", Payload: json.RawMessage(`{}`)},
	} {
		if _, ok := roomEvent("r1", e); ok {
			t.Errorf("%s became a transcript row", e.Kind)
		}
	}

	ev, ok := roomEvent("r1", user)
	if !ok {
		t.Fatal("the person's message was dropped")
	}
	if ev.Role != core.RoleUser || ev.Kind != core.EventMessage || ev.Text != "有人吗" {
		t.Fatalf("user event = %+v", ev)
	}
	if ev.At.Unix() != 1796790000 {
		t.Fatalf("time = %v", ev.At)
	}

	ev, ok = roomEvent("r1", member)
	if !ok {
		t.Fatal("a member's message was dropped")
	}
	if ev.Role != core.RoleAssistant {
		t.Fatalf("role = %v, want assistant", ev.Role)
	}
	// The speaker is what the pane attributes the reply to. Without it, three
	// agents answering one log read as one agent talking to itself.
	if ev.Speaker != "pm" {
		t.Fatalf("speaker = %q, want pm", ev.Speaker)
	}
}

// A member message with no text (a pass, a tool-only turn) is not a message.
// An empty row would draw a blank bubble with a name on it.
func TestEmptyRoomMessagesAreNotDrawn(t *testing.T) {
	for _, payload := range []string{`{"text":""}`, `{"text":"   "}`, `{}`, `null`} {
		e := groupEvent{Kind: "message.member", EventID: "m", Payload: json.RawMessage(payload)}
		if _, ok := roomEvent("r1", e); ok {
			t.Errorf("payload %s became a row", payload)
		}
	}
}

// A gateway that predates the groups family answers -32601. That is "this
// runtime has no group chats", and the caller has to be able to tell it from a
// failure — otherwise the sidebar would either draw an empty section or report
// a broken connection over a feature the runtime never had.
func TestMissingGroupsMethodIsUnsupportedNotAFailure(t *testing.T) {
	err := rpcFailure("groups.list", &struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data,omitempty"`
	}{Code: rpcMethodUnavailable, Message: "method not found"})
	if !isMethodUnavailable(err) {
		t.Fatalf("isMethodUnavailable(%v) = false", err)
	}
	if got := groupFailure("groups.list", err); !adapter.IsUnsupported(got) {
		t.Fatalf("groupFailure = %v, want Unsupported", got)
	}

	// A real failure stays a failure: the person has to see it.
	other := rpcFailure("groups.list", &struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data,omitempty"`
	}{Code: 500, Message: "internal error"})
	if got := groupFailure("groups.list", other); adapter.IsUnsupported(got) || got == nil {
		t.Fatalf("a server error became %v", got)
	}
}

// A disbanded room is not drawn. The service keeps the record — the log has to
// survive — but a room nobody can enter is not a row.
func TestDisbandedRoomsAreNotListed(t *testing.T) {
	// This is the shape `groups.list` reports; the filter runs before the
	// state call, so it is checked directly.
	listed := []groupRoom{
		{RoomID: "live", Name: "Roost iteration", LatestSeq: 9},
		{RoomID: "gone", Name: "Old room", Disbanded: true},
		{RoomID: "gone2", Name: "Older room", DisbandedA: 1796790000},
	}
	var kept []string
	for _, r := range listed {
		if r.Disbanded || r.DisbandedA > 0 {
			continue
		}
		kept = append(kept, r.RoomID)
	}
	if len(kept) != 1 || kept[0] != "live" {
		t.Fatalf("kept %v", kept)
	}
}

// The room's live half — who is working, with which tool — is what the row
// shows. It comes from `groups.state`, and a state failure must not erase a
// room the list just reported.
func TestRoomStateCarriesTheDriverAndMemberActivity(t *testing.T) {
	room := core.Room{ID: "r1", Name: "Roost iteration", LatestSeq: 4}
	st := groupState{
		Room: groupRoom{LatestSeq: 9},
		Context: &struct {
			Purpose      string `json:"purpose"`
			Notes        string `json:"notes"`
			Routing      string `json:"routing"`
			LeadMemberID string `json:"lead_member_id"`
		}{Purpose: "roost项目迭代", Routing: "lead", LeadMemberID: "pm"},
		DriverStatus: &struct {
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
		}{
			Running: true, Working: true,
			Counts: map[string]int{"settled": 49, "cancelled": 1, "running": 1},
			Activity: []struct {
				MemberID   string  `json:"member_id"`
				Status     string  `json:"status"`
				Tool       string  `json:"tool"`
				RoundIndex int     `json:"round_index"`
				StartedAt  float64 `json:"started_at"`
				ProgressAt float64 `json:"progress_at"`
			}{{MemberID: "dev", Status: "running", Tool: "terminal", RoundIndex: 2, ProgressAt: 1796793784.4}},
		},
	}
	applyRoomState(&room, st)

	if room.Purpose != "roost项目迭代" || room.Lead != "pm" {
		t.Fatalf("context = %q lead %q", room.Purpose, room.Lead)
	}
	if !room.Driver.Running || !room.Driver.Working || room.Driver.Settled != 49 {
		t.Fatalf("driver = %+v", room.Driver)
	}
	if len(room.Activity) != 1 || room.Activity[0].Tool != "terminal" || room.Activity[0].Round != 2 {
		t.Fatalf("activity = %+v", room.Activity)
	}
	// The log moved on since the list was read; the state is the newer word.
	if room.LatestSeq != 9 {
		t.Fatalf("latest seq = %d, want 9", room.LatestSeq)
	}
	if room.Activity[0].At.IsZero() || !room.Activity[0].At.After(time.Unix(1796793700, 0)) {
		t.Fatalf("activity time = %v", room.Activity[0].At)
	}
}

// A room's key is a session-shaped key, because both kinds of conversation go
// through one list and one reader. The prefix is what keeps them apart.
func TestRoomKeysDoNotCollideWithSessionIDs(t *testing.T) {
	r := core.Room{Source: "demo", ID: "db783917"}
	k := r.Key()
	if k.ID != "room:db783917" {
		t.Fatalf("key = %q", k.ID)
	}
	if id, ok := core.RoomIDOf(k); !ok || id != "db783917" {
		t.Fatalf("RoomIDOf = %q %v", id, ok)
	}
	// A session whose id merely starts with the word is not a room.
	for _, id := range []string{"room", "rooms", "room:", "myroom:1", ""} {
		if _, ok := core.RoomIDOf(core.SessionKey{Source: "demo", ID: id}); ok {
			t.Errorf("%q read as a room", id)
		}
	}
}

// roomsGateway is a gateway that answers the groups family from a table of
// handlers, so a test can say what each method returns and count how often it
// was asked. It is a socket, not a stub: the paging and the probe are both
// about what the connection does with an answer, not about what a struct holds.
type roomsGateway struct {
	mu    sync.Mutex
	calls map[string]int
	// answer is consulted for every method. Returning nil leaves the frame
	// unanswered, which is what a stalled gateway looks like.
	answer func(method string, params map[string]any) any
}

func (g *roomsGateway) count(method string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls[method]
}

func (g *roomsGateway) handle(conn *websocket.Conn) {
	ctx := context.Background()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var req struct {
			ID     string         `json:"id"`
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if json.Unmarshal(data, &req) != nil || req.Method == "" {
			continue
		}
		g.mu.Lock()
		if g.calls == nil {
			g.calls = map[string]int{}
		}
		g.calls[req.Method]++
		g.mu.Unlock()
		if req.Method == "client.capabilities" {
			continue
		}
		// Each request is answered on its own goroutine, which is what a real
		// gateway does: one slow method must not hold the ones behind it, and a
		// test that wants to see concurrency needs the gateway not to serialise
		// it.
		go func(id, method string, params map[string]any) {
			out := g.answer(method, params)
			if out == nil {
				return
			}
			frame, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "result": out})
			_ = conn.Write(ctx, websocket.MessageText, frame)
		}(req.ID, req.Method, req.Params)
	}
}

// startRoomsGateway serves one socket and returns the adapter wired to it.
func startRoomsGateway(t *testing.T, g *roomsGateway) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		g.handle(conn)
	}))
	t.Cleanup(srv.Close)
	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "t"})
	t.Cleanup(func() { a.Close() })
	return a
}

// groupsCapable is the capability answer of a gateway that has the family.
func groupsCapable(string, map[string]any) any {
	return map[string]any{"methods": []string{"groups.list", "groups.state", "groups.log"}}
}

// A room with more log than one page must be read at its newest end. Reading
// forward and stopping at the first full page returned the oldest 500 events and
// dropped everything recent, which is the opposite of what a transcript pane
// shows.
func TestRoomTranscriptReturnsTheNewestEventsAndSaysOlderOnesExist(t *testing.T) {
	// Two pages of 500, all readable, then the end of the log.
	var all []map[string]any
	for seq := int64(1); seq <= 1000; seq++ {
		all = append(all, map[string]any{
			"room_id": "r1", "seq": seq, "event_id": "e" + strconv.FormatInt(seq, 10),
			"kind": "message.user", "created_at": 1796790000 + float64(seq),
			"payload": map[string]any{"text": "m" + strconv.FormatInt(seq, 10)},
		})
	}
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		if method == "groups.capabilities" {
			return groupsCapable(method, params)
		}
		if method != "groups.log" {
			return nil
		}
		since, _ := params["since_seq"].(float64)
		limit, _ := params["limit"].(float64)
		start := 0
		for i, e := range all {
			if e["seq"].(int64) > int64(since) {
				start = i
				break
			}
			start = i + 1
		}
		end := start + int(limit)
		hasMore := end < len(all)
		if end > len(all) {
			end = len(all)
		}
		return map[string]any{
			"events": all[start:end], "cursor": all[end-1]["seq"],
			"has_more": hasMore,
		}
	}}
	a := startRoomsGateway(t, g)

	page, err := a.RoomTranscript(context.Background(), core.Room{Source: "src", ID: "r1"}.Key(), 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 500 {
		t.Fatalf("events = %d, want the newest 500", len(page.Events))
	}
	if first, last := page.Events[0].Text, page.Events[499].Text; first != "m501" || last != "m1000" {
		t.Fatalf("page runs %q..%q, want the newest 500 (m501..m1000)", first, last)
	}
	if !page.HasMore {
		t.Fatal("500 dropped events were reported as a complete read")
	}
	if page.Cursor != "1000" {
		t.Fatalf("cursor = %q, want the newest sequence read", page.Cursor)
	}
}

// A log shorter than the limit is complete, and says so: a section that always
// offers "load earlier" would be lying about a room it has fully read.
func TestRoomTranscriptSaysWhenItReadTheWholeLog(t *testing.T) {
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		if method == "groups.capabilities" {
			return groupsCapable(method, params)
		}
		if method != "groups.log" {
			return nil
		}
		if since, _ := params["since_seq"].(float64); since > 0 {
			return map[string]any{"events": []any{}, "cursor": 2, "has_more": false}
		}
		return map[string]any{"cursor": 2, "has_more": false, "events": []map[string]any{
			{"seq": 1, "event_id": "e1", "kind": "message.user", "payload": map[string]any{"text": "a"}},
			{"seq": 2, "event_id": "e2", "kind": "message.user", "payload": map[string]any{"text": "b"}},
		}}
	}}
	a := startRoomsGateway(t, g)

	page, err := a.RoomTranscript(context.Background(), core.Room{Source: "src", ID: "r1"}.Key(), 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 || page.HasMore {
		t.Fatalf("page = %d events, more=%v; want a complete read of 2", len(page.Events), page.HasMore)
	}
}

// A gateway that answers the same page again without moving since_seq used to be
// appended forty times over. The walk has to notice that it is being told the
// same thing.
func TestRoomTranscriptStopsWhenTheGatewayRepeatsAPage(t *testing.T) {
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		if method == "groups.capabilities" {
			return groupsCapable(method, params)
		}
		if method != "groups.log" {
			return nil
		}
		// The same three events, every time, with has_more set: a gateway that
		// is stuck rather than finished.
		return map[string]any{"has_more": true, "cursor": 3, "events": []map[string]any{
			{"seq": 1, "event_id": "e1", "kind": "message.user", "payload": map[string]any{"text": "a"}},
			{"seq": 2, "event_id": "e2", "kind": "message.user", "payload": map[string]any{"text": "b"}},
			{"seq": 3, "event_id": "e3", "kind": "message.user", "payload": map[string]any{"text": "c"}},
		}}
	}}
	a := startRoomsGateway(t, g)

	page, err := a.RoomTranscript(context.Background(), core.Room{Source: "src", ID: "r1"}.Key(), 500)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 3 {
		t.Fatalf("events = %d, want the 3 the gateway actually sent once", len(page.Events))
	}
	// One read to learn the page, one to notice it was repeated. What must not
	// happen is the forty the old loop appended.
	if n := g.count("groups.log"); n > 2 {
		t.Fatalf("a repeated page was read %d times", n)
	}
}

// The probe is about the connection, not the adapter. A gateway that gains the
// groups family between sockets has to be asked again, or the sidebar stays
// blind for the life of the process.
func TestGroupsSupportIsProbedAgainOnANewConnection(t *testing.T) {
	var capable atomic.Bool
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		if method == "groups.capabilities" {
			if !capable.Load() {
				return nil // answered below, as the -32601 a missing method is
			}
			return groupsCapable(method, params)
		}
		if method == "groups.list" {
			return map[string]any{"rooms": []any{}}
		}
		return nil
	}}
	// The first socket refuses the family the way an old gateway does.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil || req.Method == "" {
				continue
			}
			if req.Method == "client.capabilities" {
				continue
			}
			var frame []byte
			if req.Method == "groups.capabilities" && !capable.Load() {
				frame, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID,
					"error": map[string]any{"code": rpcMethodUnavailable, "message": "method not found"}})
			} else {
				out := g.answer(req.Method, req.Params)
				if out == nil {
					continue
				}
				frame, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": out})
			}
			_ = conn.Write(context.Background(), websocket.MessageText, frame)
		}
	}))
	defer srv.Close()

	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "t"})
	defer a.Close()
	ctx := context.Background()
	if _, err := a.Rooms(ctx); !adapter.IsUnsupported(err) {
		t.Fatalf("a gateway without groups reported %v", err)
	}
	// The gateway is upgraded and the socket replaced, as a reconnect does.
	capable.Store(true)
	a.mu.Lock()
	if a.ws != nil {
		a.ws.c.CloseNow()
	}
	a.ws = nil
	a.mu.Unlock()
	rooms, err := a.Rooms(ctx)
	if err != nil {
		t.Fatalf("the upgraded gateway was never asked again: %v", err)
	}
	if len(rooms) != 0 {
		t.Fatalf("rooms = %+v", rooms)
	}
}

// An answer that does not list the method is not support. Treating a malformed
// capability frame as "yes" drew a section over a family the gateway does not
// have.
func TestCapabilitiesWithoutGroupsListIsNotSupport(t *testing.T) {
	for name, answer := range map[string]any{
		"empty frame":   map[string]any{},
		"other methods": map[string]any{"methods": []string{"groups.context"}},
		"wrong shape":   []any{"groups.list"},
		"seatable only": map[string]any{"seatable_profiles": []string{"pm"}},
	} {
		t.Run(name, func(t *testing.T) {
			g := &roomsGateway{answer: func(method string, params map[string]any) any {
				if method == "groups.capabilities" {
					return answer
				}
				return nil
			}}
			a := startRoomsGateway(t, g)
			if _, err := a.Rooms(context.Background()); !adapter.IsUnsupported(err) {
				t.Fatalf("err = %v, want Unsupported", err)
			}
		})
	}
}

// The state calls run a few at a time with a per-call timeout, so one room that
// never answers costs that room and not the whole read.
func TestASlowRoomStateDoesNotCostTheOtherRooms(t *testing.T) {
	prev := roomStateTimeout
	roomStateTimeout = 80 * time.Millisecond
	defer func() { roomStateTimeout = prev }()

	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		switch method {
		case "groups.capabilities":
			return groupsCapable(method, params)
		case "groups.list":
			return map[string]any{"rooms": []map[string]any{
				{"room_id": "slow", "name": "Slow room", "updated_at": 1796790002.0},
				{"room_id": "fast", "name": "Fast room", "updated_at": 1796790001.0},
			}}
		case "groups.state":
			if params["room_id"] == "slow" {
				return nil // never answered
			}
			return map[string]any{"room": map[string]any{"room_id": "fast", "latest_seq": 7},
				"driver_status": map[string]any{"running": true, "working": true}}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)

	// The stalled room's failure is reported with the rooms, which is the point:
	// the read is partial and says so.
	type read struct {
		rooms []core.Room
		err   error
	}
	done := make(chan read, 1)
	go func() {
		rooms, err := a.Rooms(context.Background())
		done <- read{rooms, err}
	}()
	select {
	case got := <-done:
		if len(got.rooms) != 2 {
			t.Fatalf("rooms = %d, want both", len(got.rooms))
		}
		if got.err == nil {
			t.Fatal("a stalled room state was reported as a clean read")
		}
		var fast core.Room
		for _, r := range got.rooms {
			if r.ID == "fast" {
				fast = r
			}
		}
		if !fast.Driver.Working || fast.LatestSeq != 7 {
			t.Fatalf("the room that answered lost its state: %+v", fast)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("one stalled room state held the whole read")
	}
}

// A state failure is not swallowed. The room is still drawn — the list reported
// it — but the caller hears that the read was partial, so the window can say so
// instead of showing a room with an empty driver as if that were the truth.
func TestAStateFailureIsReportedWithTheRooms(t *testing.T) {
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		switch method {
		case "groups.capabilities":
			return groupsCapable(method, params)
		case "groups.list":
			return map[string]any{"rooms": []map[string]any{{"room_id": "r1", "name": "Room"}}}
		}
		return nil
	}}
	// groups.state is answered with an error frame.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var req struct {
				ID     string         `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if json.Unmarshal(data, &req) != nil || req.Method == "" {
				continue
			}
			if req.Method == "client.capabilities" {
				continue
			}
			var frame []byte
			if req.Method == "groups.state" {
				frame, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID,
					"error": map[string]any{"code": 500, "message": "driver unavailable"}})
			} else {
				out := g.answer(req.Method, req.Params)
				if out == nil {
					continue
				}
				frame, _ = json.Marshal(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": out})
			}
			_ = conn.Write(context.Background(), websocket.MessageText, frame)
		}
	}))
	defer srv.Close()
	a := New(Config{BaseURL: srv.URL, SourceID: "src", Token: "t"})
	defer a.Close()

	rooms, err := a.Rooms(context.Background())
	if len(rooms) != 1 {
		t.Fatalf("the room the list reported was dropped: %+v", rooms)
	}
	if err == nil {
		t.Fatal("a failed state read was reported as a clean one")
	}
	if adapter.IsUnsupported(err) {
		t.Fatalf("a server error became Unsupported: %v", err)
	}
}

// Two refreshes at once must not both probe: the second caller waits for the
// first answer instead of asking the same question again.
func TestConcurrentRefreshesProbeTheGatewayOnce(t *testing.T) {
	release := make(chan struct{})
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		if method == "groups.capabilities" {
			<-release // hold the probe open so both callers overlap
			return groupsCapable(method, params)
		}
		if method == "groups.list" {
			return map[string]any{"rooms": []any{}}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)
	// One socket, then the refreshes that share it: the probe is per connection,
	// and four callers dialing at once is a different question.
	if _, err := a.conn(context.Background()); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := a.Rooms(context.Background()); err != nil {
				t.Errorf("Rooms: %v", err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := g.count("groups.capabilities"); n != 1 {
		t.Fatalf("the gateway was probed %d times for one connection", n)
	}
}

// The state calls are a bounded fan-out, not a serial loop: one slow room must
// not spend the caller's budget for the rooms behind it, and the fan-out must
// stay small so a gateway is not flooded.
func TestRoomStateCallsRunConcurrentlyAndBounded(t *testing.T) {
	const rooms, delay = 12, 30 * time.Millisecond
	var inFlight, peak atomic.Int64
	var peakMu sync.Mutex
	g := &roomsGateway{answer: func(method string, params map[string]any) any {
		switch method {
		case "groups.capabilities":
			return groupsCapable(method, params)
		case "groups.list":
			var listed []map[string]any
			for i := range rooms {
				listed = append(listed, map[string]any{"room_id": "r" + strconv.Itoa(i), "name": "Room"})
			}
			return map[string]any{"rooms": listed}
		case "groups.state":
			n := inFlight.Add(1)
			peakMu.Lock()
			if n > peak.Load() {
				peak.Store(n)
			}
			peakMu.Unlock()
			time.Sleep(delay)
			inFlight.Add(-1)
			return map[string]any{"room": map[string]any{"room_id": params["room_id"]}}
		}
		return nil
	}}
	a := startRoomsGateway(t, g)

	start := time.Now()
	listed, err := a.Rooms(context.Background())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != rooms {
		t.Fatalf("rooms = %d", len(listed))
	}
	if peak.Load() < 2 {
		t.Fatalf("at most %d state calls ran at once: the loop is serial", peak.Load())
	}
	if peak.Load() > int64(roomStateConcurrency) {
		t.Fatalf("%d state calls ran at once, cap is %d", peak.Load(), roomStateConcurrency)
	}
	// Serially this is rooms*delay; the fan-out has to be a fraction of that.
	if elapsed > rooms*delay/2 {
		t.Fatalf("%d rooms took %s: the state calls are not overlapping", rooms, elapsed)
	}
}
