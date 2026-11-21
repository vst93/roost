package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/agent/codex"
	sock "github.com/vst93/roost/internal/herdr"
	"github.com/vst93/roost/internal/proto"
)

const (
	// screenLines is how much terminal history the fallback scrape asks for.
	screenLines = 200

	// screenPrefix marks scraped text so a client can render it as "the pane,
	// not the conversation" and an operator can tell the two channels apart.
	screenPrefix = "[pane] "

	// maxToolText bounds one tool result body, matching the codex adapter: a pi
	// toolResult can carry tens of KB of file contents and the UI collapses
	// tool rows anyway.
	maxToolText = 4000
)

// Transcript implements agent.Adapter. The id is a pane id; the routing decision
// comes from `herdr agent list` (never from guessing):
//
//	kind=path + source=herdr:pi    -> the pi session jsonl, streamed
//	kind=path + source=herdr:codex -> codex.TranscriptFile (same mapping as the
//	                                  codex adapter, not a copy of it)
//	anything else                  -> `herdr agent read` screen scrape
//
// The cursor is the 1-based line ordinal of the session file for the two native
// routes (monotonic, stable, no index needed — same convention as codex). The
// scrape route is not incremental: it returns at most one event, ever.
func (a *Adapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	if strings.TrimSpace(id) == "" {
		return nil, cur, fmt.Errorf("herdr: transcript: pane id is required")
	}
	entries, err := a.listAgents(ctx)
	if err != nil {
		return nil, cur, err
	}
	for _, e := range entries {
		if e.PaneID != id {
			continue
		}
		return a.route(ctx, e, cur, limit)
	}
	// The sentence is the adapter's (what it searched for the id); the hub keys
	// on the type, so the wording may be changed freely.
	return nil, cur, &agent.NoSession{Msg: fmt.Sprintf("herdr: unknown session %q (no pane with that id in `herdr agent list`)", id)}
}

// route picks the read channel for one pane.
func (a *Adapter) route(ctx context.Context, e agentEntry, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	ref := e.AgentSession
	if ref.Kind == "path" && ref.Value != "" {
		switch ref.Source {
		case piSource:
			if sessionFileExists(ref.Value) {
				return transcriptPi(ctx, ref.Value, cur, limit)
			}
			// The file is not there yet (see sessionFileExists): the pane is up
			// and its screen is all there is, but the cursor must not advance —
			// a saturated one would freeze this pane on its startup screen for
			// good, including after the file appears.
			return a.transcriptPendingScreen(ctx, e.PaneID, cur, limit)
		case codexSource:
			if sessionFileExists(ref.Value) {
				return codex.TranscriptFile(ctx, ref.Value, cur, limit)
			}
			return a.transcriptPendingScreen(ctx, e.PaneID, cur, limit)
		}
		// A path we cannot parse (herdr:claude, herdr:opencode, …) still falls
		// through: a scraped pane is better than an empty sidebar, and the event
		// says where it came from. Nothing is coming later that roost could
		// read, so the snapshot saturates the cursor as it always has.
	}
	return a.transcriptScreen(ctx, e.PaneID, cur, limit)
}

// sessionFileExists reports whether the session file herdr named is there yet.
//
// A freshly started agent has a path and no file: pi writes its session jsonl on
// the first turn, and until then `herdr agent list` reports a path that does not
// exist. Opening that pane used to be an error — the window showed a 502 naming
// a missing file, which reads as "roost is broken" about a pane that is simply
// still starting. The pane is there and its screen is the truth, so the read
// falls through to the screen instead (M152-C4).
//
// Only "not there" falls through. A file that exists and cannot be read is a
// real failure and is reported as one.
func sessionFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil || !os.IsNotExist(err)
}

// pendingScreenPrefix marks a screen read of a pane whose session file has not
// been written yet. It says so in the text, because a client cannot tell the two
// kinds of screen apart from the bytes: "the session file is not there yet" is a
// different fact from "this agent has no session file".
const pendingScreenPrefix = "[pane · session file not written yet] "

// transcriptPendingScreen is transcriptScreen for a pane whose session file does
// not exist yet, and it differs in exactly one way: the cursor does not advance.
//
// The screen is a snapshot, not a log, so the ordinary screen route delivers it
// once and saturates the cursor — there is nothing more to read. That is right
// for an agent roost cannot parse. It is wrong here: the file is coming, and a
// saturated cursor would keep this pane showing its startup screen for the rest
// of its life. So the cursor stays where it was, the client re-reads, and the
// first read after the file appears is the real transcript.
func (a *Adapter) transcriptPendingScreen(ctx context.Context, pane string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	text, err := a.readPane(ctx, pane, screenLines)
	if err != nil {
		return nil, cur, err
	}
	text = strings.TrimRight(text, "\n")
	if strings.TrimSpace(text) == "" {
		return []proto.Event{}, cur, nil
	}
	return []proto.Event{{
		ID:   1,
		Role: "assistant",
		Type: proto.EventAssistantText,
		Text: pendingScreenPrefix + text,
	}}, cur, nil
}

