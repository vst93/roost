// Package history reads the transcripts other agents keep on disk, read-only.
//
// Codex and Claude Code both write their conversations as JSONL, and that is
// the only place their history exists outside a running process. roost opens
// those files and reads them; it never writes one, never touches its mtime,
// never builds an index, and never starts the agent that wrote it.
package history

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// Kind is which agent's history a connection reads.
type Kind int

const (
	// Codex reads ~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl.
	Codex Kind = iota
	// Claude reads ~/.claude/projects/<slug>/*.jsonl, with
	// ~/.claude/history.jsonl as the index when it exists.
	Claude
)

// Config is one read-only connection.
type Config struct {
	Kind Kind
	// Root overrides the agent's directory, for tests and for a history
	// copied to another machine.
	Root     string
	SourceID core.SourceID
}

// Adapter reads one agent's history.
type Adapter struct {
	cfg Config
}

// New builds the connection.
func New(cfg Config) *Adapter { return &Adapter{cfg: cfg} }

// Caps is read-only: no send, no approve, no interrupt. The window draws no
// composer for such a source, which is the point of saying so here.
func (a *Adapter) Caps() core.Cap { return core.CapList | core.CapRead }

// Close implements adapter.Adapter.
func (a *Adapter) Close() error { return nil }

func (a *Adapter) root() string {
	if a.cfg.Root != "" {
		return a.cfg.Root
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	if a.cfg.Kind == Codex {
		return filepath.Join(home, ".codex", "sessions")
	}
	return filepath.Join(home, ".claude", "projects")
}

// List implements adapter.Adapter: one session per rollout or transcript file,
// newest first, capped so a machine with years of history still opens fast.
func (a *Adapter) List(ctx context.Context) ([]core.Session, error) {
	root := a.root()
	if root == "" {
		return nil, &adapter.Unavailable{Err: fmt.Errorf("no home directory")}
	}
	if _, err := os.Stat(root); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &adapter.Unavailable{
				Addr: root,
				Err:  fmt.Errorf("no history at %s: this agent has not run here", root),
			}
		}
		return nil, &adapter.Unavailable{Addr: root, Err: err}
	}
	type fileInfo struct {
		path string
		mod  time.Time
		size int64
	}
	var files []fileInfo
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a directory we cannot read is skipped, not fatal
		}
		if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, fileInfo{path: path, mod: info.ModTime(), size: info.Size()})
		return nil
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		return nil, err
	}
	sort.SliceStable(files, func(i, j int) bool { return files[i].mod.After(files[j].mod) })
	if len(files) > 200 {
		files = files[:200]
	}
	out := make([]core.Session, 0, len(files))
	for _, f := range files {
		s := core.Session{
			ID:       f.path,
			Source:   a.cfg.SourceID,
			Title:    filepath.Base(f.path),
			Status:   core.StatusUnknown,
			Updated:  f.mod,
			Agent:    "codex",
			Writable: false,
		}
		if a.cfg.Kind == Claude {
			s.Agent = "claude"
			s.Title = strings.TrimSuffix(filepath.Base(filepath.Dir(f.path)), "-") + " / " + s.Title
		}
		out = append(out, s)
	}
	return out, nil
}

// Transcript implements adapter.Adapter: the file's events, mapped from
// whichever shape the agent writes.
func (a *Adapter) Transcript(ctx context.Context, id string, limit int) ([]core.Event, error) {
	f, err := os.Open(id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &adapter.NoSession{ID: id, Err: err}
		}
		return nil, err
	}
	defer f.Close()

	var out []core.Event
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	n := 0
	for sc.Scan() {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		line := sc.Bytes()
		if len(strings.TrimSpace(string(line))) == 0 {
			continue
		}
		n++
		evs := a.mapLine(line, n)
		out = append(out, evs...)
	}
	if err := sc.Err(); err != nil {
		return out, fmt.Errorf("read %s: %w", filepath.Base(id), err)
	}
	return out, nil
}

// mapLine turns one JSONL row into events. Unknown rows are dropped rather
// than guessed at: a newer agent may add a record type at any time, and an
// invented message would be worse than a missing one.
func (a *Adapter) mapLine(line []byte, n int) []core.Event {
	var row map[string]any
	if json.Unmarshal(line, &row) != nil {
		return nil
	}
	if a.cfg.Kind == Claude {
		return mapClaude(row, n)
	}
	return mapCodex(row, n)
}

