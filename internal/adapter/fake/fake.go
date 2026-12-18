// Package fake is an adapter with no runtime behind it: a fixed set of
// sessions, transcripts that stream in on a timer, and requests that appear
// when asked.
//
// It exists for two reasons. It lets the window be built and looked at before
// a real Hermes or herdr is reachable, and it is the fixture the view tests
// drive, so the interface's rules are checked without a network.
package fake

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// World is a fake source's state.
type World struct {
	mu       sync.Mutex
	sessions []core.Session
	events   map[string][]core.Event
	asks     []core.Ask
	nextID   int
	// source is the roost source this world answers as. It is set, never
	// assumed: two fake worlds in one window must not share a source id, or a
	// notice from one would land on the other's session.
	source core.SourceID
	// Stream makes Send answer with a reply that arrives in pieces, as a real
	// model does, so the view's streaming path is exercised.
	Stream bool
	// Limited overrides capabilities for fixtures. Set it before connecting;
	// zero keeps the demo's full capabilities.
	Limited core.Cap
	emit    func(core.Notice)
}

// Retitle renames a session. It is for tests that need a title long enough to
// compete with the header's action cluster for room; it changes no behaviour.
func (w *World) Retitle(id, title string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.sessions {
		if w.sessions[i].ID == id {
			w.sessions[i].Title = title
		}
	}
}

// SetOrigin records what started a session, as Hermes reports it: "gui" for a
// conversation a person began, "cron" for a scheduled job's run. It changes no
// behaviour, only what the sidebar has to decide from.
func (w *World) SetOrigin(id, origin string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.sessions {
		if w.sessions[i].ID == id {
			w.sessions[i].Origin = origin
		}
	}
}

// LongAsk replaces the blocked session's approval with one whose explanation
// is far longer than the card's inner width, in several paragraphs. The demo's
// own body fits on one line, so without this fixture the card's wrapping
// clauses cannot be observed at all. It changes no behaviour beyond that copy.
func (w *World) LongAsk() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.asks {
		if w.asks[i].ID != "a1" {
			continue
		}
		w.asks[i].Title = "Run the upload test suite with the staging bucket? The command below rewrites every fixture object it touches, so it is worth reading before you allow it."
		w.asks[i].Body = "This runs `go test ./internal/upload -run TestFlaky -count=10`, which writes to the staging bucket and leaves the objects it created behind for the next hour.\n\nThe suite uploads three fixtures per iteration, so ten runs create thirty objects; the cleanup job sweeps them on the hour, and until then the bucket's listing will not match what the fixtures expect.\n\nIf you would rather not touch staging at all, deny this and I will run the same test against the local filesystem backend instead, which is slower but leaves nothing behind."
	}
}

// CrowdHistory appends the same searchable message to every session, so a query
// can match more times than the search limit allows. The demo has ten matching
// messages in total, which is below the cap, so without this fixture the
// palette's "the list is capped" behaviour cannot be observed at all. It changes
// no behaviour beyond adding messages.
func (w *World) CrowdHistory(perSession int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	now := time.Now()
	for i := range w.sessions {
		id := w.sessions[i].ID
		for n := 0; n < perSession; n++ {
			w.nextID++
			w.events[id] = append(w.events[id], core.Event{
				ID:   fmt.Sprintf("%se-crowd%d", id, w.nextID),
				Kind: core.EventMessage, Role: core.RoleAssistant,
				At:   now.Add(-time.Duration(n+1) * time.Minute),
				Text: fmt.Sprintf("Overflow needle %d: this line matches the crowded query.", n+1),
			})
		}
		w.sessions[i].Messages = len(w.events[id])
	}
}

// Clear removes every session. It is for tests that need the state a source
// reports when it has nothing yet; it changes no behaviour.
func (w *World) Clear() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sessions = nil
	w.events = nil
}