// --- pi session jsonl ----------------------------------------------------

// piLine is one line of a pi session file. Only the fields this adapter maps
// are decoded.
//
// Line types measured on this machine (docs/M6-H1.md §3): session,
// model_change, thinking_level_change, message, custom, custom_message,
// compaction. Only `message` is conversation; the rest is skipped.
type piLine struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Message   struct {
		Role       string          `json:"role"`
		Content    json.RawMessage `json:"content"`
		ToolName   string          `json:"toolName"`
		ToolCallID string          `json:"toolCallId"`
		IsError    bool            `json:"isError"`
	} `json:"message"`
}

// piBlock is one entry of a pi content array. pi uses text / thinking /
// toolCall (assistant) and text (user, toolResult).
type piBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Name string `json:"name"`
}

// transcriptPi streams a pi session file. pi appends while the agent works, so
// a torn last line is normal and is skipped rather than fatal.
func transcriptPi(ctx context.Context, path string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, cur, fmt.Errorf("herdr: open pi session %s: %w", path, err)
	}
	defer f.Close()

	out := make([]proto.Event, 0, 64)
	next := cur
	reader := bufio.NewReaderSize(f, 256<<10)
	var ordinal int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			ordinal++
			if ordinal <= cur.SinceID {
				// Still counted, so the cursor keeps tracking file lines.
				if readErr != nil && readErr != io.EOF {
					return nil, cur, fmt.Errorf("herdr: read %s: %w", path, readErr)
				}
				continue
			}
			if ordinal%64 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, cur, err
				}
			}
			out = append(out, mapPiLine(ordinal, line, cur.Expand)...)
			next.SinceID = ordinal
			if limit > 0 && len(out) >= limit {
				out = out[:limit]
				return out, next, nil
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return nil, cur, fmt.Errorf("herdr: read %s: %w", path, readErr)
		}
	}
	return out, next, nil
}

// mapPiLine maps one pi session line to zero or more events.
//
// Roles: user -> user_message, assistant -> assistant_text, toolResult ->
// tool_result. `system` is pi's own prompt (preamble + tools + rules) and is
// skipped: it is not part of the conversation a client renders.
//
// expand (agent.Cursor.Expand, i.e. `transcript --expand`) lifts the display
// bound on a toolResult body, exactly as the codex route does: without it the
// same `--expand` flag would work on a herdr pane running codex and silently
// do nothing on one running pi.
func mapPiLine(ordinal int64, raw []byte, expand bool) []proto.Event {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil
	}
	var line piLine
	if err := json.Unmarshal([]byte(trimmed), &line); err != nil {
		return nil // torn/unknown line: skip, never fail the transcript
	}
	if line.Type != "message" {
		// session / model_change / thinking_level_change / custom /
		// custom_message / compaction / anything new: not conversation.
		return nil
	}
	ts := line.Timestamp
	switch line.Message.Role {
	case "user":
		text := piContentText(line.Message.Content)
		if text == "" {
			return nil
		}
		return []proto.Event{{ID: ordinal, Role: "user", Type: proto.EventUserMessage, Text: text, Timestamp: ts}}
	case "assistant":
		// Only text blocks: pi's thinking blocks are reasoning (the codex
		// adapter drops reasoning for the same reason) and toolCall blocks are
		// the agent's own action log, not chat. A turn that only thinks and
		// calls tools therefore emits nothing, which is correct.
		text := piContentText(line.Message.Content)
		if text == "" {
			return nil
		}
		return []proto.Event{{ID: ordinal, Role: "assistant", Type: proto.EventAssistantText, Text: text, Timestamp: ts}}
	case "toolResult":
		text := piContentText(line.Message.Content)
		name := line.Message.ToolName
		if name == "" && text == "" {
			return nil
		}
		body := text
		if !expand {
			body = truncateRunes(text, maxToolText)
		}
		return []proto.Event{{
			ID:        ordinal,
			Role:      "tool",
			Type:      proto.EventToolResult,
			ToolName:  name,
			Text:      body,
			Timestamp: ts,
		}}
	case "system":
		return nil
	}
	return nil
}

