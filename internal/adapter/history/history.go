// Package history reads the transcripts other agents keep on disk, read-only.
//
// Codex, Claude Code and Pi store conversations as JSONL. The history adapter
// reads those files and their resume metadata.
package history

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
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
	Pi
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
	cfg   Config
	mu    sync.Mutex
	cache map[string]cachedTranscript
	use   uint64
}

type cachedTranscript struct {
	file   fs.FileInfo
	events []core.Event
	index  map[string]int
	used   uint64
	// Keep the unfinished turn before folding so newly appended results can
	// still update a call whose earlier results were already displayed.
	openTurn []core.Event
	closed   int
	lines    int
	digest   []byte
	// An append can extend the active Pi branch or switch to a different one.
	piLeaf   string
	piLinked bool
	piIDs    map[string]int
}

// New builds the connection.
func New(cfg Config) *Adapter {
	return &Adapter{cfg: cfg, cache: make(map[string]cachedTranscript)}
}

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
	if a.cfg.Kind == Pi {
		return filepath.Join(home, ".pi", "agent", "sessions")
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
			if a.cfg.Root == "" {
				return nil, nil // An installed agent may not have written history yet.
			}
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
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil // a directory we cannot read is skipped, not fatal
		}
		if d.IsDir() && d.Name() == "subagents" && path != root && a.cfg.Kind == Claude {
			return filepath.SkipDir
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		files = append(files, fileInfo{path: path, mod: info.ModTime(), size: info.Size()})
		return nil
	})
	if err != nil {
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
			ReadOnly: true,
		}
		if a.cfg.Kind == Claude {
			s.Agent = "claude"
			s.Title = strings.TrimSuffix(filepath.Base(filepath.Dir(f.path)), "-") + " / " + s.Title
		}
		if a.cfg.Kind == Pi {
			s.Agent = "pi"
			// A Pi file records the model and the token usage of every response,
			// so the context occupancy of a saved conversation is in the file
			// itself. Reading it here is what makes the composer's context ring
			// mean something for a history session, where there is no live
			// report to ask.
			s.Model, s.Provider, s.ContextUsage = a.piUsage(f.path)
		}
		// A file name says nothing about the conversation in it. A person
		// looking for "that thing I asked about the upload" finds
		// "rollout-2026-02-03T09-14-22-019c7f.jsonl" either not at all or by
		// opening a dozen files. The first question is what the conversation
		// was about, so it becomes the title.
		if title := a.openingQuestion(ctx, f.path); title != "" {
			s.Title = title
		}
		out = append(out, s)
	}
	return out, nil
}

// openingQuestion is what the conversation was about: the first thing the person
// asked, cut to a length a sidebar row can show.
//
// It reads only the head of the file. List walks up to two hundred of them, and
// a title that cost a full parse of every one would make the history inventory
// the slowest thing in the window; the first question is in the first few rows
// in every format these agents write. The scan gives up after questionLimit
// bytes, so one enormous first message cannot stall the list either.
//
// The first question is also the right one rather than the last: a conversation
// is named after what started it, as a chat app names a thread, and the last
// message of a long session is usually a follow-up that means nothing alone
// ("ok, do that").
func (a *Adapter) openingQuestion(ctx context.Context, path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	// Codex writes a session header with the full base instructions before the
	// first turn, which is tens of kilobytes on its own; a limit that cut inside
	// it would leave every Codex row titled after its file. This is a ceiling on
	// a pathological file, not a budget for the ordinary one.
	const questionLimit = 512 << 10
	sc := bufio.NewScanner(io.LimitReader(f, questionLimit))
	sc.Buffer(make([]byte, 0, 16<<10), 1<<20)
	n := 0
	for sc.Scan() {
		if ctx.Err() != nil {
			return ""
		}
		n++
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		for _, e := range a.openingEvents(line, n) {
			if e.Role != core.RoleUser || e.Kind != core.EventMessage {
				continue
			}
			if q := openingQuestionText(e.Text); q != "" {
				return q
			}
		}
	}
	return ""
}

