// Command roost is the roost client (M3-H2): a two-pane Asuka app that reads the
// Hermes sessions from ~/.hermes/state.db (opened read-only) and, from this
// milestone on, sends one user turn through the M1-H headless channel.
//
// Left: the sessions. Right: the selected session's transcript and, under it,
// the composer (a multi-line field, Send, Cancel). Send runs in a goroutine and
// hands its result back with ui.Post — the main thread never blocks on the
// child process, and never touches the database.
//
// Thread discipline (docs/data.md, "Both wait, so do them in a goroutine"):
// every List/Transcript/Send call runs in a goroutine and hands its result back
// with ui.Post.
package main

import (
	"context"
	"log"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/egoist/asuka/app"
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// queryTimeout bounds one List or Transcript call, so a locked database shows an
// error instead of a spinner that never ends. A Send is bounded by the adapter's
// own turn timeout (hermes.DefaultTimeout, 5 minutes), and cancelled early by
// the Cancel button.
const queryTimeout = 20 * time.Second

// The UI's words. The M3-H2 spec fixes them, because the coordinator drives the
// window with text-based automation (xdotool): changing one breaks that.
const (
	refreshLabel  = "Refresh"
	newLabel      = "New session"
	sendLabel     = "Send"
	cancelLabel   = "Cancel"
	placeholder   = "Message the agent…"
	sendingLabel  = "Sending…"
	cancelledText = "Cancelled."
	// newTitle is the transcript header while a new session is being composed.
	// It is deliberately not "New session": that is the button's text, and a
	// window with the same text twice is ambiguous to a text-driven click.
	newTitle = "New session in ~"
)

// row is one transcript line as the list holds it. Idx is the position in the
// loaded transcript: it is the list's recycling key and the fold state's key,
// so it is unique even if two events ever share a messages.id.
type row struct {
	Idx int
	Ev  proto.Event
}

// state is the app's signals. It is made once, in AppWith, because a component
// runs once: everything after that is signals.
type state struct {
	src Source

	sessions *signal.Signal[[]proto.Session]
	loading  *signal.Signal[bool]
	listErr  *signal.Signal[string]

	selected  *signal.Signal[string]
	rows      *signal.Signal[[]row]
	trLoading *signal.Signal[bool]
	trErr     *signal.Signal[string]
	open      *signal.Signal[map[int]bool] // which tool rows are unfolded

	// M3-H2: the composer and the turn it runs.
	draft    *signal.Signal[string] // the field's text; the widget owns it, we clear it
	sending  *signal.Signal[bool]   // a turn is in flight
	sendErr  *signal.Signal[string] // the turn's failure, shown above the field
	newDraft *signal.Signal[bool]   // composing a new session: no id yet

	// Main-thread-only state. The transcript is kept as events, not rows, so a
	// streamed frame can be merged into the bubble before it (MergeEvents); rows
	// are derived from it.
	evs []proto.Event
	// live is where the running turn's own events start in evs. The transcript
	// loaded before the turn is a different set of messages, so the turn's
	// streamed frames must never merge into its last bubble.
	live   int
	trList ui.Node // the transcript list, for ScrollToEnd
	cancel context.CancelFunc
	turn   int // the in-flight turn's generation: stale posts are dropped
	// turnTarget is the session the running turn belongs to ("" for a new one),
	// so its frames land in that session's view and nowhere else.
	turnTarget string
}

// App is the root component: the Hermes source, as the app runs.
func App() ui.Node { return AppWith(newSource()) }

// AppWith is App over any Source; tests pass a fake.
func AppWith(src Source) ui.Node {
	s := &state{
		src:       src,
		sessions:  signal.NewFunc([]proto.Session(nil), nil),
		loading:   signal.New(false),
		listErr:   signal.New(""),
		selected:  signal.New(""),
		rows:      signal.NewFunc([]row(nil), nil),
		trLoading: signal.New(false),
		trErr:     signal.New(""),
		open:      signal.NewFunc(map[int]bool{}, nil),
		draft:     signal.New(""),
		sending:   signal.New(false),
		sendErr:   signal.New(""),
		newDraft:  signal.New(false),
	}
	s.loadSessions()
	return ui.SafeArea(ui.Style{Grow: 1},
		ui.Row(ui.Style{Grow: 1},
			sessionsPane(s),
			divider(),
			transcriptPane(s),
		),
	)
}

func main() {
	app.RunWindow(ui.WindowOptions{
		Title:    ui.Val("roost"),
		Width:    1100,
		Height:   760,
		MinWidth: 640, MinHeight: 420,
	}, App)
}

// loadSessions refreshes the list. Manual only: no timers (M3-H1 kept; a turn
// that creates a session refreshes it too, see send).
func (s *state) loadSessions() {
	if s.loading.Peek() {
		return
	}
	s.loading.Set(true)
	s.listErr.Set("")
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		sessions, err := s.src.Sessions(ctx)
		if err == nil {
			// The M3-H1 acceptance log: how many sessions the app saw.
			log.Printf("roost: loaded %d sessions", len(sessions))
		}
		ui.Post(func() {
			s.loading.Set(false)
			if err != nil {
				s.listErr.Set(err.Error())
				return
			}
			s.sessions.Set(sessions)
		})
	}()
}

