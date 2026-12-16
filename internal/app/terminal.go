package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"
)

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
	scroll        *ui.ScrollState
	native        *terminalScreen
	nativeTried   bool
	nativeFocused bool
	focusGrid     bool
	pasteErr      error
	keyErr        error
	resizeErr     error
	inputReceived bool
	historyDirty  bool
	cwd           string
	err           error
}
type terminalInputDraft struct {
	text    *ui.Signal[string]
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
	return a.termOpen.Get() && a.term != nil && a.term.original
}
func (a *App) terminalHasKeyboardFocus() bool {
	return a.originalTerminalVisible() && a.term.nativeFocused && a.term.keyErr == nil && a.connected(a.term.key)
}
func (a *App) hasOriginalTerminal() bool {
	return a.hasSel.Get() && a.capsOf(a.selected.Get()).Has(core.CapTerminal)
}
func (a *App) openTerminal() {
	s, ok := a.session()
	if !ok {
		return
	}
	if a.originalTerminalVisible() && identityOf(a.term.pane) == identityOf(s) {
		if !a.terminalOnly() {
			a.returnToChat()
		}
		return
	}
	a.closeTerminal()
	a.closeFind()
	a.turnGlide = turnGlide{}
	a.term = &termPane{original: true, key: s.Key(), pane: s, source: a.sourceOf(s.Source), scroll: ui.NewScrollState()}
	a.term.input = a.terminalInputs[identityOf(s)]
	delete(a.terminalInputs, identityOf(s))
	if a.term.input == nil {
		a.term.input = &terminalInputDraft{text: ui.NewSignal("")}
	}
	a.termOpen.Set(true)
	a.readTerminal()
}

func (a *App) returnToChat() {
	dirty := a.term != nil && a.term.historyDirty && a.term.key == a.selected.Peek()
	a.closeTerminal()
	if dirty {
		a.refreshTranscript()
	}
}

