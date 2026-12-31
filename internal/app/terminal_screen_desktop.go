//go:build !android && !ios && !js

package app

import (
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
)

type terminalScreen struct {
	app                 *App
	view                *terminal.Terminal
	conn                *paneKeyboard
	last                adapter.Screen
	pal                 Palette
	ready               bool
	cols, rows          int
	cursor, initialized bool
	cursorAllowed       bool
	cursorUpdated       bool
	cursorStyle         string
	fontSize            float32
	padding             terminal.Padding
	copyOnSelect        bool
	// scrollHistory scrolls the history the runtime owns, by whole rows,
	// negative up; the wheel and the scroll keys both call it.
	scrollHistory func(rows int) bool
	// mouseTracking is whether the local emulator has been told to encode
	// pointer input as reports (see setMouseTracking).
	mouseTracking bool
	// grid is the terminal's display as last made: the keyboard button
	// hands it the focus without the pane being made again.
	grid ui.Element
	// osc strips OSC 52 clipboard writes from live frames and yields their
	// text, so a program's copy reaches roost's clipboard on the main thread.
	// Live frames arrive on the control stream's goroutine while a snapshot
	// can be fed on the window thread, so the scanner's framing state is
	// guarded.
	oscMu sync.Mutex
	osc   osc52Scanner
	// onCopy receives text a program wrote through OSC 52, on the goroutine
	// that feeds the frame. The app marshals it to the main thread.
	onCopy func(string)
	// onFocus is called when the grid is clicked, so a click on a tile of a
	// split screen focuses that pane before the grid takes the keyboard.
	onFocus func()
	// toggleTerminal lets the app's terminal toggle shortcut run while the
	// native grid has the keyboard on platforms where Ctrl is not passed
	// through to window shortcuts.
	toggleTerminal func()
	// toggleChord reads the terminal toggle's current shortcut, so rebinding
	// it in Settings also works while the native grid has the keyboard.
	toggleChord func() ui.KeyShortcut
	// fgProgram and fgAt are the last answer about what the pane runs, with
	// when it was asked (see foregroundProgram in terminal_nested.go).
	fgMu      sync.Mutex
	fgProgram string
	fgAt      time.Time
	// lastSnapCopy is the last clipboard text taken out of a snapshot feed.
	// A snapshot re-feeds the whole screen whenever any cell changes, so the
	// same OSC 52 would otherwise be copied again on every refresh.
	lastSnapCopy     string
	live             atomic.Bool
	typing           atomic.Bool
	resizeRetryAt    time.Time
	resizeRetryArmed bool
}

// Herdr owns the terminal. MyGo has a display grid and an output sink for
// keyboard bytes. The read side waits for Close; Feed supplies rendered rows.
type paneKeyboard struct {
	ctx        context.Context
	stop       context.CancelFunc
	ready      atomic.Bool
	rawCapable atomic.Bool
	rawReady   atomic.Bool
	paused     atomic.Bool
	send       func(context.Context, string, ...string) error
	sendBytes  func(context.Context, []byte) error
	// pointer forwards one structured pointer event to the runtime, which owns
	// the pane's terminal and so owns the answer to whether its program takes
	// the mouse. The emulator's reports are decoded into these rather than
	// forwarded as bytes: a report sent verbatim would reach a shell prompt as
	// escape bytes whenever the program had not asked for the mouse.
	pointer func(adapter.PointerEvent)
	// drag follows a left-button drag over the grid, for the copy a nested
	// multiplexer makes and this client never hears about (terminal_nested.go).
	// It is fed the same pointer events, on the writer goroutine.
	drag         selectionDrag
	nestedCopy   func(anchor, cursor cell)
	resize       func(context.Context, int, int, int, int) error
	resizeResult func(error)
	release      func()
	failed       func(error)
	beginInput   func()
	inputDone    func()
	resizeMu     sync.Mutex
	rawMu        sync.Mutex
	size         [4]int
	// out is the ordered write queue. Terminal input is handed to it instead of
	// being written on the caller's goroutine: the caller is the frame, and a
	// remote write can take as long as the link does. One writer goroutine keeps
	// the order the person typed in.
	out     chan inputItem
	outOnce sync.Once
}

func (p *paneKeyboard) Read([]byte) (int, error) {
	<-p.ctx.Done()
	return 0, io.EOF
}

func (p *paneKeyboard) Close() error {
	p.stop()
	if p.release != nil {
		p.release()
	}
	return nil
}

func (p *paneKeyboard) ResizePixels(cols, rows, cellWidth, cellHeight int) error {
	p.resizeMu.Lock()
	p.size = [4]int{cols, rows, cellWidth, cellHeight}
	err := p.resizeLatest()
	p.resizeMu.Unlock()
	if err == nil {
		p.flushRaw()
	} else {
		var unsupported *adapter.Unsupported
		if errors.As(err, &unsupported) {
			p.disableRaw()
		}
	}
	return err
}