// selectSession switches to a session: clear what was on screen, then load its
// transcript.
func (s *state) selectSession(id string) {
	if id == "" {
		return
	}
	s.selected.Set(id)
	s.newDraft.Set(false)
	s.open.Set(map[int]bool{})
	s.trErr.Set("")
	s.evs = nil
	s.live = 0
	s.setRows()
	s.fetchTranscript(id)
}

// fetchTranscript loads one session's transcript in a goroutine and replaces the
// rows when it lands, then scrolls to the end. It keeps the rows already on
// screen until then (a send's live bubbles stay visible while the authoritative
// read is on its way).
func (s *state) fetchTranscript(id string) {
	s.trLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		events, err := s.src.Transcript(ctx, id)
		ui.Post(func() {
			// A second click may have landed while this one read; keep the newer
			// selection's data and drop this result.
			if s.selected.Peek() != id {
				return
			}
			s.trLoading.Set(false)
			if err != nil {
				s.trErr.Set(err.Error())
				return
			}
			s.trErr.Set("")
			s.setEvents(events)
			s.scrollToEnd()
		})
	}()
}

// setEvents replaces the transcript: session_meta boundaries dropped, runs of
// streamed prose merged into one bubble.
func (s *state) setEvents(events []proto.Event) {
	kept := make([]proto.Event, 0, len(events))
	for _, ev := range events {
		if !rui.Visible(ev) { // session_meta is a boundary marker
			continue
		}
		kept = append(kept, ev)
	}
	s.evs = rui.MergeEvents(kept)
	s.live = len(s.evs)
	s.setRows()
}

// appendLive adds one event of the running turn. It merges it into the turn's
// own run only: the bubble before that run belongs to the transcript that was
// loaded before the turn, and two assistant messages are two bubbles even when
// nothing shows between them.
func (s *state) appendLive(ev proto.Event) {
	if s.live > len(s.evs) {
		s.live = len(s.evs)
	}
	tail := rui.AppendEvent(s.evs[s.live:], ev)
	s.evs = append(s.evs[:s.live:s.live], tail...)
	s.setRows()
}

// setRows derives the list's rows from the events, keyed by position.
func (s *state) setRows() {
	rows := make([]row, 0, len(s.evs))
	for _, ev := range s.evs {
		rows = append(rows, row{Idx: len(rows), Ev: ev})
	}
	s.rows.Set(rows)
}

// scrollToEnd pins the transcript to its last row. The list is anchored at its
// bottom, so this is only needed for the case it does not cover: the reader had
// scrolled up when a turn's answer arrived.
func (s *state) scrollToEnd() {
	ui.ScrollToEnd(s.trList, true)
}

// canCompose reports whether there is somewhere to send: a selected session, or
// a new one about to be created.
//
// It reads with Get, not Peek: the composer's views call it through signal.Func,
// and only a Get subscribes them to the two signals (a Peek inside an accessor
// tracks nothing, so the composer would never re-enable).
func (s *state) canCompose() bool {
	return s.selected.Get() != "" || s.newDraft.Get()
}