// openingEvents maps one row of a session file for the title scan.
//
// Pi is read without building its tree: the list of two hundred files is walked
// once, and resolving each tree to find a first question cost seconds. A branch
// switch can leave an older question above the active ancestry, so a row that
// another row names as its parent is not the opening of the conversation that is
// shown, and is passed over.
func (a *Adapter) openingEvents(line []byte, n int) []core.Event {
	if a.cfg.Kind != Pi {
		return a.mapLine(line, n)
	}
	var row map[string]any
	if jsonv2.Unmarshal(line, &row, json.DefaultOptionsV1()) != nil {
		return nil
	}
	msg, _ := row["message"].(map[string]any)
	if msg == nil {
		return nil
	}
	if role, _ := msg["role"].(string); role != "user" {
		return nil
	}
	return piBlocks(msg, fmt.Sprintf("l%d", n), timestamp(row))
}

// questionTitleRunes is how much of the opening question a row shows.
//
// A sidebar row is 320 points wide and the title is set at 13 points, so about
// thirty characters fit beside the source tag. Sixty is a little over that on
// purpose: the row clips what does not fit, and cutting at sixty keeps the stored
// value — and the accessible name a screen reader reads — a sentence rather than
// a paragraph. The cut is at a word, so what does show is not half a word.
const questionTitleRunes = 60

// openingQuestionText is a message as a title: one line, no markup scaffolding,
// and cut at a word. A question that opens with a pasted stack trace or a fenced
// block says nothing in its first line, so the first line that reads as prose is
// the one taken.
//
// A message that is only injected context has no question in it and is skipped,
// so the next message is asked instead. Every one of these agents prepends
// instructions, a working directory and a skills manifest to a session, and in
// Codex they arrive as the first user turn; titled from it, every conversation
// in the list would read "# AGENTS.md instructions".
func openingQuestionText(text string) string {
	if injectedContext(text) {
		return ""
	}
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		// A fence's contents are not prose, and are not titled from: the line
		// inside it is a declaration, not a question.
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
			continue
		}
		if fenced || line == "" || strings.HasPrefix(line, "    ") {
			continue
		}
		line = strings.Join(strings.Fields(line), " ")
		if line == "" || injectedContext(line) {
			continue
		}
		return core.TrimTitle(line, questionTitleRunes)
	}
	return ""
}

// injectedContext reports whether text is scaffolding the runtime put in the
// conversation rather than something the person wrote: a file of instructions, a
// system reminder, an environment block, or a caveat about local commands. A tag
// at the start is the signal, because these wrappers all open with one.
func injectedContext(text string) bool {
	t := strings.TrimSpace(text)
	if t == "" {
		return true
	}
	for _, tag := range []string{
		"# AGENTS.md", "<INSTRUCTIONS>", "<environment_context>",
		"<skills_instructions>", "<multi_agent", "<user_instructions>",
		"<local-command", "<command-name>", "<command-message>",
		"Caveat: The messages below", "<system-reminder>",
	} {
		if strings.HasPrefix(t, tag) {
			return true
		}
	}
	return false
}

// piUsage reads the last response's model and token usage out of a Pi session,
// and the model's window out of the models file beside it.
//
// The window is not in the session: Pi records how many tokens a response used,
// and how large the window is comes from the model definition. Without the
// second half the ring has a numerator and no denominator, which is why a Pi
// history showed an empty context reading even though every number it needed was
// on disk.
func (a *Adapter) piUsage(path string) (model, provider string, usage *core.ContextUsage) {
	return PiUsage(path)
}