func (p *paneKeyboard) retryResize() {
	p.resizeMu.Lock()
	var err error
	if p.size[0] > 0 && p.size[1] > 0 {
		err = p.resizeLatest()
	}
	p.resizeMu.Unlock()
	if err == nil {
		if p.rawCapable.Load() {
			p.flushRaw()
		} else {
			p.paused.Store(false)
		}
	} else {
		var unsupported *adapter.Unsupported
		if errors.As(err, &unsupported) {
			p.disableRaw()
			p.paused.Store(false)
		}
	}
}

// resizeLatest runs while resizeMu is held. Raw input is flushed by the
// caller after releasing that lock because SendTerminalBytes may inspect the
// same adapter state.
func (p *paneKeyboard) resizeLatest() error {
	if p.resize == nil || p.ctx.Err() != nil {
		return nil
	}
	ctx, stop := context.WithTimeout(p.ctx, 3*time.Second)
	defer stop()
	err := p.resize(ctx, p.size[0], p.size[1], p.size[2], p.size[3])
	if p.resizeResult != nil {
		p.resizeResult(err)
	}
	return err
}

func (p *paneKeyboard) Write(data []byte) (int, error) {
	if p.paused.Load() || p.ctx.Err() != nil {
		return len(data), nil
	}
	// Raw terminal input belongs to the terminal control stream. It must not
	// wait for the first output frame: a click or wheel report can be the very
	// event that makes a full-screen TUI usable. writeRaw queues it until the
	// resize handshake has made the stream writable.
	if p.rawCapable.Load() && p.sendBytes != nil {
		p.writeRaw(data)
		return len(data), nil
	}
	if !p.ready.Load() {
		return len(data), nil
	}

	var text string
	var keys []string
	text = string(data)
	key := terminalKeyNames[text]
	if key == "" && len(data) == 1 && data[0] >= 1 && data[0] <= 26 {
		key = "ctrl+" + string(rune('a'+data[0]-1))
	}
	if key != "" {
		keys, text = []string{key}, ""
	} else if !utf8.Valid(data) || strings.ContainsFunc(text, unicode.IsControl) {
		return len(data), nil
	}
	if p.beginInput != nil {
		p.beginInput()
	}
	ctx, stop := context.WithTimeout(p.ctx, 3*time.Second)
	defer stop()
	err := p.send(ctx, text, keys...)
	if err != nil && p.ctx.Err() == nil {
		p.paused.Store(true)
		if p.inputDone != nil {
			p.inputDone()
		}
		p.failed(err)
	} else if err == nil && p.inputDone != nil {
		// The semantic fallback has no frame callback to mark the echo boundary.
		p.inputDone()
	}
	return len(data), nil
}

// writeRaw preserves the terminal emulator's byte stream, including mouse and
// wheel reports.
//
// Nothing is held here any more. The write goes to the ordered queue, and the
// adapter holds it until the control stream is writable — which is where the
// knowledge of that stream lives. Two buffers in series used to mean a keystroke
// could wait for a handshake here and again there.
func (p *paneKeyboard) writeRaw(data []byte) {
	if len(data) == 0 {
		return
	}
	if p.pointer != nil {
		events, rest := parsePointerReports(data)
		for _, ev := range events {
			p.enqueuePointer(ev)
		}
		if len(rest) == 0 {
			return
		}
		data = rest
	}
	_ = p.enqueue(data)
}

// flushRaw marks the stream writable. Bytes typed before that point are already
// queued and are written in order by the writer goroutine.
func (p *paneKeyboard) flushRaw() {
	if !p.rawCapable.Load() || p.sendBytes == nil || p.ctx.Err() != nil {
		return
	}
	p.rawReady.Store(true)
}

func (p *paneKeyboard) sendRawLocked(data []byte) error {
	return p.enqueue(data)
}

// inputItem is one thing waiting to go to the pane: bytes the program reads, or
// a pointer event the runtime encodes for it.
//
// Both travel one queue because they are one stream. A click is a press, then
// maybe a drag, then a release, and a program that sees the release before the
// press has a stuck button; a keystroke typed between two of them has to keep its
// place for the same reason. Sending pointer events from their own goroutines put
// them in whatever order the scheduler chose.
type inputItem struct {
	data    []byte
	pointer *adapter.PointerEvent
}

// enqueue hands bytes to the writer goroutine. It never blocks the frame: the
// queue is bounded, and a full queue drops the oldest input rather than freezing
// the window. Echo arrives from the output stream, so a dropped keystroke is
// visible to the person immediately.
func (p *paneKeyboard) enqueue(data []byte) error {
	if len(data) == 0 {
		return nil
	}
	return p.push(inputItem{data: data})
}

// enqueuePointer queues one pointer event in the same order as the bytes around
// it.
func (p *paneKeyboard) enqueuePointer(ev adapter.PointerEvent) {
	p.push(inputItem{pointer: &ev})
}

