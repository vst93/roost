package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

// termPane holds a view of an existing herdr pane or a local auxiliary shell.
type termPane struct {
	term          *auxiliaryTerminal
	original      bool
	source        core.Source
	screen        adapter.Screen
	readAt        time.Time
	loading       bool
	copied        bool
	copyErr       error
	cancel        context.CancelFunc
	seq           uint64
	key           core.SessionKey
	pane          core.Session
	input         *terminalInputDraft
	scroll        ui.ScrollState
	native        *terminalScreen
	nativeTried   bool
	nativeFocused bool
	focusGrid     bool
	pasteErr      error
	keyErr        error
	resizeErr     error
	nextRead      time.Time
	inputReceived bool
	cwd           string
	// err is why it could not start, shown in the pane rather than as a crash.
	err error
}

type terminalInputDraft struct {
	text    string
	sending bool
	err     error
}

type terminalIdentity struct {
	key                      core.SessionKey
	workspace, tab, terminal string
}

func identityOf(s core.Session) terminalIdentity {
	return terminalIdentity{s.Key(), s.Workspace, s.Tab, s.TerminalID}
}

func (a *App) terminalOnly() bool {
	s, ok := a.session()
	if ok {
		return s.TerminalOnly
	}
	return a.originalTerminalVisible() && a.term.pane.TerminalOnly
}

func (a *App) originalTerminalVisible() bool {
	return a.termOpen && a.term != nil && a.term.original
}

func (a *App) terminalHasKeyboardFocus() bool {
	return a.originalTerminalVisible() && a.term.nativeFocused && a.term.keyErr == nil && a.connected(a.term.key)
}

func (a *App) hasOriginalTerminal() bool {
	return a.hasSel && a.capsOf(a.selected).Has(core.CapTerminal)
}

// openTerminal toggles between Chat and the selected pane's Terminal view.
func (a *App) openTerminal() {
	s, ok := a.session()
	if !ok {
		return
	}
	if a.originalTerminalVisible() && identityOf(a.term.pane) == identityOf(s) {
		if !a.terminalOnly() {
			a.closeTerminal()
		}
		return
	}
	a.closeTerminal()
	a.closeFind()
	// Only the turn glide is cancelled here. transcriptScroll is the offset the
	// hidden transcript keeps while the terminal owns the pane, and clearing it
	// is what made coming back from the terminal jump to the top of the
	// conversation: the framework leaves a hidden list's offset alone
	// (ui/layout.go: a hidden element is not laid out, and what is inside it
	// keeps its scroll offsets), so resetting it here threw that away.
	a.turnGlide = turnGlide{}
	a.term = &termPane{original: true, key: s.Key(), pane: s, source: a.sourceOf(s.Source)}
	a.term.input = a.terminalInputs[identityOf(s)]
	delete(a.terminalInputs, identityOf(s))
	if a.term.input == nil {
		a.term.input = &terminalInputDraft{}
	}
	a.termOpen = true
	a.readTerminal()
}

func (a *App) readTerminal() {
	t := a.term
	if t == nil || !t.original || !a.termOpen || t.loading {
		return
	}
	t.seq++
	seq, cl := t.seq, a.client
	t.err = nil
	if s, ok := a.session(); !ok || identityOf(s) != identityOf(t.pane) {
		t.err = errors.New(S("terminal.targetChanged"))
		a.refresh()
		return
	}
	if !a.connected(t.key) {
		t.err = errors.New(S("composer.offlineHint"))
		a.refresh()
		return
	}
	conn, _ := cl.Conn(t.key.Source)
	if _, ok := conn.Adapter.(adapter.ScreenReader); !ok || !conn.Caps.Has(core.CapTerminal) {
		t.err = errors.New(S("terminal.unsupported"))
		a.refresh()
		return
	}
	tryNative := !t.nativeTried && !a.phone()
	ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
	t.cancel = cancel
	t.loading = true
	a.refresh()
	go func() {
		defer cancel()
		screen, err := cl.ReadScreen(ctx, t.key)
		var renderErr error
		if err == nil && tryNative {
			renderErr = loadTerminalRenderer()
		}
		a.update(func() {
			if a.client != cl || a.term != t || t.seq != seq || !a.termOpen {
				return
			}
			t.loading, t.cancel = false, nil
			if err == nil && (t.pane.Workspace != "" && t.pane.Workspace != screen.Workspace ||
				t.pane.Tab != "" && t.pane.Tab != screen.Tab ||
				!t.readAt.IsZero() && t.screen.Workspace != screen.Workspace) {
				err = errors.New(S("terminal.targetChanged"))
			}
			if err != nil {
				t.err = err
				return
			}
			if t.scroll.Y >= t.scroll.MaxY-1 {
				t.scroll.Y = math.MaxFloat32
			}
			if t.screen != screen {
				t.copied, t.copyErr = false, nil
			}
			t.screen, t.readAt = screen, time.Now()
			if tryNative {
				t.nativeTried = true
				if renderErr == nil {
					t.native, _ = a.newTerminalScreen(t)
				}
			}
		})
	}()
}