func (a *App) readTerminal() {
	t := a.term
	if t == nil || !t.original || !a.termOpen.Get() || t.loading {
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
			if a.client != cl || a.term != t || t.seq != seq || !a.termOpen.Get() {
				return
			}
			t.loading, t.cancel = false, nil
			if err == nil && (t.pane.Workspace != "" && t.pane.Workspace != screen.Workspace || t.pane.Tab != "" && t.pane.Tab != screen.Tab || !t.readAt.IsZero() && t.screen.Workspace != screen.Workspace) {
				err = errors.New(S("terminal.targetChanged"))
			}
			if err != nil {
				t.err = err
				return
			}
			if t.scroll.Y() >= t.scroll.MaxY()-1 {
				t.scroll.ScrollTo(0, math.MaxFloat32)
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
func (a *App) closeTerminal() {
	if a.term != nil && a.term.input != nil && a.term.input.text.Get() != "" {
		if a.terminalInputs == nil {
			a.terminalInputs = map[
			// termPane holds a view of an existing herdr pane or a local auxiliary shell.
			// err is why it could not start, shown in the pane rather than as a crash.
			// openTerminal toggles between Chat and the selected pane's Terminal view.
			// Only the turn glide is cancelled here. transcriptScroll is the offset the
			// hidden transcript keeps while the terminal owns the pane, and clearing it
			// is what made coming back from the terminal jump to the top of the
			// conversation: the framework leaves a hidden list's offset alone
			// (ui/layout.go: a hidden element is not laid out, and what is inside it
			// keeps its scroll offsets), so resetting it here threw that away.
			// closeTerminal cancels reads and closes only a roost-owned auxiliary shell.
			// terminalView draws the pane, or the reason it could not start.
			// The native grid keeps its own selection and scrollback. A source without
			// keystroke support keeps the explicit line field below the screen.
			// Give the pane time to echo a short burst of keystrokes before reading.
			// The shared canvas is uniform here. Tint and a lit rim give the terminal
			// the same depth as the sidebar lens without blurring the full pane per frame.
			// Splitting comes right after making a tab, because they are the same kind of
			// thing: another terminal, either beside this one in the tab row or beside it
			// inside the tab.
			// Copy the entire returned text, not just visible lines, with the successful
			// read's identity/time and truncation warning. No promise of full scrollback.
			// terminalAvailable reports whether the feature can work here: a phone has no
			// shell to give, so the entry is not drawn there rather than failing on a
			// click.
			// openTerminalIn shows a shell in a directory, whether or not a session is
			// open: a row's menu uses it to go to that session's project.
			// copyText puts text on the system clipboard, and says so: a copy that shows
			// nothing leaves a person unsure it happened.
			terminalIdentity]*terminalInputDraft{}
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
	a.termOpen.Set(false)
	a.refresh()
}
func (a *App) terminalView() {
	if a.term == nil {
		return
	}
	if a.term.original {
		a.originalTerminalView()
		return
	}
	if a.term.err != nil {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space8), style.Padding(Space24)).Children(func() {
			ui.Text(S("terminal.failed")).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(a.pal.Text))
			ui.Text(a.term.err.Error()).Style(style.FontSize(12), style.TextColor(a.pal.Blocked), style.MaxWidth(480))
			ui.Text(S("terminal.hint")).Style(style.FontSize(12), style.TextColor(a.pal.Text3), style.MaxWidth(480))
			a.button(S("action.dismiss")).OnClick(func() {
				a.closeTerminal()
			})
		})
		return
	}
	t := a.term
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(Space4, Space12), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			a.label(S("terminal.title"), a.pal.Text3)
			if t.cwd != "" {
				ui.Text(t.cwd).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
			ui.Spacer()
			iconSquare("close", S("terminal.close"), a.tapSize(24)).OnClick(func() {
				a.closeTerminal()
			})
		})
		if a.term == t {
			auxiliaryTerminalView(t.term)
		}
	})
}
func (a *App) originalTerminalView() {
	c := ui.Current()
	t := a.term
	// A read may finish after the pane mounted. Keep the grid mounted across
	// snapshots, but replace the loading view when its renderer arrives.
	type paneState struct {
		native                   *terminalScreen
		current, keyboard, ready bool
	}
	ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
		if a.term != t || t.native == nil {
			return
		}
		st := a.settings.Get()
		if !t.native.paddingMatches(st.TerminalPaddingX, st.TerminalPaddingY) {
			t.native.Close()
			t.native, _ = a.newTerminalScreen(t)
		}
	})
	state := ui.NewMemo(func() paneState {
		a.rev.Get()
		s, exists := a.client.Session(t.key)
		current := exists && identityOf(s) == identityOf(t.pane) && a.connected(t.key)
		keyboard := false
		if conn, ok := a.client.Conn(t.key.Source); ok && t.native != nil && conn.Caps.Has(core.CapTerminal|core.CapKeys) {
			_, keyboard = conn.Adapter.(adapter.TerminalKeys)
		}
		return paneState{t.native, current, keyboard, current && !t.readAt.IsZero() && t.err == nil && t.keyErr == nil && !a.navigationBlocked()}
	})
	ui.Watch(func() time.Duration {
		a.rev.Get()
		p := state.Get()
		if !p.keyboard || !p.ready || t.loading || c.WindowHidden().Get() || p.native.live.Load() {
			return 0
		}
		if t.inputReceived {
			return 40 * time.Millisecond
		}
		return 250 * time.Millisecond
	}, func(delay, _ time.Duration) {
		if delay > 0 {
			ui.OnCleanup(c.After(delay, func() {
				if a.term == t && t.native != nil && !t.native.live.Load() {
					t.inputReceived = false
					a.readTerminal()
				}
			}))
		}
	})
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, Space8, paneInset, Space8), style.Gap(Space4)).Children(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			a.terminalStatus(t, state.Get().current)
		})
		sheet := ui.Column().Key("terminal-glass").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Radius(RadiusPanel), style.Overflow(style.Clip))
		a.terminalGlass(sheet)
		// The grid's size is the layout's, and the layout answers as the
		// pane paints: what the screen shows follows there, without the
		// pane being made again.
		sheet.Draw(func(_ *ui.Painter, _ ui.Rect) {
			if a.term == t && t.native != nil {
				t.native.noteSize(t)
			}
		})
		sheet.Children(func() {
			ui.DynamicOn(state.Get, func(p paneState) {
				if p.native == nil {
					a.terminalTextView(t)
					return
				}
				st := a.settings.Get()
				t.nativeFocused = p.native.draw(t, a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect, p.keyboard && p.ready)
			})
			ui.Watch(func() uint64 { return a.rev.Get() }, func(_, _ uint64) {
				if a.term != t || t.native == nil {
					return
				}
				st := a.settings.Get()
				t.native.noteSize(t)
				t.native.applyLook(a.pal, st.TerminalCursor, st.TerminalFontSize, st.TerminalCopyOnSelect)
			})
		})
		ui.Show(func() bool { return !state.Get().keyboard }, func() {
			a.terminalInputView(t)
		})
	})
}
func (a *App) terminalGlass(sheet ui.Element) {
	c := ui.Current()
	if ui.Untrack(c.Preferences).ReduceTransparency {
		sheet.Style(style.Background(a.pal.Bg), style.BorderWidth(1), style.BorderColor(a.pal.Hairline))
		return
	}
	top, bottom, rim := a.pal.Elevated.Alpha(.24), a.pal.Bg.Alpha(.12), style.RGBA(255, 255, 255, .12)
	if a.pal.isLight() {
		top, bottom, rim = a.pal.Bg.Alpha(.50), a.pal.Bg.Alpha(.10), style.RGBA(255, 255, 255, .64)
	}
	sheet.Style(ui.GradientFill(ui.LinearGradient{From: top, To: bottom, Angle: 155}), style.BorderWidth(1), style.BorderColor(a.pal.Stroke)).DrawOver(func(p *ui.Painter, r ui.Rect) {
		p.Border(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}, rim, 1, RadiusPanel-1)
	})
}
func (a *App) terminalStatus(t *termPane, current bool) {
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
		ui.Text(message).Style(style.Padding(0, Space16), style.FontSize(FontLabel), style.TextColor(ink)).Selectable()
	}
}
func (a *App) terminalHeaderActions() {
	c := ui.Current()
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
	w, _ := windowSize(c)
	paneWidth := w
	if wide() {
		paneWidth -= a.sidebarWidth
	}
	compactTools := paneWidth < 600
	ui.Row().Style(style.Height(a.headerSurfaceHeight()), style.NoShrink(true), style.Gap(headerActionGap), style.Align(style.Center), style.Padding(Space4), style.Radius(RadiusPill)).Material(a.pal.barSurface()).Children(func() {
		if a.terminalCreator(t.key.Source) != nil {
			bareIconSquare("plus", S("terminal.new"), a.actionSize()).Disabled(a.creatingTerminal).OnClick(func() {
				a.createTerminal(t.pane)
			})
		}
		a.splitButtons(t.pane)
		if keyboard && !compactTools {
			b := bareIconSquare("keyboard", S("terminal.focus"), a.actionSize()).AccessSelected(t.nativeFocused).Disabled(!ready)
			if t.nativeFocused && ready {
				b.Style(style.Background(a.pal.Selected), style.Radius(RadiusPill))
			}
			b.OnClick(func() {
				t.focusGrid = true
				if t.native != nil && t.native.grid.Valid() {
					t.native.grid.Focus()
					t.focusGrid = false
				}
				a.refresh()
			})
		}
		glyph := "copy"
		if t.copied {
			glyph = "check"
		}
		if !compactTools {
			if a.closable(t.pane) {
				a.closeButton(t.pane)
			}
			bareIconSquare(glyph, S("terminal.copy"), a.actionSize()).Disabled(!hasSnapshot).OnClick(func() {
				t.copyErr = mygo.Clipboard.Write(transfer.TextData(snapshotText(t)), mygo.ClipboardOptions{})
				t.copied = t.copyErr == nil
			})
			bareIconSquare("refresh", S("header.refresh"), a.actionSize()).Disabled(t.loading || !(online && current)).OnClick(func() {
				t.keyErr, t.pasteErr = nil, nil
				if t.native != nil {
					t.native.resumeKeyboard()
				}
				a.readTerminal()
			})
			return
		}
		more := bareIconSquare("more", S("header.more"), a.actionSize())
		more.PopoverMenuButton(func(m *ui.Menu) {
			if keyboard {
				m.Item(S("terminal.focus")).Disabled(!ready).OnClick(func() {
					t.focusGrid = true
					if t.native != nil && t.native.grid.Valid() {
						t.native.grid.Focus()
						t.focusGrid = false
					}
					a.refresh()
				})
			}
			m.Item(S("terminal.copy")).Disabled(!hasSnapshot).OnClick(func() {
				t.copyErr = mygo.Clipboard.Write(transfer.TextData(snapshotText(t)), mygo.ClipboardOptions{})
				t.copied = t.copyErr == nil
			})
			m.Item(S("header.refresh")).Disabled(t.loading || !(online && current)).OnClick(func() {
				t.keyErr, t.pasteErr = nil, nil
				if t.native != nil {
					t.native.resumeKeyboard()
				}
				a.readTerminal()
			})
			if a.closable(t.pane) {
				m.Separator()
				m.Item(S("pane.close")).Disabled(a.closingSession).OnClick(func() {
					a.closeSession(t.pane)
				})
			}
		}, a.glassMenu())
	})
}
func (a *App) terminalTextView(t *termPane) {
	ui.ScrollView().Key(identityOf(t.pane)).Style(style.Grow(1), style.Width(style.Fill), style.Padding(Space12, Space16)).TrackScroll(t.scroll).Children(func() {
		ui.Text(func() string {
			a.rev.Get()
			if t.screen.Text != "" {
				return t.screen.Text
			}
			if !t.readAt.IsZero() {
				return S("terminal.empty")
			}
			if t.loading {
				return S("terminal.loading")
			}
			return ""
		}).Style(style.Font(MonoCode), style.FontSize(FontCode), style.FixedLineHeight(18), style.TextColor(a.pal.Text)).Selectable()
	})
}
func (a *App) terminalInputView(t *termPane) {
	conn, ok := a.client.Conn(t.key.Source)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return
	}
	if _, ok := conn.Adapter.(adapter.TerminalInput); !ok {
		return
	}
	draft := t.input
	ui.Dynamic(func() {
		a.rev.Get()
		if draft.err != nil {
			ui.Text(draft.err.Error()).Style(style.Padding(0, Space16), style.FontSize(12), style.TextColor(a.pal.Blocked)).Selectable()
		}
	})
	ui.Row().Style(style.Padding(0, Space12, Space4, Space12), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		in := a.textInput(draft.text)
		in.Placeholder(S("terminal.input"))
		in.Element = in.Element.Style(style.Grow(1), style.MinWidth(0), style.MinHeight(a.actionSize()))
		in.Label(S("terminal.input")).Disabled(func() bool { a.rev.Get(); return draft.sending })
		b := ui.ButtonBase().Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Radius(RadiusPill)).Label(S("terminal.submit")).Tooltip(S("terminal.submit")).Material(a.pal.primaryGlass()).Disabled(func() bool {
			a.rev.Get()
			return draft.sending || t.readAt.IsZero() || t.err != nil || strings.TrimSpace(draft.text.Get()) == ""
		})
		b = withGlassMaterial(b, a.pal.primaryGlass(), a.pal.primaryGlassHover(), a.pal.primaryGlassPressed())
		b.Children(func() {
			ui.Icon(icon("send")).Style(style.Width(16), style.Height(16), style.TextColor(a.pal.OnAccent))
		})
		b.OnClick(func() {
			a.submitTerminalInput(t)
		})
	})
}
func (a *App) submitTerminalInput(t *termPane) {
	draft := t.input
	if a.term != t || !a.originalTerminalVisible() || draft.sending || t.readAt.IsZero() || t.err != nil || strings.TrimSpace(draft.text.Get()) == "" || a.navigationBlocked() {
		return
	}
	if strings.ContainsFunc(draft.text.Get(), unicode.IsControl) {
		draft.err = errors.New(S("terminal.singleLine"))
		a.refresh()
		return
	}
	text, cl := draft.text.Get(), a.client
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
			draft.text.Set("")
			if a.originalTerminalVisible() && a.term.input == draft {
				a.readTerminal()
			} else if key := identityOf(t.pane); a.terminalInputs[key] == draft {
				delete(a.terminalInputs, key)
			}
		})
	}()
}
func snapshotText(t *termPane) string {
	lines := []string{S("terminal.original"), fmt.Sprintf(S("terminal.source"), t.source.Name+" · "+string(t.key.Source)), fmt.Sprintf(S("terminal.target"), t.key.ID)}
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
func terminalAvailable() bool {
	switch runtime.GOOS {
	case "ios", "android", "js":
		return false
	}
	return true
}
func (a *App) openTerminalIn(dir string) {
	if !terminalAvailable() {
		return
	}
	a.closeTerminal()
	if dir != "" && !dirExists(dir) {
		a.term = &termPane{err: fmt.Errorf("%s: %s", S("terminal.localDirMissing"), dir), scroll: ui.NewScrollState()}
		a.termOpen.Set(true)
		a.refresh()
		return
	}
	t, err := newAuxiliaryTerminal(dir)
	if err != nil {
		a.term = &termPane{err: err, scroll: ui.NewScrollState()}
		a.termOpen.Set(true)
		a.refresh()
		return
	}
	a.term = &termPane{term: t, cwd: dir, scroll: ui.NewScrollState()}
	a.termOpen.Set(true)
	a.refresh()
}
func (a *App) copyText(text string) {
	if text == "" {
		return
	}
	mygo.Clipboard.WriteText(text)
	a.toast(S("toast.copied"))
}
