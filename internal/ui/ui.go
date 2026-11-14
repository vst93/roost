// Package ui holds roost's presentation-only helpers: how a session row and a
// transcript event turn into strings, and which semantic color a status gets.
//
// It deliberately depends on nothing but internal/proto: no UI toolkit, no
// database. That keeps the rules unit-testable without a device, a window or
// state.db (see ui_test.go), and lets a future non-Asuka frontend reuse them.
package ui

import (
	"fmt"
	"strings"
	"time"

	"github.com/vst93/roost/internal/proto"
)

// Untitled is what a session without a title shows in the list.
const Untitled = "(untitled)"

// ToolPreviewRunes is how much of a tool call's or result's text an expanded
// row shows. The M3-H1 spec fixes it at 500.
const ToolPreviewRunes = 500

// SessionTitle is a session row's first line.
func SessionTitle(s proto.Session) string {
	if strings.TrimSpace(s.Title) == "" {
		return Untitled
	}
	return s.Title
}

// SessionSource is the session's source label ("gui", "feishu", ...); "?" when
// the adapter did not report one.
func SessionSource(s proto.Session) string {
	if strings.TrimSpace(s.Source) == "" {
		return "?"
	}
	return s.Source
}

// StatusLabel is the status as the list shows it. An empty or unknown status is
// "unknown", never a guess (PLAN.md D2).
func StatusLabel(s proto.Status) string {
	if s == "" {
		return string(proto.StatusUnknown)
	}
	return string(s)
}

// RelativeTime formats t against now: "just now", "4m ago", "3h ago", "2d ago",
// and a date for anything older than a week. A zero t (an adapter that reported
// no activity timestamp) is "—", not 1970.
func RelativeTime(t time.Time, now time.Time) string {
	if t.IsZero() {
		return "—"
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute: // includes a timestamp slightly in the future
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Local().Format("2006-01-02")
	}
}

// SessionSubtitle is a session row's second line: "source · relative time · status".
func SessionSubtitle(s proto.Session, now time.Time) string {
	var at time.Time
	if s.UpdatedAt != nil {
		at = *s.UpdatedAt
	}
	return strings.Join([]string{
		SessionSource(s),
		RelativeTime(at, now),
		StatusLabel(s.Status),
	}, " · ")
}

// CountLabel is the list's header count: "194 sessions", "1 session".
func CountLabel(n int) string {
	if n == 1 {
		return "1 session"
	}
	return fmt.Sprintf("%d sessions", n)
}

// Tone is a semantic color name. The view layer maps it to a real color, so
// these rules stay free of any toolkit.
type Tone string

const (
	// TonePositive is a finished turn.
	TonePositive Tone = "positive"
	// ToneAccent is a session doing work right now.
	ToneAccent Tone = "accent"
	// ToneWarn is a session blocked on a human.
	ToneWarn Tone = "warn"
	// ToneMuted is "we don't know", and anything idle.
	ToneMuted Tone = "muted"
)

// StatusTone picks the color family for a status. Conservative on purpose:
// "done" is only "the last turn ended", so it gets the positive tone but the
// label still says "done".
func StatusTone(s proto.Status) Tone {
	switch s {
	case proto.StatusWorking:
		return ToneAccent
	case proto.StatusDone:
		return TonePositive
	case proto.StatusBlocked:
		return ToneWarn
	default:
		return ToneMuted
	}
}

// Visible reports whether an event is rendered at all. session_meta is a
// boundary marker with no content, so it is skipped (the cursor still moved).
func Visible(ev proto.Event) bool {
	return ev.Type != proto.EventSessionMeta
}

// Foldable reports whether the event is one collapsed line the user can open:
// tool calls and tool results.
func Foldable(ev proto.Event) bool {
	return ev.Type == proto.EventToolCall || ev.Type == proto.EventToolResult
}

// ToolName is the name shown on a tool line: the adapter's tool_name, else the
// event type, so the line is never empty.
func ToolName(ev proto.Event) string {
	if strings.TrimSpace(ev.ToolName) != "" {
		return ev.ToolName
	}
	switch ev.Type {
	case proto.EventToolCall:
		return "tool_call"
	case proto.EventToolResult:
		return "tool_result"
	}
	return "tool"
}

// FoldLabel is a tool line: "▸ web_search" closed, "▾ web_search" open.
func FoldLabel(ev proto.Event, expanded bool) string {
	if expanded {
		return "▾ " + ToolName(ev)
	}
	return "▸ " + ToolName(ev)
}

// Author is the small line above an event's text: "You", "Assistant",
// "thinking". Tool events have none (the fold line names them); unknown types
// have none either.
func Author(ev proto.Event) string {
	switch ev.Type {
	case proto.EventUserMessage:
		return "You"
	case proto.EventAssistantText:
		return "Assistant"
	case proto.EventThinking:
		return "thinking"
	}
	return ""
}

// Muted reports whether the event's text is rendered de-emphasized: thinking is.
func Muted(ev proto.Event) bool {
	return ev.Type == proto.EventThinking
}

// PreviewText cuts text to max runes (not bytes, so CJK is not split) and marks
// the cut with "…". max <= 0 means no cut.
func PreviewText(text string, max int) string {
	if max <= 0 {
		return text
	}
	r := []rune(text)
	if len(r) <= max {
		return text
	}
	return strings.TrimRight(string(r[:max]), "\n") + "…"
}

// EventText is what an expanded event shows: the whole text for prose, its first
// ToolPreviewRunes for a tool line.
func EventText(ev proto.Event) string {
	if Foldable(ev) {
		return PreviewText(ev.Text, ToolPreviewRunes)
	}
	return ev.Text
}