// PiUsage reads the last response's model and token usage out of a Pi session
// file, and the model's window out of the models file beside it. It is exported
// because the herdr adapter needs the same answer for a live pane: the pane's
// session file is named by the runtime, and reading it is the only way to know
// how full the context is when the Pi extension that would report it is not
// installed.
func PiUsage(path string) (model, provider string, usage *core.ContextUsage) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", nil
	}
	defer f.Close()
	// Only the tail matters, and a long session is large: the last response is
	// the one that describes the current occupancy.
	const tail = 512 << 10
	if st, err := f.Stat(); err == nil && st.Size() > tail {
		if _, err := f.Seek(st.Size()-tail, io.SeekStart); err != nil {
			return "", "", nil
		}
	}
	var used int64
	sc := bufio.NewScanner(io.LimitReader(f, tail))
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"usage"`)) && !bytes.Contains(line, []byte(`"model"`)) {
			continue
		}
		var row struct {
			Message struct {
				Role     string `json:"role"`
				Model    string `json:"model"`
				Provider string `json:"provider"`
				Usage    *struct {
					Input      int64 `json:"input"`
					Output     int64 `json:"output"`
					CacheRead  int64 `json:"cacheRead"`
					CacheWrite int64 `json:"cacheWrite"`
					Total      int64 `json:"totalTokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if jsonv2.Unmarshal(line, &row, json.DefaultOptionsV1()) != nil {
			continue
		}
		m := row.Message
		if m.Model != "" {
			model, provider = m.Model, m.Provider
		}
		if m.Usage != nil && m.Role == "assistant" {
			// What the next turn carries is the whole prompt: the new input,
			// what was read from the cache, and what was written to it.
			used = m.Usage.Total
			if used == 0 {
				used = m.Usage.Input + m.Usage.Output + m.Usage.CacheRead + m.Usage.CacheWrite
			}
		}
	}
	if used <= 0 {
		return model, provider, nil
	}
	size := PiContextWindow(model)
	if size <= 0 {
		return model, provider, nil
	}
	return model, provider, &core.ContextUsage{Used: used, Size: size}
}

// piContextWindow is a model's context window, from Pi's own models file.
//
// The file is the authority: a model's window is a property of the model, and Pi
// already carries it. It is read once per adapter rather than per session, and a
// missing or unreadable file leaves the window unknown rather than guessed.
func PiContextWindow(model string) int64 {
	piModelsOnce.Do(loadPiModels)
	piModelsMu.Lock()
	defer piModelsMu.Unlock()
	return piModels[model]
}

var (
	piModelsOnce sync.Once
	piModelsMu   sync.Mutex
	piModels     = map[string]int64{}
)

func loadPiModels() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	data, err := os.ReadFile(filepath.Join(home, ".pi", "agent", "models.json"))
	if err != nil {
		return
	}
	var file struct {
		Providers map[string]struct {
			Models []struct {
				ID            string `json:"id"`
				Name          string `json:"name"`
				ContextWindow int64  `json:"contextWindow"`
			} `json:"models"`
		} `json:"providers"`
	}
	if jsonv2.Unmarshal(data, &file, json.DefaultOptionsV1()) != nil {
		return
	}
	piModelsMu.Lock()
	defer piModelsMu.Unlock()
	for _, p := range file.Providers {
		for _, m := range p.Models {
			if m.ContextWindow <= 0 {
				continue
			}
			if m.ID != "" {
				piModels[m.ID] = m.ContextWindow
			}
			if m.Name != "" {
				piModels[m.Name] = m.ContextWindow
			}
		}
	}
}

// Transcript implements adapter.Adapter: the file's events, mapped from
// whichever shape the agent writes. A non-positive limit means the complete
// transcript; callers that need a page use TranscriptPage below.
func (a *Adapter) Transcript(ctx context.Context, id string, limit int) ([]core.Event, error) {
	transcript, err := a.events(ctx, id)
	if err != nil {
		return nil, err
	}
	events := transcript.events
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	return slices.Clone(events), nil
}

// TranscriptPage implements the common older-history contract for JSONL
// sessions. Parsing is cached by file size and mtime, so loading another page
// does not reparse a large Pi/Codex/Claude file. The cache is invalidated as
// soon as the agent appends to the file.
func (a *Adapter) TranscriptPage(ctx context.Context, id, before string, limit int) (adapter.TranscriptPage, error) {
	if limit <= 0 {
		limit = 200
	}
	transcript, err := a.events(ctx, id)
	if err != nil {
		return adapter.TranscriptPage{}, err
	}
	events := transcript.events
	end := len(events)
	if before != "" {
		var ok bool
		end, ok = transcript.index[before]
		if !ok {
			return adapter.TranscriptPage{}, fmt.Errorf("history cursor %q was not found", before)
		}
	}
	start := max(0, end-limit)
	page := slices.Clone(events[start:end])
	cursor := ""
	if len(page) > 0 {
		cursor = page[0].ID
	}
	return adapter.TranscriptPage{Events: page, HasMore: start > 0, Cursor: cursor}, nil
}

