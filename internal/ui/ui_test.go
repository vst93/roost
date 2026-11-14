package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/vst93/roost/internal/proto"
)

func TestSessionTitle(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"Fix the build", "Fix the build"},
		{"", Untitled},
		{"   ", Untitled},
	}
	for _, c := range cases {
		if got := SessionTitle(proto.Session{Title: c.title}); got != c.want {
			t.Errorf("SessionTitle(%q) = %q, want %q", c.title, got, c.want)
		}
	}
}

func TestRelativeTime(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		at   time.Time
		want string
	}{
		{"zero", time.Time{}, "—"},
		{"seconds", now.Add(-20 * time.Second), "just now"},
		{"future (clock skew)", now.Add(30 * time.Second), "just now"},
		{"minutes", now.Add(-4 * time.Minute), "4m ago"},
		{"hours", now.Add(-3 * time.Hour), "3h ago"},
		{"days", now.Add(-2 * 24 * time.Hour), "2d ago"},
		{"over a week", time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC), "2026-11-02"},
	}
	for _, c := range cases {
		if got := RelativeTime(c.at, now); got != c.want {
			t.Errorf("%s: RelativeTime = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestSessionSubtitle(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	at := now.Add(-4 * time.Minute)
	got := SessionSubtitle(proto.Session{Source: "feishu", UpdatedAt: &at, Status: proto.StatusDone}, now)
	if want := "feishu · 4m ago · done"; got != want {
		t.Errorf("SessionSubtitle = %q, want %q", got, want)
	}

	// No timestamp, no source, no status: still three fields, no panic.
	got = SessionSubtitle(proto.Session{}, now)
	if want := "? · — · unknown"; got != want {
		t.Errorf("empty SessionSubtitle = %q, want %q", got, want)
	}
}

func TestCountLabel(t *testing.T) {
	cases := map[int]string{0: "0 sessions", 1: "1 session", 2: "2 sessions", 194: "194 sessions"}
	for n, want := range cases {
		if got := CountLabel(n); got != want {
			t.Errorf("CountLabel(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestStatusTone(t *testing.T) {
	cases := map[proto.Status]Tone{
		proto.StatusWorking: ToneAccent,
		proto.StatusDone:    TonePositive,
		proto.StatusBlocked: ToneWarn,
		proto.StatusIdle:    ToneMuted,
		proto.StatusUnknown: ToneMuted,
		"":                  ToneMuted,
	}
	for s, want := range cases {
		if got := StatusTone(s); got != want {
			t.Errorf("StatusTone(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestVisible(t *testing.T) {
	if Visible(proto.Event{Type: proto.EventSessionMeta}) {
		t.Error("session_meta must not render")
	}
	for _, typ := range []proto.EventType{
		proto.EventUserMessage, proto.EventAssistantText, proto.EventThinking,
		proto.EventToolCall, proto.EventToolResult,
	} {
		if !Visible(proto.Event{Type: typ}) {
			t.Errorf("%s should render", typ)
		}
	}
}

func TestFoldableAndLabel(t *testing.T) {
	call := proto.Event{Type: proto.EventToolCall, ToolName: "web_search"}
	result := proto.Event{Type: proto.EventToolResult}
	text := proto.Event{Type: proto.EventAssistantText, ToolName: "ignored"}

	if !Foldable(call) || !Foldable(result) {
		t.Error("tool_call and tool_result are foldable")
	}
	if Foldable(text) {
		t.Error("assistant_text is not foldable")
	}
	if got, want := FoldLabel(call, false), "▸ web_search"; got != want {
		t.Errorf("closed label = %q, want %q", got, want)
	}
	if got, want := FoldLabel(call, true), "▾ web_search"; got != want {
		t.Errorf("open label = %q, want %q", got, want)
	}
	// No tool_name: fall back to the event type, never an empty line.
	if got, want := FoldLabel(result, false), "▸ tool_result"; got != want {
		t.Errorf("unnamed tool label = %q, want %q", got, want)
	}
}

func TestAuthorAndMuted(t *testing.T) {
	cases := []struct {
		typ    proto.EventType
		author string
		muted  bool
	}{
		{proto.EventUserMessage, "You", false},
		{proto.EventAssistantText, "Assistant", false},
		{proto.EventThinking, "thinking", true},
		{proto.EventToolCall, "", false},
		{proto.EventToolResult, "", false},
	}
	for _, c := range cases {
		ev := proto.Event{Type: c.typ}
		if got := Author(ev); got != c.author {
			t.Errorf("Author(%s) = %q, want %q", c.typ, got, c.author)
		}
		if got := Muted(ev); got != c.muted {
			t.Errorf("Muted(%s) = %v, want %v", c.typ, got, c.muted)
		}
	}
}

func TestPreviewText(t *testing.T) {
	if got := PreviewText("short", ToolPreviewRunes); got != "short" {
		t.Errorf("short text changed: %q", got)
	}
	// Exactly the limit: no cut, no ellipsis.
	exact := strings.Repeat("a", ToolPreviewRunes)
	if got := PreviewText(exact, ToolPreviewRunes); got != exact {
		t.Errorf("exact-length text changed: len %d", len([]rune(got)))
	}
	// One past: cut, marked, and still ToolPreviewRunes + 1 runes.
	long := strings.Repeat("b", ToolPreviewRunes+10)
	got := PreviewText(long, ToolPreviewRunes)
	if n := len([]rune(got)); n != ToolPreviewRunes+1 {
		t.Errorf("truncated length = %d, want %d", n, ToolPreviewRunes+1)
	}
	if !strings.HasSuffix(got, "…") {
		t.Error("truncated text should end with …")
	}
	// Runes, not bytes: 600 CJK characters are 600 runes, and none is split.
	cjk := strings.Repeat("会", 600)
	got = PreviewText(cjk, ToolPreviewRunes)
	if n := len([]rune(got)); n != ToolPreviewRunes+1 {
		t.Errorf("CJK truncated length = %d runes, want %d", n, ToolPreviewRunes+1)
	}
	if strings.ContainsRune(got, '\uFFFD') {
		t.Error("CJK preview split a rune")
	}
	// max <= 0: no cut.
	if got := PreviewText(long, 0); got != long {
		t.Error("max <= 0 must not cut")
	}
}

func TestEventText(t *testing.T) {
	long := strings.Repeat("x", 900)
	if got := EventText(proto.Event{Type: proto.EventAssistantText, Text: long}); got != long {
		t.Error("prose must not be truncated")
	}
	if got := EventText(proto.Event{Type: proto.EventToolResult, Text: long}); len([]rune(got)) != ToolPreviewRunes+1 {
		t.Errorf("tool text = %d runes, want %d", len([]rune(got)), ToolPreviewRunes+1)
	}
}

// TestMergeEvents is M3-H2's incremental-text rule: one reply that arrives as
// several assistant_text frames ("AG" + "AIN") is one bubble, "AGAIN".
func TestMergeEvents(t *testing.T) {
	ag := proto.Event{ID: 2, Role: "assistant", Type: proto.EventAssistantText, Text: "AG"}
	ain := proto.Event{ID: 3, Role: "assistant", Type: proto.EventAssistantText, Text: "AIN"}
	merged := MergeEvents([]proto.Event{ag, ain})
	if len(merged) != 1 {
		t.Fatalf("two incremental frames merged into %d bubbles, want 1", len(merged))
	}
	if merged[0].Text != "AGAIN" {
		t.Errorf("merged text = %q, want %q", merged[0].Text, "AGAIN")
	}

	// A tool call between two text frames is its own line and ends the run.
	tool := proto.Event{ID: 4, Type: proto.EventToolCall, ToolName: "shell", Text: "ls"}
	split := MergeEvents([]proto.Event{ag, tool, ain})
	if len(split) != 3 {
		t.Fatalf("frames split by a tool call merged into %d events, want 3", len(split))
	}

	// Different roles never merge, and neither do non-prose kinds.
	user := proto.Event{ID: 5, Role: "user", Type: proto.EventUserMessage, Text: "AG"}
	if got := MergeEvents([]proto.Event{user, ag}); len(got) != 2 {
		t.Errorf("a user line and an assistant line merged into %d events, want 2", len(got))
	}
	if got := MergeEvents([]proto.Event{tool, tool}); len(got) != 2 {
		t.Errorf("two tool calls merged into %d events, want 2", len(got))
	}

	// Empty in, empty out.
	if got := MergeEvents(nil); len(got) != 0 {
		t.Errorf("MergeEvents(nil) = %v, want empty", got)
	}
}

// TestAppendEvent checks the incremental append: it joins only a matching run
// and never writes through the caller's slice.
func TestAppendEvent(t *testing.T) {
	base := MergeEvents([]proto.Event{{Role: "assistant", Type: proto.EventAssistantText, Text: "AG"}})
	out := AppendEvent(base, proto.Event{Role: "assistant", Type: proto.EventAssistantText, Text: "AIN"})
	if len(out) != 1 || out[0].Text != "AGAIN" {
		t.Fatalf("append = %v, want one AGAIN bubble", out)
	}
	if base[0].Text != "AG" {
		t.Errorf("the caller's slice was modified: %q", base[0].Text)
	}

	// A thinking block after assistant text is its own bubble.
	out = AppendEvent(out, proto.Event{Role: "assistant", Type: proto.EventThinking, Text: "hmm"})
	if len(out) != 2 || out[1].Text != "hmm" {
		t.Fatalf("append of thinking = %v, want two bubbles", out)
	}
}

// TestCorrectLastText: the terminal result frame's text corrects the last
// assistant bubble, and only that.
func TestCorrectLastText(t *testing.T) {
	evs := []proto.Event{
		{Role: "assistant", Type: proto.EventAssistantText, Text: "AG"},
		{Role: "assistant", Type: proto.EventAssistantText, Text: "AIN"},
	}
	got := CorrectLastText(evs, "AGAIN")
	if len(got) != 2 || got[1].Text != "AGAIN" || got[0].Text != "AG" {
		t.Fatalf("corrected = %v, want the last bubble to be AGAIN", got)
	}
	if evs[1].Text != "AIN" {
		t.Error("CorrectLastText modified the caller's slice")
	}
	// No assistant bubble, or no text: nothing to do.
	if got := CorrectLastText(nil, "AGAIN"); len(got) != 0 {
		t.Errorf("CorrectLastText(nil) = %v, want empty", got)
	}
	if got := CorrectLastText(evs, ""); len(got) != 2 || got[1].Text != "AIN" {
		t.Error("an empty correction must change nothing")
	}
}

// TestFromSendEvent: a turn's streamed events become transcript events; its
// terminal envelopes do not.
func TestFromSendEvent(t *testing.T) {
	cases := []struct {
		in   proto.SendEvent
		ok   bool
		role string
	}{
		{proto.SendEvent{Type: proto.EventAssistantText, Text: "AG"}, true, "assistant"},
		{proto.SendEvent{Type: proto.EventThinking, Text: "hmm"}, true, "assistant"},
		{proto.SendEvent{Type: proto.EventUserMessage, Text: "hi"}, true, "user"},
		{proto.SendEvent{Type: proto.EventToolCall, ToolName: "shell"}, true, ""},
		{proto.SendEvent{Type: proto.EventToolResult, ToolName: "shell"}, true, ""},
		{proto.SendEvent{Type: proto.EventSessionMeta}, false, ""},
		{proto.SendEvent{Type: proto.EventTurnResult, Text: "OK"}, false, ""},
		{proto.SendEvent{Type: proto.EventError}, false, ""},
	}
	for _, c := range cases {
		got, ok := FromSendEvent(c.in)
		if ok != c.ok {
			t.Errorf("FromSendEvent(%s) ok = %v, want %v", c.in.Type, ok, c.ok)
			continue
		}
		if ok && got.Role != c.role {
			t.Errorf("FromSendEvent(%s) role = %q, want %q", c.in.Type, got.Role, c.role)
		}
	}
}

// TestSessionMeta is the M3-H3 row line: source, age, message count. The status
// is no longer in it — the row's dot carries it (docs/M3-H3.md §2).
func TestSessionMeta(t *testing.T) {
	now := time.Date(2026, 11, 14, 12, 0, 0, 0, time.UTC)
	at := now.Add(-4 * time.Minute)
	got := SessionMeta(proto.Session{Source: "gui", UpdatedAt: &at, MessageCount: 12, Status: proto.StatusWorking}, now)
	if want := "gui · 4m ago · 12 msgs"; got != want {
		t.Errorf("SessionMeta = %q, want %q", got, want)
	}
	// One message is "1 msg", not "1 msgs".
	if got := SessionMeta(proto.Session{Source: "gui", MessageCount: 1}, now); got != "gui · — · 1 msg" {
		t.Errorf("SessionMeta with one message = %q", got)
	}
	// No timestamp, no source, no count: still three fields, no panic.
	if got := SessionMeta(proto.Session{}, now); got != "? · — · 0 msgs" {
		t.Errorf("empty SessionMeta = %q", got)
	}
}

// TestSessionChip is the composer's chip: the agent the turn goes to and the
// source it came from.
func TestSessionChip(t *testing.T) {
	if got := SessionChip(proto.Session{Agent: "hermes", Source: "gui"}); got != "hermes · gui" {
		t.Errorf("SessionChip = %q, want %q", got, "hermes · gui")
	}
	if got := SessionChip(proto.Session{}); got != "? · ?" {
		t.Errorf("empty SessionChip = %q, want %q", got, "? · ?")
	}
}
