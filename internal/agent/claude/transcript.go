package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

const (
	// DefaultTranscriptLimit bounds one Transcript call when the caller gives
	// no limit. A transcript line can carry a whole pasted document, so the
	// default stays small enough to render in one screenful of chunks.
	DefaultTranscriptLimit = 500

	// maxToolText bounds one tool argument/result body in an event. The UI
	// collapses tool rows; a bounded summary keeps the wire small.
	maxToolText = 2000
)

// rawEvent is one line of a transcript or projects file. Only fields roost
// renders are declared; a line whose type roost does not know is skipped, never
// guessed at.
//
// The two layouts roost reads agree on type/timestamp/content and differ on the
// rest: transcripts/ses_*.jsonl carries the turn at the top level, while
// projects/*.jsonl nests it under "message" and marks sub-agent turns with
// isSidechain. normalized() hoists one onto the other so expand() has a single
// shape to read.
type rawEvent struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	// Name is set on some tool_use lines that carry no content array.
	Name string `json:"name"`
	// Message is the projects/ nesting of one turn.
	Message *messageBody `json:"message"`
	// IsSidechain marks a sub-agent turn inside a session: it is part of the
	// file but not of the conversation the person had, so it is skipped.
	IsSidechain bool `json:"isSidechain"`
	// Cwd is recorded per turn in projects/ files (history.jsonl already has it).
	Cwd string `json:"cwd"`
	// Summary is the title a projects/ file records on its own "summary" line.
	// It is the file's word for the session, so it is shown as the meta row
	// rather than dropped as an empty record.
	Summary string `json:"summary"`
}

// messageBody is the turn as projects/ files nest it.
type messageBody struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// normalized lifts message.role/message.content onto the top level. A record
// that already carries its content at the top level (transcripts/) is returned
// unchanged, and a "summary" record (no message at all) keeps its empty body.
func (ev rawEvent) normalized() rawEvent {
	if ev.Message == nil {
		return ev
	}
	if len(ev.Content) == 0 && len(ev.Message.Content) > 0 {
		ev.Content = ev.Message.Content
	}
	if ev.Role == "" && ev.Message.Role != "" {
		ev.Role = ev.Message.Role
	}
	return ev
}

// block is one entry of a content array: text, thinking, tool_use or
// tool_result. Fields that do not apply stay zero.
type block struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
	Content  json.RawMessage `json:"content"`
}

// Transcript implements agent.Adapter: the session's own transcript file, read
// from the start or from cur.
//
// The event id is the 1-based line number, which is the only monotonic cursor a
// jsonl file has. One line may expand into several events (thinking + text +
// tool calls in one assistant record), and those share the line's id, exactly
// as proto.Event documents.
func (a *Adapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	if limit <= 0 {
		limit = DefaultTranscriptLimit
	}
	file, ok := a.resolve(id)
	if !ok {
		if !safeID(id) {
			return nil, cur, fmt.Errorf("claude: invalid session id %q", id)
		}
		return nil, cur, a.noTranscript(id, filepath.Join(a.transcripts, id+".jsonl"))
	}
	path := file.path

	out := make([]proto.Event, 0, 64)
	next := cur
	line := 0
	err := forEachLine(ctx, path, func(raw []byte) error {
		if len(strings.TrimSpace(string(raw))) == 0 {
			return nil
		}
		line++
		if int64(line) <= cur.SinceID {
			return nil
		}
		var ev rawEvent
		if err := json.Unmarshal(raw, &ev); err != nil {
			return nil // torn line: skip, do not invent an event
		}
		if ev.IsSidechain {
			return nil // a sub-agent's turn, not the conversation
		}
		for _, e := range expand(int64(line), ev.normalized(), cur.Expand) {
			out = append(out, e)
			next.SinceID = e.ID
			if len(out) >= limit {
				return errStopWalk
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStopWalk) {
		return nil, cur, fmt.Errorf("claude: %s: %w", path, err)
	}
	return out, next, nil
}

// errStopWalk ends the line walk when the caller's limit is reached.
var errStopWalk = errors.New("claude: stop walk")

// noTranscript explains the honest gap between the files: history.jsonl records
// what the person typed, and neither transcripts/ nor projects/ necessarily has
// a body for that session.
func (a *Adapter) noTranscript(id, path string) error {
	known := 0
	for _, dir := range []string{a.transcripts, a.projects} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".jsonl") {
				known++
			}
		}
	}
	return &agent.NoBody{Msg: fmt.Sprintf("claude: session %q has no transcript: %s does not exist and no file of that name is under %s (%d transcript file(s) in %s); "+
		"history.jsonl records the prompt, not the conversation body — that session is listable and readable-by-id only if Claude Code wrote one",
		id, path, a.projects, known, a.transcripts)}
}