func (a *Adapter) events(ctx context.Context, id string) (cachedTranscript, error) {
	if err := ctx.Err(); err != nil {
		return cachedTranscript{}, err
	}
	st, err := os.Stat(id)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return cachedTranscript{}, &adapter.NoSession{ID: id, Err: err}
		}
		return cachedTranscript{}, err
	}
	a.mu.Lock()
	cached := a.cache[id]
	if cached.file != nil && os.SameFile(cached.file, st) && cached.file.Size() == st.Size() && cached.file.ModTime().Equal(st.ModTime()) {
		a.use++
		cached.used = a.use
		a.cache[id] = cached
		a.mu.Unlock()
		return cached, nil
	}
	a.mu.Unlock()

	transcript := cachedTranscript{file: st}
	err = a.readFile(ctx, id, cached, &transcript)
	if err != nil {
		return cachedTranscript{}, err
	}
	transcript.index = make(map[string]int, len(transcript.events))
	for i := len(transcript.events) - 1; i >= 0; i-- {
		transcript.index[transcript.events[i].ID] = i
	}
	a.mu.Lock()
	a.use++
	transcript.used = a.use
	a.cache[id] = transcript
	const cachedSessions = 8
	if len(a.cache) > cachedSessions {
		oldest, age := id, transcript.used
		for path, entry := range a.cache {
			if entry.used < age {
				oldest, age = path, entry.used
			}
		}
		delete(a.cache, oldest)
	}
	a.mu.Unlock()
	return transcript, nil
}

func (a *Adapter) readFile(ctx context.Context, id string, cached cachedTranscript, transcript *cachedTranscript) error {
	f, err := os.Open(id)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	transcript.file = st
	digest := sha256.New()
	var offset int64
	var prefix, events []core.Event
	if cached.digest != nil && os.SameFile(cached.file, st) && st.Size() > cached.file.Size() {
		// Verify that growth was a pure append. Some agents rewrite or replace
		// their history, and file size alone cannot distinguish those cases.
		if _, err := io.CopyN(digest, f, cached.file.Size()); err == nil && bytes.Equal(digest.Sum(nil), cached.digest) {
			offset = cached.file.Size()
			prefix, events = cached.events[:cached.closed], slices.Clone(cached.openTurn)
			transcript.lines = cached.lines
		} else {
			if _, err := f.Seek(0, io.SeekStart); err != nil {
				return err
			}
			digest.Reset()
		}
	}
	sc := bufio.NewScanner(io.TeeReader(io.LimitReader(f, st.Size()-offset), digest))
	sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
	if a.cfg.Kind == Pi {
		if offset > 0 {
			transcript.piLeaf, transcript.piLinked = cached.piLeaf, cached.piLinked
			transcript.piIDs = maps.Clone(cached.piIDs)
		}
		var ok bool
		events, ok = transcript.readPi(ctx, sc, events)
		if !ok {
			// A new branch can reach any prior entry, including one that was
			// not on the old active path. Rebuild the ancestry from the root.
			*transcript = cachedTranscript{}
			return a.readFile(ctx, id, cachedTranscript{}, transcript)
		}
	} else {
		for sc.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			line := sc.Bytes()
			if len(bytes.TrimSpace(line)) == 0 {
				continue
			}
			transcript.lines++
			events = append(events, a.mapLine(line, transcript.lines)...)
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(id), err)
	}
	// An unterminated line can be completed by the next write. Only cache an
	// append checkpoint immediately after a newline.
	var last [1]byte
	if st.Size() > 0 {
		if _, err := f.ReadAt(last[:], st.Size()-1); err == nil && last[0] == '\n' {
			lastTurn := len(events) - 1
			for lastTurn > 0 && events[lastTurn].Role != core.RoleUser {
				lastTurn--
			}
			lastTurn = max(0, lastTurn)
			transcript.openTurn = slices.Clone(events[lastTurn:])
			transcript.digest = digest.Sum(nil)
			closed := adapter.FoldToolResults(events[:lastTurn])
			transcript.closed = len(prefix) + len(closed)
			events = append(closed, adapter.FoldToolResults(events[lastTurn:])...)
		}
	}
	if transcript.digest == nil {
		events = adapter.FoldToolResults(events)
	}
	transcript.events = events
	if len(prefix) > 0 {
		transcript.events = slices.Concat(prefix, events)
	}
	return ctx.Err()
}