// piContentText renders a pi message content, which is either a plain string
// (system messages, and some tool results) or an array of typed blocks.
// Non-text blocks are ignored.
func piContentText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	var blocks []piBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		if blk.Type != "text" || blk.Text == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(blk.Text)
	}
	return b.String()
}

// --- pane screen fallback ------------------------------------------------

// transcriptScreen is the last-resort channel: `agent.read` (socket) or
// `herdr agent read <pane> --source recent --lines 200 --format text` (CLI)
// returns the terminal as text, TUI borders included. It is honest about what
// it is:
//
//   - one event, prefixed "[pane] ", type assistant_text: there is no message
//     boundary, no role and no timestamp in a screen dump, so inventing any
//     would be a lie;
//   - not incremental: the cursor saturates at 1 and later calls return
//     nothing, because a screen is a snapshot, not an append-only log.
//
// It exists only because a pane running an agent roost does not understand must
// still be visible (PLAN.md D4: any agent at least shows up).
func (a *Adapter) transcriptScreen(ctx context.Context, pane string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	if cur.SinceID >= 1 {
		return []proto.Event{}, cur, nil // snapshot already delivered
	}
	text, err := a.readPane(ctx, pane, screenLines)
	if err != nil {
		return nil, cur, err
	}
	text = strings.TrimRight(text, "\n")
	next := agent.Cursor{SinceID: 1}
	if strings.TrimSpace(text) == "" {
		return []proto.Event{}, next, nil
	}
	ev := proto.Event{
		ID:   1,
		Role: "assistant",
		Type: proto.EventAssistantText,
		Text: screenPrefix + text,
	}
	return []proto.Event{ev}, next, nil
}

// readPane returns the pane's recent terminal text: `agent.read` on the socket,
// or the CLI equivalent when the socket is unavailable. Both produce the same
// text (the CLI calls the same method).
func (a *Adapter) readPane(ctx context.Context, pane string, lines int) (string, error) {
	var text string
	err := a.socketOrCLI(ctx,
		func(c *sock.Client, ep sock.Endpoint) error {
			var res struct {
				Read struct {
					Text string `json:"text"`
				} `json:"read"`
			}
			params := map[string]any{
				"target": pane,
				"source": "recent",
				"lines":  lines,
				"format": "text",
			}
			if err := c.Call(ctx, "agent.read", params, &res); err != nil {
				return err
			}
			text = res.Read.Text
			return nil
		},
		func(env []string) error {
			out, err := a.runEnv(ctx, env, "agent", "read", pane,
				"--source", "recent",
				"--lines", fmt.Sprint(lines),
				"--format", "text")
			if err != nil {
				return err
			}
			text = string(out)
			return nil
		})
	return text, err
}

// --- the terminal as a terminal ------------------------------------------

// Screen implements agent.Screen: the pane's text as the program drew it, which
// is the fourth item of the experience axis ("the terminal is still there",
// docs/POSITIONING.md §1).
//
// Why this is not Transcript: the transcript's own route for a pi or codex pane
// is the agent's session file, and that file is the *conversation* — roost's
// rendering of it, one role per line. The terminal is the program's own
// interface: a picker, a diff, a prompt waiting for a key. They are different
// documents that happen to describe the same session, so this reads the screen
// unconditionally, even when a session file exists.
//
// Read-only, and by design: the same `agent.read` the fallback scrape uses, no
// keystrokes (D0 rule 6 — the pane is the user's live terminal, and Send's
// workspace gate stays the only write path).
//
// A pane herdr does not list is a NoSession (404), the same as Transcript: the
// sentence says what was searched, so a client can tell "this pane is gone"
// from "the read failed".
func (a *Adapter) Screen(ctx context.Context, sessionID string, lines int) (agent.ScreenText, error) {
	if strings.TrimSpace(sessionID) == "" {
		return agent.ScreenText{}, fmt.Errorf("herdr: screen: pane id is required")
	}
	if lines <= 0 {
		lines = screenLines
	}
	entries, err := a.listAgents(ctx)
	if err != nil {
		return agent.ScreenText{}, err
	}
	found := false
	for _, e := range entries {
		if e.PaneID == sessionID {
			found = true
			break
		}
	}
	if !found {
		return agent.ScreenText{}, &agent.NoSession{Msg: fmt.Sprintf("herdr: unknown session %q (no pane with that id in `herdr agent list`)", sessionID)}
	}
	text, err := a.readPane(ctx, sessionID, lines)
	if err != nil {
		return agent.ScreenText{}, err
	}
	return agent.ScreenText{Text: strings.TrimRight(text, "\n"), Lines: lines}, nil
}
