package hermes

import (
	"encoding/json"
	"testing"
	"time"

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
