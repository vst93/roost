package app

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/fake"
	"github.com/vst93/roost/internal/adapter/herdrcore"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// App is the window's whole state. It lives for the run; the view is a function
// of it, rebuilt on every frame.
type App struct {
	win   *mygo.Window
	ctx   context.Context
	stop  context.CancelFunc
	theme *ui.Theme
	pal   Palette

	settings *store.File
	local    *store.Local
	client   *client.Client

	// Screen is which page shows: the chat, or the settings.
	screen Screen
	// Selected is the session being read.
	selected core.SessionKey
	hasSel   bool

	// transcript is the open session's events, merged from the source and the
	// live stream.
	transcript    []core.Event
	loading       bool
	loadErr       error
	loadCancel    context.CancelFunc
	loadSeq       uint64
	liveTail      []core.Event
	restoreOnLoad bool
	autoSelect    bool

	// composer is the text being typed.
	composer string
	// sending is true while a send is in flight.
	sending bool
	// sendErr is the last failure, shown above the composer.
	sendErr error

	// sidebarWidth and listSplit are the layout's remembered sizes.
	sidebarWidth float32

	// list keeps the transcript's place, by event id, and sidebarList the
	// sidebar's. They belong to the app rather than the elements, whose local
	// state mygo dev writes down as JSON and reads back on a restart: a
	// ListState does not survive that, so the list came back inconsistent.
	list        ui.ListState
	sidebarList ui.ListState
	// md is the Markdown options shared by every message.
	md markdown.Options

	// folded records which tool lines are open, by event id.
	folded map[string]bool

	// search state
	searching bool
	query     string

	// settings form
	form settingsForm
	// toasts are the transient messages at the bottom.
	toasts []toast
	// askDrafts holds the text typed into clarify and secret cards.
	askDrafts map[string]string
	// askHolders are the strings the text fields edit, copied back into
	// askDrafts after each frame.
	askHolders map[string]*string
	askSync    []string
	// confirm holds a pending destructive confirmation.
	confirm confirmState
	// scrollPinned remembers whether the transcript was following its end.
	following bool

	// notified is the set of requests already announced, so a notification
	// shows once rather than on every frame.
	notified map[core.AskKey]bool
	// term is the terminal open beside the transcript, and termOpen says
	// whether it shows.
	term     *termPane
	termOpen bool
	// palette is the search panel over the window.
	palette paletteState
	// tray is the menu bar icon, nil where the desktop has none.
	tray *mygo.Tray
	// newChat is the panel that starts a session.
	newChat newChatState
	// draining is the set of sessions whose queued reply is being sent, so a
	// second notice does not send the next one too.
	draining map[core.SessionKey]bool

	mu sync.Mutex
}

// Screen is which page the window shows.
type Screen int

const (
	ScreenChat Screen = iota
	ScreenSettings
)

type toast struct {
	text string
	at   time.Time
	// err marks a failure, which draws in the danger color and stays longer.
	err bool
}

type confirmState struct {
	open  bool
	title string
	body  string
	onYes func()
}

// settingsForm is the settings screen's working copy: edits apply on Save, and
// a failed save keeps the form so nothing typed is lost.
type settingsForm struct {
	editing *core.Source
	// fields
	name  string
	kind  int
	addr  string
	token string
	user  string
	pass  string
	// testing and testMsg are the Test button's state.
	testing bool
	testMsg string
	testErr bool
	// err is the last save failure.
	err error
}

// New builds the window's state from the settings on disk.
func New(win *mygo.Window, settings *store.File, local *store.Local) *App {
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{
		win:          win,
		ctx:          ctx,
		stop:         cancel,
		settings:     settings,
		local:        local,
		client:       client.New(),
		folded:       map[string]bool{},
		askDrafts:    map[string]string{},
		following:    true,
		sidebarWidth: 288,
	}
	if win != nil {
		a.applyLook()
	}
	a.subscribeClient()
	return a
}