func (p *paneKeyboard) push(item inputItem) error {
	p.outOnce.Do(func() {
		p.out = make(chan inputItem, outQueueDepth)
		go p.writeLoop()
	})
	if item.data != nil {
		item.data = append([]byte(nil), item.data...)
	}
	select {
	case p.out <- item:
		return nil
	default:
		// The link is behind. Drop the newest input instead of blocking: the
		// terminal's own echo is the signal that something was lost.
		return nil
	}
}

// writeLoop is the only place input is written. Order is the queue's order,
// which is the order the person typed and clicked in.
func (p *paneKeyboard) writeLoop() {
	for {
		select {
		case <-p.ctx.Done():
			return
		case item := <-p.out:
			// Input waits while paused for an explicit focus/switch or a
			// successful resize to resume it; draining the queue without
			// sending keeps a broken stream from replaying stale keys later.
			if p.paused.Load() {
				continue
			}
			if item.pointer != nil {
				if p.pointer != nil {
					p.pointer(*item.pointer)
				}
				if anchor, cursor, done := p.drag.track(*item.pointer); done && p.nestedCopy != nil {
					p.nestedCopy(anchor, cursor)
				}
				continue
			}
			if p.sendBytes == nil {
				continue
			}
			ctx, cancel := context.WithTimeout(p.ctx, 3*time.Second)
			err := p.sendBytes(ctx, item.data)
			cancel()
			if err != nil && p.ctx.Err() == nil {
				p.rawReady.Store(false)
				p.paused.Store(true)
				if p.failed != nil {
					p.failed(err)
				}
				// Stay alive: a failed write must not kill the only writer
				// goroutine, or later resumed input would queue forever.
				continue
			}
		}
	}
}

// outQueueDepth is how many input writes may be in flight before new input is
// dropped. A keystroke is a few bytes; a paste is one entry. 64 entries is
// several seconds of typing at a very fast rate.
const outQueueDepth = 64

func (p *paneKeyboard) disableRaw() {
	p.rawMu.Lock()
	p.rawCapable.Store(false)
	p.rawReady.Store(false)
	p.rawMu.Unlock()
}

func terminalPalette(p Palette) *terminal.Theme {
	return terminalPaletteForInput(p, false)
}

func terminalPaletteForInput(p Palette, typing bool) *terminal.Theme {
	theme := terminal.DarkTheme()
	if p.isLight() {
		theme = terminal.LightTheme()
	}
	theme.Background, theme.Foreground = p.Panel, p.Text
	theme.Cursor, theme.CursorText = p.Accent, p.Bg
	if typing {
		theme.Cursor, theme.CursorText = mygostyle.Hex("#000000"), mygostyle.Hex("#ffffff")
	}
	theme.Selection, theme.SelectionText = p.Selected, p.Text
	return theme
}

func loadTerminalRenderer() error { return terminal.Load() }

// noCursorPainter hides a terminal pane's cursor without touching the
// emulator's own cursor state: an unselected pane of a split screen must not
// blink or draw one, while the selected pane keeps the view's normal cursor.
func noCursorPainter(*ui.Painter, terminal.CursorPaint) {}

// allowCursor switches the pane's cursor painter between the view's own and a
// no-op as its selection changes. It touches the view only when the answer
// changes, so an idle frame and every ordinary repaint leave it alone.
func (s *terminalScreen) allowCursor(on bool) {
	if !s.cursorUpdated {
		s.cursorUpdated = true
		s.cursorAllowed = on
		if !on {
			s.view.SetCursorPainter(noCursorPainter)
		}
		return
	}
	if s.cursorAllowed == on {
		return
	}
	s.cursorAllowed = on
	if on {
		s.view.SetCursorPainter(nil)
	} else {
		s.view.SetCursorPainter(noCursorPainter)
	}
}

func terminalCursorOption(style string) (terminal.CursorStyle, string) {
	switch style {
	case "underline":
		return terminal.CursorUnderline, "\x1b[3 q"
	case "block":
		return terminal.CursorBlock, "\x1b[1 q"
	default:
		return terminal.CursorBar, "\x1b[5 q"
	}
}

func terminalPadding(x, y float32) terminal.Padding {
	if x < 0 || x > 40 {
		x = 16
	}
	if y < 0 || y > 40 {
		y = 12
	}
	return terminal.Padding{X: x, Y: y}
}

// terminalMouseModes is what the local emulator is told when the pane's program
// takes the mouse: button events, drags, and SGR coordinates.
//
// The emulator's reports never reach the program as bytes — writeRaw decodes
// them into structured events — so this is not the program's mode being faked,
// it is how the click becomes a report at all instead of a text selection. The
// program's real mode is applied by the runtime, which drops a report the
// program did not ask for.
const terminalMouseModes = "\x1b[?1000h\x1b[?1002h\x1b[?1006h"

