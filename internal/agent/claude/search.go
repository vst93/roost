package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

const (
	// DefaultSearchLimit matches the CLI default.
	DefaultSearchLimit = 50

	// maxSearchFiles bounds how many session files one query reads. It is far
	// above a real ~/.claude and only exists so a pathological tree cannot turn
	// one search into minutes of I/O.
	maxSearchFiles = 200

	// maxSearchHits bounds what one query collects before it stops reading. The
	// result is cut to the caller's limit anyway; this only keeps a common word
	// from holding every turn of every file in memory.
	maxSearchHits = 2000

	// searchSnippetRunes bounds one hit's snippet.
	searchSnippetRunes = 160
)

// Search (M131-R25) is a scan of the files roost already reads, not a call to
// Claude Code: there is no runtime roost may talk to, so the index is whatever
// history.jsonl and the session files happen to contain.
//
// What is searched is what the transcript renders: the text of each turn and
// its thinking blocks. Tool arguments and tool results are deliberately *not*
// searched — they are bodies roost collapses in the transcript, and reporting a
// hit the reader cannot see at that line would be a lie about where the match
// was. The doc says so instead of widening silently.
//
// The hit's MessageID is the 1-based line number, the same id Transcript uses as
// its cursor, so "open this session at this row" works with the existing read.
// Source is the file kind the match came from ("history", "transcript",
// "projects") — the same words List puts in Session.Source, so `--source`
// filters on one vocabulary.
func (a *Adapter) Search(ctx context.Context, query string, opt agent.SearchOptions) ([]proto.SearchHit, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return []proto.SearchHit{}, nil
	}
	limit := opt.Limit
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	needle := strings.ToLower(q)
	hits := make([]proto.SearchHit, 0, limit)

	// history.jsonl first: it is small, it is the user's own words, and it is
	// the only place a session whose transcript roost cannot see still says
	// something.
	lineNo := 0
	err := forEachLine(ctx, a.history, func(line []byte) error {
		lineNo++
		if len(hits) >= maxSearchHits {
			return nil
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			return nil
		}
		var e historyEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil // torn tail while Claude Code appends
		}
		if e.SessionID == "" || !contains(e.Display, needle) {
			return nil
		}
		if !sourceMatches(opt.Source, "history") {
			return nil
		}
		hits = append(hits, proto.SearchHit{
			SessionID: e.SessionID,
			MessageID: int64(lineNo),
			Role:      "user",
			Source:    "history",
			Snippet:   snippetAround(e.Display, needle, searchSnippetRunes),
			Timestamp: normalizeStamp(e.Timestamp),
		})
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("claude: search %s: %w", a.history, err)
	}

	// Session files, newest first: a search result list is read top-down, and
	// nothing here is ordered by anything but recency.
	files := a.sessionFiles(ctx)
	sort.Slice(files, func(i, j int) bool {
		if !files[i].mod.Equal(files[j].mod) {
			return files[i].mod.After(files[j].mod)
		}
		return files[i].id < files[j].id
	})
	if len(files) > maxSearchFiles {
		files = files[:maxSearchFiles]
	}

	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(hits) >= maxSearchHits {
			break
		}
		if !sourceMatches(opt.Source, f.kind) {
			continue
		}
		if err := a.searchFile(ctx, f, needle, &hits); err != nil {
			// An unreadable or vanishing file is not a failed search: the
			// caller asked a question about the files that are there.
			continue
		}
	}

	sortHits(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

// searchFile streams one session file and appends its matching turns.
func (a *Adapter) searchFile(ctx context.Context, f sessionFile, needle string, hits *[]proto.SearchHit) error {
	lineNo := 0
	return forEachLine(ctx, f.path, func(line []byte) error {
		lineNo++
		if len(*hits) >= maxSearchHits {
			return nil
		}
		if len(strings.TrimSpace(string(line))) == 0 {
			return nil
		}
		var ev rawEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			return nil // torn tail
		}
		ev = ev.normalized()
		if ev.IsSidechain {
			// A sub-agent's turn is in the file but not in the conversation.
			return nil
		}
		text := searchableText(ev)
		if text == "" || !contains(text, needle) {
			return nil
		}
		role := ev.Role
		if role == "" {
			role = nativeRole(ev.Type)
		}
		ts := parseStamp(ev.Timestamp)
		if ts.IsZero() {
			ts = f.mod
		}
		*hits = append(*hits, proto.SearchHit{
			SessionID: f.id,
			MessageID: int64(lineNo),
			Role:      role,
			Source:    f.kind,
			Snippet:   snippetAround(text, needle, searchSnippetRunes),
			Timestamp: ts,
		})
		return nil
	})
}