// Start connects every configured source. When none is configured, it connects
// the demo source so the window is not empty on a fresh install: a preview with
// sample sessions, said plainly in the header.
func (a *App) Start() {
	a.autoSelect = true
	s := a.settings.Get()
	if len(s.Sources) == 0 {
		demo := core.Source{ID: "demo", Kind: core.KindHermes, Name: i18n.S("conn.demo")}
		a.client.Add(a.ctx, demo, func(core.Source) (adapter.Adapter, error) {
			return fake.New(), nil
		})
		return
	}
	for _, src := range s.Sources {
		src := src
		a.client.Add(a.ctx, src, func(s core.Source) (adapter.Adapter, error) {
			return a.build(s)
		})
	}
}

// build makes the adapter for a source.
func (a *App) build(src core.Source) (adapter.Adapter, error) {
	switch src.Kind {
	case core.KindHermes:
		cfg := hermes.Config{BaseURL: src.Addr, SourceID: src.ID}
		cfg.Token = a.secret(src.ID, "token")
		if cfg.Token == "" {
			cfg.User = a.secret(src.ID, "user")
			cfg.Pass = a.secret(src.ID, "pass")
		}
		if cfg.BaseURL == "" {
			cfg.BaseURL = "http://127.0.0.1:9119"
		}
		return hermes.New(cfg), nil
	case core.KindHerdrTUI:
		return herdrtui.New(herdrtui.Config{Socket: src.Addr, SourceID: src.ID}), nil
	case core.KindHerdrCore:
		return herdrcore.New(herdrcore.Config{Socket: src.Addr, SourceID: src.ID}), nil
	case core.KindCodex:
		return history.New(history.Config{Kind: history.Codex, Root: src.Addr, SourceID: src.ID}), nil
	case core.KindClaude:
		return history.New(history.Config{Kind: history.Claude, Root: src.Addr, SourceID: src.ID}), nil
	}
	return nil, &adapter.Unsupported{What: string(src.Kind)}
}

func (a *App) secret(id core.SourceID, field string) string {
	b, err := mygo.Secrets.Get(string(id) + "/" + field)
	if err != nil {
		return ""
	}
	return string(b)
}

// Close releases the connections and the terminal.
func (a *App) Close() {
	a.stop()
	a.client.Close()
	if a.term != nil && a.term.term != nil {
		a.term.term.Close()
	}
}

// selectFirst opens a default session only while no selection has been made.
func (a *App) selectFirst() bool {
	sessions := a.client.Sessions()
	if len(sessions) == 0 {
		return false
	}
	if a.hasSel {
		return true
	}
	sorted := view.Sidebar(sessions, a.localOf)
	for _, g := range sorted {
		if len(g.Rows) > 0 {
			a.open(g.Rows[0].Session.Key())
			return true
		}
	}
	return false
}

// open switches to a session and reads its transcript.
func (a *App) open(k core.SessionKey) {
	if a.hasSel && a.selected == k {
		return
	}
	a.saveDraft()
	a.saveReading()
	a.selected = k
	a.hasSel = true
	a.autoSelect = false
	// Opening a session is reading it.
	a.clearUnread(k)
	a.restoreDraft(k)
	a.transcript = nil
	a.liveTail = nil
	a.list = ui.ListState{}
	a.following = true
	a.sendErr = nil
	a.sending = false
	a.searching = false
	a.query = ""
	a.loading = true
	a.loadErr = nil
	a.restoreOnLoad = true
	a.load(k)
	a.refresh()
}

// load starts a cancellable snapshot read on the UI thread. Background
// refreshes keep the existing transcript and its ListState in place.
func (a *App) load(k core.SessionKey) {
	if !a.hasSel || a.selected != k {
		return
	}
	if a.loadCancel != nil {
		a.loadCancel()
	}
	a.loadSeq++
	seq, cl := a.loadSeq, a.client
	ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
	a.loadCancel = cancel
	go func() {
		defer cancel()
		evs, err := cl.Transcript(ctx, k, 0)
		a.update(func() {
			if a.client != cl || a.selected != k || !a.hasSel || a.loadSeq != seq {
				return
			}
			a.loadCancel = nil
			a.loading = false
			if err != nil {
				a.loadErr = err
				return
			}
			a.loadErr = nil
			// Every read brings history-only events (including the user's own
			// messages) into view, even while the assistant is streaming. Keep
			// unacknowledged live events on top instead of dropping the read.
			a.transcript, a.liveTail = joinHistory(evs, a.liveTail)
			if a.restoreOnLoad {
				a.restoreReading(k)
				a.restoreOnLoad = false
			}
		})
	}()
}