// expand maps one transcript line to zero or more normalized events. full
// skips the display bound on tool bodies (agent.Cursor.Expand); it is named
// full rather than expand so it cannot be confused with this function.
func expand(id int64, ev rawEvent, full bool) []proto.Event {
	ts := parseStamp(ev.Timestamp)
	role := ev.Role
	if role == "" {
		role = nativeRole(ev.Type)
	}

	// An unknown record type is skipped whole: flattening it into a text row
	// would show something the file does not say.
	evType := eventType(ev.Type)
	if evType == "" {
		return nil
	}

	// Content is either a plain string (history-style record) or an array of
	// blocks (conversation record).
	if text, ok := asString(ev.Content); ok || len(ev.Content) == 0 {
		if text == "" && ev.Summary != "" {
			text = ev.Summary
		}
		return []proto.Event{{ID: id, Role: role, Type: evType, Text: text, ToolName: ev.Name, Timestamp: ts}}
	}
	var blocks []block
	if err := json.Unmarshal(ev.Content, &blocks); err != nil {
		return nil
	}

	out := make([]proto.Event, 0, len(blocks))
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text == "" {
				continue
			}
			out = append(out, proto.Event{ID: id, Role: role, Type: evType, Text: b.Text, Timestamp: ts})
		case "thinking":
			text := b.Thinking
			if text == "" {
				text = b.Text
			}
			if text == "" {
				continue
			}
			out = append(out, proto.Event{ID: id, Role: role, Type: proto.EventThinking, Text: text, Timestamp: ts})
		case "tool_use":
			out = append(out, proto.Event{
				ID: id, Role: role, Type: proto.EventToolCall,
				ToolName: b.Name, Text: cut(string(b.Input), maxToolText, full), Timestamp: ts,
			})
		case "tool_result":
			out = append(out, proto.Event{
				ID: id, Role: role, Type: proto.EventToolResult,
				Text: cut(resultText(b.Content), maxToolText, full), Timestamp: ts,
			})
		default:
			// Unknown block type: skipped rather than flattened into a text
			// row, so the transcript never shows something the file does not say.
		}
	}
	return out
}

// eventType maps a native record type to the normalized vocabulary. The zero
// value means "roost does not know this record": the caller skips it.
func eventType(native string) proto.EventType {
	switch native {
	case "user":
		return proto.EventUserMessage
	case "assistant":
		return proto.EventAssistantText
	case "thinking", "reasoning":
		return proto.EventThinking
	case "summary", "meta", "system":
		return proto.EventSessionMeta
	default:
		return ""
	}
}

// nativeRole is the role to render when the record does not name one.
func nativeRole(native string) string {
	switch native {
	case "user":
		return "user"
	case "assistant":
		return "assistant"
	case "system", "meta", "summary":
		return "system"
	default:
		return ""
	}
}

// parseStamp parses an RFC3339 timestamp; anything else is the zero time (the
// source did not say), never "now".
func parseStamp(s string) time.Time {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// asString reports whether raw is a JSON string and returns it.
func asString(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// textOf renders content for a title: a plain string, else the first text
// block of an array.
func textOf(raw json.RawMessage) string {
	if s, ok := asString(raw); ok {
		return s
	}
	var blocks []block
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Type != "text" || bl.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString(" ")
		}
		b.WriteString(bl.Text)
	}
	return b.String()
}

// resultText renders a tool_result body, which is a string or content blocks.
func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if s, ok := asString(raw); ok {
		return s
	}
	var blocks []block
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return string(raw)
	}
	var b strings.Builder
	for _, bl := range blocks {
		if bl.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(bl.Text)
	}
	return b.String()
}

// cut applies the display bound to a tool body unless full is set (M11-C3).
// The line was already parsed in full, so this only decides how much of it a
// reader has to scroll through.
func cut(s string, n int, full bool) string {
	if full {
		return s
	}
	return truncate(s, n)
}

// truncate cuts s to n runes and marks the cut.
func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