// terminalMouseOff turns the reports off again, for a pane whose program has let
// go of the mouse.
const terminalMouseOff = "\x1b[?1006l\x1b[?1002l\x1b[?1000l"

// setMouseTracking tells the local emulator whether to encode pointer input as
// reports. A program that takes the mouse gets reports; one that does not gets
// selection, which is what a person expects from a shell prompt.
func (s *terminalScreen) setMouseTracking(on bool) {
	if s.mouseTracking == on {
		return
	}
	s.mouseTracking = on
	if on {
		s.view.Feed([]byte(terminalMouseModes))
		return
	}
	s.view.Feed([]byte(terminalMouseOff))
}

func (a *App) newTerminalScreen(t *termPane) (*terminalScreen, error) {
	ctx, stop := context.WithCancel(a.ctx)
	cl, pane := a.client, t.pane
	var screen *terminalScreen
	var resize func(context.Context, int, int, int, int) error
	liveControl, rawInput, pointerInput := false, false, false
	if source, ok := cl.Conn(t.key.Source); ok {
		_, canResize := source.Adapter.(adapter.TerminalResizer)
		_, canOutput := source.Adapter.(adapter.TerminalOutputSink)
		liveControl = canResize && canOutput
		_, rawInput = source.Adapter.(adapter.TerminalByteSender)
		_, pointerInput = source.Adapter.(adapter.TerminalPointer)
		if canResize {
			resize = func(ctx context.Context, cols, rows, cellWidth, cellHeight int) error {
				return cl.ResizeTerminal(ctx, pane, cols, rows, cellWidth, cellHeight)
			}
		}
	}
	conn := &paneKeyboard{ctx: ctx, stop: stop, resize: resize,
		release: func() { cl.ReleaseTerminal(pane) }, send: func(ctx context.Context, text string, keys ...string) error {
			err := cl.SendTerminalKeys(ctx, pane, text, keys...)
			if err == nil {
				a.update(func() {
					if a.termLive(t) && a.client == cl {
						t.inputReceived, t.pasteErr, t.keyErr = true, nil, nil
					}
				})
			}
			return err
		}, failed: func(err error) {
			a.update(func() {
				if a.termLive(t) && a.client == cl {
					t.keyErr = err
					if screen != nil && screen.resizeRetryAt.IsZero() {
						screen.resizeRetryAt = a.uiNow().Add(time.Second)
					}
				}
			})
		}}
	st := a.settings.Get()
	cursorKind, _ := terminalCursorOption(st.TerminalCursor)
	fontSize := terminalFontSize(st.TerminalFontSize)
	padding := terminalPadding(st.TerminalPaddingX, st.TerminalPaddingY)
	copyOnSelect := terminal.CopyOnSelectNone
	if st.TerminalCopyOnSelect {
		copyOnSelect = terminal.CopyOnSelectClipboard
	}
	// scrollHistory forwards rows of scrolling to the runtime that owns the
	// pane's history: the wheel and the scroll keys both end here, so the
	// keyboard scrolls the same history the wheel does.
	scrollHistory := func(rows int) bool {
		if !pointerInput || rows == 0 || conn.paused.Load() || ctx.Err() != nil || !a.termLive(t) || a.navigationBlocked() {
			return false
		}
		kind := adapter.PointerScrollDown
		if rows < 0 {
			kind, rows = adapter.PointerScrollUp, -rows
		}
		conn.enqueuePointer(adapter.PointerEvent{Kind: kind, Lines: rows})
		return true
	}
	// copied is the one copy path for the pane: a selection, the Copy keys,
	// the context menu and a program's write all land on the same clipboard
	// and say so once, as every other terminal page does.
	copied := func(text string, by terminal.CopySource) {
		copyNow := func() {
			if ctx.Err() != nil || !a.termLive(t) || a.client != cl || t.native != screen {
				return
			}
			if err := a.copyTerminalText(text); err != nil {
				t.copyErr = err
				return
			}
			t.copyErr = nil
		}
		// A program's write arrives while a frame is drawn, or from the
		// stream's goroutine; a selection and the Copy keys arrive from a
		// pointer or key handler, where the clipboard and toast belong now.
		if by == terminal.CopyProgram {
			a.update(copyNow)
			return
		}
		copyNow()
	}
	vt, err := terminal.New(terminal.Options{
		Conn: conn, Theme: terminalPalette(a.pal), MinimumContrast: 4.5,
		Font: terminal.Font{Size: fontSize}, Cursor: cursorKind,
		CopyOnSelect: copyOnSelect, Padding: padding, Transparent: true, NoClipboardWrite: true,
		// The pane's scrollback is the runtime's, not this emulator's.
		//
		// What arrives here is a stream of painted frames, not the program's
		// output: Herdr's blitter moves the cursor with CUP and never enters
		// the alternate screen, so this emulator is always on its primary
		// screen and has nowhere to put a full-screen program's rows but its
		// scrollback. Whatever the frame's last row leaves below the cursor is
		// scrollback too, and a scrollback is what makes the emulator draw a
		// scroll bar down the right edge — over a full-screen program that has
		// none, which is the bar a person sees and cannot use.
		//
		// Keeping none is not a loss: the wheel is forwarded as
		// AttachScroll and the runtime scrolls its own history, which is the
		// only history that exists. A local scrollback here would be a second
		// one, scrolled by a bar nothing else knows about.
		Scrollback: -1,
		// MyGo calls this only for scrollback. Programs taking the mouse
		// already receive wheel reports through the raw input path.
		OnScroll: scrollHistory,
		OnDrop:   func([]string) bool { return true },
		// A copy that says nothing leaves a person unsure it happened, and in
		// the terminal the clipboard is written by a drag that looks like a
		// selection and nothing else. Every copy says so, the selection one
		// included: that is the one with no other feedback at all.
		// The emulator has already put the text on its own clipboard; the
		// pane writes it again through roost's clipboard path so every
		// terminal page shares one clipboard and one toast.
		OnCopy: func(text string, by terminal.CopySource) { copied(text, by) },
		OnPaste: func(d transfer.Data) bool {
			text, err := d.Read(transfer.Text)
			if err != nil {
				return true
			}
			if strings.ContainsFunc(string(text), unicode.IsControl) &&
				(!conn.rawCapable.Load() || conn.sendBytes == nil || strings.ContainsFunc(string(text), func(r rune) bool {
					return unicode.IsControl(r) && r != '\r' && r != '\n' && r != '\t'
				})) {
				t.pasteErr = errors.New(S("terminal.pasteLine"))
				a.refresh()
				return true
			}
			t.pasteErr = nil
			return false
		},
	})
	if err != nil {
		stop()
		return nil, err
	}
	if rawInput && resize != nil {
		// Raw input remains available when output polling is used as a
		// fallback. Mouse, wheel, touch, and application-key bytes cannot be
		// represented by the semantic key API and must reach the PTY intact.
		conn.rawCapable.Store(true)
		conn.sendBytes = func(ctx context.Context, data []byte) error {
			return cl.SendTerminalBytes(ctx, pane, data)
		}
	}
	if pointerInput {
		// A runtime that takes structured pointer events gets them instead of
		// the emulator's bytes, because it owns the pane's terminal and so owns
		// the answer to whether the program takes the mouse.
		// The send runs on the writer goroutine, not on the frame and not on a
		// goroutine per event: a click is a press, then a drag, then a release, and
		// a program that sees them out of order has a stuck button. Order is the
		// queue's, which is the order they happened in.
		conn.pointer = func(ev adapter.PointerEvent) {
			ctx, cancel := context.WithTimeout(a.ctx, 5*time.Second)
			defer cancel()
			if err := cl.SendTerminalPointer(ctx, pane, ev); err != nil {
				a.update(func() {
					if a.termLive(t) && a.client == cl {
						t.keyErr = err
					}
				})
			}
		}
	}
	screen = &terminalScreen{app: a, view: vt, conn: conn, pal: a.pal, cursorStyle: st.TerminalCursor, fontSize: fontSize, padding: padding, copyOnSelect: st.TerminalCopyOnSelect, scrollHistory: scrollHistory, toggleTerminal: a.toggleTerminalShortcut, toggleChord: func() ui.KeyShortcut { return a.shortcutChord("terminal") }}
	screen.onFocus = func() {
		a.update(func() {
			if a.termLive(t) {
				a.focusTermPane(t)
			}
		})
	}
	if pointerInput {
		// A nested multiplexer copies through OSC 52, which the runtime routes
		// to its own foreground client and never here, so the same range is
		// read back when a drag ends over one.
		conn.nestedCopy = func(anchor, cursor cell) {
			a.mirrorNestedSelection(t, cl, anchor, cursor)
		}
	}
	screen.onCopy = func(text string) { copied(text, terminal.CopyProgram) }
	conn.resizeResult = func(err error) {
		a.update(func() {
			if ctx.Err() != nil || !a.termLive(t) || a.client != cl || t.native != screen {
				return
			}
			t.resizeErr = err
			if err == nil {
				screen.resizeRetryAt = time.Time{}
				screen.resizeRetryArmed = false
				if conn.rawCapable.Load() {
					t.keyErr = nil
					conn.paused.Store(false)
				}
				if t.controlLost {
					t.controlLost = false
					a.restartTerminalPaneRead(t)
				}
			}
			var unsupported *adapter.Unsupported
			if err != nil && !errors.As(err, &unsupported) && !a.navigationBlocked() {
				screen.resizeRetryAt = a.uiNow().Add(time.Second)
			}
		})
	}
	conn.beginInput = func() {
		a.update(func() {
			if a.termLive(t) && t.native == screen {
				screen.beginInput()
			}
		})
	}
	conn.inputDone = func() {
		if liveControl {
			return
		}
		a.update(func() {
			if a.termLive(t) && t.native == screen {
				screen.finishInput()
			}
		})
	}

	if liveControl {
		cl.SetTerminalOutput(pane, func(frame []byte) {
			// The live frame is the pane's rendered rows. OSC 52 writes are
			// handled by the clipboard sink below; feed strips any that arrive
			// in this text so the emulator never has to reject them.
			screen.feed(frame)
			screen.live.Store(true)
			if screen.typing.Load() {
				a.update(func() {
					if a.termLive(t) && t.native == screen {
						screen.finishInput()
					}
				})
			}
		}, func(err error) {
			conn.rawReady.Store(false)
			a.update(func() {
				if ctx.Err() != nil || !a.termLive(t) || a.client != cl || t.native != screen {
					return
				}
				screen.live.Store(false)
				if !t.readAt.IsZero() {
					// Keep the old screen marked as a cached snapshot until the
					// fresh one replaces it.
					t.snapshotCached = true
				}
				t.resizeErr = err
				t.controlLost = true
				screen.resizeRetryAt = time.Time{}
				screen.resizeRetryArmed = false
				if conn.resize != nil {
					go conn.retryResize()
				}
				a.restartTerminalPaneRead(t)
			})
		})
	}
	// The pane's program may take the mouse or let it go at any time, and only
	// the runtime knows: the frames are rendered rows, so they never carry the
	// program's mouse modes. The local emulator is told, so a click becomes a
	// report for a program that wants one and a selection for a shell prompt.
	//
	// This is registered whether or not the live stream opened: the snapshot
	// fallback reads the same pane, and a terminal that only forwarded pointers
	// on the live path would still select text on a full-screen program when the
	// stream was down.
	//
	// It is skipped when the runtime cannot take pointer events at all. Turning
	// the reports on there would stop the click from selecting and send it
	// nowhere: a selection lost silently is worse than a click the program never
	// sees, and the runtime is the one that knows the difference.
	// Programs copy through OSC 52. Herdr forwards those writes as its own
	// control-stream message, and the runtime's JSON-RPC screen read can carry
	// the same sequence in its ANSI text; both paths end in screen.feed, which
	// strips the escape and writes the clipboard on the main thread.
	cl.SetTerminalClipboard(pane, screen.receiveClipboard)
	if pointerInput {
		cl.SetTerminalMouse(pane, func(tracking bool) {
			a.update(func() {
				if ctx.Err() != nil || !a.termLive(t) || a.client != cl || t.native != screen {
					return
				}
				screen.setMouseTracking(tracking)
			})
		})
	}
	return screen, nil
}