// joinHistory combines the authoritative snapshot with live events not yet
// reflected in it. The returned tail is retained across reads; a streaming
// anchor stays in it until a completed snapshot has caught up.
func joinHistory(history, live []core.Event) ([]core.Event, []core.Event) {
	if len(live) == 0 {
		return history, nil
	}
	for i := len(live) - 1; i >= 0; i-- {
		for j := len(history) - 1; j >= 0; j-- {
			h, e := history[j], live[i]
			sameID := h.ID != "" && h.ID == e.ID
			historyContainsLive := e.Text != "" && (strings.HasPrefix(h.Text, e.Text) || strings.HasSuffix(h.Text, e.Text))
			// Search backwards for the newest common event, not merely the
			// last historical row: a subsequent user question may already be
			// stored after this answer. History is authoritative up to this
			// anchor; only live events beyond it need appending.
			sameContent := h.Kind == e.Kind && h.Role == e.Role && e.Text != "" &&
				(historyContainsLive || strings.HasPrefix(e.Text, h.Text) && h.Text != "")
			if !sameID && !sameContent {
				continue
			}
			if historyContainsLive {
				// A fuller stored response confirms an older partial tail too,
				// including when disconnect/idle ended it without a complete frame.
				e.Text = h.Text
			}
			// Keep the stored ID for reading anchors, but keep the gateway ID
			// in live so further deltas still coalesce with their own stream.
			// A later stored event also confirms that this partial stream has
			// ended. Do not carry its writing cue across the next question.
			if historyContainsLive && j < len(history)-1 {
				e.Streaming = false
			}
			// Both copies must use the same accumulated text from now on,
			// otherwise the next delta would continue from a shorter baseline.
			live[i].Text = e.Text
			live[i].Streaming = e.Streaming
			e.ID = h.ID
			history[j] = e
			remaining := live[i+1:]
			if e.Streaming || h.Text != e.Text {
				// A matching prefix is not acknowledgment of the entire reply.
				remaining = live[i:]
			}
			return append(history, live[i+1:]...), remaining
		}
	}
	return append(history, live...), live
}

func (a *App) refreshTranscript() {
	if !a.hasSel || a.loadCancel != nil {
		return
	}
	a.load(a.selected)
}

// Ignore notices queued by a connection replaced in Settings.
func (a *App) subscribeClient() {
	cl := a.client
	cl.Subscribe(func(n core.Notice) {
		a.update(func() {
			if a.client == cl {
				a.applyNotice(n)
			}
		})
	})
}

// Subscribe callbacks run on transport goroutines; all view state changes
// belong to the window thread, including selection and scroll restoration.
func (a *App) onNotice(n core.Notice) {
	a.update(func() { a.applyNotice(n) })
}

