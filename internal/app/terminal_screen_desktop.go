//go:build !android && !ios && !js

package app

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
)

type terminalScreen struct {
	view                *terminal.Terminal
	conn                *paneKeyboard
	last                adapter.Screen
	pal                 Palette
	cols, rows          int
	cursor, initialized bool
	cursorStyle         string
	fontSize            float32
	padding             terminal.Padding
	copyOnSelect        bool
	live                atomic.Bool
	typing              atomic.Bool
	resizeRetryAt       time.Time
}

// Herdr owns the terminal. MyGo has a display grid and an output sink for
// keyboard bytes. The read side waits for Close; Feed supplies rendered rows.
type paneKeyboard struct {
	ctx          context.Context
	stop         context.CancelFunc
	ready        atomic.Bool
	rawCapable   atomic.Bool
	rawReady     atomic.Bool
	paused       atomic.Bool
	send         func(context.Context, string, ...string) error
	sendBytes    func(context.Context, []byte) error
	resize       func(context.Context, int, int, int, int) error
	resizeResult func(error)
	release      func()
	failed       func(error)
	beginInput   func()
	inputDone    func()
	resizeMu     sync.Mutex
	rawMu        sync.Mutex
	pendingRaw   [][]byte
	size         [4]int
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
		p.flushRaw()
	} else {
		var unsupported *adapter.Unsupported
		if errors.As(err, &unsupported) {
			p.disableRaw()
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

var paneKeyName = map[string]string{
	"\r": "Enter", "\t": "Tab", "\x1b[Z": "shift+tab", "\x1b": "esc", "\x7f": "backspace",
	"\x1b[A": "up", "\x1b[B": "down", "\x1b[C": "right", "\x1b[D": "left",
	"\x1b[H": "home", "\x1b[F": "end", "\x1b[2~": "insert", "\x1b[3~": "delete",
	"\x1b[5~": "pageup", "\x1b[6~": "pagedown",
	"\x1bOP": "f1", "\x1bOQ": "f2", "\x1bOR": "f3", "\x1bOS": "f4",
	"\x1b[15~": "f5", "\x1b[17~": "f6", "\x1b[18~": "f7", "\x1b[19~": "f8",
	"\x1b[20~": "f9", "\x1b[21~": "f10", "\x1b[23~": "f11", "\x1b[24~": "f12",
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
	key := paneKeyName[text]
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
// wheel reports. The control stream is established by the terminal resize
// handshake, which can complete after the emulator has already produced input.
func (p *paneKeyboard) writeRaw(data []byte) {
	if len(data) == 0 {
		return
	}
	p.rawMu.Lock()
	defer p.rawMu.Unlock()
	if !p.rawReady.Load() {
		p.pendingRaw = append(p.pendingRaw, append([]byte(nil), data...))
		return
	}
	if err := p.sendRawLocked(data); err != nil {
		p.rawReady.Store(false)
		p.pendingRaw = append([][]byte{append([]byte(nil), data...)}, p.pendingRaw...)
		p.paused.Store(true)
		p.failed(err)
	}
}

// flushRaw releases reports queued before the control stream became writable.
// It runs under rawMu so a newly generated report cannot pass an older one.
func (p *paneKeyboard) flushRaw() {
	p.rawMu.Lock()
	defer p.rawMu.Unlock()
	if !p.rawCapable.Load() || p.sendBytes == nil || p.ctx.Err() != nil {
		return
	}
	p.rawReady.Store(true)
	for len(p.pendingRaw) > 0 {
		data := p.pendingRaw[0]
		if err := p.sendRawLocked(data); err != nil {
			p.rawReady.Store(false)
			p.paused.Store(true)
			p.failed(err)
			return
		}
		p.pendingRaw = p.pendingRaw[1:]
	}
}

func (p *paneKeyboard) sendRawLocked(data []byte) error {
	ctx, cancel := context.WithTimeout(p.ctx, 3*time.Second)
	defer cancel()
	return p.sendBytes(ctx, data)
}

func (p *paneKeyboard) disableRaw() {
	p.rawMu.Lock()
	p.rawCapable.Store(false)
	p.rawReady.Store(false)
	p.pendingRaw = nil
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
		theme.Cursor, theme.CursorText = ui.Hex("#000000"), ui.Hex("#ffffff")
	}
	theme.Selection, theme.SelectionText = p.Selected, p.Text
	return theme
}

func loadTerminalRenderer() error { return terminal.Load() }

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

func terminalFontSize(size float32) float32 {
	if size >= 11 && size <= 20 {
		return size
	}
	return FontCode
}

func terminalPadding(x, y float32) terminal.Padding {
	if x < 0 || x > 40 {
		x = 16
	}
	if y < 0 || y > 40 {
		y = 12
	}
	if x == 0 {
		x = 16
	}
	if y == 0 {
		y = 12
	}
	return terminal.Padding{X: x, Y: y}
}

func (a *App) newTerminalScreen(t *termPane) (*terminalScreen, error) {
	ctx, stop := context.WithCancel(a.ctx)
	cl, pane := a.client, t.pane
	var resize func(context.Context, int, int, int, int) error
	liveControl, rawInput := false, false
	if source, ok := cl.Conn(t.key.Source); ok {
		_, canResize := source.Adapter.(adapter.TerminalResizer)
		_, canOutput := source.Adapter.(adapter.TerminalOutputSink)
		liveControl = canResize && canOutput
		_, rawInput = source.Adapter.(adapter.TerminalByteSender)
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
					if a.term == t && a.client == cl {
						t.inputReceived, t.pasteErr = true, nil
					}
				})
			}
			return err
		}, failed: func(err error) {
			a.update(func() {
				if a.term == t && a.client == cl {
					t.keyErr = err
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
	vt, err := terminal.New(terminal.Options{
		Conn: conn, Theme: terminalPalette(a.pal), MinimumContrast: 4.5,
		Font: terminal.Font{Size: fontSize}, Cursor: cursorKind,
		CopyOnSelect: copyOnSelect, Padding: padding, Transparent: true, NoClipboardWrite: true,
		OnDrop: func([]string) bool { return true },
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
	if liveControl && rawInput {
		conn.rawCapable.Store(true)
		conn.sendBytes = func(ctx context.Context, data []byte) error {
			return cl.SendTerminalBytes(ctx, pane, data)
		}
	}
	screen := &terminalScreen{view: vt, conn: conn, pal: a.pal, cursorStyle: st.TerminalCursor, fontSize: fontSize, padding: padding, copyOnSelect: st.TerminalCopyOnSelect}
	conn.resizeResult = func(err error) {
		a.update(func() {
			if ctx.Err() != nil || a.term != t || a.client != cl || t.native != screen {
				return
			}
			t.resizeErr = err
			if err == nil && conn.rawCapable.Load() {
				t.keyErr = nil
				conn.paused.Store(false)
			}
			var unsupported *adapter.Unsupported
			if liveControl && err != nil && !errors.As(err, &unsupported) {
				screen.resizeRetryAt = time.Now().Add(time.Second)
			}
		})
	}
	conn.beginInput = func() {
		a.update(func() {
			if a.term == t && t.native == screen {
				screen.beginInput()
			}
		})
	}
	conn.inputDone = func() {
		if liveControl {
			return
		}
		a.update(func() {
			if a.term == t && t.native == screen {
				screen.finishInput()
			}
		})
	}

	if liveControl {
		cl.SetTerminalOutput(pane, func(frame []byte) {
			vt.Feed(frame)
			screen.live.Store(true)
			if screen.typing.Load() {
				a.update(func() {
					if a.term == t && t.native == screen {
						screen.finishInput()
					}
				})
			}
		}, func(err error) {
			conn.rawReady.Store(false)
			a.update(func() {
				if ctx.Err() != nil || a.term != t || a.client != cl || t.native != screen {
					return
				}
				screen.live.Store(false)
				t.resizeErr = err
				screen.resizeRetryAt = time.Now().Add(time.Second)
				t.nextRead = time.Time{}
				a.readTerminal()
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

func (s *terminalScreen) paddingMatches(x, y float32) bool {
	return s.padding == terminalPadding(x, y)
}

func (s *terminalScreen) resumeKeyboard() { s.conn.paused.Store(false) }

func (s *terminalScreen) draw(c *ui.Context, t *termPane, pal Palette, cursorStyle string, fontSize float32, copyOnSelect, ready bool) bool {
	if !s.resizeRetryAt.IsZero() && !c.WindowHidden() {
		if remaining := s.resizeRetryAt.Sub(c.Now()); remaining > 0 {
			c.After(remaining)
		} else {
			s.resizeRetryAt = time.Time{}
			go s.conn.retryResize()
		}
	}
	if s.pal != pal {
		s.pal = pal
		s.view.SetTheme(terminalPaletteForInput(pal, s.typing.Load()), nil)
	}
	fontSize = terminalFontSize(fontSize)
	if s.fontSize != fontSize {
		s.fontSize = fontSize
		s.view.SetFont(terminal.Font{Size: fontSize})
	}
	copyMode := terminal.CopyOnSelectNone
	if copyOnSelect {
		copyMode = terminal.CopyOnSelectClipboard
	}
	if s.copyOnSelect != copyOnSelect {
		s.copyOnSelect = copyOnSelect
		s.view.SetCopyOnSelect(copyMode)
	}
	if s.cursorStyle != cursorStyle {
		s.cursorStyle = cursorStyle
		if !s.typing.Load() {
			_, seq := terminalCursorOption(cursorStyle)
			s.view.Feed([]byte(seq))
		}
	}
	cols, rows := s.view.Size()
	if t.screen != s.last || cols != s.cols || rows != s.rows {
		patchColumns := 0
		if cols == s.cols && rows == s.rows {
			patchColumns = cols
		}
		// A live ANSI stream owns the emulator state. The initial snapshot is
		// still useful before the first frame arrives, but later polling must
		// never replay text over a full-screen TUI's cursor and alternate screen.
		if !s.live.Load() {
			s.view.Feed(snapshotVT(s.last, t.screen, patchColumns))
			if s.typing.Load() && t.screen != s.last {
				s.finishInput()
			}
		}
		s.last, s.cols, s.rows = t.screen, cols, rows
	}
	grid := terminal.View(c.Key("terminal-grid"), s.view).Grow(1).FillWidth().MinHeight(0).
		Label(S("terminal.grid")).Description(S("terminal.keyboardHint")).FocusRing(true)
	if t.focusGrid {
		grid.Focus()
		t.focusGrid = false
	}
	// Clicking inside the terminal grid gives it keyboard focus naturally.
	if grid.Clicked() && !grid.Focused() {
		grid.Focus()
	}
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