// closeTerminal cancels reads and closes only a roost-owned auxiliary shell.
func (a *App) closeTerminal() {
	if a.term != nil && a.term.input != nil && a.term.input.text != "" {
		if a.terminalInputs == nil {
			a.terminalInputs = map[terminalIdentity]*terminalInputDraft{}
		}
		a.terminalInputs[identityOf(a.term.pane)] = a.term.input
	}
	if a.term != nil && a.term.cancel != nil {
		a.term.cancel()
		a.term.seq++
	}
	if a.term != nil && a.term.native != nil {
		a.term.native.Close()
	}
	if a.term != nil && a.term.term != nil {
		a.term.term.Close()
	}
	a.term = nil
	a.termOpen = false
	a.refresh()
}

// terminalView draws the pane, or the reason it could not start.
func (a *App) terminalView(c *ui.Context) {
	if a.term == nil {
		return
	}
	if a.term.original {
		a.originalTerminalView(c)
		return
	}
	if a.term.err != nil {
		ui.Column(c).Fill().Center().Gap(Space8).Padding(Space24).Children(func() {
			ui.Text(c, S("terminal.failed")).FontSize(13).Bold().TextColor(a.pal.Text)
			ui.Text(c, a.term.err.Error()).FontSize(12).TextColor(a.pal.Blocked).MaxWidth(480)
			ui.Text(c, S("terminal.hint")).FontSize(12).TextColor(a.pal.Text3).MaxWidth(480)
			if a.button(c, S("action.dismiss")).Clicked() {
				a.closeTerminal()
			}
		})
		return
	}
	t := a.term
	ui.Column(c).Fill().Children(func() {
		ui.Row(c).Padding(Space4, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
			a.label(c, S("terminal.title"), a.pal.Text3)
			if t.cwd != "" {
				ui.Text(c, t.cwd).FontSize(11).TextColor(a.pal.Text3)
			}
			ui.Spacer(c)
			if b := iconSquare(c, "close", S("terminal.close"), a.tapSize(24)); b.Clicked() {
				a.closeTerminal()
			}
		})
		if a.term == t {
			auxiliaryTerminalView(c, t.term)
		}
	})
}