// New builds the demo world: a few sessions in every status, one of them with
// a tool call and a long body, one waiting on an approval.
func New() *World {
	w := &World{events: map[string][]core.Event{}, Stream: true, source: "demo"}
	now := time.Now()
	mk := func(id, title string, st core.Status, agent string, mins int) {
		w.sessions = append(w.sessions, core.Session{
			ID:       id,
			Source:   w.source,
			Title:    title,
			Status:   st,
			Agent:    agent,
			Cwd:      "/home/dev/apps/" + id,
			Model:    "claude-sonnet-4.5",
			Updated:  now.Add(-time.Duration(mins) * time.Minute),
			Messages: 4 + mins,
			Writable: true,
			Pending:  0,
		})
	}
	mk("s1", "Fix the flaky upload test", core.StatusBlocked, "claude", 2)
	mk("s2", "Refactor the auth middleware", core.StatusWorking, "codex", 6)
	mk("s3", "Why is the build 40s slower?", core.StatusWorking, "pi", 11)
	mk("s4", "Add dark mode to the settings page", core.StatusDone, "claude", 47)
	mk("s5", "Migrate the queue to SQLite", core.StatusDone, "codex", 190)
	mk("s6", "Investigate the memory leak", core.StatusIdle, "pi", 1440)

	w.sessions[0].Pending = 1
	w.asks = append(w.asks, core.Ask{
		ID: "a1", Source: w.source, Session: "s1", Kind: core.AskApproval,
		Title: "Run the upload test suite?",
		Body:  "This runs `go test ./internal/upload -run TestFlaky -count=10`, which writes to the staging bucket.",
		Options: []core.AskOpt{
			{Value: "once", Label: "Run once"},
			{Value: "session", Label: "Allow for this session", Danger: true},
			{Value: "deny", Label: "Don't run it"},
		},
		At: now.Add(-2 * time.Minute),
	})

	w.events["s1"] = []core.Event{
		{ID: "s1e1", Kind: core.EventMessage, Role: core.RoleUser, At: now.Add(-40 * time.Minute),
			Text: "The upload test fails about one run in five. Can you find out why?"},
		{ID: "s1e2", Kind: core.EventMessage, Role: core.RoleAssistant, At: now.Add(-39 * time.Minute),
			Text: "I'll start by reading the test and the code it exercises.\n\nTwo candidates come to mind: a goroutine that outlives the test, and a shared temp directory between parallel subtests."},
		{ID: "s1e3", Kind: core.EventTool, Role: core.RoleTool, At: now.Add(-38 * time.Minute),
			Tool: "Read", Title: "internal/upload/upload_test.go", Text: "package upload_test\n\nfunc TestFlaky(t *testing.T) {\n\tt.Parallel()\n\tdir := t.TempDir()\n\t…\n}", Truncated: true},
		{ID: "s1e4", Kind: core.EventTool, Role: core.RoleTool, At: now.Add(-37 * time.Minute),
			Tool: "Grep", Title: "t.TempDir() in the upload package", Text: "internal/upload/upload_test.go:14\ninternal/upload/queue_test.go:31"},
		{ID: "s1e5", Kind: core.EventMessage, Role: core.RoleAssistant, At: now.Add(-30 * time.Minute),
			Text: "Found it. `TestFlaky` calls `t.Parallel()` and then shares one `httptest.Server` between subtests, so whichever subtest closes it first makes the others fail.\n\n```go\n// before\nsrv := httptest.NewServer(h)\ndefer srv.Close()\n\n// after: one server per subtest\nt.Run(name, func(t *testing.T) {\n\tt.Parallel()\n\tsrv := httptest.NewServer(h)\n\tt.Cleanup(srv.Close)\n})\n```\n\nBefore I apply it, I want to run the suite ten times to confirm the failure rate."},
	}
	w.events["s2"] = []core.Event{
		{ID: "s2e1", Kind: core.EventMessage, Role: core.RoleUser, At: now.Add(-70 * time.Minute),
			Text: "Split the auth middleware into a token check and a session check, and keep the public API the same."},
		{ID: "s2e2", Kind: core.EventMessage, Role: core.RoleAssistant, At: now.Add(-12 * time.Minute), Streaming: true,
			Text: "I'm restructuring `internal/auth` now. The plan:\n\n1. `token.go` verifies the signature and expiry, returning a `Principal`.\n2. `session.go` looks the principal up in the store and enforces revocation.\n3. `middleware.go` chains them, so the handler still sees one `*User`.\n\nSo far `token.go` compiles and its tests pass."},
	}
	for _, id := range []string{"s3", "s4", "s5", "s6"} {
		w.events[id] = []core.Event{
			{ID: id + "e1", Kind: core.EventMessage, Role: core.RoleUser, At: now.Add(-90 * time.Minute),
				Text: "Summarize where we got to."},
			{ID: id + "e2", Kind: core.EventMessage, Role: core.RoleAssistant, At: now.Add(-89 * time.Minute),
				Text: "Here is the state of the work, and what I would do next.\n\n- The change is in place and tested.\n- Two follow-ups remain: a migration note, and a benchmark."},
		}
	}
	return w
}

