package claude

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vst93/roost/internal/agent"
	"github.com/vst93/roost/internal/proto"
)

const (
	// DefaultLimit bounds List when the caller gives none.
	DefaultLimit = 200

	// maxTitleRunes bounds a title lifted from the first prompt. Claude's
	// history stores whole prompts, including pasted documents, so the title
	// is one short line and the rest stays in the transcript.
	maxTitleRunes = 80
)

// historyEntry is one line of history.jsonl. Only the fields roost renders are
// read; pastedContents is deliberately ignored (it can hold large blobs).
type historyEntry struct {
	Display   string `json:"display"`
	Project   string `json:"project"`
	SessionID string `json:"sessionId"`
	// Timestamp is milliseconds since the epoch in every Claude Code version
	// observed so far (1787216000515). normalizeStamp keeps a seconds value
	// working if that ever changes.
	Timestamp int64 `json:"timestamp"`
}

// sessionScan is what one pass over a transcript file yields for the sidebar.
type sessionScan struct {
	title        string
	last         time.Time
	userCount    int
	assistCount  int
	toolCount    int
	eventsSeen   int
	tornLines    int
	modTime      time.Time
	transcriptOK bool
}

// List implements agent.Adapter: history entries and transcript files merged,
// newest activity first.
//
// The two sources are not joined: history.jsonl keys sessions by uuid and
// transcripts are named ses_*.jsonl, and nothing on disk maps one to the other.
// roost therefore lists both and says which is which in Session.Source rather
// than inventing a match (docs/PRINCIPLES.md rule 8: the UI must be able to
// answer "where does this session come from").
//
// Status is always Unknown: there is no runtime channel to ask, and deriving
// "working" from an mtime would be the poll loop rule 7 forbids.
func (a *Adapter) List(ctx context.Context, opt agent.ListOptions) ([]proto.Session, error) {
	limit := opt.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}

	out := make([]proto.Session, 0, limit)
	index := make(map[string]int, limit)

	// History first: it is one bounded file, and it names the working
	// directory that transcripts do not record.
	hist, err := a.readHistory(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range hist {
		index[s.ID] = len(out)
		out = append(out, s)
	}

	trs, err := a.transcriptSessions(ctx, limit)
	if err != nil {
		return nil, err
	}
	for _, s := range trs {
		if i, ok := index[s.ID]; ok {
			// Same id from both sources: keep one row, but let the transcript
			// supply the counts it knows and history keep the cwd/title.
			if s.MessageCount > out[i].MessageCount {
				out[i].MessageCount = s.MessageCount
			}
			if s.ToolCallCount > out[i].ToolCallCount {
				out[i].ToolCallCount = s.ToolCallCount
			}
			if out[i].Title == "" {
				out[i].Title = s.Title
			}
			if s.UpdatedAt != nil && (out[i].UpdatedAt == nil || s.UpdatedAt.After(*out[i].UpdatedAt)) {
				out[i].UpdatedAt = s.UpdatedAt
			}
			out[i].Source = "history+transcript"
			continue
		}
		index[s.ID] = len(out)
		out = append(out, s)
	}

	sortSessions(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// readHistory streams history.jsonl into one session per sessionId.
//
// A missing file is not an error (transcripts alone are enough to list
// something), a torn line is counted and skipped, and an entry without a
// sessionId is dropped: it cannot be opened, so listing it would be a dead row.
func (a *Adapter) readHistory(ctx context.Context) ([]proto.Session, error) {
	type acc struct {
		sess proto.Session
	}
	byID := make(map[string]*acc)
	order := make([]string, 0, 64)

	err := forEachLine(ctx, a.history, func(line []byte) error {
		if len(strings.TrimSpace(string(line))) == 0 {
			return nil
		}
		var e historyEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return nil // torn tail while Claude Code appends
		}
		if e.SessionID == "" {
			return nil
		}
		ts := normalizeStamp(e.Timestamp)
		cur, ok := byID[e.SessionID]
		if !ok {
			cur = &acc{sess: proto.Session{
				ID:        e.SessionID,
				Agent:     AgentName,
				Title:     oneLine(e.Display, maxTitleRunes),
				Source:    "history",
				Cwd:       e.Project,
				Status:    proto.StatusUnknown,
				UpdatedAt: stampPtr(ts),
			}}
			byID[e.SessionID] = cur
			order = append(order, e.SessionID)
			cur.sess.MessageCount = 1
			return nil
		}
		cur.sess.MessageCount++
		if !ts.IsZero() {
			if cur.sess.UpdatedAt == nil || ts.After(*cur.sess.UpdatedAt) {
				cur.sess.UpdatedAt = stampPtr(ts)
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("claude: read %s: %w", a.history, err)
	}

	out := make([]proto.Session, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id].sess)
	}
	return out, nil
}

// transcriptSessions lists the transcript files, newest mtime first, and scans
// at most limit of them (a transcript can be megabytes; the sidebar does not
// need the rest).
func (a *Adapter) transcriptSessions(ctx context.Context, limit int) ([]proto.Session, error) {
	entries, err := os.ReadDir(a.transcripts)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("claude: read %s: %w", a.transcripts, err)
	}

	type candidate struct {
		id  string
		mod time.Time
	}
	cands := make([]candidate, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue // vanished between ReadDir and Info: not a session
		}
		cands = append(cands, candidate{id: strings.TrimSuffix(e.Name(), ".jsonl"), mod: info.ModTime()})
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].mod.Equal(cands[j].mod) {
			return cands[i].mod.After(cands[j].mod)
		}
		return cands[i].id < cands[j].id
	})
	if len(cands) > limit {
		cands = cands[:limit]
	}

	out := make([]proto.Session, 0, len(cands))
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		scan, err := a.scanTranscript(ctx, c.id)
		if err != nil {
			continue // unreadable file: not a listable session
		}
		updated := scan.modTime
		if !scan.last.IsZero() {
			updated = scan.last
		}
		out = append(out, proto.Session{
			ID:            c.id,
			Agent:         AgentName,
			Title:         scan.title,
			Source:        "transcript",
			MessageCount:  scan.userCount + scan.assistCount,
			ToolCallCount: scan.toolCount,
			Status:        proto.StatusUnknown,
			UpdatedAt:     stampPtr(updated),
		})
	}
	return out, nil
}