// The native grid keeps its own selection and scrollback. A source without
// keystroke support keeps the explicit line field below the screen.
func (a *App) originalTerminalView(c *ui.Context) {
	t := a.term
	online := a.connected(t.key)
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane)
	hasSnapshot := !t.readAt.IsZero()
	ready := online && current && hasSnapshot && t.err == nil
	conn, _ := a.client.Conn(t.key.Source)
	keyboard := false
	if conn != nil && conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		_, keyboard = conn.Adapter.(adapter.TerminalKeys)
	}
	keyboard = keyboard && t.native != nil
	if keyboard && ready && !t.loading && !c.WindowHidden() && t.keyErr == nil && (t.native == nil || !t.native.live.Load()) {
		const interval = 250 * time.Millisecond
		now := c.Now()
		if t.nextRead.IsZero() {
			t.nextRead = now.Add(interval)
		}
		if t.inputReceived {
			// Give the pane time to echo a short burst of keystrokes before reading.
			if soon := now.Add(40 * time.Millisecond); t.nextRead.After(soon) {
				t.nextRead = soon
			}
			t.inputReceived = false
		}
		if !now.Before(t.nextRead) {
			t.nextRead = now.Add(interval)
			a.readTerminal()
		}
		c.After(t.nextRead.Sub(now))
	}
	ui.Column(c).Fill().Padding(0, Space8, paneInset, Space8).Gap(Space4).Children(func() {
		a.terminalStatus(c, t, online && current)
		sheet := ui.Column(c.Key("terminal-glass")).Grow(1).FillWidth().MinHeight(0).
			Radius(RadiusPanel).Clip()
		a.terminalGlass(c, sheet)
		sheet.Children(func() {
			if t.native != nil {
				st := a.settings.Get()
				if !t.native.paddingMatches(st.TerminalPaddingX, st.TerminalPaddingY) {
					t.native.Close()
					t.native, _ = a.newTerminalScreen(t)
				}
				if t.native != nil {
					t.nativeFocused = t.native.draw(c, t, a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect, keyboard && ready && t.keyErr == nil && !a.navigationBlocked())
				}
				return
			}
			a.terminalTextView(c, t, hasSnapshot)
		})
		if a.term == t && !keyboard {
			a.terminalInputView(c, t, ready)
		}
	})
}

// The shared canvas is uniform here. Tint and a lit rim give the terminal
// the same depth as the sidebar lens without blurring the full pane per frame.
func (a *App) terminalGlass(c *ui.Context, sheet ui.Element) {
	if c.Preferences().ReduceTransparency {
		sheet.Background(a.pal.Bg).Border(1, a.pal.Hairline)
		return
	}
	top, bottom, rim := a.pal.Elevated.Alpha(.24), a.pal.Bg.Alpha(.12), ui.RGBA(255, 255, 255, .12)
	if a.pal.isLight() {
		top, bottom, rim = a.pal.Bg.Alpha(.50), a.pal.Bg.Alpha(.10), ui.RGBA(255, 255, 255, .64)
	}
	sheet.Gradient(top, bottom, 155).Border(1, a.pal.Stroke).DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.Stroke(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, rim, RadiusPanel-1, 1)
	})
}

func (a *App) terminalStatus(c *ui.Context, t *termPane, current bool) {
	var message string
	ink := a.pal.Text2
	switch {
	case t.copyErr != nil:
		message, ink = S("terminal.copyFailed"), a.pal.Blocked
	case t.keyErr != nil:
		message, ink = S("terminal.inputFailed")+" "+t.keyErr.Error(), a.pal.Blocked
	case t.resizeErr != nil:
		message, ink = S("terminal.resizeFailed")+" "+t.resizeErr.Error(), a.pal.Blocked
	case t.pasteErr != nil:
		message, ink = t.pasteErr.Error(), a.pal.Working
	case t.err != nil:
		message, ink = S("terminal.readFailed")+" "+t.err.Error(), a.pal.Blocked
	case !t.readAt.IsZero() && !current:
		message, ink = S("terminal.cached"), a.pal.Working
	}
	if message != "" {
		ui.Text(c, message).Padding(0, Space16).FontSize(FontLabel).TextColor(ink).Selectable()
	}
}

