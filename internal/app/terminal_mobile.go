package app

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// Mobile platforms cannot load the desktop's Ghostty library, so the terminal
// page runs a pure-Go VT emulator and paints its real cell grid. It is the
// terminal itself: tapping the page focuses it, the soft keyboard types into
// the emulator's input stream, and the size reports real cols/rows to the
// remote pane so programs re-render for the phone instead of being squeezed.

const (
	// The phone terminal has to stay usable on a narrow screen, so its font can
	// go smaller than the desktop's and its cells pack tighter. Six DIPs is
	// about the smallest monospace glyph that still reads on a phone; the
	// tighter line box turns the saved height into more terminal rows.
	mobileTermMinFont    = 6
	mobileTermMaxFont    = 24
	mobileTermLineHeight = 1.2
)

type mobileMetrics struct {
	font            ui.Font
	cellW, cellH    float32
	ascent, descent float32
}

type mobileResizeTarget struct {
	cols, rows, cellW, cellH int
}

type mobileGlyphKey struct {
	text   string
	family string
	size   float32
	weight int
	italic bool
}

var mobileMonoOnce sync.Once
var mobileMonoSelected string

func mobileMonospaceFamilyPick() string {
	candidates := []string{
		"DejaVu Sans Mono", "Liberation Mono", "Noto Sans Mono", "Menlo", "SF Mono",
		"Droid Sans Mono", "Roboto Mono", "Consolas", "Courier New", "monospace",
	}
	for _, fam := range candidates {
		f := ui.Font{Family: fam, Size: 13}
		m, i := ui.Shape("M", f), ui.Shape("i", f)
		if len(m) == 0 || len(i) == 0 {
			continue
		}
		if m[0].Advance > 0 && math.Abs(float64(m[0].Advance-i[0].Advance)) < 0.01 {
			return fam
		}
	}
	return MonoCode
}

func mobileMonoFamily() string {
	mobileMonoOnce.Do(func() { mobileMonoSelected = mobileMonospaceFamilyPick() })
	return mobileMonoSelected
}

func mobileTermFontSize(size float32) float32 {
	if size == 0 {
		return FontCode
	}
	if size < mobileTermMinFont {
		return mobileTermMinFont
	}
	if size > mobileTermMaxFont {
		return mobileTermMaxFont
	}
	return size
}

func mobileMetricsFor(size float32) mobileMetrics {
	size = mobileTermFontSize(size)
	font := ui.Font{Family: mobileMonoFamily(), Size: size}
	m := font.Metrics()
	h := m.Ascent + m.Descent + m.LineGap
	if minH := size * mobileTermLineHeight; h < minH {
		h = minH
	}
	// A cell is exactly one glyph advance wide and one line high. Rounding the
	// cell up to an integer DIP threw away most of a narrow column (at 10 DIP
	// a 6-DIP advance became 7), which is what kept the phone grid around 40
	// columns. Fractional grid geometry is fine here: the painter already works
	// in floats and only the resize report rounds the cell size to whole DIPs.
	cellH := roundMobileMetric(h)
	adv := size * .6
	if g := ui.Shape("M", font); len(g) > 0 && g[0].Advance > 0 {
		adv = g[0].Advance
	}
	cellW := roundMobileMetric(adv)
	ascent := m.Ascent
	if descent := cellH - ascent; descent < m.Descent {
		ascent = cellH - m.Descent
	}
	return mobileMetrics{font: font, cellW: cellW, cellH: cellH, ascent: ascent, descent: m.Descent}
}

// roundMobileMetric keeps a fractional cell metric stable without letting
// float noise accumulate in the painted grid.
func roundMobileMetric(v float32) float32 {
	return float32(math.Round(float64(v)*100)) / 100
}

func mobilePaddingClamp(v, def float32) float32 {
	if v < 0 {
		return def
	}
	if v > 40 {
		return 40
	}
	return v
}

func mobileColor(c color.Color, fallback style.Color) style.Color {
	if c == nil {
		return fallback
	}
	r, g, b, a := c.RGBA()
	if a == 0 {
		return style.Transparent
	}
	return style.RGBA(uint8(r>>8), uint8(g>>8), uint8(b>>8), float32(a)/65535)
}

// mobileTerminal owns one pane's VT emulator and paints its grid.
type mobileTerminal struct {
	app  *App
	cl   *client.Client
	t    *termPane
	key  core.SessionKey
	pane core.Session

	emu   *vt.Emulator
	emuMu sync.Mutex

	mu             sync.Mutex
	cols, rows     int
	metrics        mobileMetrics
	pal            Palette
	fontSize       float32
	cursorStyle    string
	copyOnSelect   bool
	padX, padY     float32
	boundsW        float32
	boundsH        float32
	grid           ui.Element
	lastScreen     adapter.Screen
	ready, focused bool
	painted        bool
	preedit        string
	caret          ui.Rect
	cursorCol      int
	cursorRow      int
	glyphCache     map[mobileGlyphKey][]ui.Glyph
	paintCells     []uv.Cell

	// programCursorStyle is zero until the program sends DECSCUSR, then
	// stores vt.CursorStyle+1 so the zero value means "use the setting".
	programCursorStyle atomic.Int32
	programBlink       atomic.Bool

	live         atomic.Bool
	closed       atomic.Bool
	canResize    atomic.Bool
	rawInput     bool
	keyInput     bool
	pointerInput bool

	out         chan []byte
	outOnce     sync.Once
	pointerOut  chan adapter.PointerEvent
	pointerOnce sync.Once
	done        chan struct{}
	wg          sync.WaitGroup

	// Touch scrolling and double-tap keyboard toggle state (UI thread only,
	// guarded by mu for reads from paint/test helpers).
	pixelScroll       float32
	scrollOffset      int
	dragActive        bool
	dragScrolling     bool
	dragHorizontal    bool
	dragStartX        float32
	dragStartY        float32
	dragLastX         float32
	dragLastY         float32
	dragSuppressClick bool
	lastTapAt         time.Time
	lastTapFromHidden bool
	justFocused       bool
	focusGainedAt     time.Time
	pressFromHidden   bool
	tapArm            *ui.Signal[bool]
	tapSeq            uint64
	// sizeSig carries the rendered cols×rows as a string for the phone's
	// display sheet, so the resolution readout follows a font or padding
	// change without waiting for an unrelated revision.
	sizeSig *ui.Signal[string]

	// Long-press text selection on the phone grid. A hold arms selection;
	// dragging then extends the range cell by cell, and lifting copies it when
	// copy-on-select is on. Guarded by mu like the drag state above.
	selecting    bool
	selectShown  bool
	selectAnchor cell
	selectCursor cell
	dragged      bool
	// selSig shows the floating Copy button when a selection was made with
	// copy-on-select off: the text stays selected until the person copies it.
	selSig *ui.Signal[bool]
	// longPressArmed is set while a press is held short of the long-press
	// delay: moving past the slop or lifting first cancels it.
	longPressArmed  bool
	longPressCancel func()

	// Sticky modifiers from the phone key dock: armed once for the next key
	// or text, or locked by long press until tapped off again. modSig bumps
	// so the dock's modifier keys repaint their active look.
	stickyMods   ui.Modifiers
	stickyLocked ui.Modifiers
	modSig       *ui.Signal[uint64]
	// tapCell is the grid cell the current press landed on, for a click report
	// when the finger lifts without scrolling or selecting.
	tapCell cell

	resizeMu        sync.Mutex
	resizeBusy      bool
	resizePending   *mobileResizeTarget
	resizeLast      *mobileResizeTarget
	resizeRetryAt   time.Time
	resizeFails     int
	lastResizeToast time.Time

	repaintQueued atomic.Bool
}