// mapLine turns one JSONL row into events. Unknown rows are dropped rather
// than guessed at: a newer agent may add a record type at any time, and an
// invented message would be worse than a missing one.
func (a *Adapter) mapLine(line []byte, n int) []core.Event {
	// Reject rows that cannot contain a supported type. Unicode escapes can
	// spell any of the ASCII type names, so those rows still go to the decoder.
	first, second := []byte(`"response_item"`), []byte(`"event_msg"`)
	if a.cfg.Kind == Claude {
		first, second = []byte(`"user"`), []byte(`"assistant"`)
	}
	if !bytes.Contains(line, first) && !bytes.Contains(line, second) && !bytes.Contains(line, []byte(`\u`)) {
		return nil
	}
	var row map[string]any
	if jsonv2.Unmarshal(line, &row, json.DefaultOptionsV1()) != nil {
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
	case "turn_context":
		// A Codex rollout records the route and the reasoning depth once per
		// turn, in the same row that carries the sandbox policy. Reading it is
		// what lets the composer show "high" instead of nothing at all: the
		// messages themselves never repeat it.
		payload, _ := row["payload"].(map[string]any)
		if payload == nil {
			return nil
		}
		model, _ := payload["model"].(string)
		effort := core.ReasoningOf(payload["effort"], payload["reasoning_effort"], payload["reasoning"])
		if model == "" && effort.Raw == "" {
			return nil
		}
		return []core.Event{{
			ID: id, Kind: core.EventNotice, Role: core.RoleSystem, At: at,
			Model: model, Reasoning: effort,
		}}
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
			} else if role != "assistant" {
				return nil
			}
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: r, Text: text, At: at}}
		case "function_call", "custom_tool_call":
			name, _ := item["name"].(string)
			args := jsonText(item["arguments"])
			if args == "" {
				args = jsonText(item["input"])
			}
			call := historyTool(name, args)
			call.ID, call.At, call.ToolCallID = id, at, jsonText(item["call_id"])
			return []core.Event{call}
		case "function_call_output", "custom_tool_call_output":
			out := contentText(item["output"])
			if out == "" {
				out = jsonText(item["output"])
			}
			return []core.Event{historyResult(id, jsonText(item["call_id"]), out, at, false)}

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
	model, _ := msg["model"].(string)
	var out []core.Event
	// A message's content is a list of blocks in the assistant's turns, but a
	// plain string in the person's, so both shapes are read.
	if text, ok := msg["content"].(string); ok {
		if strings.TrimSpace(text) != "" {
			return []core.Event{{ID: id, Kind: core.EventMessage, Role: role, Text: text, At: at, Model: model}}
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
				Role: role, Text: text, At: at, Model: model,
			})
		case "tool_use":
			name, _ := block["name"].(string)
			event := historyTool(name, jsonText(block["input"]))
			event.ID, event.At, event.ToolCallID = fmt.Sprintf("%s-%d", id, i), at, jsonText(block["id"])
			out = append(out, event)
		case "tool_result":
			text := contentText(block["content"])
			failed, _ := block["is_error"].(bool)
			out = append(out, historyResult(fmt.Sprintf("%s-%d", id, i), jsonText(block["tool_use_id"]), text, at, failed))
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