// SetSource names the roost source this world answers as.
func (w *World) SetSource(id core.SourceID) {
	w.mu.Lock()
	w.source = id
	w.mu.Unlock()
}

// Source is the fake's source id.
func (w *World) Source() core.SourceID {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.source
}

// Caps uses the fixture limit, or everything Hermes can do for the demo.
func (w *World) Caps() core.Cap {
	if w.Limited != 0 {
		return w.Limited
	}
	return core.CapList | core.CapRead | core.CapWatch | core.CapSend |
		core.CapInterrupt | core.CapApprove | core.CapClarify | core.CapSearch |
		core.CapNew | core.CapExpand | core.CapAttachments | core.CapCommands | core.CapModelSwitch
}

func (w *World) List(ctx context.Context) ([]core.Session, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]core.Session, len(w.sessions))
	copy(out, w.sessions)
	return out, nil
}

func (w *World) Transcript(ctx context.Context, sessionID string, limit int) ([]core.Event, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ev, ok := w.events[sessionID]
	if !ok {
		return nil, &adapter.NoSession{ID: sessionID}
	}
	out := make([]core.Event, len(ev))
	copy(out, ev)
	return out, nil
}

func (w *World) Pending() []core.Ask {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]core.Ask, len(w.asks))
	copy(out, w.asks)
	for i := range out {
		out[i].Source = w.source
	}
	return out
}

func (w *World) Send(ctx context.Context, req core.SendRequest) error {
	w.mu.Lock()
	if _, ok := w.events[req.Session]; !ok {
		w.mu.Unlock()
		return &adapter.NoSession{ID: req.Session}
	}
	w.nextID++
	uid := fmt.Sprintf("%se-u%d", req.Session, w.nextID)
	rid := fmt.Sprintf("%se-r%d", req.Session, w.nextID)
	atts := make([]core.Attachment, len(req.Attachments))
	copy(atts, req.Attachments)
	w.events[req.Session] = append(w.events[req.Session],
		core.Event{ID: uid, Kind: core.EventMessage, Role: core.RoleUser, Text: req.Text, At: time.Now(), Attachments: atts},
		core.Event{ID: rid, Kind: core.EventMessage, Role: core.RoleAssistant, Streaming: true, At: time.Now()},
	)
	for i := range w.sessions {
		if w.sessions[i].ID == req.Session {
			w.sessions[i].Status = core.StatusWorking
			w.sessions[i].Updated = time.Now()
		}
	}
	emit := w.emit
	src := w.source
	w.mu.Unlock()

	reply := "I've noted that. Here is what I would do next:\n\n1. Reproduce it once.\n2. Fix the shared state.\n3. Run the suite ten times.\n\n```sh\ngo test ./internal/upload -count=10\n```"
	if !w.Stream || emit == nil {
		w.finish(req.Session, rid, reply)
		return nil
	}
	go func() {
		for i := 0; i < len(reply); i += 24 {
			end := min(i+24, len(reply))
			time.Sleep(40 * time.Millisecond)
			w.mu.Lock()
			ev := w.events[req.Session]
			for j := range ev {
				if ev[j].ID == rid {
					ev[j].Text = reply[:end]
				}
			}
			partial := ev[len(ev)-1]
			w.mu.Unlock()
			emit(core.Notice{Source: src, Session: req.Session, Event: &partial})
		}
		w.finish(req.Session, rid, reply)
	}()
	return nil
}

func (w *World) finish(session, id, text string) {
	w.mu.Lock()
	ev := w.events[session]
	for j := range ev {
		if ev[j].ID == id {
			ev[j].Text = text
			ev[j].Streaming = false
		}
	}
	var done core.Event
	for j := range ev {
		if ev[j].ID == id {
			done = ev[j]
		}
	}
	for i := range w.sessions {
		if w.sessions[i].ID == session {
			w.sessions[i].Status = core.StatusDone
		}
	}
	emit := w.emit
	src := w.source
	w.mu.Unlock()
	if emit != nil {
		emit(core.Notice{Source: src, Session: session, Event: &done, Status: core.StatusDone})
	}
}