func (a *App) applyNotice(n core.Notice) {
	if a.autoSelect && !a.hasSel {
		a.selectFirst()
	}
	if n.Event != nil && a.hasSel && n.Source == a.selected.Source && n.Session == a.selected.ID {
		a.mergeEventLocked(*n.Event)
	} else if n.Event != nil && n.Session != "" {
		if n.Event.Kind == core.EventMessage || n.Event.Kind == core.EventTool {
			a.markUnread(core.SessionKey{Source: n.Source, ID: n.Session})
		}
	}
	if a.hasSel && n.Source == a.selected.Source {
		if n.Err != "" {
			a.finishStream()
			// Keep the displayed conversation while offline, but do not replay
			// an unconfirmed tail from a broken stream over recovered history.
			// Events from the next connection build a fresh tail as usual.
			a.liveTail = nil
			if a.loadCancel != nil {
				a.loadCancel()
				a.loadCancel = nil
			}
			a.loadSeq++
			a.loading = false
			a.loadErr = errors.New(n.Err)
		}
		if n.Session == "" && n.Err == "" {
			a.refreshTranscript()
		}
		if n.Session == a.selected.ID && (n.Status == core.StatusDone || n.Status == core.StatusIdle) {
			a.finishStream()
			a.refreshTranscript()
		}
	}
	if n.Ask != nil {
		a.notify(*n.Ask)
	}
	if (n.Status == core.StatusDone || n.Status == core.StatusIdle) && n.Session != "" {
		a.drainQueue(core.SessionKey{Source: n.Source, ID: n.Session})
	}
	a.setBadge()
}

func (a *App) finishStream() {
	for i := range a.transcript {
		a.transcript[i].Streaming = false
	}
	for i := range a.liveTail {
		a.liveTail[i].Streaming = false
	}
}

// update is the single handoff for asynchronous loading and connection notices.
func (a *App) update(fn func()) {
	if a.win != nil {
		a.win.Update(func() {
			if a.ctx.Err() == nil {
				fn()
			}
		})
	} else if a.ctx.Err() == nil {
		fn()
	}
}

// mergeEventLocked folds a runtime event into the open transcript.
//
// The gateway gives every frame its own sequence number, so a delta and the
// message.complete that ends the same reply arrive under *different* ids: an
// id is a frame's, not a message's. Matching on the id alone therefore appends
// the finished reply beside the streaming one, which shows the same answer two
// or three times.
//
// The rule that holds instead: a streaming assistant message is open, and the
// next assistant message — delta or complete — continues it. Only an event of
// another kind, or one for another role, closes it.
func (a *App) mergeEventLocked(e core.Event) {
	a.transcript = mergeEvent(a.transcript, e)
	a.liveTail = mergeEvent(a.liveTail, e)
}

func mergeEvent(events []core.Event, e core.Event) []core.Event {
	// A frame with an id already in the transcript is the same frame replayed
	// (a reconnect's replay), so it replaces rather than appends.
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].ID == e.ID {
			if e.Kind == core.EventMessage && events[i].Streaming && e.Streaming {
				events[i].Text += e.Text
				return events
			}
			events[i] = e
			return events
		}
	}

	if e.Kind == core.EventMessage && e.Role == core.RoleAssistant && len(events) > 0 {
		last := &events[len(events)-1]
		if last.Kind == core.EventMessage && last.Role == core.RoleAssistant && last.Streaming {
			if e.Streaming {
				// Another delta of the same reply.
				last.Text += e.Text
				return events
			}
			// The reply is finished: the complete frame carries the whole text,
			// so it replaces what was streamed rather than following it.
			id := last.ID
			*last = e
			last.ID = id
			if e.Tokens != nil {
				last.Tokens = e.Tokens
			}
			return events
		}
	}
	return append(events, e)
}

// localOf is what the sidebar shows about a session's local state.
func (a *App) localOf(k core.SessionKey) view.LocalState {
	st := a.local.Get(k)
	return view.LocalState{Draft: st.Draft, Queued: len(st.Queue), Failed: st.Failed != "", Unread: st.Unread}
}

// applyLook rebuilds the theme from the settings.
func (a *App) applyLook() {
	s := a.settings.Get()
	dark := true
	switch s.Theme {
	case "light":
		dark = false
	case "dark":
		dark = true
	default:
		dark = mygo.Theme.IsDark()
	}
	if dark {
		a.pal = Dark()
	} else {
		a.pal = Light()
	}
	a.theme = a.pal.Theme(dark)
	a.md.Theme = a.markdownTheme()
	switch s.Lang {
	case "zh-Hans":
		i18n.Set(i18n.ZH)
	case "en":
		i18n.Set(i18n.EN)
	}
}

// S is the window's shortcut to the message table.
func S(key string) string { return i18n.S(key) }