func (a *App) newMobileTerminal(t *termPane) *mobileTerminal {
	st := a.settings.Get()
	s := &mobileTerminal{
		app: a, cl: a.client, t: t, key: t.key, pane: t.pane,
		cols: 40, rows: 20,
		pal: a.pal, fontSize: mobileTermFontSize(st.TerminalFontSize), cursorStyle: st.TerminalCursor,
		copyOnSelect: st.TerminalCopyOnSelect,
		padX:         mobilePaddingClamp(st.TerminalPaddingX, 16), padY: mobilePaddingClamp(st.TerminalPaddingY, 12),
		glyphCache: map[mobileGlyphKey][]ui.Glyph{},
		tapArm:     ui.NewSignal(false),
		sizeSig:    ui.NewSignal(""),
		selSig:     ui.NewSignal(false),
		modSig:     ui.NewSignal(uint64(0)),
		done:       make(chan struct{}),
	}
	s.metrics = mobileMetricsFor(s.fontSize)
	s.emu = vt.NewEmulator(s.cols, s.rows)
	s.emu.SetCallbacks(vt.Callbacks{
		CursorStyle: func(style vt.CursorStyle, blink bool) {
			s.programCursorStyle.Store(int32(style) + 1)
			s.programBlink.Store(blink)
		},
	})
	s.lastScreen = adapter.Screen{}
	s.emuMu.Lock()
	s.emu.Write(snapshotVT(s.lastScreen, t.screen, 0))
	s.lastScreen = t.screen
	s.emuMu.Unlock()

	if conn, ok := a.client.Conn(t.key.Source); ok {
		_, raw := conn.Adapter.(adapter.TerminalByteSender)
		_, keys := conn.Adapter.(adapter.TerminalKeys)
		_, pointer := conn.Adapter.(adapter.TerminalPointer)
		_, resizer := conn.Adapter.(adapter.TerminalResizer)
		_, output := conn.Adapter.(adapter.TerminalOutputSink)
		s.rawInput, s.keyInput, s.pointerInput = raw, keys, pointer
		s.canResize.Store(resizer && conn.Caps.Has(core.CapTerminal))
		if output && conn.Caps.Has(core.CapTerminal) {
			s.cl.SetTerminalOutput(t.pane, func(frame []byte) {
				if s.closed.Load() {
					return
				}
				s.mu.Lock()
				s.emuMu.Lock()
				s.emu.Write(frame)
				s.emuMu.Unlock()
				s.mu.Unlock()
				wasLive := s.live.Swap(true)
				if !wasLive {
					a.update(func() {
						if a.termLive(t) && t.mobile == s {
							a.refresh()
						}
					})
				}
				s.scheduleRepaint()
			}, func(err error) {
				if s.closed.Load() {
					return
				}
				s.live.Store(false)
				a.update(func() {
					if !a.termLive(t) || t.mobile != s {
						return
					}
					if !t.readAt.IsZero() {
						t.snapshotCached = true
					}
					t.controlLost = true
					s.reconnectControl()
					a.restartTerminalPaneRead(t)
					a.refresh()
				})
			})
		}
	}
	s.wg.Add(1)
	go s.readInputLoop()
	return s
}

func (s *mobileTerminal) readInputLoop() {
	defer s.wg.Done()
	buf := make([]byte, 2048)
	for {
		n, err := s.emu.Read(buf)
		if err != nil {
			return
		}
		if n > 0 {
			s.enqueue(append([]byte(nil), buf[:n]...))
		}
	}
}

func (s *mobileTerminal) enqueue(data []byte) {
	if len(data) == 0 || s.closed.Load() {
		return
	}
	s.outOnce.Do(func() {
		s.out = make(chan []byte, 64)
		go s.writeLoop()
	})
	select {
	case s.out <- data:
	default:
		// The link is behind. Dropping input is better than freezing the
		// window; the terminal's own echo is what shows the loss.
	}
}

func (s *mobileTerminal) writeLoop() {
	for {
		select {
		case <-s.done:
			return
		case data := <-s.out:
			if s.closed.Load() {
				return
			}
			if s.rawInput {
				s.sendRaw(data)
			} else if s.keyInput {
				s.sendSemantic(data)
			}
		}
	}
}

// pointerLoop forwards touch scrolls and taps as structured pointer reports,
// in order and off the UI thread, so the runtime can scroll its own scrollback
// or the program's mouse-mode view, and a full-screen program gets its click.
func (s *mobileTerminal) pointerLoop() {
	for {
		select {
		case <-s.done:
			return
		case ev := <-s.pointerOut:
			if s.closed.Load() || s.cl == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := s.cl.SendTerminalPointer(ctx, s.pane, ev)
			cancel()
			if err != nil && !s.closed.Load() {
				s.reportInputError(err)
			}
		}
	}
}

// sendPointer queues one pointer event for the writer goroutine. Reports stay
// in the order the finger made them; a burst that fills the queue drops the
// newest event rather than blocking the UI thread.
func (s *mobileTerminal) sendPointer(ev adapter.PointerEvent) {
	if !s.pointerInput || s.closed.Load() {
		return
	}
	s.pointerOnce.Do(func() {
		s.pointerOut = make(chan adapter.PointerEvent, 64)
		go s.pointerLoop()
	})
	select {
	case s.pointerOut <- ev:
	default:
	}
}

func absMobileInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// scrollRows applies a signed row delta: positive scrolls toward newer content
// (down), negative toward history (up).
func (s *mobileTerminal) scrollRows(rows int) {
	if rows == 0 || s.closed.Load() {
		return
	}
	if s.pointerInput {
		ev := adapter.PointerEvent{Lines: max(absMobileInt(rows), 1), Column: 1, Row: 1}
		if rows < 0 {
			ev.Kind = adapter.PointerScrollUp
		} else {
			ev.Kind = adapter.PointerScrollDown
		}
		s.sendPointer(ev)
		return
	}
	// Fallback for a runtime without structured pointer events: scroll the
	// emulator's own scrollback when there is one.
	s.mu.Lock()
	s.scrollOffset -= rows
	if s.scrollOffset < 0 {
		s.scrollOffset = 0
	}
	s.mu.Unlock()
	if s.grid.Valid() {
		s.grid.Repaint()
	}
}

// scrollPixels converts a DIP delta into whole rows, keeping the remainder so
// a slow drag accumulates smoothly.
func (s *mobileTerminal) scrollPixels(delta float32) bool {
	if delta == 0 || s.closed.Load() {
		return false
	}
	s.mu.Lock()
	cellH := s.metrics.cellH
	if cellH <= 0 {
		s.mu.Unlock()
		return false
	}
	s.pixelScroll += delta
	rows := int(s.pixelScroll / cellH)
	if rows != 0 {
		s.pixelScroll -= float32(rows) * cellH
	}
	s.mu.Unlock()
	if rows != 0 {
		s.scrollRows(rows)
	}
	return true
}