func (s *terminalScreen) beginInput() {
	if s.typing.Swap(true) {
		return
	}
	s.view.SetTheme(terminalPaletteForInput(s.pal, true), nil)
	s.view.Feed([]byte("\x1b[1 q\x1b[?25h"))
}

func (s *terminalScreen) finishInput() {
	if !s.typing.Swap(false) {
		return
	}
	s.view.SetTheme(terminalPaletteForInput(s.pal, false), nil)
	_, seq := terminalCursorOption(s.cursorStyle)
	s.view.Feed([]byte(seq))
}

func (s *terminalScreen) Close() { _ = s.view.Close() }

// receiveClipboard takes one OSC 52 clipboard write from the runtime, on the
// goroutine that delivered the frame. It marshals the write to the main thread
// where the clipboard and the toast belong.
func (s *terminalScreen) receiveClipboard(data string) {
	text, ok := decodeTerminalClipboard(data)
	if !ok || s.onCopy == nil {
		return
	}
	s.onCopy(text)
}

// feed gives the emulator a frame after removing OSC 52 clipboard writes.
// The text of each write goes to onCopy; anything that is not an OSC 52 write
// is passed through untouched, so titles, hyperlinks and other controls keep
// reaching the emulator exactly as the runtime painted them.
func (s *terminalScreen) feed(frame []byte) {
	s.oscMu.Lock()
	clean, copies := s.osc.Feed(frame)
	s.oscMu.Unlock()
	if len(clean) > 0 {
		s.view.Feed(clean)
	}
	if s.onCopy != nil {
		for _, text := range copies {
			s.onCopy(text)
		}
	}
}

