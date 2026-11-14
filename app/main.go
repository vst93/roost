// Command roost is the roost client (M3-H1): a read-only two-pane Asuka app.
//
// Left: the Hermes sessions from ~/.hermes/state.db (opened read-only). Right:
// the selected session's transcript. M3-H1 has no send, approve or interrupt —
// that is M3-H2.
//
// Thread discipline (docs/data.md, "Both wait, so do them in a goroutine"):
// every List/Transcript call runs in a goroutine and hands its result back with
// ui.Post. Nothing on the main thread touches the database.
package main

import (
	"context"
	"log"
	"maps"
	"time"

	"github.com/egoist/asuka/app"
	"github.com/egoist/asuka/signal"
	"github.com/egoist/asuka/ui"

	"github.com/vst93/roost/internal/proto"
	rui "github.com/vst93/roost/internal/ui"
)

// queryTimeout bounds one List or Transcript call, so a locked database shows an
// error instead of a spinner that never ends.
const queryTimeout = 20 * time.Second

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

// loadSessions refreshes the list. Manual only in M3-H1: no timers.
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

// selectSession loads one session's transcript, in a goroutine.
func (s *state) selectSession(id string) {
	if id == "" {
		return
	}
	s.selected.Set(id)
	s.rows.Set(nil)
	s.open.Set(map[int]bool{})
	s.trErr.Set("")
	s.trLoading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
		defer cancel()
		events, err := s.src.Transcript(ctx, id)
		ui.Post(func() {
			// A second click may have landed while this one read; keep the
			// newer selection's data and drop this result.
			if s.selected.Peek() != id {
				return
			}
			s.trLoading.Set(false)
			if err != nil {
				s.trErr.Set(err.Error())
				return
			}
			rows := make([]row, 0, len(events))
			for _, ev := range events {
				if !rui.Visible(ev) { // session_meta is a boundary marker
					continue
				}
				rows = append(rows, row{Idx: len(rows), Ev: ev})
			}
			s.rows.Set(rows)
		})
	}()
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
