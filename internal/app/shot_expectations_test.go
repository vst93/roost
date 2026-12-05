package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// shotExpect is one scene's semantic gate: what that state must say, which
// controls it must offer, and what it must not pretend to be. Before this table
// existed, 22 of the scenes were checked only by a line of t.Logf, so a
// picture could be wrong in any way and TestShots still passed.
//
// The strings are literals, never i18n.S(key), on purpose: a gate that reads
// its expectation from the same table the product reads its copy from cannot
// catch a change of that copy. Each literal's provenance is the i18n key named
// beside it, the scene built in shot_test.go, and the picture itself.
type shotExpect struct {
	scene string
	// exact are labels drawn as one whole string. Find matches a label exactly
	// and returns its rect, so each of these is also required to sit completely
	// inside the window.
	exact []string
	// contains are lines inside a multi-line label (an error panel's cause, an
	// empty state's body): Find cannot match those, HasText can, as a substring.
	contains []string
	// forbidden are the words this state must not show. HasText again, as a
	// substring, because a leak rides inside a longer sentence.
	forbidden []string
}

// shotExpectations is the expected content of the scenes TestShots writes,
// in the same order as its cases table. Every row names at least three
// expectations and covers the state's own words (A), the way out it offers (B),
// and the other states it must not be mistaken for (C).
var shotExpectations = []shotExpect{
	// A: status.blocked "needs you", the fixture's "Demo data" badge, the
	// session's title. B: the approval's own options (fixture literals from
	// fake.World, not i18n keys), the composer and the queue.
	{
		scene: "wide-dark",
		exact: []string{
			"needs you", "Demo data", "Fix the flaky upload test",
			"Run once", "Allow for this session", "Don't run it",
			"Message", "Queues", "Add a source", "Queue",
		},
	},
	// The same frame in the light palette: the palette must not drop content.
	{
		scene: "wide-light",
		exact: []string{"needs you", "Demo data", "Run once", "Queue"},
	},
	// Chinese interface: A 状态文案 搜索/演示数据, B 新会话/待回答请求/当前草稿/消息.
	// C: the English control names must not survive the switch.
	{
		scene:     "wide-dark-zh",
		exact:     []string{"搜索", "演示数据", "新会话", "待回答请求", "消息", "排队"},
		forbidden: []string{"Search"},
	},
	// A single column: the list is replaced by the conversation, and the way
	// back plus the composer's key hints must both be there.
	{
		scene: "narrow-dark",
		exact: []string{
			"needs you", "Fix the flaky upload test",
			"Back to sessions", "Queue", "Message",
		},
	},
	// The person's own message, scrolled to the top of a long conversation.
	{
		scene: "conversation-dark",
		exact: []string{
			"The upload test fails about one run in five. Can you find out why?",
			"Jump to the latest", "Queue", "Run once",
		},
	},
	{
		scene: "conversation-light",
		exact: []string{
			"The upload test fails about one run in five. Can you find out why?",
			"Jump to the latest", "Queue", "Run once",
		},
	},
	{
		scene: "conversation-narrow",
		exact: []string{
			"The upload test fails about one run in five. Can you find out why?",
			"Jump to the latest", "Queue", "Run once",
		},
	},
	{
		scene:    "find-highlight-dark",
		exact:    []string{"Search the conversation", "Current matching entry", "Queue"},
		contains: []string{"needle"},
	},
	// The command palette with a metadata-only result: A is the coverage line
	// (palette.searchCoverage), B the scope button and the two result rows,
	// C the empty-source state it must not be confused with.
	{
		scene:    "palette-dark",
		exact:    []string{"All sources", "Session info only", "Session information · Demo data · demo / s1", "Message · s1e1 · Demo data · demo / s1"},
		contains: []string{"Connected transcript search: 1 / 1 sources"},
		forbidden: []string{
			"No source is connected",
		},
	},
	{
		scene:    "palette-light",
		exact:    []string{"All sources", "Session info only", "Session information · Demo data · demo / s1"},
		contains: []string{"Connected transcript search: 1 / 1 sources"},
	},
	{
		scene: "filters-light",
		exact: []string{"Filters", "Has draft", "Pinned only", "Recent activity"},
	},
	{
		scene:     "turns-dark",
		exact:     []string{"1 · Check the build output", "2 · What should I try next?", "Error · 11 lines"},
		forbidden: []string{"Build diagnostic"},
	},
	// Settings with one source being edited: the sections and every field the
	// form offers must be drawn.
	{
		scene: "settings-dark",
		exact: []string{
			"Settings", "Local services", "Laptop", "Connection",
			"Name", "Address", "Authentication", "Token", "Username", "Password",
		},
	},
	// The narrow settings screen keeps the section list and the form.
	{
		scene: "settings-narrow",
		exact: []string{"Settings", "Appearance", "Sources", "Terminal", "Relay", "Laptop", "Name"},
	},
	// A transcript read that failed: A is the classified cause, C keeps the raw
	// network error off the screen and the loading state out of the error state.
	{
		scene:     "error-dark",
		contains:  []string{"Connection error · cause unknown", "No reliable cause was provided"},
		forbidden: []string{"dial tcp", "connect: connection refused", "Reading the transcript…"},
	},
	// An update over a conversation that already has content: the prose stays on
	// screen and no full-pane loading copy replaces it (R14 G3).
	{
		scene:     "loading-dark",
		contains:  []string{"The upload test fails about one run in five."},
		forbidden: []string{"This session has no messages yet", "Choose a session"},
	},
	// The header at its narrowest with a title far longer than the space: the
	// status stays, the title is cut to one line with an ellipsis, and the full
	// title is therefore not on screen at all.
	{
		scene: "header-long-narrow",
		exact: []string{"needs you", "Fix the flaky upload test that fails about one run in five on…"},
		forbidden: []string{
			"Fix the flaky upload test that fails about one run in five on CI only",
		},
	},
	// A reply mid-arrival: the progress cue, the queued message, the session
	// title, and the three controls that stop or undo a running turn.
	{
		scene: "streaming-dark",
		exact: []string{
			"still writing…", "Waiting to be sent", "Refactor the auth middleware",
			"Pause queue", "Take it back", "Stop",
		},
	},
	// The same moment with Reduce Motion: the words stay, the spinner goes.
	{
		scene: "streaming-still",
		exact: []string{"still writing…", "Waiting to be sent", "Stop"},
	},
	// Nothing configured: the state's own words, the body explaining what to do,
	// the way to add a source, and none of the other empty states.
	{
		scene:     "no-source-dark",
		exact:     []string{"No source is connected", "Add a source"},
		contains:  []string{"Open Settings to discover local services"},
		forbidden: []string{"No sessions yet", "Choose a session", "Connecting to"},
	},
	// A source that cannot be reached: the classified title and status, the two
	// ways out, the service's own classification, and none of the empty states
	// or the raw upstream message.
	{
		scene:     "offline-source-dark",
		exact:     []string{"Can't reach Laptop", "Offline · Laptop", "Retry", "Open settings"},
		contains:  []string{"Runtime request failed · HTTP 503", "The server returned an error."},
		forbidden: []string{"No sessions yet", "No source is connected", "Hermes service unavailable"},
	},
	{
		scene:     "offline-source-narrow",
		exact:     []string{"Can't reach Laptop", "Offline · Laptop"},
		contains:  []string{"Runtime request failed · HTTP 503"},
		forbidden: []string{"No sessions yet", "Hermes service unavailable"},
	},
	// Connected, with nothing reported yet: the source is fine, so it must not
	// be described as unreachable or as having no source at all.
	{
		scene:     "connected-empty-dark",
		exact:     []string{"No sessions yet"},
		contains:  []string{"This source is connected and has not reported any sessions."},
		forbidden: []string{"No source is connected", "Choose a session"},
	},
	// A session with nothing in it: its own copy, not the "choose a session" one.
	{
		scene:     "empty-session-dark",
		exact:     []string{"This session has no messages yet", "Say something below and it starts here."},
		forbidden: []string{"Choose a session"},
	},
	// No session chosen: the invitation, and neither of the two states that
	// could be mistaken for it.
	{
		scene:     "no-session-dark",
		exact:     []string{"Choose a session", "Pick one from the sidebar to read it, and to answer what is waiting."},
		forbidden: []string{"No source is connected", "This session has no messages yet"},
	},
	// Still connecting: the progress line and the way out, not an empty result.
	{
		scene:     "connecting-source-dark",
		exact:     []string{"Connecting to Demo…", "Open settings"},
		forbidden: []string{"No sessions yet", "No source is connected"},
	},
	// Read-only, English: the badge, the explanation, and none of the write
	// affordances. The geometry and absence gates that already existed for this
	// scene stay in TestShots and are only added to here.
	{
		scene:     "readonly-dark",
		exact:     []string{"This connection is read-only", "roost reads this history and never writes to it. Reply through a herdr pane, or connect Hermes to answer here."},
		forbidden: []string{"Write a message…", "Send"},
	},
	// The same scene in Chinese.
	{
		scene:     "readonly-dark-zh",
		exact:     []string{"这个连接是只读的", "只读"},
		forbidden: []string{"Write a message…", "Send"},
	},
}