// feedSnapshot feeds a re-rendered snapshot. The whole screen is replayed
// whenever it changes, so a program's OSC 52 write would be seen again on
// every later refresh; identical consecutive snapshot copies are dropped.
func (s *terminalScreen) feedSnapshot(frame []byte) {
	s.oscMu.Lock()
	clean, copies := s.osc.Feed(frame)
	s.oscMu.Unlock()
	if len(clean) > 0 {
		s.view.Feed(clean)
	}
	if s.onCopy == nil {
		return
	}
	for _, text := range copies {
		if text == s.lastSnapCopy {
			continue
		}
		s.lastSnapCopy = text
		s.onCopy(text)
	}
}

func (s *terminalScreen) paddingMatches(x, y float32) bool {
	return s.padding == terminalPadding(x, y)
}

func (s *terminalScreen) resumeKeyboard() { s.conn.paused.Store(false) }

// applyLook gives the screen the palette, font, cursor and copy-on-select
// chosen elsewhere, without making it again: what the terminal holds and
// the focus it has stay as they are.
func (s *terminalScreen) applyLook(pal Palette, cursorStyle string, fontSize float32, copyOnSelect bool) {
	if s.pal != pal {
		s.pal = pal
		s.view.SetTheme(terminalPaletteForInput(pal, s.typing.Load()), nil)
	}
	fontSize = terminalFontSize(fontSize)
	if s.fontSize != fontSize {
		s.fontSize = fontSize
		s.view.SetFont(terminal.Font{Size: fontSize})
	}
	if s.cursorStyle != cursorStyle {
		s.cursorStyle = cursorStyle
		if !s.typing.Load() {
			_, seq := terminalCursorOption(cursorStyle)
			s.view.Feed([]byte(seq))
		}
	}
	if s.copyOnSelect != copyOnSelect {
		s.copyOnSelect = copyOnSelect
		mode := terminal.CopyOnSelectNone
		if copyOnSelect {
			mode = terminal.CopyOnSelectClipboard
		}
		s.view.SetCopyOnSelect(mode)
	}
}