func (a *App) terminalHeaderActions(c *ui.Context) {
	t := a.term
	if t == nil || !t.original {
		return
	}
	online := a.connected(t.key)
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane)
	hasSnapshot := !t.readAt.IsZero()
	ready := online && current && hasSnapshot && t.err == nil && t.keyErr == nil
	conn, _ := a.client.Conn(t.key.Source)
	keyboard := conn != nil && conn.Caps.Has(core.CapTerminal|core.CapKeys)
	if keyboard {
		_, keyboard = conn.Adapter.(adapter.TerminalKeys)
	}
	keyboard = keyboard && t.native != nil
	w, _ := c.Size()
	compactTools := w < 540
	// The workspace's tabs sit before the tools: they are where a person goes, and
	// the tools are what they do once there. A strip on the right of a header is a
	// strip read after the buttons, which is the wrong order for a navigation.
	a.workspaceTabs(c, t.pane)
	ui.Row(c).Height(a.headerSurfaceHeight()).Shrink(0).Gap(headerActionGap).AlignItems(ui.Center).Padding(Space4).
		Radius(RadiusPill).Material(a.pal.barSurface()).Children(func() {
		if a.terminalCreator(t.key.Source) != nil && bareIconSquare(c, "plus", S("terminal.new"), a.actionSize()).Disabled(a.creatingTerminal).Clicked() {
			a.createTerminal(t.pane)
		}
		if keyboard && !compactTools {
			b := bareIconSquare(c.Key("focus-grid"), "keyboard", S("terminal.focus"), a.actionSize()).AccessSelected(t.nativeFocused).Disabled(!ready)
			if t.nativeFocused && ready {
				b.Background(a.pal.Selected).Radius(RadiusPill)
			}
			if b.Clicked() {
				t.focusGrid = true
			}
		}
		glyph := "copy"
		if t.copied {
			glyph = "check"
		}
		if !compactTools {
			if bareIconSquare(c.Key("copy-screen"), glyph, S("terminal.copy"), a.actionSize()).Disabled(!hasSnapshot).Clicked() {
				t.copyErr = mygo.Clipboard.Write(transfer.TextData(snapshotText(t)), mygo.ClipboardOptions{})
				t.copied = t.copyErr == nil
			}
			if bareIconSquare(c.Key("refresh-screen"), "refresh", S("header.refresh"), a.actionSize()).Disabled(t.loading || !(online && current)).Clicked() {
				t.keyErr, t.pasteErr = nil, nil
				if t.native != nil {
					t.native.resumeKeyboard()
				}
				a.readTerminal()
			}
			return
		}
		more := bareIconSquare(c, "more", S("header.more"), a.actionSize())
		more.PopoverMenuButton(func(m *ui.Menu) {
			if keyboard && m.Item(S("terminal.focus")).Disabled(!ready).Chosen() {
				t.focusGrid = true
			}
			if m.Item(S("terminal.copy")).Disabled(!hasSnapshot).Chosen() {
				t.copyErr = mygo.Clipboard.Write(transfer.TextData(snapshotText(t)), mygo.ClipboardOptions{})
				t.copied = t.copyErr == nil
			}
			if m.Item(S("header.refresh")).Disabled(t.loading || !(online && current)).Chosen() {
				t.keyErr, t.pasteErr = nil, nil
				if t.native != nil {
					t.native.resumeKeyboard()
				}
				a.readTerminal()
			}
		}, a.glassMenu())
	})
}

func (a *App) terminalTextView(c *ui.Context, t *termPane, hasSnapshot bool) {
	ui.Scroll(c.Key(identityOf(t.pane))).Grow(1).FillWidth().TrackScroll(&t.scroll).Padding(Space12, Space16).Children(func() {
		text := t.screen.Text
		if text == "" {
			if hasSnapshot {
				text = S("terminal.empty")
			} else if t.loading {
				text = S("terminal.loading")
			}
		}
		ui.Text(c, text).Font(MonoCode).FontSize(FontCode).FixedLineHeight(18).TextColor(a.pal.Text).Selectable()
	})
}