// expectationsFor finds the row for a scene.
func expectationsFor(scene string) (shotExpect, bool) {
	for _, e := range shotExpectations {
		if e.scene == scene {
			return e, true
		}
	}
	return shotExpect{}, false
}

// checkShot holds one scene to its row: every exact label must be drawn and
// completely inside the window, every contained line must be on screen, and no
// forbidden word may appear anywhere in the frame.
func checkShot(t *testing.T, scene string, tt *ui.Tester, w, h int) {
	t.Helper()
	e, ok := expectationsFor(scene)
	if !ok {
		t.Fatalf("%s: no expectation row", scene)
	}
	inside := func(what string, r ui.Rect) {
		if !(r.W > 0 && r.H > 0 && r.X >= 0 && r.Y >= 0 && r.X+r.W <= float32(w) && r.Y+r.H <= float32(h)) {
			t.Fatalf("%s: %q is outside the window: %+v", scene, what, r)
		}
	}
	for _, want := range e.exact {
		r, ok := tt.Find(want)
		if !ok {
			t.Fatalf("%s: expected %q is missing", scene, want)
		}
		inside(want, r)
	}
	for _, part := range e.contains {
		if !tt.HasText(part) {
			t.Fatalf("%s: expected text containing %q is missing", scene, part)
		}
	}
	for _, bad := range e.forbidden {
		if tt.HasText(bad) {
			t.Fatalf("%s: %q must not appear in this state", scene, bad)
		}
	}
}
