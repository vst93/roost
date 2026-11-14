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