// pointer handles the terminal's touch drag and scroll gestures. The grid is
// the only scrollable thing on the page, so a vertical drag scrolls the pane
// instead of selecting text, and does not click when it lifts.
func (s *mobileTerminal) pointer(ev ui.PointerEvent) {
	if s == nil || s.closed.Load() {
		return
	}
	hideFocus := false
	swipe := 0
	click := false
	var tap cell
	s.mu.Lock()
	switch ev.Kind {
	case ui.PointerPress:
		if ev.Button != 0 {
			s.mu.Unlock()
			return
		}
		s.dragActive = true
		s.dragScrolling = false
		s.dragHorizontal = false
		s.dragStartX, s.dragStartY, s.dragLastX, s.dragLastY = ev.X, ev.Y, ev.X, ev.Y
		s.dragSuppressClick = false
		s.selecting = false
		s.selectShown = false
		s.dragged = false
		s.tapCell = s.cellAtLocked(ev.X, ev.Y)
		s.armLongPressLocked(ev.X, ev.Y)
		// The engine focuses a text client as the finger lands; defer that
		// focus for a touch until the tap is confirmed, so a scroll drag does
		// not raise the keyboard.
		now := time.Now()
		if c := ui.Current(); c != nil {
			now = c.Now()
		}
		s.pressFromHidden = s.justFocused && now.Sub(s.focusGainedAt) <= 80*time.Millisecond
		s.justFocused = false
		// A terminal on a phone only raises the keyboard on a double tap.
		// The engine focuses a text client as the finger lands; undo that
		// automatic focus so a single tap (or a drag) never shows the keyboard.
		hideFocus = s.pressFromHidden
	case ui.PointerMove:
		if !s.dragActive {
			s.mu.Unlock()
			return
		}
		if s.selecting {
			// Extend the selection to the cell under the finger.
			s.selectCursor = s.cellAtLocked(ev.X, ev.Y)
			s.dragSuppressClick = true
			s.mu.Unlock()
			s.repaintGrid()
			return
		}
		if s.longPressArmed && absF32(ev.X-s.dragStartX) < 10 && absF32(ev.Y-s.dragStartY) < 10 {
			s.mu.Unlock()
			return
		}
		dx, dy := ev.X-s.dragStartX, ev.Y-s.dragStartY
		if !s.dragScrolling && !s.dragHorizontal {
			if absF32(dy) > 6 && absF32(dy) > absF32(dx) {
				s.dragScrolling = true
				s.dragSuppressClick = true
				s.cancelLongPressLocked()
				s.tapArm.Set(false)
				// The second press of a would-be double tap may have focused
				// the client before the drag revealed itself; drop that focus
				// so scrolling never raises the keyboard.
				if s.justFocused {
					s.justFocused = false
					s.mu.Unlock()
					if c := ui.Current(); c != nil {
						c.ClearFocus()
					}
					return
				}
			} else if absF32(dx) > 12 && absF32(dx) > absF32(dy) {
				// A horizontal drag is the phone deck's pane switch gesture;
				// it never scrolls the terminal.
				s.dragHorizontal = true
				s.dragSuppressClick = true
				s.cancelLongPressLocked()
				s.tapArm.Set(false)
			} else {
				s.mu.Unlock()
				return
			}
		}
		if s.dragHorizontal {
			s.dragLastX = ev.X
			s.mu.Unlock()
			return
		}
		delta := s.dragLastY - ev.Y
		s.dragLastY = ev.Y
		s.mu.Unlock()
		s.scrollPixels(delta)
		return
	case ui.PointerRelease, ui.PointerCancel:
		if s.selecting {
			anchor, cursor := s.selectAnchor, s.selectCursor
			s.selecting = false
			s.dragActive, s.dragScrolling, s.dragHorizontal = false, false, false
			s.dragSuppressClick = true
			s.tapSeq++
			s.cancelLongPressLocked()
			text := s.selectionTextLocked(anchor, cursor)
			copyOnSelect := s.copyOnSelect
			s.mu.Unlock()
			s.repaintGrid()
			if copyOnSelect {
				s.clearSelection()
				if app := s.app; app != nil {
					app.update(func() { _ = app.copyTerminalText(text) })
				}
			} else if text != "" {
				s.selSig.Set(true)
			} else {
				s.clearSelection()
			}
			return
		}
		s.cancelLongPressLocked()
		if s.dragScrolling && ev.Kind == ui.PointerRelease {
			s.dragSuppressClick = true
		}
		if s.dragHorizontal && ev.Kind == ui.PointerRelease {
			travel := s.dragLastX - s.dragStartX
			if travel <= -44 {
				swipe = 1
			} else if travel >= 44 {
				swipe = -1
			}
		}
		click = ev.Kind == ui.PointerRelease && !s.dragScrolling && !s.dragHorizontal && !s.dragSuppressClick
		tap = s.tapCell
		s.dragActive, s.dragScrolling, s.dragHorizontal = false, false, false
	}
	s.mu.Unlock()
	if click {
		col, row := tap.col+1, tap.row+1
		s.sendPointer(adapter.PointerEvent{Kind: adapter.PointerDown, Button: adapter.PointerLeft, Column: col, Row: row})
		s.sendPointer(adapter.PointerEvent{Kind: adapter.PointerUp, Button: adapter.PointerLeft, Column: col, Row: row})
	}
	if hideFocus {
		if c := ui.Current(); c != nil {
			c.ClearFocus()
		}
	}
	if swipe != 0 && s.app != nil {
		s.app.switchMobileTerminalPane(swipe)
	}
}