func (w *World) Interrupt(ctx context.Context, sessionID string) error {
	w.mu.Lock()
	var src core.SourceID
	found := false
	for i := range w.sessions {
		if w.sessions[i].ID == sessionID {
			w.sessions[i].Status = core.StatusIdle
			src = w.source
			found = true
		}
	}
	emit := w.emit
	w.mu.Unlock()
	if !found {
		return &adapter.NoSession{ID: sessionID}
	}
	// A stop is a state change like any other, and the window hears it the same
	// way: silently changing it would leave the sidebar saying "working" about a
	// turn that is over.
	if emit != nil {
		emit(core.Notice{Source: src, Session: sessionID, Status: core.StatusIdle})
	}
	return nil
}

func (w *World) Answer(ctx context.Context, key core.AskKey, choice string, answers map[string]string, secret string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, a := range w.asks {
		if a.ID != key.ID {
			continue
		}
		w.asks = append(w.asks[:i], w.asks[i+1:]...)
		src := w.source
		for j := range w.sessions {
			if w.sessions[j].ID == a.Session {
				w.sessions[j].Pending = 0
				if choice == "deny" {
					w.sessions[j].Status = core.StatusIdle
				} else {
					w.sessions[j].Status = core.StatusWorking
				}
			}
		}
		if w.emit != nil {
			w.emit(core.Notice{Source: src, Session: a.Session, AskDone: a.ID})
		}
		return nil
	}
	return adapter.NoAsk
}

func (w *World) Search(ctx context.Context, query string, limit int) ([]core.SearchHit, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []core.SearchHit
	for id, evs := range w.events {
		for _, e := range evs {
			if containsFold(e.Text, query) || containsFold(e.Title, query) {
				out = append(out, core.SearchHit{Session: id, Event: e.ID, Snippet: snippet(e.Text, query)})
				if limit > 0 && len(out) >= limit {
					return out, nil
				}
			}
		}
	}
	return out, nil
}

func (w *World) Expand(ctx context.Context, sessionID, eventID string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, e := range w.events[sessionID] {
		if e.ID == eventID {
			return e.Text + "\n\n… (the rest of the file, which the runtime had trimmed)", nil
		}
	}
	return "", &adapter.NoSession{ID: eventID}
}

// Models returns the demo's model catalog.
func (w *World) Models(ctx context.Context, session core.Session) ([]core.ModelOption, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	current := ""
	for _, s := range w.sessions {
		if s.ID == session.ID {
			current = s.Model
		}
	}
	out := []core.ModelOption{
		{ID: "claude-sonnet-4.5", Name: "Claude Sonnet 4.5", Provider: "anthropic"},
		{ID: "gpt-5-codex", Name: "GPT-5 Codex", Provider: "openai"},
		{ID: "deepseek-v3.2", Name: "DeepSeek V3.2", Provider: "deepseek"},
	}
	for i := range out {
		out[i].Current = out[i].ID == current
	}
	return out, nil
}

// SetModel switches a demo session's model and announces the change.
func (w *World) SetModel(ctx context.Context, session core.Session, modelID string) error {
	w.mu.Lock()
	found := false
	for i := range w.sessions {
		if w.sessions[i].ID == session.ID {
			w.sessions[i].Model = modelID
			found = true
		}
	}
	if !found {
		w.mu.Unlock()
		return &adapter.NoSession{ID: session.ID}
	}
	info := core.Session{}
	for _, s := range w.sessions {
		if s.ID == session.ID {
			info = s
			break
		}
	}
	emit, src := w.emit, w.source
	w.mu.Unlock()
	if emit != nil {
		emit(core.Notice{Source: src, Session: session.ID, SessionInfo: &info})
	}
	return nil
}

// Efforts returns the demo's reasoning depth options.
func (w *World) Efforts(ctx context.Context, session core.Session) ([]core.EffortOption, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	current := ""
	for _, s := range w.sessions {
		if s.ID == session.ID {
			current = core.ParseReasoning(firstText(s.ThinkingEffort, s.ThinkingRaw)).Level
		}
	}
	levels := []string{core.ReasoningOff, core.ReasoningMinimal, core.ReasoningLow, core.ReasoningMedium, core.ReasoningHigh, core.ReasoningXHigh, core.ReasoningMax}
	out := make([]core.EffortOption, 0, len(levels))
	for _, level := range levels {
		out = append(out, core.EffortOption{ID: level, Level: level, Current: level == current})
	}
	return out, nil
}