// piTranscript reads the event-sourced JSONL a pi agent writes: one object per
// line, `type` naming the record, and a `message` whose `content` is a string
// or a list of blocks.
//
// It is the third shape this package reads, and it is here rather than in the
// herdr adapter because what a file holds is history, whichever runtime points
// at it: herdr reports the path of a pi session, and roost reads it the same
// way it reads a Codex rollout.
func piTranscript(path string) ([]core.Event, error) {
	return piTranscriptContext(context.Background(), path)
}

func piTranscriptContext(ctx context.Context, path string) ([]core.Event, error) {
	var t cachedTranscript
	err := New(Config{Kind: Pi}).readFile(ctx, path, cachedTranscript{}, &t)
	return t.events, err
}

func (t *cachedTranscript) readPi(ctx context.Context, sc *bufio.Scanner, out []core.Event) ([]core.Event, bool) {
	// Pi sessions are an append-only tree, not a linear transcript. A file can
	// contain messages from several /tree branches; the active conversation is
	// the ancestry of the last entry. Flattening every row made an old branch
	// appear between the person's prompt and the agent's answer.
	type piEntry struct {
		id, parent string
		line       int
		row        map[string]any
	}
	var entries []piEntry
	appending := t.piIDs != nil
	if !appending {
		t.piIDs = make(map[string]int)
	}
	for sc.Scan() {
		if ctx.Err() != nil {
			return nil, true
		}
		t.lines++
		line := sc.Bytes()
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row map[string]any
		if jsonv2.Unmarshal(line, &row, json.DefaultOptionsV1()) != nil {
			continue
		}
		id, _ := row["id"].(string)
		if id == "" {
			// Legacy Pi files were linear and did not have entry IDs.
			id = fmt.Sprintf("l%d", t.lines)
		}
		parent, _ := row["parentId"].(string)
		if appending {
			_, duplicate := t.piIDs[id]
			if duplicate || t.piLinked && parent != t.piLeaf || !t.piLinked && parent != "" {
				return nil, false
			}
		}
		t.piLinked = t.piLinked || parent != ""
		t.piLeaf = id
		t.piIDs[id] = len(entries)
		entries = append(entries, piEntry{id: id, parent: parent, line: t.lines, row: row})
	}

	// A v1/legacy file has no links, so retain its original order. For a tree,
	// walk from the latest entry and reverse the ancestry into root-to-leaf
	// order. The last entry is Pi's current leaf after a branch switch.
	active := entries
	if t.piLinked && !appending {
		var chain []piEntry
		seen := make(map[string]bool)
		for i := len(entries) - 1; i >= 0; {
			entry := entries[i]
			if seen[entry.id] {
				break
			}
			seen[entry.id] = true
			chain = append(chain, entry)
			if entry.parent == "" {
				break
			}
			parent, ok := t.piIDs[entry.parent]
			if !ok {
				// A truncated file still has useful history. Keep the known
				// ancestry rather than silently reintroducing unrelated branches.
				break
			}
			i = parent
		}
		slices.Reverse(chain)
		active = chain
	}

	for _, entry := range active {
		if entry.row["type"] != "message" {
			continue
		}
		msg, _ := entry.row["message"].(map[string]any)
		if msg == nil {
			continue
		}
		at := timestamp(entry.row)
		if at.IsZero() {
			at = timestamp(msg)
		}
		out = append(out, piBlocks(msg, fmt.Sprintf("l%d", entry.line), at)...)
	}
	return out, true
}