// noteSize takes the grid's size as the pane painted it, and the screen
// it shows: a resize reaches the terminal here, as it paints.
func (s *terminalScreen) noteSize(t *termPane) {
	cols, rows := s.view.Size()
	if t.screen != s.last || cols != s.cols || rows != s.rows {
		patchColumns := 0
		if cols == s.cols && rows == s.rows {
			patchColumns = cols
		}
		if !s.live.Load() {
			s.feedSnapshot(snapshotVT(s.last, t.screen, patchColumns))
			if s.typing.Load() && t.screen != s.last {
				s.finishInput()
			}
		}
		s.last, s.cols, s.rows = t.screen, cols, rows
	}
}

// armResizeRetry schedules one retry after a failed or closed terminal control
// stream. It runs from both the grid draw and the pane revision watch: a failed
// resize does not change the grid's key, so the draw alone would never run
// again and a remote pane could sit with no control stream and swallow every
// keystroke forever.
func (s *terminalScreen) armResizeRetry(c *ui.Context) {
	if s == nil || c == nil || s.resizeRetryAt.IsZero() || s.resizeRetryArmed {
		return
	}
	remaining := s.resizeRetryAt.Sub(c.Now())
	if remaining <= 0 {
		s.resizeRetryAt = time.Time{}
		go s.conn.retryResize()
		return
	}
	s.resizeRetryArmed = true
	c.After(remaining, func() {
		s.resizeRetryArmed = false
		s.resizeRetryAt = time.Time{}
		go s.conn.retryResize()
	})
}

func (s *terminalScreen) draw(t *termPane, pal Palette, cursorStyle string, fontSize float32, copyOnSelect, ready, selected bool) bool {
	c := ui.Current()
	s.armResizeRetry(c)
	s.applyLook(pal, cursorStyle, fontSize, copyOnSelect)
	s.allowCursor(selected)
	s.noteSize(t)
	grid := terminal.View(s.view).Key("terminal-grid:"+t.key.ID).Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).
		Label(S("terminal.grid")).Description(S("terminal.keyboardHint")).FocusRing(true)
	if s.app != nil {
		grid = grid.OnKey(func(k ui.KeyEvent) bool {
			if rows := s.scrollKeyRows(k.Mods, k.Key); rows != 0 && s.scrollHistory != nil && s.scrollHistory(rows) {
				return true
			}
			if terminalOwnsKey(k.Mods, k.Key) || k.Mods&ui.Super != 0 {
				return false
			}
			return s.app.handleShortcutKey(k.Mods, k.Key)
		})
	}
	if s.toggleChord != nil {
		if chord := s.toggleChord(); !chord.IsZero() {
			grid = grid.OnShortcut(chord.Mods, chord.Key, s.toggleTerminal)
		}
	}
	s.ready = ready
	if t.focusGrid || t.nativeFocused && selected {
		// Keep a persistent grid focused across a remount, but never let an
		// unfocused split tile's stale flag pull focus away from the selected
		// one. A focus request that cannot land during this build stays pending
		// for the retry rather than being dropped.
		if s.app != nil && s.app.navigationBlocked() {
			t.focusGrid = true
		} else {
			grid.Focus()
			if grid.Focused() {
				t.focusGrid = false
			} else if s.app != nil {
				t.focusGrid = true
				s.app.retryPaneGridFocus(c, t)
			}
		}
	}

	s.grid = grid
	// The cursor is the terminal's own, and it follows the focus as it
	// changes: the pane is not made again for a press on its keyboard button.
	grid.OnFocus(func(on bool) {
		// The pane is not made again for a press on its keyboard button:
		// what that press decided is kept here as it happens, the bytes it
		// takes too.
		t.nativeFocused = on
		s.conn.ready.Store(on && s.ready)
		if s.live.Load() {
			return
		}
		if on == s.cursor && s.initialized {
			return
		}
		if on {
			s.view.Feed([]byte("\x1b[?25h"))
		} else {
			s.view.Feed([]byte("\x1b[?25l"))
		}
		s.cursor, s.initialized = on, true
	})
	// Clicking inside the terminal grid gives it keyboard focus naturally, and
	// focuses its pane first when the screen holds more than one.
	grid.OnClick(func() {
		if s.onFocus != nil {
			s.onFocus()
		}
		if !grid.Focused() {
			grid.Focus()
		}
	})
	focused := grid.Focused()
	if !s.live.Load() {
		if cursor := ready && focused; cursor != s.cursor || !s.initialized {
			if cursor {
				s.view.Feed([]byte("\x1b[?25h"))
			} else {
				s.view.Feed([]byte("\x1b[?25l"))
			}
			s.cursor, s.initialized = cursor, true
		}
	}
	s.conn.ready.Store(ready && focused)
	return focused
}