func mapCodex(row map[string]any, n int) []core.Event {
	typ, _ := row["type"].(string)
	id := fmt.Sprintf("l%d", n)
	at := timestamp(row)
	switch typ {
	case "response_item":
		item, _ := row["payload"].(map[string]any)
		if item == nil {
			return nil
		}
		switch item["type"] {
		case "message":
			role, _ := item["role"].(string)
			text := contentText(item["content"])
			if strings.TrimSpace(text) == "" {
				return nil
			}
			r := core.RoleAssistant
			if role == "user" {
				r = core.RoleUser
			}
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: r, Text: text, At: at}}
		case "function_call":
			name, _ := item["name"].(string)
			args, _ := item["arguments"].(string)
			return []core.Event{{
				ID: id, Kind: core.EventTool, Role: core.RoleTool, Tool: name,
				Title: firstLine(args, 90), Text: args, At: at,
			}}
		case "function_call_output":
			out := fmt.Sprint(item["output"])
			return []core.Event{{
				ID: id, Kind: core.EventTool, Role: core.RoleTool, Tool: "result",
				Title: firstLine(out, 90), Text: out, At: at, Truncated: len(out) > 4000,
			}}
		case "reasoning":
			text := contentText(item["summary"])
			if strings.TrimSpace(text) == "" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventThinking, Role: core.RoleAssistant, Text: text, At: at}}
		}
	case "event_msg":
		payload, _ := row["payload"].(map[string]any)
		if payload == nil {
			return nil
		}
		if payload["type"] == "agent_message" {
			text, _ := payload["message"].(string)
			if strings.TrimSpace(text) == "" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: core.RoleAssistant, Text: text, At: at}}
		}
	}
	return nil
}

func mapClaude(row map[string]any, n int) []core.Event {
	typ, _ := row["type"].(string)
	if typ != "user" && typ != "assistant" {
		return nil
	}
	id := fmt.Sprintf("l%d", n)
	at := timestamp(row)
	msg, _ := row["message"].(map[string]any)
	if msg == nil {
		return nil
	}
	role := core.RoleAssistant
	if typ == "user" {
		role = core.RoleUser
	}
	var out []core.Event
	// A message's content is a list of blocks in the assistant's turns, but a
	// plain string in the person's, so both shapes are read.
	if text, ok := msg["content"].(string); ok {
		if strings.TrimSpace(text) != "" {
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: role, Text: text, At: at}}
		}
		return nil
	}
	content, _ := msg["content"].([]any)
	for i, c := range content {
		block, _ := c.(map[string]any)
		if block == nil {
			continue
		}
		switch block["type"] {
		case "text":
			text, _ := block["text"].(string)
			if strings.TrimSpace(text) == "" {
				continue
			}
			out = append(out, core.Event{
				ID: fmt.Sprintf("%s-%d", id, i), Kind: core.EventMessage,
				Role: role, Text: text, At: at,
			})
		case "tool_use":
			name, _ := block["name"].(string)
			args, _ := json.Marshal(block["input"])
			out = append(out, core.Event{
				ID: fmt.Sprintf("%s-%d", id, i), Kind: core.EventTool, Role: core.RoleTool,
				Tool: name, Title: firstLine(string(args), 90), Text: string(args), At: at,
			})
		case "tool_result":
			text := contentText(block["content"])
			out = append(out, core.Event{
				ID: fmt.Sprintf("%s-%d", id, i), Kind: core.EventTool, Role: core.RoleTool,
				Tool: "result", Title: firstLine(text, 90), Text: text, At: at,
				Truncated: len(text) > 4000,
			})
		case "thinking":
			text, _ := block["thinking"].(string)
			if strings.TrimSpace(text) != "" {
				out = append(out, core.Event{
					ID: fmt.Sprintf("%s-%d", id, i), Kind: core.EventThinking,
					Role: core.RoleAssistant, Text: text, At: at,
				})
			}
		}
	}
	return out
}

// contentText flattens a content value, which is a string or a list of blocks.
func contentText(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		var parts []string
		for _, c := range x {
			switch b := c.(type) {
			case string:
				parts = append(parts, b)
			case map[string]any:
				if t, ok := b["text"].(string); ok {
					parts = append(parts, t)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func timestamp(row map[string]any) time.Time {
	for _, k := range []string{"timestamp", "ts", "time"} {
		switch v := row[k].(type) {
		case string:
			for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.000Z"} {
				if t, err := time.Parse(layout, v); err == nil {
					return t
				}
			}
		case float64:
			if v > 1e12 {
				return time.UnixMilli(int64(v))
			}
			return time.Unix(int64(v), 0)
		}
	}
	return time.Time{}
}

func firstLine(s string, max int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	r := []rune(strings.TrimSpace(s))
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return string(r)
}