// SetEffort switches a demo session's reasoning depth and announces it.
func (w *World) SetEffort(ctx context.Context, session core.Session, effortID string) error {
	level := core.ParseReasoning(effortID).Level
	if level == "" {
		return fmt.Errorf("unknown reasoning depth %q", effortID)
	}
	w.mu.Lock()
	found := false
	for i := range w.sessions {
		if w.sessions[i].ID == session.ID {
			w.sessions[i].ThinkingEffort, w.sessions[i].ThinkingRaw = level, effortID
			found = true
		}
	}
	if !found {
		w.mu.Unlock()
		return &adapter.NoSession{ID: session.ID}
	}
	info := core.Session{}
	for _, s := range w.sessions {
		if s.ID == session.ID {
			info = s
			break
		}
	}
	emit, src := w.emit, w.source
	w.mu.Unlock()
	if emit != nil {
		emit(core.Notice{Source: src, Session: session.ID, SessionInfo: &info})
	}
	return nil
}

func firstText(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// Commands returns a small demo slash catalog.
func (w *World) Commands(ctx context.Context, session core.Session) ([]core.Command, error) {
	return []core.Command{
		{Name: "model", Description: "Choose the model and reasoning effort"},
		{Name: "new", Description: "Start a new conversation"},
		{Name: "compact", Description: "Compact the conversation context"},
	}, nil
}

// Watch makes the demo emit an occasional status change, so the window shows
// live updates without a runtime.
func (w *World) Watch(ctx context.Context, emit func(core.Notice)) error {
	w.mu.Lock()
	w.emit = emit
	w.mu.Unlock()
	t := time.NewTicker(20 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			w.mu.Lock()
			// Clear() empties the world to stage a connected source with no
			// sessions, and the ticker outlives it: `nextID % 0` panicked the
			// whole test binary from a goroutine, which surfaced as a random
			// failure in whichever test happened to be running.
			if len(w.sessions) == 0 {
				w.mu.Unlock()
				continue
			}
			i := w.nextID % len(w.sessions)
			w.nextID++
			s := w.sessions[i]
			src := w.source
			w.mu.Unlock()
			emit(core.Notice{Source: src, Session: s.ID, Status: s.Status})
		}
	}
}

func (w *World) Close() error { return nil }

func containsFold(hay, needle string) bool {
	if needle == "" {
		return false
	}
	h, n := []rune(lower(hay)), []rune(lower(needle))
	for i := 0; i+len(n) <= len(h); i++ {
		ok := true
		for j := range n {
			if h[i+j] != n[j] {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func lower(s string) string {
	r := []rune(s)
	for i, c := range r {
		if c >= 'A' && c <= 'Z' {
			r[i] = c + 32
		}
	}
	return string(r)
}

func snippet(text, query string) string {
	i := indexFold(text, query)
	if i < 0 {
		return text
	}
	start := max(0, i-40)
	end := min(len(text), i+len(query)+40)
	s := text[start:end]
	if start > 0 {
		s = "…" + s
	}
	if end < len(text) {
		s += "…"
	}
	return s
}

func indexFold(text, query string) int {
	h, n := lower(text), lower(query)
	if n == "" {
		return -1
	}
	for i := 0; i+len(n) <= len(h); i++ {
		if h[i:i+len(n)] == n {
			return i
		}
	}
	return -1
}

// Create implements adapter.Creator, so the demo can show the New session
// panel working end to end.
func (w *World) Create(ctx context.Context, opts adapter.CreateOptions) (core.Session, error) {
	w.mu.Lock()
	w.nextID++
	id := fmt.Sprintf("new%d", w.nextID)
	s := core.Session{
		ID: id, Source: w.source, Title: opts.Title,
		Status: core.StatusIdle, Cwd: opts.Cwd, Agent: "hermes",
		Updated: time.Now(), Writable: true,
	}
	if s.Title == "" {
		s.Title = "New session"
	}
	w.sessions = append(w.sessions, s)
	w.events[id] = []core.Event{
		{ID: id + "e0", Kind: core.EventNotice, Role: core.RoleSystem,
			Text: "Session started in " + opts.Cwd, At: time.Now()},
	}
	w.mu.Unlock()
	if opts.Text != "" {
		if err := w.Send(ctx, core.SendRequest{Session: id, Text: opts.Text}); err != nil {
			return core.Session{}, err
		}
	}
	return s, nil
}