// transcriptPath resolves a session id to its file, refusing anything that is
// not a single safe path component.
func (a *Adapter) transcriptPath(id string) (string, error) {
	if !safeID(id) {
		return "", fmt.Errorf("claude: invalid session id %q", id)
	}
	return filepath.Join(a.transcripts, id+".jsonl"), nil
}

// scanTranscript is one read-only pass over a transcript file: first user text
// (the title), last timestamp, and the counts the sidebar shows.
func (a *Adapter) scanTranscript(ctx context.Context, id string) (*sessionScan, error) {
	path, err := a.transcriptPath(id)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	scan := &sessionScan{modTime: info.ModTime(), transcriptOK: true}

	err = forEachLine(ctx, path, func(line []byte) error {
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" {
			return nil
		}
		var ev rawEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			scan.tornLines++
			return nil
		}
		scan.eventsSeen++
		if ts := parseStamp(ev.Timestamp); !ts.IsZero() {
			if scan.last.IsZero() || ts.After(scan.last) {
				scan.last = ts
			}
		}
		switch ev.Type {
		case "user":
			scan.userCount++
			if scan.title == "" {
				scan.title = oneLine(textOf(ev.Content), maxTitleRunes)
			}
		case "assistant":
			scan.assistCount++
		case "tool_use", "tool_call":
			scan.toolCount++
		}
		// Tool calls usually live inside an assistant record's content array
		// rather than as a line of their own.
		scan.toolCount += countToolBlocks(ev.Content)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if scan.title == "" {
		scan.title = "(untitled transcript)"
	}
	return scan, nil
}

// countToolBlocks counts the tool_use entries of a content array (0 when the
// content is a plain string or not an array).
func countToolBlocks(raw json.RawMessage) int {
	if len(raw) == 0 || raw[0] != '[' {
		return 0
	}
	var blocks []block
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return 0
	}
	n := 0
	for _, b := range blocks {
		if b.Type == "tool_use" {
			n++
		}
	}
	return n
}

// sortSessions orders newest activity first; sessions with no timestamp go
// last, and ties fall back to the id so two runs agree.
func sortSessions(list []proto.Session) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i].UpdatedAt, list[j].UpdatedAt
		switch {
		case a == nil && b == nil:
			return list[i].ID < list[j].ID
		case a == nil:
			return false
		case b == nil:
			return true
		case !a.Equal(*b):
			return a.After(*b)
		default:
			return list[i].ID < list[j].ID
		}
	})
}

// forEachLine streams a file line by line with no length cap, so a 2 MB pasted
// prompt is one line rather than a scanner error.
func forEachLine(ctx context.Context, path string, fn func([]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	r := bufio.NewReaderSize(f, 64*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			if ferr := fn(line); ferr != nil {
				return ferr
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// normalizeStamp turns Claude's history timestamp into a time. Values are
// milliseconds in every version seen; a value small enough to be seconds is
// accepted rather than dropped, and anything else is the zero time (unknown).
func normalizeStamp(ms int64) time.Time {
	switch {
	case ms <= 0:
		return time.Time{}
	case ms > 1e12: // milliseconds (anything after 2001-09 in ms)
		return time.UnixMilli(ms)
	default:
		return time.Unix(ms, 0)
	}
}

// stampPtr is stampPtr(nil) for "the source did not say".
func stampPtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

// oneLine collapses whitespace and cuts to n runes: a sidebar title is one
// line, never a pasted document.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