// terminalOwnsKey reports whether a chord belongs to the terminal program
// rather than to a roost shortcut. Terminals send Ctrl and Alt chords to the
// program (Ctrl+W, Ctrl+R, Alt+Left, Ctrl+Backspace...), and roost's own
// commands keep chords with Shift, session switching and settings. A Command
// chord on macOS is left to the terminal's own keybinds, and the window's
// shortcut runs the ones the terminal leaves.
func terminalOwnsKey(mods ui.Modifiers, key ui.Key) bool {
	if mods&(ui.Super|ui.Shift) != 0 || mods&(ui.Ctrl|ui.Alt) == 0 {
		return false
	}
	switch key {
	case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown,
		ui.KeyBackspace, ui.KeyDelete, ui.KeyInsert,
		ui.KeyHome, ui.KeyEnd, ui.KeyTab, ui.KeyEnter, ui.KeyEscape, ui.KeySpace:
		return true
	case ui.KeyPageUp, ui.KeyPageDown:
		// Ctrl+PageUp/Down switch sessions; Alt+PageUp/Down are page keys.
		return mods&ui.Alt != 0
	}
	if key >= ui.KeyA && key <= ui.KeyZ {
		return true
	}
	return mods&ui.Alt != 0 && key >= ui.Key0 && key <= ui.Key9
}

// scrollKeyRows maps the keyboard scroll chords Ghostty binds to a number of
// rows, negative up. This pane keeps no local scrollback, so the key scrolls
// the runtime's history as the wheel does instead of being swallowed by an
// action over an empty scrollback.
func (s *terminalScreen) scrollKeyRows(mods ui.Modifiers, key ui.Key) int {
	if s == nil || s.rows <= 0 {
		return 0
	}
	page := max(s.rows-1, 1)
	top := page * 1000
	scroll := false
	switch runtime.GOOS {
	case "darwin":
		scroll = mods == ui.Shift && (key == ui.KeyPageUp || key == ui.KeyPageDown) ||
			mods == ui.Super && (key == ui.KeyPageUp || key == ui.KeyPageDown || key == ui.KeyHome || key == ui.KeyEnd)
	case "windows":
		scroll = mods == ui.Shift && (key == ui.KeyPageUp || key == ui.KeyPageDown) ||
			mods == ui.Ctrl|ui.Shift && (key == ui.KeyPageUp || key == ui.KeyPageDown || key == ui.KeyHome || key == ui.KeyEnd)
	default:
		scroll = mods == ui.Shift && (key == ui.KeyPageUp || key == ui.KeyPageDown || key == ui.KeyHome || key == ui.KeyEnd)
	}
	if !scroll {
		return 0
	}
	switch key {
	case ui.KeyPageUp:
		return -page
	case ui.KeyPageDown:
		return page
	case ui.KeyHome:
		return -top
	case ui.KeyEnd:
		return top
	}
	return 0
}

// setReady follows whether the pane can take keys without remaking the grid:
// connection, error and overlay state change readiness while the focused grid
// stays mounted, so a dialog still has the same node to give the keyboard back
// to and the stream's readiness follows.
func (s *terminalScreen) setReady(t *termPane, ready bool) {
	if s == nil || s.ready == ready {
		return
	}
	s.ready = ready
	focused := s.grid.Valid() && s.grid.Focused()
	s.conn.ready.Store(ready && focused)
	if t != nil {
		t.nativeFocused = focused
	}
	if s.live.Load() {
		return
	}
	cursor := ready && focused
	if cursor == s.cursor && s.initialized {
		return
	}
	if cursor {
		s.view.Feed([]byte("\x1b[?25h"))
	} else {
		s.view.Feed([]byte("\x1b[?25l"))
	}
	s.cursor, s.initialized = cursor, true
}