// searchableText is the text one record shows in the transcript: plain-string
// content, the text blocks, and thinking. Tool bodies are not included on
// purpose (see Search's doc comment).
func searchableText(ev rawEvent) string {
	if s, ok := asString(ev.Content); ok {
		if s != "" {
			return s
		}
		return ev.Summary
	}
	if len(ev.Content) == 0 {
		return ev.Summary
	}
	var blocks []block
	if err := json.Unmarshal(ev.Content, &blocks); err != nil {
		return ""
	}
	var b strings.Builder
	for _, bl := range blocks {
		switch bl.Type {
		case "text", "thinking":
			t := bl.Text
			if t == "" {
				t = bl.Thinking
			}
			if t == "" {
				continue
			}
			if b.Len() > 0 {
				b.WriteString(" ")
			}
			b.WriteString(t)
		}
	}
	return b.String()
}

// sourceMatches applies SearchOptions.Source: the label is the one the hit will
// carry, compared case-insensitively. An empty filter keeps everything.
func sourceMatches(filter, label string) bool {
	if filter == "" {
		return true
	}
	return strings.EqualFold(filter, label)
}

func contains(haystack, needle string) bool {
	return strings.Contains(strings.ToLower(haystack), needle)
}

// snippetAround cuts a one-line window around the first match. The window is
// centred so the match is visible even when the turn is a pasted document; the
// ellipses say the text was cut rather than quoting something that was not
// there.
func snippetAround(text, needle string, n int) string {
	flat := strings.Join(strings.Fields(text), " ")
	lower := strings.ToLower(flat)
	if idx := strings.Index(lower, needle); idx < 0 {
		return truncate(flat, n)
	}
	// Work in runes so a cut never lands inside a character, and find the match
	// by comparing rune windows case-insensitively: lower-casing can change byte
	// lengths, so a byte offset into a lowered copy cannot be trusted.
	runes := []rune(flat)
	needleRunes := []rune(needle)
	lowerRunes := []rune(strings.ToLower(flat))
	at := 0
	for i := 0; i+len(needleRunes) <= len(lowerRunes); i++ {
		if string(lowerRunes[i:i+len(needleRunes)]) == string(needleRunes) {
			at = i
			break
		}
	}
	start := at - n/4
	switch {
	case start < 0:
		start = 0
	case start+n > len(runes):
		start = len(runes) - n
		if start < 0 {
			start = 0
		}
	}
	end := start + n
	if end > len(runes) {
		end = len(runes)
	}
	out := string(runes[start:end])
	if start > 0 {
		out = "…" + out
	}
	if end < len(runes) {
		out = out + "…"
	}
	return out
}

// sortHits orders newest activity first, then by session and row so the same
// query always returns the same list.
func sortHits(hits []proto.SearchHit) {
	sort.SliceStable(hits, func(i, j int) bool {
		if !hits[i].Timestamp.Equal(hits[j].Timestamp) {
			return hits[i].Timestamp.After(hits[j].Timestamp)
		}
		if hits[i].SessionID != hits[j].SessionID {
			return hits[i].SessionID < hits[j].SessionID
		}
		return hits[i].MessageID < hits[j].MessageID
	})
}