// send starts one turn: the field's text to the selected session, or to a new
// session in $HOME when New session was pressed.
//
// Nothing here blocks. The field keeps its text until the turn succeeds, so a
// failure never costs the user what they typed.
func (s *state) send() {
	if s.sending.Peek() {
		return
	}
	text := strings.TrimSpace(s.draft.Peek())
	if text == "" || !s.canCompose() {
		return
	}
	req := SendRequest{SessionID: s.selected.Peek(), Text: text}
	if s.newDraft.Peek() {
		req = SendRequest{New: true, Cwd: homeDir(), Text: text}
	}

	s.turn++
	turn := s.turn
	s.turnTarget = req.SessionID
	s.sending.Set(true)
	s.sendErr.Set("")

	// The question shows at once: a turn's frames carry the answer only, and the
	// re-read that follows the turn would otherwise make the wait look empty.
	s.live = len(s.evs)
	s.appendLive(proto.Event{
		Type: proto.EventUserMessage, Role: "user", Text: text, Timestamp: time.Now(),
	})
	s.scrollToEnd()

	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	req.OnEvent = func(ev proto.SendEvent) error {
		// This runs on the sending goroutine: hand the work to the main thread.
		ui.Post(func() {
			// A cancelled turn, or one the reader has navigated away from: its
			// frames must not land in another session's transcript.
			if s.turn != turn || s.selected.Peek() != s.turnTarget {
				return
			}
			e, ok := rui.FromSendEvent(ev)
			if !ok {
				return
			}
			s.appendLive(e)
			s.scrollToEnd()
		})
		return nil
	}

	go func() {
		res, err := s.src.Send(ctx, req)
		ui.Post(func() {
			cancel()
			if s.turn != turn {
				return // cancelled: the Cancel button already said so
			}
			s.sending.Set(false)
			s.cancel = nil
			if err != nil {
				// Keep the text and the live bubbles: the user retries with the
				// same turn, not by retyping it.
				s.sendErr.Set(err.Error())
				return
			}
			s.draft.Set("")
			s.sendErr.Set("")
			// The terminal frame's text is the authoritative whole reply; it
			// corrects what the incremental frames assembled.
			s.evs = rui.CorrectLastText(s.evs, res.Text)
			s.setRows()

			id := res.SessionID
			if req.New {
				s.newDraft.Set(false)
				s.loadSessions() // the new session belongs in the list
			}
			// Follow the turn only if the reader is still on it: a click made
			// while the turn ran wins over the turn's own selection.
			if id != "" && s.selected.Peek() == s.turnTarget {
				s.selected.Set(id)
				s.fetchTranscript(id) // re-read: the source is the truth
			}
		})
	}()
}

// cancelSend aborts the in-flight turn: it cancels the context, which kills the
// child process group (internal/agent/hermes/chat.go), and drops the turn's
// queued updates so a late frame cannot land in a newer turn's transcript.
func (s *state) cancelSend() {
	if !s.sending.Peek() {
		return
	}
	s.turn++ // every post of the cancelled turn is now stale
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.sending.Set(false)
	s.sendErr.Set(cancelledText)
}

// newSession starts a draft: no session selected yet, the composer enabled, and
// the first Send creates the session in $HOME (a Hermes session exists only once
// a turn has run, so there is nothing to select before that).
func (s *state) newSession() {
	if s.sending.Peek() {
		return
	}
	s.selected.Set("")
	s.newDraft.Set(true)
	s.open.Set(map[int]bool{})
	s.trErr.Set("")
	s.sendErr.Set("")
	s.draft.Set("")
	s.evs = nil
	s.live = 0
	s.setRows()
}

// toggle folds or unfolds one tool line.
func (s *state) toggle(idx int) {
	m := maps.Clone(s.open.Peek())
	if m == nil {
		m = make(map[int]bool, 1)
	}
	m[idx] = !m[idx]
	s.open.Set(m)
}

// homeDir is where New session creates its session: the user's home, as the
// spec says, with "." as the honest fallback when the environment has none.
func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return "."
}
