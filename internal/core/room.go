package core

import "time"

// Room is a group chat: a named set of agent profiles that take turns answering
// one conversation. It is not a session and does not belong to one — the
// service keeps it in its own log, with its own members and its own sequence
// numbers — so it gets its own type rather than being bent into Session.
//
// A room's conversation is read like a transcript (RoomTranscript), which is
// why a window can show one with the pane it already has.
type Room struct {
	Source SourceID `json:"source"`
	// ID is the service's room id, which is what every groups.* call names.
	ID   string `json:"id"`
	Name string `json:"name"`
	// Members are the agents seated in the room, in the order the service
	// reports them.
	Members []RoomMember `json:"members,omitempty"`
	// Lead is the member the room routes to first, empty when it routes to
	// everyone.
	Lead string `json:"lead,omitempty"`
	// Purpose and Notes are the room's own context, as the person set it.
	Purpose string `json:"purpose,omitempty"`
	Notes   string `json:"notes,omitempty"`
	// Driver describes what the room is doing now.
	Driver RoomDriver `json:"driver,omitempty"`
	// Activity is what each member is doing now, keyed by member id.
	Activity []RoomActivity `json:"activity,omitempty"`
	// LatestSeq is the newest event in the room's log. It is what a reader
	// asks from when it already holds everything before it.
	LatestSeq int64 `json:"latestSeq,omitempty"`
	// Updated is the last activity the service reports.
	Updated time.Time `json:"updated"`
}

// RoomMember is one seated agent.
type RoomMember struct {
	// ID is the member's identity inside the room (a handle may repeat across
	// rooms with a different id).
	ID      string `json:"id"`
	Handle  string `json:"handle,omitempty"`
	Profile string `json:"profile,omitempty"`
	// DisplayName is the person-facing name, empty when the room only knows
	// the profile.
	DisplayName string `json:"displayName,omitempty"`
}

// Name is what to call this member: the display name when the service has one,
// else the handle, else the profile.
func (m RoomMember) Name() string {
	for _, v := range []string{m.DisplayName, m.Handle, m.Profile, m.ID} {
		if v != "" {
			return v
		}
	}
	return ""
}

// RoomDriver is the room's turn driver, as the service reports it.
type RoomDriver struct {
	Running bool `json:"running,omitempty"`
	Working bool `json:"working,omitempty"`
	Blocked bool `json:"blocked,omitempty"`
	// Settled, Cancelled and Running count turns by their outcome.
	Settled   int `json:"settled,omitempty"`
	Cancelled int `json:"cancelled,omitempty"`
	RunningN  int `json:"runningTurns,omitempty"`
}

// RoomActivity is one member's current state: what it is doing, with which
// tool, in which round.
type RoomActivity struct {
	MemberID string    `json:"memberId"`
	Status   string    `json:"status,omitempty"`
	Tool     string    `json:"tool,omitempty"`
	Round    int       `json:"round,omitempty"`
	At       time.Time `json:"at,omitempty"`
}

// RoomPrefix marks a session key that names a room rather than a session. Both
// live in the same sidebar and the same reader, and the prefix is how a caller
// tells them apart without a second key type.
const RoomPrefix = "room:"

// RoomKey is the session-shaped key a room is read under.
func (r Room) Key() SessionKey { return SessionKey{Source: r.Source, ID: RoomPrefix + r.ID} }

// RoomIDOf returns the service's room id for a session-shaped key, and whether
// the key names a room at all.
func RoomIDOf(k SessionKey) (string, bool) {
	if len(k.ID) > len(RoomPrefix) && k.ID[:len(RoomPrefix)] == RoomPrefix {
		return k.ID[len(RoomPrefix):], true
	}
	return "", false
}