func absF32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// click selects the pane on a single tap and toggles the soft keyboard only
// on a double tap. A single tap must never raise the keyboard on a phone:
// touches on the terminal are also how the page is read and scrolled, so the
// keyboard is reserved for an explicit double tap. A double tap with the
// keyboard hidden focuses the grid; one with it shown dismisses it.
func (s *mobileTerminal) click(t *termPane, box ui.Element) {
	if s == nil || s.closed.Load() {
		return
	}
	s.mu.Lock()
	if s.dragSuppressClick {
		s.dragSuppressClick = false
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	var now time.Time
	if c := ui.Current(); c != nil {
		now = c.Now()
	} else {
		now = time.Now()
	}
	s.mu.Lock()
	doubleTap := !s.lastTapAt.IsZero() && now.Sub(s.lastTapAt) <= 350*time.Millisecond
	fromHidden := s.lastTapFromHidden
	s.pressFromHidden = false
	s.justFocused = false
	focused := s.focused
	if doubleTap {
		s.lastTapAt = time.Time{}
		s.lastTapFromHidden = false
		s.tapSeq++
	} else {
		s.lastTapAt = now
		s.lastTapFromHidden = !focused
	}
	s.mu.Unlock()
	if doubleTap {
		s.tapArm.Set(false)
		if fromHidden {
			// The double tap began with the keyboard hidden: show it.
			if !box.Focused() {
				box.Focus()
			}
		} else if focused {
			if c := ui.Current(); c != nil {
				c.ClearFocus()
			} else if s.app != nil {
				s.app.clearFocusOnPhone()
			}
		}
		s.mu.Lock()
		s.justFocused = false
		s.pressFromHidden = false
		s.mu.Unlock()
		return
	}
	if focused {
		// Open keyboard: a single tap leaves it alone and asks for nothing.
		s.tapArm.Set(false)
		return
	}
	// Hidden keyboard: a single tap may pick which pane is active, and it
	// arms the next press within the double-tap window to focus the client
	// and ask for the keyboard. The arm expires so an unrelated later tap
	// starts over.
	if t != nil && s.app != nil && s.app.term != t {
		s.app.focusTermPane(t)
	}
	s.mu.Lock()
	s.tapSeq++
	seq := s.tapSeq
	s.mu.Unlock()
	s.tapArm.Set(true)
	if c := ui.Current(); c != nil {
		c.After(350*time.Millisecond, func() {
			s.mu.Lock()
			same := s.tapSeq == seq
			s.mu.Unlock()
			if same {
				s.tapArm.Set(false)
			}
		})
	}
}

func (s *mobileTerminal) sendRaw(data []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	err := s.cl.SendTerminalBytes(ctx, s.pane, data)
	cancel()
	s.reportInputError(err)
}

func (s *mobileTerminal) sendSemantic(data []byte) {
	events := mobileSemanticEvents(data)
	for _, ev := range events {
		if s.closed.Load() {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := s.cl.SendTerminalKeys(ctx, s.pane, ev.text, ev.keys...)
		cancel()
		if err != nil {
			s.reportInputError(err)
			return
		}
	}
}

func (s *mobileTerminal) reportInputError(err error) {
	if err == nil || s.closed.Load() {
		return
	}
	s.app.update(func() {
		if s.app.termLive(s.t) && s.t.mobile == s {
			s.t.keyErr = err
			s.app.refresh()
		}
	})
}

type mobileSemanticEvent struct {
	text string
	keys []string
}

var mobileByteKeys = map[string]string{
	"\r": "Enter", "\n": "Enter", "\x7f": "backspace", "\x08": "backspace",
	"\t": "tab", "\x1b": "esc", "\x1b[Z": "shift+tab",
	"\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left",
	"\x1bOA": "up", "\x1bOB": "down", "\x1bOC": "right", "\x1bOD": "left",
	"\x1b[H": "home", "\x1b[F": "end", "\x1bOH": "home", "\x1bOF": "end",
	"\x1b[2~": "insert", "\x1b[3~": "delete",
	"\x1b[5~": "pageup", "\x1b[6~": "pagedown",
	"\x1bOP": "f1", "\x1bOQ": "f2", "\x1bOR": "f3", "\x1bOS": "f4",
	"\x1b[15~": "f5", "\x1b[17~": "f6", "\x1b[18~": "f7", "\x1b[19~": "f8",
	"\x1b[20~": "f9", "\x1b[21~": "f10", "\x1b[23~": "f11", "\x1b[24~": "f12",
}

// mobileSemanticEvents converts raw terminal input into the semantic key calls
// of a runtime that has no raw byte transport.
func mobileSemanticEvents(data []byte) []mobileSemanticEvent {
	var out []mobileSemanticEvent
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			out = append(out, mobileSemanticEvent{text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(data); {
		rest := string(data[i:])
		matched := ""
		key := ""
		for seq, name := range mobileByteKeys {
			if strings.HasPrefix(rest, seq) && len(seq) > len(matched) {
				matched, key = seq, name
			}
		}
		if matched != "" {
			flush()
			out = append(out, mobileSemanticEvent{keys: []string{key}})
			i += len(matched)
			continue
		}
		b := data[i]
		if b < 0x20 || b == 0x7f {
			flush()
			if b >= 1 && b <= 26 {
				out = append(out, mobileSemanticEvent{keys: []string{"ctrl+" + string(rune('a'+b-1))}})
			}
			i++
			continue
		}
		r, size := rune(b), 1
		if b >= 0x80 {
			// Let the terminal's UTF-8 decoding pass valid text through;
			// invalid bytes are dropped rather than sent as garbage.
			r, size = decodeMobileRune(data[i:])
			if r == unicode.ReplacementChar && size == 1 {
				i++
				continue
			}
		}
		text.WriteRune(r)
		i += size
	}
	flush()
	return out
}

func decodeMobileRune(b []byte) (rune, int) {
	for n := 2; n <= 4 && n <= len(b); n++ {
		var rr rune
		ok := true
		for j := 0; j < n; j++ {
			if b[j]&0xc0 != 0x80 {
				ok = false
				break
			}
			if j == 0 {
				rr = rune(b[j]) << (6 * uint(n-1))
			} else {
				rr |= rune(b[j]&0x3f) << (6 * uint(n-1-j))
			}
		}
		if ok && (n == 2 || (rr >= 0x800 && n == 3) || (rr >= 0x10000 && n == 4)) {
			// Validate by round-tripping through strings.
			if s := strings.ToValidUTF8(string(b[:n]), ""); len(s) == n {
				for _, v := range s {
					return v, n
				}
			}
		}
	}
	return unicode.ReplacementChar, 1
}

func (s *mobileTerminal) keyDown(ev ui.KeyEvent) bool {
	if s.closed.Load() {
		return false
	}
	sticky := s.takeSticky()
	ev.Mods |= sticky
	key, ok := mobileUVKey(ev)
	if !ok {
		return false
	}
	s.emuMu.Lock()
	s.emu.SendKey(uv.KeyPressEvent(key))
	s.emuMu.Unlock()
	return true
}

// toggleSticky arms or locks a modifier from the phone key dock. A tap arms
// it for the next key or typed character; a long press locks it until it is
// tapped off again, so a run of combinations keeps the modifier.
func (s *mobileTerminal) toggleSticky(mod ui.Modifiers, lock bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if lock {
		if s.stickyLocked&mod != 0 {
			s.stickyLocked &^= mod
			s.stickyMods &^= mod
		} else {
			s.stickyLocked |= mod
			s.stickyMods |= mod
		}
	} else if s.stickyLocked&mod != 0 {
		// A tap on a locked modifier releases it.
		s.stickyLocked &^= mod
		s.stickyMods &^= mod
	} else if s.stickyMods&mod != 0 {
		s.stickyMods &^= mod
	} else {
		s.stickyMods |= mod
	}
	s.mu.Unlock()
	s.bumpMods()
}

// stickyActive reports whether a modifier is armed or locked.
func (s *mobileTerminal) stickyActive(mod ui.Modifiers) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stickyMods&mod != 0
}

// stickyLockedOn reports whether a modifier stays on until tapped off.
func (s *mobileTerminal) stickyLockedOn(mod ui.Modifiers) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stickyLocked&mod != 0
}

// takeSticky returns the armed modifiers and releases the one-shot ones.
func (s *mobileTerminal) takeSticky() ui.Modifiers {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	mods := s.stickyMods
	oneShot := s.stickyMods &^ s.stickyLocked
	s.stickyMods = s.stickyLocked
	s.mu.Unlock()
	if oneShot != 0 {
		s.bumpMods()
	}
	return mods
}

func (s *mobileTerminal) bumpMods() {
	if s.modSig != nil {
		s.modSig.Set(s.modSig.Peek() + 1)
	}
}

func (s *mobileTerminal) KeyReleased(ev ui.KeyEvent) bool {
	return false
}

func mobileUVMods(mods ui.Modifiers) uv.KeyMod {
	mod := uv.KeyMod(0)
	if mods&ui.Shift != 0 {
		mod |= uv.ModShift
	}
	if mods&ui.Ctrl != 0 {
		mod |= uv.ModCtrl
	}
	if mods&ui.Alt != 0 {
		mod |= uv.ModAlt
	}
	if mods&ui.Super != 0 {
		mod |= uv.ModSuper
	}
	return mod
}

func mobileUVKey(ev ui.KeyEvent) (uv.Key, bool) {
	mod := mobileUVMods(ev.Mods)
	k := uv.Key{Mod: mod}
	switch ev.Key {
	case ui.KeyEnter:
		k.Code = uv.KeyEnter
	case ui.KeyEscape:
		k.Code = uv.KeyEscape
	case ui.KeyBackspace:
		k.Code = uv.KeyBackspace
	case ui.KeyTab:
		k.Code = uv.KeyTab
	case ui.KeyDelete:
		k.Code = uv.KeyDelete
	case ui.KeyInsert:
		k.Code = uv.KeyInsert
	case ui.KeyHome:
		k.Code = uv.KeyHome
	case ui.KeyEnd:
		k.Code = uv.KeyEnd
	case ui.KeyPageUp:
		k.Code = uv.KeyPgUp
	case ui.KeyPageDown:
		k.Code = uv.KeyPgDown
	case ui.KeyLeft:
		k.Code = uv.KeyLeft
	case ui.KeyRight:
		k.Code = uv.KeyRight
	case ui.KeyUp:
		k.Code = uv.KeyUp
	case ui.KeyDown:
		k.Code = uv.KeyDown
	case ui.KeySpace:
		if mod&(uv.ModCtrl|uv.ModAlt|uv.ModSuper) == 0 {
			return uv.Key{}, false
		}
		k.Code = uv.KeySpace
	case ui.KeyF1, ui.KeyF2, ui.KeyF3, ui.KeyF4, ui.KeyF5, ui.KeyF6,
		ui.KeyF7, ui.KeyF8, ui.KeyF9, ui.KeyF10, ui.KeyF11, ui.KeyF12:
		k.Code = uv.KeyF1 + rune(ev.Key-ui.KeyF1)
	default:
		if ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ {
			if mod&(uv.ModCtrl|uv.ModAlt|uv.ModSuper) == 0 {
				// Printable keys type through the input method, as a native
				// terminal's text input does, not as key sequences.
				return uv.Key{}, false
			}
			k.Code = rune('a' + int(ev.Key-ui.KeyA))
		} else if ev.Key >= ui.Key0 && ev.Key <= ui.Key9 {
			if mod&(uv.ModCtrl|uv.ModAlt|uv.ModSuper) == 0 {
				return uv.Key{}, false
			}
			k.Code = rune('0' + int(ev.Key-ui.Key0))
		} else {
			return uv.Key{}, false
		}
	}
	return k, true
}

// TextClient: the soft keyboard and input method type straight into the pane.
func (s *mobileTerminal) InsertText(text string, replace bool, from, to int) {
	if s.closed.Load() || text == "" {
		return
	}
	mods := s.takeSticky()
	s.mu.Lock()
	s.preedit = ""
	s.mu.Unlock()
	s.emuMu.Lock()
	rs := []rune(text)
	switch {
	case len(rs) == 1 && mods&(ui.Ctrl|ui.Alt|ui.Super) != 0:
		// A sticky modifier combines with the character the soft keyboard
		// typed: Ctrl+C, Alt+b, and so on.
		s.emu.SendKey(uv.KeyPressEvent(uv.Key{Code: unicode.ToLower(rs[0]), Mod: mobileUVMods(mods)}))
	case mods&ui.Shift != 0 && !strings.ContainsAny(text, "\r\n"):
		s.emu.SendText(strings.ToUpper(text))
	case strings.ContainsAny(text, "\r\n"):
		s.emu.Paste(text)
	default:
		s.emu.SendText(text)
	}
	s.emuMu.Unlock()
	if mods&ui.Shift != 0 && len(rs) == 1 && !strings.ContainsAny(text, "\r\n") {
		s.scheduleRepaint()
		return
	}
	s.scheduleRepaint()
}

func (s *mobileTerminal) Compose(text string, caret int, replace bool, from, to int) {
	s.mu.Lock()
	s.preedit = text
	s.mu.Unlock()
	s.scheduleRepaint()
}

func (s *mobileTerminal) EndComposition() {
	s.mu.Lock()
	s.preedit = ""
	s.mu.Unlock()
	s.scheduleRepaint()
}

func (s *mobileTerminal) RefusesComposition() bool { return false }

func (s *mobileTerminal) TextInputState() ui.TextInputState {
	s.mu.Lock()
	caret := s.caret
	s.mu.Unlock()
	return ui.TextInputState{Caret: caret}
}

// longPressDelay is how long a finger rests on the grid before text selection
// begins, matching the platform convention.
const longPressDelay = 420 * time.Millisecond

func (s *mobileTerminal) armLongPressLocked(x, y float32) {
	s.cancelLongPressLocked()
	s.longPressArmed = true
	anchor := s.cellAtLocked(x, y)
	var seq uint64
	s.tapSeq++
	seq = s.tapSeq
	c := ui.Current()
	if c == nil {
		s.longPressArmed = false
		return
	}
	s.longPressCancel = c.After(longPressDelay, func() {
		s.mu.Lock()
		if seq != s.tapSeq || !s.longPressArmed || s.closed.Load() || !s.dragActive {
			s.mu.Unlock()
			return
		}
		s.longPressArmed = false
		s.selecting = true
		s.selectShown = true
		s.selectAnchor, s.selectCursor = anchor, anchor
		s.dragSuppressClick = true
		s.tapArm.Set(false)
		s.mu.Unlock()
		s.repaintGrid()
		if s.app != nil {
			s.app.impactHaptic()
		}
	})
}

func (s *mobileTerminal) cancelLongPressLocked() {
	s.longPressArmed = false
	if s.longPressCancel != nil {
		s.longPressCancel()
		s.longPressCancel = nil
	}
}

// cellAtLocked maps a pointer position inside the grid's bounds to a screen
// cell. Before the first paint the metrics are zero and the origin is assumed
// to be the pointer, which selects the first cell.
func (s *mobileTerminal) cellAtLocked(x, y float32) cell {
	if s.metrics.cellW <= 0 || s.metrics.cellH <= 0 || s.cols <= 0 || s.rows <= 0 {
		return cell{}
	}
	col := int((x - s.padX) / s.metrics.cellW)
	row := int((y - s.padY) / s.metrics.cellH)
	return cell{row: min(max(row, 0), s.rows-1), col: min(max(col, 0), s.cols-1)}
}

// selectionTextLocked reads the characters between two cells of the visible
// grid, in reading order regardless of which end the finger finished at.
func (s *mobileTerminal) selectionTextLocked(anchor, cursor cell) string {
	a, c := anchor, cursor
	if a.row > c.row || (a.row == c.row && a.col > c.col) {
		a, c = c, a
	}
	s.emuMu.Lock()
	defer s.emuMu.Unlock()
	sbLen := s.emu.ScrollbackLen()
	top := max(0, sbLen-s.scrollOffset)
	var b strings.Builder
	for row := a.row; row <= c.row; row++ {
		from, to := 0, s.cols-1
		if row == a.row {
			from = a.col
		}
		if row == c.row {
			to = c.col
		}
		var line strings.Builder
		for col := from; col <= to; col++ {
			gy := top + row
			var cl *uv.Cell
			if gy < sbLen {
				cl = s.emu.ScrollbackCellAt(col, gy)
			} else {
				cl = s.emu.CellAt(col, gy-sbLen)
			}
			if cl != nil && cl.Width != 0 {
				line.WriteString(cl.Content)
			} else if cl != nil && cl.Width == 0 {
				continue
			} else {
				line.WriteByte(' ')
			}
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		if row < c.row {
			b.WriteByte('\n')
		}
	}
	return strings.TrimRight(b.String(), " \n")
}

// clearSelection drops the visible selection after it has been copied or
// dismissed.
func (s *mobileTerminal) clearSelection() {
	s.mu.Lock()
	s.selecting, s.selectShown = false, false
	s.selectAnchor, s.selectCursor = cell{}, cell{}
	s.mu.Unlock()
	s.selSig.Set(false)
	s.repaintGrid()
}

// copySelection copies the current range on the UI thread, for the floating
// Copy button shown when copy-on-select is off.
func (s *mobileTerminal) copySelection() {
	s.mu.Lock()
	anchor, cursor := s.selectAnchor, s.selectCursor
	shown := s.selectShown
	s.mu.Unlock()
	if !shown {
		return
	}
	text := s.selectionText(anchor, cursor)
	s.clearSelection()
	if s.app != nil {
		_ = s.app.copyTerminalText(text)
	}
}

func (s *mobileTerminal) selectionText(anchor, cursor cell) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectionTextLocked(anchor, cursor)
}

func (s *mobileTerminal) repaintGrid() {
	s.mu.Lock()
	grid := s.grid
	s.mu.Unlock()
	if grid.Valid() {
		grid.Repaint()
	}
}

func (s *mobileTerminal) plainTextLocked() string {
	return strings.TrimRight(snapshotEscape.ReplaceAllString(s.emu.Render(), ""), " \n\t")
}

func (s *mobileTerminal) screenText() string {
	if s == nil || s.closed.Load() {
		return ""
	}
	s.emuMu.Lock()
	defer s.emuMu.Unlock()
	return s.plainTextLocked()
}

// notifyGridSizeLocked publishes the rendered cols×rows to the phone display
// sheet: the resolution readout follows a font or padding change immediately.
func (s *mobileTerminal) notifyGridSizeLocked() {
	if s.app == nil || s.sizeSig == nil {
		return
	}
	label := fmt.Sprintf("%d × %d", s.cols, s.rows)
	sig := s.sizeSig
	s.app.update(func() {
		if s.closed.Load() {
			return
		}
		if sig.Peek() != label {
			sig.Set(label)
		}
	})
}

// gridSize is the terminal's current columns and rows, as reported to the
// runtime: the rendered resolution the phone's display settings control.
func (s *mobileTerminal) gridSize() (cols, rows int) {
	if s == nil || s.closed.Load() {
		return 0, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

func (s *mobileTerminal) applyLook(pal Palette, cursorStyle string, fontSize float32, copyOnSelect bool) {
	s.mu.Lock()
	fontSize = mobileTermFontSize(fontSize)
	changed := s.pal != pal || s.cursorStyle != cursorStyle || s.copyOnSelect != copyOnSelect
	s.pal, s.cursorStyle, s.copyOnSelect = pal, cursorStyle, copyOnSelect
	if s.fontSize != fontSize {
		s.fontSize = fontSize
		s.metrics = mobileMetricsFor(fontSize)
		s.glyphCache = map[mobileGlyphKey][]ui.Glyph{}
		changed = true
	}
	if s.app != nil && s.app.settings != nil {
		st := s.app.settings.Get()
		px, py := mobilePaddingClamp(st.TerminalPaddingX, 16), mobilePaddingClamp(st.TerminalPaddingY, 12)
		if s.padX != px || s.padY != py {
			s.padX, s.padY = px, py
			changed = true
		}
	}
	s.mu.Unlock()
	if changed && s.grid.Valid() {
		s.grid.Repaint()
	}
}

func (s *mobileTerminal) paddingMatches(float32, float32) bool { return true }

func (s *mobileTerminal) Close() {
	if s == nil || s.closed.Swap(true) {
		return
	}
	s.live.Store(false)
	close(s.done)
	s.emuMu.Lock()
	_ = s.emu.Close()
	s.emuMu.Unlock()
	if s.cl != nil {
		s.cl.ReleaseTerminal(s.pane)
	}
	s.wg.Wait()
}

func (s *mobileTerminal) scheduleRepaint() {
	if s.repaintQueued.Swap(true) {
		return
	}
	paint := func() {
		s.repaintQueued.Store(false)
		if !s.grid.Valid() {
			return
		}
		// A terminal kept mounted under the phone conversation still takes live
		// frames into its emulator, but paints nothing until it is shown again.
		if s.app.phone() && !s.app.termOpen.Peek() {
			return
		}
		s.grid.Repaint()
	}
	// Without a window (tests, headless) the queued update never drains, so
	// run it inline instead of leaving repaintQueued stuck true.
	if s.app.win == nil {
		paint()
		return
	}
	s.app.update(paint)
}

func (s *mobileTerminal) noteSize(t *termPane) {
	if s == nil || t == nil || s.closed.Load() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lastScreen == t.screen {
		return
	}
	prev := s.lastScreen
	s.lastScreen = t.screen
	if !s.live.Load() {
		s.emuMu.Lock()
		s.emu.Write(snapshotVT(prev, t.screen, s.cols))
		s.emuMu.Unlock()
		if s.grid.Valid() {
			s.grid.Repaint()
		}
	}
}

func (s *mobileTerminal) layoutLocked(width, height float32, t *termPane) bool {
	if width <= 0 || height <= 0 {
		return false
	}
	if s.metrics.cellW <= 0 || s.metrics.cellH <= 0 {
		s.metrics = mobileMetricsFor(s.fontSize)
	}
	availW := width - 2*s.padX
	availH := height - 2*s.padY
	if availW < s.metrics.cellW {
		availW = s.metrics.cellW
	}
	if availH < s.metrics.cellH {
		availH = s.metrics.cellH
	}
	cols := max(1, int(availW/s.metrics.cellW))
	rows := max(1, int(availH/s.metrics.cellH))
	if cols == s.cols && rows == s.rows {
		return false
	}
	s.cols, s.rows = cols, rows
	s.emuMu.Lock()
	s.emu.Resize(cols, rows)
	if t != nil && !s.live.Load() {
		s.emu.Write(snapshotVT(adapter.Screen{}, t.screen, cols))
	}
	s.emuMu.Unlock()
	s.queueResizeLocked(cols, rows)
	s.notifyGridSizeLocked()
	return true
}

func (s *mobileTerminal) queueResizeLocked(cols, rows int) {
	if !s.canResize.Load() || s.closed.Load() {
		return
	}
	target := mobileResizeTarget{
		cols: cols, rows: rows,
		cellW: max(1, int(math.Round(float64(s.metrics.cellW)))),
		cellH: max(1, int(math.Round(float64(s.metrics.cellH)))),
	}
	s.resizeMu.Lock()
	if s.resizeLast != nil && *s.resizeLast == target {
		s.resizeMu.Unlock()
		return
	}
	s.resizeLast = &target
	s.resizePending = &target
	if s.resizeBusy {
		s.resizeMu.Unlock()
		return
	}
	s.resizeBusy = true
	s.resizeMu.Unlock()
	go s.resizeLoop()
}

func (s *mobileTerminal) resizeLoop() {
	for {
		s.resizeMu.Lock()
		target := s.resizePending
		s.resizePending = nil
		if target == nil || s.closed.Load() || !s.canResize.Load() || s.cl == nil {
			s.resizeBusy = false
			s.resizeMu.Unlock()
			return
		}
		s.resizeMu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := s.cl.ResizeTerminal(ctx, s.pane, target.cols, target.rows, target.cellW, target.cellH)
		cancel()
		if s.closed.Load() {
			s.resizeMu.Lock()
			s.resizeBusy = false
			s.resizeMu.Unlock()
			return
		}
		s.app.update(func() {
			if s.closed.Load() {
				return
			}
			t := s.t
			if t == nil || t.mobile != s || !s.app.termLive(t) {
				return
			}
			if err != nil {
				var unsupported *adapter.Unsupported
				if errors.As(err, &unsupported) {
					s.canResize.Store(false)
					t.resizeErr = err
					s.resizeMu.Lock()
					s.resizeRetryAt = time.Time{}
					s.resizeMu.Unlock()
					return
				}
				// A resize failure is recoverable on weak networks: keep the
				// pane usable, back off, and only nudge with a quiet toast.
				now := time.Now()
				s.resizeMu.Lock()
				s.resizeFails++
				backoff := time.Second << min(s.resizeFails-1, 3)
				if backoff > 8*time.Second {
					backoff = 8 * time.Second
				}
				s.resizeRetryAt = now.Add(backoff)
				tell := s.resizeFails >= 3 && (s.lastResizeToast.IsZero() || now.Sub(s.lastResizeToast) >= 30*time.Second)
				if tell {
					s.lastResizeToast = now
				}
				s.resizeMu.Unlock()
				if tell {
					s.app.toast(S("terminal.resizeRetrying"))
				}
				return
			}
			t.resizeErr = nil
			s.resizeMu.Lock()
			s.resizeFails = 0
			s.resizeMu.Unlock()
			if !s.live.Load() {
				t.controlLost = false
				s.app.restartTerminalPaneRead(t)
			}
			if s.grid.Valid() {
				s.grid.Repaint()
			}
		})
		if err != nil {
			s.resizeMu.Lock()
			s.resizeBusy = false
			s.resizeMu.Unlock()
			return
		}
	}
}

// reconnectControl reattaches a pane whose control stream dropped without
// waiting for the next layout draw or retry tick.
func (s *mobileTerminal) reconnectControl() {
	s.resizeMu.Lock()
	if s.closed.Load() || !s.canResize.Load() || s.cl == nil || s.resizeLast == nil {
		s.resizeMu.Unlock()
		return
	}
	cp := *s.resizeLast
	s.resizePending = &cp
	s.resizeRetryAt = time.Time{}
	if s.resizeBusy {
		s.resizeMu.Unlock()
		return
	}
	s.resizeBusy = true
	s.resizeMu.Unlock()
	go s.resizeLoop()
}

func (s *mobileTerminal) retryResizeIfDue() {
	s.resizeMu.Lock()
	if s.resizeRetryAt.IsZero() || time.Now().Before(s.resizeRetryAt) {
		s.resizeMu.Unlock()
		return
	}
	target := s.resizeLast
	s.resizeRetryAt = time.Time{}
	if target != nil && !s.resizeBusy && s.canResize.Load() && !s.closed.Load() {
		cp := *target
		s.resizePending = &cp
		s.resizeBusy = true
		s.resizeMu.Unlock()
		go s.resizeLoop()
		return
	}
	s.resizeMu.Unlock()
}

func (s *mobileTerminal) draw(t *termPane, pal Palette, cursorStyle string, fontSize float32, copyOnSelect, ready bool) bool {
	if s == nil || s.closed.Load() {
		return false
	}
	s.applyLook(pal, cursorStyle, fontSize, copyOnSelect)
	s.mu.Lock()
	s.ready = ready
	s.mu.Unlock()
	s.retryResizeIfDue()
	// The pointer surface sits above the text client and keeps the current
	// focus on a press: a single tap therefore never steals the keyboard or
	// asks the system to show it again. Only the double tap in click moves
	// focus to the grid below.
	var box ui.Element
	holder := ui.Box().Key("terminal-mobile-grid").Style(
		style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Overflow(style.Clip),
	).Label(S("terminal.grid")).Role(ui.RoleLog)
	holder.Children(func() {
		box = ui.Box().Key("terminal-mobile-grid-client").Style(
			style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), style.Overflow(style.Clip),
		)
		box.TextClient(s)
		box.OnKey(s.keyDown)
		box.OnFocus(func(in bool) {
			now := time.Now()
			if c := ui.Current(); c != nil {
				now = c.Now()
			}
			s.mu.Lock()
			s.focused = in
			if in {
				s.justFocused = true
				s.focusGainedAt = now
			} else {
				s.justFocused = false
			}
			s.mu.Unlock()
			if t != nil {
				t.nativeFocused = in
			}
			s.scheduleRepaint()
		})
		box.Draw(func(p *ui.Painter, r ui.Rect) {
			s.paint(t, p, r)
		})
		wire := func(el ui.Element) {
			el.OnScroll(func(ev ui.ScrollEvent) bool {
				if s.dragActive {
					return false
				}
				s.scrollPixels(ev.DY)
				return true
			})
			el.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress {
					s.tapArm.Set(false)
				}
				s.pointer(ev)
			})
			el.OnClick(func() {
				s.click(t, box)
			})
		}
		surface := ui.Box().Style(
			style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.ZIndex(1),
		).KeepFocus().PassThrough(func() bool {
			if !s.tapArm.Get() {
				return false
			}
			s.mu.Lock()
			focused := s.focused
			s.mu.Unlock()
			return !focused
		})
		wire(surface)
		box.OnScroll(func(ev ui.ScrollEvent) bool {
			if s.dragActive {
				return false
			}
			s.scrollPixels(ev.DY)
			return true
		})
		box.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				s.tapArm.Set(false)
			}
			s.pointer(ev)
		})
		box.OnClick(func() {
			s.click(t, box)
		})
		ui.Show(func() bool { return s.selSig.Get() }, func() {
			copyBtn := ui.ButtonBase().Style(
				style.Position(style.Absolute), style.Right(Space8), style.Top(Space8), style.ZIndex(2),
				style.Height(Space32), style.Padding(0, Space12), style.Radius(RadiusPill),
				style.Background(s.pal.Panel), style.BorderWidth(1), style.BorderColor(s.pal.Stroke),
				style.Pressed(style.Scale(.95)), ui.Animate(colourTransition()),
			).Label(S("action.copyText")).Tooltip(S("action.copyText")).KeepFocus()
			copyBtn.Children(func() {
				ui.Text(S("action.copyText")).Style(style.FontSize(FontLabel), style.FontWeight(style.Medium), style.TextColor(s.pal.Text))
			})
			copyBtn.OnClick(func() {
				if s.app != nil {
					s.app.tapHaptic()
				}
				s.copySelection()
			})
		})
	})
	s.mu.Lock()
	s.grid = box
	s.mu.Unlock()
	if t != nil && (t.focusGrid || t.nativeFocused && s.app != nil && s.app.term == t) {
		if s.app != nil && s.app.mobileDeckStageOpen() {
			// The pane switcher is up: a pane action must not raise the
			// keyboard behind the overlay.
			t.focusGrid = false
		} else if s.app != nil && s.app.navigationBlocked() {
			t.focusGrid = true
		} else {
			box.Focus()
			if box.Focused() {
				t.focusGrid = false
			} else if s.app != nil {
				t.focusGrid = true
				s.app.retryPaneGridFocus(ui.Current(), t)
			}
		}
	}
	return box.Focused()
}