func (a *App) terminalInputView(c *ui.Context, t *termPane, ready bool) {
	conn, ok := a.client.Conn(t.key.Source)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return
	}
	if _, ok := conn.Adapter.(adapter.TerminalInput); !ok {
		return
	}
	draft := t.input
	if draft.err != nil {
		ui.Text(c, draft.err.Error()).Padding(0, Space16).FontSize(12).TextColor(a.pal.Blocked).Selectable()
	}
	ui.Row(c).Padding(0, Space12, Space4, Space12).Gap(Space8).AlignItems(ui.Center).Children(func() {
		a.textInput(c.Key(identityOf(t.pane)), &draft.text).Grow(1).MinWidth(0).MinHeight(a.actionSize()).
			Label(S("terminal.input")).Placeholder(S("terminal.input")).Disabled(draft.sending)
		b := ui.ButtonBase(c).Size(a.actionSize(), a.actionSize()).Radius(RadiusPill).
			Label(S("terminal.submit")).Tooltip(S("terminal.submit")).
			Material(a.pal.primaryGlass()).Disabled(!ready || draft.sending || strings.TrimSpace(draft.text) == "")
		if b.Pressed() {
			b.Material(a.pal.primaryGlassPressed())
		} else if b.Hovered() {
			b.Material(a.pal.primaryGlassHover())
		}
		b.Children(func() { ui.Icon(c, icon("send")).Size(16, 16).TextColor(a.pal.OnAccent) })
		if b.Clicked() {
			a.submitTerminalInput(t)
		}
	})
}

func (a *App) submitTerminalInput(t *termPane) {
	draft := t.input
	if a.term != t || !a.originalTerminalVisible() || draft.sending || t.readAt.IsZero() || t.err != nil || strings.TrimSpace(draft.text) == "" || a.navigationBlocked() {
		return
	}
	if strings.ContainsFunc(draft.text, unicode.IsControl) {
		draft.err = errors.New(S("terminal.singleLine"))
		a.refresh()
		return
	}
	text, cl := draft.text, a.client
	draft.sending, draft.err = true, nil
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		err := cl.SendTerminalInput(ctx, t.pane, text)
		a.update(func() {
			if a.client != cl {
				return
			}
			draft.sending = false
			if err != nil {
				draft.err = fmt.Errorf("%s %w", S("terminal.inputFailed"), err)
				return
			}
			draft.text = ""
			if a.originalTerminalVisible() && a.term.input == draft {
				a.readTerminal()
			} else if key := identityOf(t.pane); a.terminalInputs[key] == draft {
				delete(a.terminalInputs, key)
			}
		})
	}()
}

// Copy the entire returned text, not just visible lines, with the successful
// read's identity/time and truncation warning. No promise of full scrollback.
func snapshotText(t *termPane) string {
	lines := []string{S("terminal.original"),
		fmt.Sprintf(S("terminal.source"), t.source.Name+" · "+string(t.key.Source)),
		fmt.Sprintf(S("terminal.target"), t.key.ID)}
	if t.screen.Workspace != "" {
		lines = append(lines, fmt.Sprintf(S("terminal.workspace"), t.screen.Workspace))
	} else {
		lines = append(lines, S("terminal.noWorkspace"))
	}
	lines = append(lines, fmt.Sprintf(S("terminal.readAt"), t.readAt.Local().Format(time.RFC3339)))
	if t.screen.Truncated {
		lines = append(lines, S("terminal.truncated"))
	}
	return strings.Join(lines, "\n") + "\n\n" + t.screen.Text
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

// terminalAvailable reports whether the feature can work here: a phone has no
// shell to give, so the entry is not drawn there rather than failing on a
// click.
func terminalAvailable() bool {
	switch runtime.GOOS {
	case "ios", "android", "js":
		return false
	}
	return true
}

// openTerminalIn shows a shell in a directory, whether or not a session is
// open: a row's menu uses it to go to that session's project.
func (a *App) openTerminalIn(dir string) {
	if !terminalAvailable() {
		return
	}
	a.closeTerminal()
	if dir != "" && !dirExists(dir) {
		a.term = &termPane{err: fmt.Errorf("%s: %s", S("terminal.localDirMissing"), dir)}
		a.termOpen = true
		a.refresh()
		return
	}
	t, err := newAuxiliaryTerminal(dir)
	if err != nil {
		a.term = &termPane{err: err}
		a.termOpen = true
		a.refresh()
		return
	}
	a.term = &termPane{term: t, cwd: dir}
	a.termOpen = true
	a.refresh()
}

// copyText puts text on the system clipboard, and says so: a copy that shows
// nothing leaves a person unsure it happened.
func (a *App) copyText(text string) {
	if text == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
	a.toast(S("toast.copied"))
}
