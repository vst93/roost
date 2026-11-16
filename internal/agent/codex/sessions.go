package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

const (
	// DefaultLimit bounds List when the caller gives none. 200 newest rollouts
	// is roughly the last two weeks on this machine (423 files in 90 days).
	DefaultLimit = 200

	// windowDays is how far back List looks. Codex writes one directory per
	// day, so this is 90 globs — not a directory walk, and never a disk scan.
	windowDays = 90

	// workingWindow is the "recently active" horizon for status derivation. It
	// is the same 5 minutes the Hermes adapter uses.
	workingWindow = 5 * time.Minute
)

// sessionFile is one rollout file plus the mtime used for ordering.
type sessionFile struct {
	path string
	mod  time.Time
}

// List implements agent.Adapter: newest rollout first, one entry per
// session_meta line, capped at Limit (default 200) after filtering.
//
// Two phases, because a rollout can be megabytes:
//  1. read the first line of every candidate (cheap) and keep the first `limit`
//     in mtime order — this is where background sessions are filtered out;
//  2. stream those files concurrently (scanWorkers at a time) to fill title,
//     message_count and status. Without step 2 the hub's /healthz 5 s budget
//     would expire on a 200-file list (measured: 9.6 s serial, ~1.5 s with 8).
func (a *Adapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	files, err := a.recentSessionFiles(ctx)
	if err != nil {
		return nil, err
	}

	candidates := make([]sessionFile, 0, min(len(files), limit))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		meta, err := readMetaLine(f.path)
		if err != nil {
			continue // empty file, torn first line: not a session
		}
		if !opt.IncludeBackground && isBackgroundMeta(meta) {
			continue
		}
		candidates = append(candidates, f)
		if len(candidates) >= limit {
			break
		}
	}

	scans := make([]*sessionScan, len(candidates))
	errs := make([]error, len(candidates))
	sem := make(chan struct{}, scanWorkers())
	var wg sync.WaitGroup
	for i := range candidates {
		i := i
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			scans[i], errs[i] = scanSession(ctx, candidates[i].path)
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	out := make([]proto.Session, 0, len(candidates))
	for i, scan := range scans {
		if errs[i] != nil || scan == nil {
			continue // one unreadable rollout must not empty the sidebar
		}
		out = append(out, scan.session(candidates[i].mod))
	}
	return out, nil
}

// scanWorkers is the concurrency cap for List. Rollout files are independent,
// and the work is I/O plus JSON decoding, so a small fixed pool is enough.
func scanWorkers() int {
	n := runtime.GOMAXPROCS(0)
	if n > 8 {
		n = 8
	}
	if n < 1 {
		n = 1
	}
	return n
}

// recentSessionFiles globs the last windowDays day-directories and sorts the
// matches by mtime, newest first.
func (a *Adapter) recentSessionFiles(ctx context.Context) ([]sessionFile, error) {
	now := time.Now()
	var out []sessionFile
	for i := 0; i < windowDays; i++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		day := now.AddDate(0, 0, -i)
		pattern := filepath.Join(a.dir, day.Format("2006"), day.Format("01"), day.Format("02"), "*.jsonl")
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("codex: glob %s: %w", pattern, err)
		}
		for _, p := range matches {
			st, err := os.Stat(p)
			if err != nil {
				continue
			}
			out = append(out, sessionFile{path: p, mod: st.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].mod.Equal(out[j].mod) {
			return out[i].mod.After(out[j].mod)
		}
		return out[i].path > out[j].path // stable, deterministic tie-break
	})
	return out, nil
}

// findSessionFile resolves a session id to its rollout path. The id is part of
// the file name (rollout-<ISO>-<uuid>.jsonl), so one glob over the dated tree is
// enough — no recursive walk and no sqlite.
func (a *Adapter) findSessionFile(id string) (string, error) {
	if id == "" {
		return "", fmt.Errorf("codex: session id is required")
	}
	for _, r := range id {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '-', r == '_':
		default:
			return "", fmt.Errorf("codex: invalid session id %q", id)
		}
	}
	pattern := filepath.Join(a.dir, "*", "*", "*", "rollout-*-"+id+".jsonl")
	matches, err := filepath.Glob(pattern)
	if err != nil {
		return "", fmt.Errorf("codex: glob %s: %w", pattern, err)
	}
	if len(matches) == 0 {
		return "", &agent.NoSession{Msg: fmt.Sprintf("codex: unknown session %q", id)}
	}
	// An id is a uuid, so more than one match means a duplicated rollout; take
	// the newest rather than failing.
	sort.Strings(matches)
	return matches[len(matches)-1], nil
}

// --- rollout scanning ----------------------------------------------------

// sessionMeta is the first line of every rollout (type=session_meta). Only the
// fields roost actually renders are decoded.
type sessionMeta struct {
	SessionID     string    `json:"session_id"`
	ID            string    `json:"id"`
	Cwd           string    `json:"cwd"`
	Timestamp     time.Time `json:"timestamp"`
	Originator    string    `json:"originator"`
	Source        string    `json:"source"`
	ThreadSource  string    `json:"thread_source"`
	CLIVersion    string    `json:"cli_version"`
	ModelProvider string    `json:"model_provider"`
	Git           *struct {
		Branch string `json:"branch"`
	} `json:"git"`
}

