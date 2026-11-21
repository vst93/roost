package herdrcore

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

// Read is milestone C2: the body of a terminal.
//
// herdr-core keeps no message log. `terminal.read` answers the *screen* plus
// however many lines of history above it were asked for, as text, with three
// facts about that answer: how it was produced ("screen", "history" or
// "stitched"), whether it is complete, and — when only the screen could be
// read — why ("working", "blocked", "error": a full-screen app is not scrolled
// in those states). roost passes those three through instead of guessing a role
// or a timestamp that a screen does not have.

const (
	// historyLines is how far above the screen C2 asks for. 200 is the same
	// figure the TUI adapter's fallback scrape uses, so the two channels show a
	// person a comparable amount of text.
	historyLines = 200

	// snapshotID is the cursor of a delivered snapshot. A screen is not an
	// append-only log: once it has been handed over, the same read would only
	// return the same text (or a scrolled one), so the cursor saturates and a
	// later call returns nothing. Reopening the terminal reads it again.
	snapshotID = 1

	// screenPrefix marks text read off a terminal so a client can render it as
	// "what the program printed" instead of as a message the program sent. It is
	// the same marker the TUI adapter uses: the two channels are different
	// runtimes, but a scraped screen means the same thing in both.
	screenPrefix = "[terminal] "
)

// readResult is `terminal.read` on hc 0.1.21 (docs/M150-C2.md §2.1):
//
//	{"text":"…","complete":true,"how":"history","why":null}
type readResult struct {
	Text     string  `json:"text"`
	Complete bool    `json:"complete"`
	How      string  `json:"how"`
	Why      *string `json:"why"`
}

// Transcript implements agent.Adapter. The events are the terminal's text, one
// event, marked with where it came from: a screen has no message boundaries, no
// roles and no timestamps, and inventing any of them would make roost's
// transcript claim more than the core said.
//
// An empty screen is *not* delivered as an empty transcript: the cursor stays
// where it was, so a client that polls again after the program paints gets the
// text instead of a permanently empty pane.
func (a *Adapter) Transcript(ctx context.Context, id string, cur agent.Cursor, limit int) ([]proto.Event, agent.Cursor, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, cur, errors.New("herdr-core: transcript: terminal id is required")
	}
	if cur.SinceID >= snapshotID {
		return []proto.Event{}, cur, nil // the snapshot was already handed over
	}
	var res readResult
	if err := a.call(ctx, "terminal.read", map[string]any{
		"terminal": id,
		"lines":    historyLines,
	}, &res); err != nil {
		// A terminal the core does not know is a *missing session*, not a
		// broken one: the hub answers 404 for this type and 502 for anything
		// else, and the sentence says what was searched (the core's list).
		if KindOf(err) == "not_found" {
			return nil, cur, &agent.NoSession{
				Msg: fmt.Sprintf("herdr-core: no terminal %q (the core knows the terminals `hc ls` shows)", id),
				Err: err,
			}
		}
		return nil, cur, err
	}
	text := strings.TrimRight(res.Text, "\n")
	if strings.TrimSpace(text) == "" {
		return []proto.Event{}, cur, nil
	}
	ev := proto.Event{
		ID:   snapshotID,
		Role: "assistant",
		Type: proto.EventAssistantText,
		Text: snapshotHeader(id, res) + "\n" + text,
	}
	return []proto.Event{ev}, agent.Cursor{SinceID: snapshotID}, nil
}

// readScreen is the plain screen (no provenance header) used by Send for the
// answer to a turn: the send's own events already say where the text came from,
// so repeating the header inside the body would double it.
func (a *Adapter) readScreen(ctx context.Context, id string) (string, error) {
	var res readResult
	if err := a.call(ctx, "terminal.read", map[string]any{
		"terminal": id,
		"lines":    historyLines,
	}, &res); err != nil {
		return "", err
	}
	return strings.TrimRight(res.Text, "\n"), nil
}

// snapshotHeader is the one line above the text: which terminal, how the text
// was produced, and what it is not. It is part of the event's text on purpose —
// the transcript has nowhere else to put provenance, and a client that copies
// the text should copy the caveat with it.
func snapshotHeader(id string, res readResult) string {
	parts := []string{"terminal " + id}
	switch strings.ToLower(strings.TrimSpace(res.How)) {
	case "history":
		parts = append(parts, fmt.Sprintf("screen + %d lines of history", historyLines))
	case "stitched":
		parts = append(parts, "stitched (a full-screen app, read by scrolling it)")
	default:
		parts = append(parts, "screen only")
	}
	if why := strings.TrimSpace(deref(res.Why)); why != "" {
		parts = append(parts, "not scrolled while "+why)
	}
	if !res.Complete {
		parts = append(parts, "part may be missing")
	}
	parts = append(parts, "a snapshot, not a log")
	return "[" + strings.Join(parts, " · ") + "]"
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Screen implements agent.Screen: the terminal as the program drew it, which is
// the fourth item of the experience axis (docs/POSITIONING.md §1). It is the
// same `terminal.read` Transcript uses, and the difference is what the caller
// gets back, not what is asked for:
//
//   - Transcript folds the read into one assistant_text event, because a
//     transcript is roost's rendering of a conversation and a screen has no
//     message boundaries to render.
//   - Screen hands back the core's own three facts alongside the text (how it
//     was produced, whether it is complete, why a full-screen program could not
//     be scrolled). A terminal view that dropped them would be showing text it
//     cannot describe, and the core is the only party that knows.
//
// Read-only: no keys are pressed here (D0 rule 6). The core's `terminal.keys`
// stays uncalled, and terminal.send's workspace gate stays the only write path.
func (a *Adapter) Screen(ctx context.Context, sessionID string, lines int) (agent.ScreenText, error) {
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return agent.ScreenText{}, errors.New("herdr-core: screen: terminal id is required")
	}
	if lines <= 0 {
		lines = historyLines
	}
	var res readResult
	if err := a.call(ctx, "terminal.read", map[string]any{
		"terminal": id,
		"lines":    lines,
	}, &res); err != nil {
		if KindOf(err) == "not_found" {
			return agent.ScreenText{}, &agent.NoSession{
				Msg: fmt.Sprintf("herdr-core: no terminal %q (the core knows the terminals `hc ls` shows)", id),
				Err: err,
			}
		}
		return agent.ScreenText{}, err
	}
	out := agent.ScreenText{
		Text:     strings.TrimRight(res.Text, "\n"),
		Lines:    lines,
		How:      res.How,
		Complete: &res.Complete,
	}
	if res.Why != nil {
		out.Why = *res.Why
	}
	return out, nil
}