// setSettings saves and re-applies the look.
func (a *App) setSettings(fn func(*store.Settings)) {
	if err := a.settings.Update(fn); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.applyLook()
	a.refresh()
}

func (a *App) toast(text string) {
	a.toasts = append(a.toasts, toast{text: text, at: time.Now()})
	a.refresh()
}

func (a *App) toastErr(text string) {
	a.toasts = append(a.toasts, toast{text: text, at: time.Now(), err: true})
	a.refresh()
}

// liveToasts drops the ones that have shown long enough.
func (a *App) liveToasts() []toast {
	now := time.Now()
	kept := a.toasts[:0]
	for _, t := range a.toasts {
		life := 4 * time.Second
		if t.err {
			life = 9 * time.Second
		}
		if now.Sub(t.at) < life {
			kept = append(kept, t)
		}
	}
	a.toasts = kept
	return kept
}

// session returns the open session, and whether there is one.
func (a *App) session() (core.Session, bool) {
	if !a.hasSel {
		return core.Session{}, false
	}
	return a.client.Session(a.selected)
}

// capsOf is what the open session's connection can do.
func (a *App) capsOf(k core.SessionKey) core.Cap {
	if conn, ok := a.client.Conn(k.Source); ok {
		return conn.Caps
	}
	return 0
}

func (a *App) connected(k core.SessionKey) bool {
	conn, ok := a.client.Conn(k.Source)
	return ok && conn.State == client.StateConnected
}

// send delivers the composer's text.
func (a *App) send() {
	text := strings.TrimSpace(a.composer)
	if text == "" || a.sending {
		return
	}
	k := a.selected
	if !a.connected(k) {
		a.toastErr(S("conn.offline"))
		return
	}
	caps := a.capsOf(k)
	if !caps.Has(core.CapSend) {
		a.toastErr(i18n.S("composer.readonly"))
		return
	}
	// A working agent takes the reply when its turn ends, rather than having it
	// race the turn. A blocked one is waiting on a person: sending would talk
	// over the question it asked, which is the one thing this client exists to
	// make impossible to miss. Both queue.
	if s, ok := a.client.Session(k); ok &&
		(s.Status == core.StatusWorking || s.Status == core.StatusBlocked) {
		a.composer = ""
		a.saveDraft()
		a.enqueue(k, text)
		return
	}
	a.sending = true
	a.sendErr = nil
	a.composer = ""
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 60*time.Second)
		defer cancel()
		err := a.client.Send(ctx, k, text)
		a.update(func() {
			if err != nil {
				a.local.Update(k, func(s *store.SessionLocal) {
					s.Failed, s.FailErr = text, err.Error()
				})
			} else {
				a.local.Update(k, func(s *store.SessionLocal) { s.Failed, s.FailErr = "", "" })
			}
			if !a.hasSel || a.selected != k {
				return
			}
			a.sending = false
			if err != nil {
				a.sendErr = err
				if a.composer == "" {
					a.composer = text
				}
			} else {
				a.refreshTranscript()
			}
		})
	}()
}

// stopTurn interrupts the running turn.
func (a *App) stopTurn() {
	k := a.selected
	if !a.connected(k) {
		a.toastErr(S("conn.offline"))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		if err := a.client.Interrupt(ctx, k); err != nil {
			a.toastErr(err.Error())
			return
		}
		// A runtime is not obliged to push the state change back to the client
		// that asked for it, so the window applies it too: the sidebar must not
		// go on saying "working" about a turn the person just stopped.
		a.client.Apply(core.Notice{Source: k.Source, Session: k.ID, Status: core.StatusIdle})
		a.drainQueue(k)
	}()
}

// answerAsk answers a pending request.
func (a *App) answerAsk(ask core.Ask, choice string, answers map[string]string, secret string) {
	if !a.connected(core.SessionKey{Source: ask.Source, ID: ask.Session}) {
		a.toastErr(S("conn.offline"))
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 30*time.Second)
		defer cancel()
		if err := a.client.Answer(ctx, ask.Key(), choice, answers, secret); err != nil {
			a.toastErr(err.Error())
			return
		}
		a.refresh()
	}()
}