// scanSession streams one rollout and keeps the few facts List needs: the meta
// line, the first real user text (title), message/tool counters, the last
// activity timestamp and the last turn boundary.
type sessionScan struct {
	meta    sessionMeta
	title   string
	msgs    int
	tools   int
	updated time.Time
	last    string // task_started | task_complete | turn_aborted
	lastAt  time.Time
}

// isBackgroundMeta reports whether a rollout is background noise (subagent or
// review threads) rather than an interactive session.
func isBackgroundMeta(meta sessionMeta) bool {
	return meta.ThreadSource == "subagent" || meta.ThreadSource == "review"
}

func (s *sessionScan) session(mod time.Time) proto.Session {
	updated := s.updated
	if updated.IsZero() {
		updated = mod
	}
	ts := updated
	src := s.meta.Originator
	if src == "" {
		src = s.meta.Source
	}
	sess := proto.Session{
		ID:            s.id(),
		Agent:         AgentName,
		Title:         s.title,
		Source:        src,
		Cwd:           s.meta.Cwd,
		MessageCount:  s.msgs,
		ToolCallCount: s.tools,
		UpdatedAt:     &ts,
		Status:        deriveStatus(s.last, s.lastAt, updated, time.Now()),
	}
	if s.meta.Git != nil {
		sess.GitBranch = s.meta.Git.Branch
	}
	return sess
}

func (s *sessionScan) id() string {
	if s.meta.SessionID != "" {
		return s.meta.SessionID
	}
	return s.meta.ID
}

// deriveStatus is deliberately conservative (PLAN.md D2: done only means "the
// client has seen it"; never invent progress). The rule, in order:
//
//  1. the rollout's last turn boundary is task_complete:
//     - it completed less than workingWindow ago -> working (the turn is fresh;
//     a client polling now is looking at a just-finished run)
//     - older -> done (that turn finished and is no longer news)
//  2. the last boundary is task_started (no completion after it):
//     - the file was touched less than workingWindow ago -> working
//     - stale -> unknown (the process may have been killed; do not claim work)
//  3. the last boundary is turn_aborted -> unknown (we cannot tell whether the
//     user wants to retry)
//  4. no turn boundary at all -> unknown
func deriveStatus(last string, lastAt, updated, now time.Time) proto.Status {
	fresh := func(t time.Time) bool {
		return !t.IsZero() && now.Sub(t) < workingWindow
	}
	switch last {
	case "task_complete":
		if fresh(lastAt) {
			return proto.StatusWorking
		}
		return proto.StatusDone
	case "task_started":
		if fresh(updated) {
			return proto.StatusWorking
		}
		return proto.StatusUnknown
	default:
		return proto.StatusUnknown
	}
}