func piBlocks(msg map[string]any, id string, at time.Time) []core.Event {
	role, _ := msg["role"].(string)
	if role == "toolResult" {
		// The result's own timestamp is inside the message; the row may not
		// carry one, and a zero time printed "Jan 1" beside every tool result.
		if at.IsZero() {
			at = timestamp(msg)
		}
		failed, _ := msg["isError"].(bool)
		event := historyResult(id, jsonText(msg["toolCallId"]), contentText(msg["content"]), at, failed)
		if name := jsonText(msg["toolName"]); name != "" {
			event.Tool = name
		}
		if event.Text == "" {
			event.Text = jsonText(msg["details"])
		}
		return []core.Event{event}
	}
	r := core.RoleAssistant
	switch role {
	case "user":
		r = core.RoleUser
	case "assistant":
	case "system":
		// The first row of a pi file is its system prompt, which pi stores as a
		// message. It is not something either side said, so it is dropped here
		// rather than drawn as the person's opening line.
		return nil
	default:
		return nil
	}
	var out []core.Event

	if text, ok := msg["content"].(string); ok {
		if strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: id, Kind: core.EventMessage, Role: r, Text: text, At: at})
		}
		return piResponseMetadata(msg, out)
	}
	blocks, _ := msg["content"].([]any)
	for i, b := range blocks {
		block, _ := b.(map[string]any)
		if block == nil {
			continue
		}
		eid := fmt.Sprintf("%s-%d", id, i)
		// A pi tool call is {type:"toolCall", id, name, arguments}: `name` and
		// `arguments`, not the `toolName`/`input` an earlier guess used, which
		// is why the live run showed 904 messages and no tools at all.
		name, _ := block["name"].(string)
		if block["type"] == "toolCall" && name != "" {
			args := jsonText(block["arguments"])
			event := historyTool(name, args)
			event.ID, event.At, event.ToolCallID = eid, at, jsonText(block["id"])
			out = append(out, event)
			continue
		}
		if t, _ := block["type"].(string); t == "thinking" {
			if text, _ := block["thinking"].(string); strings.TrimSpace(text) != "" {
				out = append(out, core.Event{ID: eid, Kind: core.EventThinking, Role: core.RoleAssistant, Text: text, At: at})
			}
			continue
		}
		if text, _ := block["text"].(string); strings.TrimSpace(text) != "" {
			out = append(out, core.Event{ID: eid, Kind: core.EventMessage, Role: r, Text: text, At: at})
		}
	}
	return piResponseMetadata(msg, out)
}

// Each assistant record describes one model response, including tool-only calls.
func piResponseMetadata(msg map[string]any, events []core.Event) []core.Event {
	if len(events) == 0 || msg["role"] != "assistant" {
		return events
	}
	last := &events[len(events)-1]
	last.Model, _ = msg["model"].(string)
	last.Provider, _ = msg["provider"].(string)
	// Pi stores the depth it ran at on every response (off … max), which is the
	// only place a saved session records it: /thinking is a keybinding, not a
	// transcript row.
	last.Reasoning = core.ReasoningOf(msg["thinkingLevel"], msg["thinking_level"], msg["providerThinkingLevel"])
	usage, _ := msg["usage"].(map[string]any)
	in, _ := usage["input"].(float64)
	out, _ := usage["output"].(float64)
	if in > 0 || out > 0 {
		last.Tokens = &core.Tokens{In: int(in), Out: int(out)}
	}
	return events
}

// jsonText renders a JSON value as text, empty for nothing.
func jsonText(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// AgentSession is a file a runtime pointed at, read as a transcript.
//
// The kinds it knows are the ones a runtime actually reports: a pi session, a
// Codex rollout, or a Claude transcript. An unknown shape is refused rather
// than guessed at.
func AgentSession(path, source string) ([]core.Event, error) {
	return AgentSessionContext(context.Background(), path, source)
}

func AgentSessionContext(ctx context.Context, path, source string) ([]core.Event, error) {
	if kind, ok := AgentKind(source); ok {
		return New(Config{Kind: kind}).Transcript(ctx, path, 0)
	}
	return nil, &adapter.Unsupported{What: "reading a " + source + " session file"}
}

// AgentKind identifies the history format reported by a runtime.
func AgentKind(source string) (Kind, bool) {
	source = strings.ToLower(source)
	switch {
	case strings.Contains(source, "pi"):
		return Pi, true
	case strings.Contains(source, "codex"):
		return Codex, true
	case strings.Contains(source, "claude"):
		return Claude, true
	}
	return 0, false
}