// sortedSessions is the merged list in the order the sidebar shows.
func (a *App) groups() []view.Group {
	sessions := a.client.Sessions()
	for i := range sessions {
		if conn, ok := a.client.Conn(sessions[i].Source); ok && conn.State != client.StateConnected {
			sessions[i].Status = core.StatusUnknown
		}
	}
	return view.Sidebar(sessions, a.localOf)
}

// asksOf is the open session's pending requests.
func (a *App) asksOf(k core.SessionKey) []core.Ask {
	return a.client.AsksFor(k)
}

// anyAsk reports whether anything anywhere is waiting, for the window title.
func (a *App) anyAsk() int {
	n := len(a.client.Asks())
	return n
}

// sortStable is a helper the settings list uses.
func sortSources(srcs []core.Source) []core.Source {
	out := append([]core.Source(nil), srcs...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// askField is the pointer a text field edits: the drafts live in a map, whose
// entries cannot be addressed, so the field writes through a small holder that
// puts the value back where the view reads it.
func (a *App) askField(key string) *string {
	if a.askHolders == nil {
		a.askHolders = map[string]*string{}
	}
	h, ok := a.askHolders[key]
	if !ok {
		v := a.askDrafts[key]
		h = &v
		a.askHolders[key] = h
	}
	// Keep the drafts in step after every frame.
	a.askSync = append(a.askSync[:0], key)
	return h
}

// syncAskDrafts copies the edited holders back into the drafts map.
func (a *App) syncAskDrafts() {
	for k, h := range a.askHolders {
		if h != nil {
			a.askDrafts[k] = *h
		}
	}
}

// SetWindow gives the app its window. It is separate from New because the
// window's content is the app's view, which needs the app first.
func (a *App) SetWindow(win *mygo.Window) {
	a.win = win
	a.applyLook()
}

// refresh asks the window for a frame. It is safe before the window exists and
// after it closed, which is what lets the view run in a test with no window.
// saveReading remembers where the person is in the open transcript, and
// whether they were following its end.
//
// It is what makes leaving a session and coming back land where they were
// reading, rather than at the bottom of a long conversation they had scrolled
// up from. The row is remembered by its event id, so events arriving above it
// do not move it.
func (a *App) saveReading() {
	if !a.hasSel || len(a.transcript) == 0 {
		return
	}
	first, _ := a.list.Visible()
	first = max(0, min(first, len(a.transcript)-1))
	id := a.transcript[first].ID
	// At the end means "the last event is in view". A transcript short enough
	// to fit has nothing to follow, and calling that "not following" would show
	// the jump-to-latest entry over a conversation that has nowhere to jump.
	atEnd := a.list.AtEnd()
	k := a.selected
	a.local.Update(k, func(s *store.SessionLocal) {
		s.ScrollID = id
		s.Follow = atEnd
	})
}

// restoreReading puts the transcript back where it was left.
func (a *App) restoreReading(k core.SessionKey) {
	st := a.local.Get(k)
	a.following = st.Follow || st.ScrollID == ""
	if st.Follow || st.ScrollID == "" {
		return
	}
	for i := range a.transcript {
		if a.transcript[i].ID == st.ScrollID {
			a.list.ScrollTo(i, ui.Start)
			// FollowEnd resumes naturally if the person later scrolls to the end.
			a.following = true
			return
		}
	}
	a.following = true
}

// saveDraft keeps what is typed for the open session, per source.
func (a *App) saveDraft() {
	if !a.hasSel {
		return
	}
	k := a.selected
	text := a.composer
	a.local.Update(k, func(s *store.SessionLocal) { s.Draft = text })
}

// restoreDraft brings back what was typed for the session being opened, which
// is what makes closing the window mid-reply harmless.
func (a *App) restoreDraft(k core.SessionKey) {
	a.composer = a.local.Get(k).Draft
}

func (a *App) refresh() {
	if a.win != nil {
		a.win.Update(func() {})
	}
}