// envelope is the outer shape shared by every rollout line.
type envelope struct {
	Timestamp time.Time       `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

// scanSession streams path line by line. A nil result with a nil error means
// "nothing to list" (empty file, or no parseable session_meta).
func scanSession(ctx context.Context, path string) (*sessionScan, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	scan := &sessionScan{}
	reader := bufio.NewReaderSize(f, 64<<10)
	n := 0
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			n++
			if n%64 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			scan.line(line)
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return nil, readErr
		}
	}
	if scan.id() == "" {
		return nil, nil
	}
	return scan, nil
}

// scanItem is the only part of a response_item the list scan needs. Decoding
// into this instead of rawItem matters: a custom_tool_call carries its whole
// input and output (tens of KB each), and the list scan must not copy them.
type scanItem struct {
	Type    string        `json:"type"`
	Role    string        `json:"role"`
	Content []contentPart `json:"content"`
}

// line folds one rollout line into the scan. Bad JSON is skipped: codex
// appends under a lock, and a torn last line is normal for a live session.
//
// This is the hot path: the newest 200 rollouts are ~400 MB, and decoding every
// line cost ~25 s of CPU. The line type and the payload type are therefore read
// from the leading bytes (both are the first keys in every rollout codex
// writes) and only the lines the list needs are decoded.
func (s *sessionScan) line(raw []byte) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return
	}
	if ts := timestampField(trimmed); !ts.IsZero() {
		s.updated = ts
	}
	switch jsonStringField(trimmed, "type", 128) {
	case "session_meta":
		if s.id() != "" {
			return // only the first meta line counts
		}
		var line struct {
			Payload sessionMeta `json:"payload"`
		}
		if err := json.Unmarshal(trimmed, &line); err != nil {
			return
		}
		s.meta = line.Payload
	case "response_item":
		typ := payloadType(trimmed)
		if typ != "message" {
			if isToolCallType(typ) {
				s.tools++
			}
			return
		}
		var line struct {
			Payload scanItem `json:"payload"`
		}
		if err := json.Unmarshal(trimmed, &line); err != nil {
			return
		}
		item := line.Payload
		switch {
		case item.Type == "message" && item.Role == "user":
			// A user turn that only carries codex' own <environment_context>
			// block is not a human message: it neither counts nor becomes the
			// title (the transcript skips it for the same reason).
			if isInternalOnly(item.Content) {
				return
			}
			s.msgs++
			if s.title == "" {
				s.title = titleFromContent(item.Content, 80)
			}
		case item.Type == "message" && item.Role == "assistant":
			s.msgs++
		}
	case "event_msg":
		switch payloadType(trimmed) {
		case "task_started", "task_complete", "turn_aborted":
			var line struct {
				Payload struct {
					Type        string `json:"type"`
					CompletedAt int64  `json:"completed_at"`
					StartedAt   int64  `json:"started_at"`
				} `json:"payload"`
			}
			if err := json.Unmarshal(trimmed, &line); err != nil {
				return
			}
			s.last = line.Payload.Type
			switch {
			case line.Payload.CompletedAt > 0:
				s.lastAt = time.Unix(line.Payload.CompletedAt, 0).UTC()
			case line.Payload.StartedAt > 0:
				s.lastAt = time.Unix(line.Payload.StartedAt, 0).UTC()
			default:
				s.lastAt = s.updated
			}
		}
	}
}

// payloadType reads the type of a line's payload. `"payload":{"type":"…"` is
// the shape codex writes; if it is not there (an unseen shape), the whole line
// is decoded instead.
func payloadType(line []byte) string {
	head := line
	if len(head) > 192 {
		head = head[:192]
	}
	i := bytes.Index(head, []byte(`"payload":`))
	if i < 0 {
		var v struct {
			Payload struct {
				Type string `json:"type"`
			} `json:"payload"`
		}
		if err := json.Unmarshal(line, &v); err != nil {
			return ""
		}
		return v.Payload.Type
	}
	return jsonStringField(line[i:], "type", 64)
}

// jsonStringField reads a string field from the first window bytes of b. It is
// a scanner, not a parser: callers use it only for fields they know are at the
// front of the object, and fall back to encoding/json when it returns "".
func jsonStringField(b []byte, key string, window int) string {
	head := b
	if len(head) > window {
		head = head[:window]
	}
	needle := []byte(`"` + key + `":`)
	i := bytes.Index(head, needle)
	if i < 0 {
		return ""
	}
	rest := b[i+len(needle):]
	for len(rest) > 0 && (rest[0] == ' ' || rest[0] == '\t') {
		rest = rest[1:]
	}
	if len(rest) == 0 || rest[0] != '"' {
		return ""
	}
	rest = rest[1:]
	j := bytes.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return string(rest[:j])
}

// timestampField reads the top-level timestamp without decoding the line.
func timestampField(line []byte) time.Time {
	raw := jsonStringField(line, "timestamp", 32)
	if raw == "" {
		return time.Time{}
	}
	ts, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}
	}
	return ts
}

// internalTags are the blocks codex injects into a user turn. They are not
// written by a human, so they never become a sidebar title and (see
// transcript.go) they are not rendered as chat.
var internalTags = []string{
	"environment_context", "user_instructions", "skills_instructions",
	"INSTRUCTIONS", "stdin", "turn_aborted",
}

// titleFromContent joins a message's text parts, strips internal blocks, and
// returns the first n runes of what a human actually wrote.
func titleFromContent(parts []contentPart, n int) string {
	var b strings.Builder
	for _, p := range parts {
		if p.Text != "" {
			if b.Len() > 0 {
				b.WriteString(" ")
			}
			b.WriteString(p.Text)
		}
	}
	text := strings.TrimSpace(stripInternalBlocks(b.String()))
	if text == "" {
		return ""
	}
	text = strings.Join(strings.Fields(text), " ")
	r := []rune(text)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return text
}

// stripInternalBlocks removes <tag>…</tag> regions for the tags codex injects.
// It is a plain scanner rather than a regexp so a huge block cannot backtrack.
func stripInternalBlocks(text string) string {
	for _, tag := range internalTags {
		open, close := "<"+tag, "</"+tag+">"
		for {
			i := strings.Index(text, open)
			if i < 0 {
				break
			}
			j := strings.Index(text[i:], close)
			if j < 0 {
				// Unterminated block: drop the rest, it is all internal.
				text = text[:i]
				break
			}
			text = text[:i] + text[i+j+len(close):]
		}
	}
	return text
}

// isInternalOnly reports whether a user message carries no human text.
func isInternalOnly(parts []contentPart) bool {
	return titleFromContent(parts, 1) == ""
}

// isToolCallType lists the response_item types that represent an agent action.
// The set is what this machine's rollouts actually contain (docs/M5-C1.md §3);
// anything else falls through to the unknown-type skip.
func isToolCallType(t string) bool {
	switch t {
	case "function_call", "custom_tool_call", "local_shell_call",
		"mcp_tool_call", "web_search_call", "image_generation_call":
		return true
	}
	return false
}