// setReady follows whether the pane can take keys without remaking the grid,
// keeping the keyboard and the cursor attached as connection and overlay state
// change.
func (s *mobileTerminal) setReady(ready bool) {
	if s == nil || s.closed.Load() {
		return
	}
	s.mu.Lock()
	changed := s.ready != ready
	s.ready = ready
	s.mu.Unlock()
	if changed {
		s.scheduleRepaint()
	}
}

func (s *mobileTerminal) paint(t *termPane, p *ui.Painter, r ui.Rect) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed.Load() {
		return
	}
	if s.boundsW != r.W || s.boundsH != r.H {
		s.boundsW, s.boundsH = r.W, r.H
	}
	s.layoutLocked(r.W, r.H, t)
	if s.metrics.cellW <= 0 || s.metrics.cellH <= 0 || s.cols <= 0 || s.rows <= 0 {
		return
	}
	x0, y0 := r.X+s.padX, r.Y+s.padY
	cellW, cellH := s.metrics.cellW, s.metrics.cellH
	defaultFG := s.pal.Text
	defaultBG := s.pal.Panel

	s.emuMu.Lock()
	sbLen := s.emu.ScrollbackLen()
	if s.scrollOffset > sbLen {
		s.scrollOffset = sbLen
	}
	if s.scrollOffset < 0 {
		s.scrollOffset = 0
	}
	pos := s.emu.CursorPosition()
	curCol, curRow := pos.X, pos.Y
	cursorHidden := s.emu.CursorHidden()
	n := s.cols * s.rows
	if cap(s.paintCells) < n {
		s.paintCells = make([]uv.Cell, n)
	}
	cells := s.paintCells[:n]
	top := sbLen - s.scrollOffset
	for y := 0; y < s.rows; y++ {
		gy := top + y
		for x := 0; x < s.cols; x++ {
			var cell *uv.Cell
			if gy < 0 {
				cell = nil
			} else if gy < sbLen {
				cell = s.emu.ScrollbackCellAt(x, gy)
			} else {
				cell = s.emu.CellAt(x, gy-sbLen)
			}
			if cell != nil {
				cells[y*s.cols+x] = *cell
			} else {
				cells[y*s.cols+x] = uv.EmptyCell
			}
		}
	}
	s.emuMu.Unlock()
	// The cursor belongs to the terminal, not to the grid's keyboard focus:
	// the phone tap surface keeps focus off the grid, and a weak link can
	// drop ready while the stream still shows a live or last painted screen.
	selected := s.app == nil || t == nil || s.app.term == t
	haveScreen := s.ready || s.live.Load() || s.painted
	focused := s.focused
	visible := selected && s.scrollOffset == 0 && haveScreen && !cursorHidden && curRow >= 0 && curRow < s.rows && curCol >= 0 && curCol < s.cols
	blink := true
	if v := s.programCursorStyle.Load(); v != 0 {
		blink = s.programBlink.Load()
	}
	if visible && focused && s.ready && blink && !p.ReduceMotion() {
		const period = 530 * time.Millisecond
		phase := p.Now().UnixNano() % int64(2*period)
		if phase >= int64(period) {
			visible = false
		}
		p.RepaintAfter(time.Duration(int64(2*period) - phase))
	}
	cursorColor := s.pal.Accent
	if !focused {
		cursorColor = cursorColor.Alpha(.55)
	}
	shape := s.cursorStyle
	if shape == "" {
		shape = "bar"
	}
	if v := s.programCursorStyle.Load(); v != 0 {
		switch vt.CursorStyle(v - 1) {
		case vt.CursorUnderline:
			shape = "underline"
		case vt.CursorBar:
			shape = "bar"
		default:
			shape = "block"
		}
	}

	// Paint backgrounds in runs of the same colour.
	for y := 0; y < s.rows; y++ {
		runStart := -1
		runBG := style.Transparent
		flush := func(x int) {
			if runStart >= 0 && runBG.A > 0 {
				p.Fill(ui.Rect{X: x0 + float32(runStart)*cellW, Y: y0 + float32(y)*cellH, W: float32(x-runStart) * cellW, H: cellH}, runBG, 0)
			}
			runStart = -1
			runBG = style.Transparent
		}
		for x := 0; x < s.cols; x++ {
			cell := &cells[y*s.cols+x]
			if cell.Width == 0 {
				continue
			}
			bg := style.Transparent
			if cell.Style.Bg != nil {
				bg = mobileColor(cell.Style.Bg, style.Transparent)
			}
			if cell.Style.Attrs&uv.AttrReverse != 0 {
				fg := defaultFG
				if cell.Style.Fg != nil {
					fg = mobileColor(cell.Style.Fg, defaultFG)
				}
				bg = fg
			}
			if visible && shape == "block" && y == curRow && x == curCol {
				bg = cursorColor
			}
			if bg != runBG {
				flush(x)
				if bg.A > 0 {
					runStart = x
					runBG = bg
				}
			}
		}
		flush(s.cols)
	}

	if s.selectShown {
		// Draw the selected range with a translucent accent wash so a long-press
		// drag reads as a selection before it lifts.
		a, c := s.selectAnchor, s.selectCursor
		if a.row > c.row || (a.row == c.row && a.col > c.col) {
			a, c = c, a
		}
		for row := a.row; row <= c.row && row < s.rows; row++ {
			from, to := 0, s.cols-1
			if row == a.row {
				from = a.col
			}
			if row == c.row {
				to = c.col
			}
			from = min(max(from, 0), s.cols-1)
			to = min(max(to, 0), s.cols-1)
			if to < from {
				continue
			}
			p.Fill(ui.Rect{X: x0 + float32(from)*cellW, Y: y0 + float32(row)*cellH, W: float32(to-from+1) * cellW, H: cellH}, s.pal.Accent.Alpha(.22), 0)
		}
	}

	baseline := y0 + (cellH-(s.metrics.ascent+s.metrics.descent))/2 + s.metrics.ascent
	for y := 0; y < s.rows; y++ {
		for x := 0; x < s.cols; x++ {
			cell := &cells[y*s.cols+x]
			if cell.Width == 0 || cell.Content == "" || cell.Style.Attrs&uv.AttrConceal != 0 {
				continue
			}
			fg := defaultFG
			if cell.Style.Fg != nil {
				fg = mobileColor(cell.Style.Fg, defaultFG)
			}
			bg := defaultBG
			if cell.Style.Bg != nil {
				bg = mobileColor(cell.Style.Bg, defaultBG)
			} else {
				bg = style.Transparent
			}
			if cell.Style.Attrs&uv.AttrReverse != 0 {
				oldFG := fg
				fg = bg
				if fg.A == 0 {
					fg = defaultBG
				}
				bg = oldFG
			}
			weight := 400
			if cell.Style.Attrs&uv.AttrBold != 0 {
				weight = 650
			}
			italic := cell.Style.Attrs&uv.AttrItalic != 0
			if cell.Style.Attrs&uv.AttrFaint != 0 {
				fg = fg.Mix(bg, .35)
			}
			isCursor := visible && shape == "block" && y == curRow && x == curCol
			if isCursor {
				fg = s.pal.OnAccent
			}
			glyphs := s.glyphsLocked(cell.Content, weight, italic)
			cx := x0 + float32(x)*cellW
			cy := y0 + float32(y)*cellH
			if len(glyphs) > 0 {
				p.Glyphs(glyphs, cx, baseline+float32(y)*cellH, fg)
			}
			if cell.Style.Underline != 0 {
				p.Fill(ui.Rect{X: cx, Y: cy + cellH - 2, W: cellW, H: 1}, fg, 0)
			}
			if cell.Style.Attrs&uv.AttrStrikethrough != 0 {
				p.Fill(ui.Rect{X: cx, Y: cy + cellH*.55, W: cellW, H: 1}, fg, 0)
			}
		}
	}

	// IME composition sits at the cursor, underlined, before it commits.
	if s.preedit != "" && curRow >= 0 && curRow < s.rows {
		px := x0 + float32(curCol)*cellW
		py := y0 + float32(curRow)*cellH
		fg := s.pal.Text
		p.Fill(ui.Rect{X: px, Y: py + cellH - 2, W: cellW * float32(max(len([]rune(s.preedit)), 1)), H: 1}, s.pal.Accent, 0)
		p.Glyphs(s.glyphsLocked(s.preedit, 400, false), px, baseline+float32(curRow)*cellH, fg)
	}

	caretCol := curCol
	if s.preedit != "" {
		caretCol += len([]rune(s.preedit))
	}
	caretCol = min(max(caretCol, 0), s.cols)
	caretRow := min(max(curRow, 0), s.rows-1)
	s.cursorCol, s.cursorRow = curCol, curRow
	s.caret = ui.Rect{X: x0 + float32(caretCol)*cellW, Y: y0 + float32(caretRow)*cellH, W: max(cellW, 1), H: cellH}

	if visible {
		cx := x0 + float32(curCol)*cellW
		cy := y0 + float32(curRow)*cellH
		switch shape {
		case "underline":
			p.Fill(ui.Rect{X: cx, Y: cy + cellH - 2, W: cellW, H: 2}, cursorColor, 1)
		case "bar":
			p.Fill(ui.Rect{X: cx, Y: cy + 1, W: 2, H: max(cellH-2, 1)}, cursorColor, 1)
		}
	}
	s.painted = true
}

func (s *mobileTerminal) glyphsLocked(text string, weight int, italic bool) []ui.Glyph {
	key := mobileGlyphKey{text: text, family: s.metrics.font.Family, size: s.metrics.font.Size, weight: weight, italic: italic}
	if g, ok := s.glyphCache[key]; ok {
		return g
	}
	f := s.metrics.font
	f.Weight = weight
	f.Italic = italic
	g := ui.Shape(text, f)
	if len(s.glyphCache) > 4096 {
		s.glyphCache = map[mobileGlyphKey][]ui.Glyph{}
	}
	s.glyphCache[key] = g
	return g
}
