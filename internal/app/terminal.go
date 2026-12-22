package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"math"
	"os"
	"runtime"
	"strings"
	"time"
	"unicode"
)

type termPane struct {
	term           *auxiliaryTerminal
	original       bool
	source         core.Source
	screen         adapter.Screen
	readAt         time.Time
	loading        bool
	copied         bool
	copyErr        error
	cancel         context.CancelFunc
	seq            uint64
	key            core.SessionKey
	pane           core.Session
	input          *terminalInputDraft
	inputEl        *ui.TextInputElement
	scroll         *ui.ScrollState
	native         *terminalScreen
	nativeTried    bool
	phone          *phoneTerminal
	nativeFocused  bool
	focusGrid      bool
	pasteErr       error
	keyErr         error
	resizeErr      error
	inputReceived  bool
	historyDirty   bool
	snapshotCached bool
	cwd            string
	err            error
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

// newScreenPane is one herdr pane opened as a terminal view: the focused pane
// or one tile of the screen its tab lays out.
func (a *App) newScreenPane(s core.Session) *termPane {
	if t := a.takeWarmTerm(s); t != nil {
		return t
	}
	t := &termPane{original: true, key: s.Key(), pane: s, source: a.sourceOf(s.Source), scroll: ui.NewScrollState()}
	t.input = a.terminalInputs[identityOf(s)]
	delete(a.terminalInputs, identityOf(s))
	if t.input == nil {
		t.input = &terminalInputDraft{text: ui.NewSignal("")}
	}
	// A cold revisit shows the last screen it painted while the fresh snapshot
	// and control stream are on their way, rather than a loading placeholder.
	// The text is not authoritative: the pane stays not-ready until the fresh
	// read lands, so input is not forwarded against a guessed state.
	if screen, ok := a.cachedTermScreen(s); ok {
		t.screen = screen
		t.snapshotCached = true
	}
	return t
}

// terminalSnapshotCache keeps the last painted screen of recently visited
// terminals after their live pane is evicted. Live panes are limited by SSH
// channel budgets (warmTerms); a plain text snapshot is cheap enough to keep
// for more panes and longer, like T3 Code's cached pre-detach terminal buffer.
const (
	termSnapshotLimit = 32
	termSnapshotTTL   = 30 * time.Minute
)

type termSnapshot struct {
	screen adapter.Screen
	at     time.Time
}

func (a *App) rememberTermScreen(t *termPane) {
	if t == nil || t.screen.Text == "" && t.screen.ANSI == "" {
		return
	}
	if a.termSnapshots == nil {
		a.termSnapshots = map[terminalIdentity]termSnapshot{}
	}
	now := time.Now()
	for id, snap := range a.termSnapshots {
		if now.Sub(snap.at) >= termSnapshotTTL {
			delete(a.termSnapshots, id)
		}
	}
	id := identityOf(t.pane)
	if _, exists := a.termSnapshots[id]; !exists && len(a.termSnapshots) >= termSnapshotLimit {
		var oldestID terminalIdentity
		var oldest time.Time
		found := false
		for key, snap := range a.termSnapshots {
			if !found || snap.at.Before(oldest) {
				oldestID, oldest, found = key, snap.at, true
			}
		}
		if found {
			delete(a.termSnapshots, oldestID)
		}
	}
	a.termSnapshots[id] = termSnapshot{screen: t.screen, at: now}
}

func (a *App) cachedTermScreen(s core.Session) (adapter.Screen, bool) {
	id := identityOf(s)
	snap, ok := a.termSnapshots[id]
	if !ok || time.Since(snap.at) >= termSnapshotTTL {
		return adapter.Screen{}, false
	}
	return snap.screen, true
}

func (a *App) dropTermSnapshot(key core.SessionKey) {
	for id := range a.termSnapshots {
		if id.key == key {
			delete(a.termSnapshots, id)
		}
	}
}

// Recently viewed terminal panes stay warm for a short while, as hidden tabs do
// in a browser: switching to another session and back reuses the live terminal
// control stream and its emulator instead of paying for a new SSH channel,
// resize handshake and screen fetch. The cache is bounded and expires, and an
// explicit close releases every entry at once.
const (
	termWarmLimit = 4
	termWarmTTL   = 2 * time.Minute
)

type warmTerm struct {
	pane  *termPane
	at    time.Time
	timer *time.Timer
}

func (a *App) putWarmTerm(t *termPane) {
	if t == nil {
		return
	}
	if !t.original || t.native == nil && t.phone == nil {
		a.closeTermPane(t)
		return
	}
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
		t.seq++
		t.loading = false
	}
	t.focusGrid = false
	if a.warmTerms == nil {
		a.warmTerms = map[core.SessionKey]*warmTerm{}
	}
	if old, ok := a.warmTerms[t.key]; ok {
		if old.pane == t {
			return
		}
		a.evictWarm(old)
	}
	for len(a.warmTerms) >= termWarmLimit {
		var oldest *warmTerm
		for _, e := range a.warmTerms {
			if oldest == nil || e.at.Before(oldest.at) {
				oldest = e
			}
		}
		if oldest == nil {
			break
		}
		a.evictWarm(oldest)
	}
	key := t.key
	e := &warmTerm{pane: t, at: time.Now()}
	e.timer = time.AfterFunc(termWarmTTL, func() {
		a.update(func() { a.expireWarmTerm(key, t) })
	})
	a.warmTerms[key] = e
}

func (a *App) evictWarm(e *warmTerm) {
	if e == nil {
		return
	}
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	for k, cur := range a.warmTerms {
		if cur == e {
			delete(a.warmTerms, k)
			break
		}
	}
	a.closeTermPane(e.pane)
}

func (a *App) expireWarmTerm(key core.SessionKey, pane *termPane) {
	e, ok := a.warmTerms[key]
	if !ok || e.pane != pane {
		return
	}
	a.evictWarm(e)
}

func (a *App) dropWarmTerm(key core.SessionKey) {
	if e, ok := a.warmTerms[key]; ok {
		a.evictWarm(e)
	}
	a.dropTermSnapshot(key)
}

func (a *App) closeWarmTerms() {
	for _, e := range a.warmTerms {
		if e.timer != nil {
			e.timer.Stop()
			e.timer = nil
		}
		a.closeTermPane(e.pane)
	}
	a.warmTerms = nil
}

func (a *App) takeWarmTerm(s core.Session) *termPane {
	key := s.Key()
	e, ok := a.warmTerms[key]
	if !ok {
		return nil
	}
	delete(a.warmTerms, key)
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
	t := e.pane
	cur, exists := a.client.Session(key)
	if !exists || identityOf(cur) != identityOf(t.pane) {
		a.closeTermPane(t)
		return nil
	}
	t.pane, t.key, t.source = cur, key, a.sourceOf(cur.Source)
	t.snapshotCached = false
	t.err, t.keyErr, t.pasteErr, t.resizeErr = nil, nil, nil, nil
	t.loading, t.cancel = false, nil
	t.seq++
	t.nativeTried = t.native != nil
	return t
}

// termLive reports whether a pane's terminal view is still mounted: the focused
// one or any sibling tile of the same screen.
func (a *App) termLive(t *termPane) bool {
	if t == nil {
		return false
	}
	if a.term == t {
		return true
	}
	cur, ok := a.terms[t.key]
	return ok && cur == t
}

// termInScreen finds a pane among the tiles of the open screen.
func (a *App) termInScreen(k core.SessionKey) (*termPane, bool) {
	t, ok := a.terms[k]
	return t, ok && t != nil
}

// focusTermPane moves the keyboard and the selection to another tile of the
// same screen, without closing the terminal or rebuilding the screen.
func (a *App) focusTermPane(t *termPane) {
	if t == nil {
		return
	}
	cur, ok := a.terms[t.key]
	if !ok || cur != t {
		return
	}
	if a.term != t {
		a.term = t
		a.selected.Set(t.key)
		a.hasSel.Set(true)
		a.clearUnread(t.key)
		a.selectSessionInventory(t.pane)
		if len(a.navigation.keys) == 0 {
			a.navigation.record(a.selected.Peek())
		}
		a.navigation.record(t.key)
	}
	t.focusGrid = true
	a.refresh()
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
	if a.term != nil {
		if a.term.original {
			a.stashTerminal()
		} else {
			a.closeTerminal()
		}
	}
	a.closeFind()
	a.turnGlide = turnGlide{}
	t := a.takeWarmTerm(s)
	reused := t != nil
	if t == nil {
		t = a.newScreenPane(s)
	}
	if reused {
		t.focusGrid = true
	}
	a.term = t
	a.terms = map[core.SessionKey]*termPane{s.Key(): t}
	a.termLayout = adapter.Layout{}
	a.termOpen.Set(true)
	// A warm live screen is already current; a warm snapshot refreshes when it
	// is older than a moment, and a cold pane always reads once.
	live := t.native != nil && t.native.live.Load() || t.phone != nil && t.phone.live.Load()
	if (t.native == nil && t.phone == nil) || t.readAt.IsZero() || !live && time.Since(t.readAt) >= time.Second {
		a.readTerminal()
	}
	a.loadTerminalLayout(t)
}

// loadTerminalLayout asks the runtime how the focused pane's tab is laid out.
// A screen with one pane has nothing to ask: the focused pane is the screen.
func (a *App) loadTerminalLayout(t *termPane) {
	if t == nil || !t.original || a.client == nil {
		return
	}
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		layout, err := cl.Layout(ctx, t.key)
		if err != nil {
			return
		}
		a.update(func() {
			if a.client != cl || !a.termOpen.Get() || !a.termLive(t) {
				return
			}
			a.applyTerminalLayout(t, layout)
		})
	}()
}

// applyTerminalLayout makes the open screen match the runtime's layout: panes
// that left are released, new ones are opened, and the geometry (including a
// screen that collapsed back to one pane) is the runtime's. It validates every
// pane before changing anything, so a partial answer never half-rewrites the
// screen.
func (a *App) applyTerminalLayout(t *termPane, layout adapter.Layout) {
	if layout.Zoomed || len(layout.Panes) == 0 {
		return
	}
	if layout.Tab != "" && t.pane.Tab != "" && layout.Tab != t.pane.Tab {
		return
	}
	if layout.Workspace != "" && t.pane.Workspace != "" && layout.Workspace != t.pane.Workspace {
		return
	}
	wanted := make(map[core.SessionKey]bool, len(layout.Panes))
	var add []*termPane
	for _, pane := range layout.Panes {
		k := core.SessionKey{Source: t.key.Source, ID: pane.ID}
		wanted[k] = true
		if _, ok := a.terms[k]; ok {
			continue
		}
		sess, ok := a.client.Session(k)
		if !ok {
			return
		}
		add = append(add, a.newScreenPane(sess))
	}
	if a.terms == nil {
		a.terms = map[core.SessionKey]*termPane{}
	}
	for k, pt := range a.terms {
		if !wanted[k] {
			a.closeTermPane(pt)
			delete(a.terms, k)
		}
	}
	for _, pt := range add {
		a.terms[pt.key] = pt
	}
	if a.term != nil && !wanted[a.term.key] && t != nil && wanted[t.key] {
		a.term = t
	}
	a.termLayout = layout
	for _, pt := range add {
		a.readTerminalPane(pt)
	}
	a.refresh()
}

func (a *App) returnToChat() {
	if a.term != nil && a.term.original {
		a.stashTerminal()
	} else {
		a.closeTerminal()
	}
	if s, ok := a.session(); ok && !s.TerminalOnly {
		// A /new or /clear typed in the terminal can replace the agent's
		// session file without changing the pane's status, and herdr does not
		// always emit a pane.updated event for that replacement. Drop the
		// cached file path so the reload resolves the current session, then
		// reconcile metadata without forcing a second transcript read.
		cl := a.client
		cl.ForgetSessionFile(s.Key())
		a.refreshTranscript()
		a.reconcileSourceSoon(cl, s.Source)
	}
}

func (a *App) readTerminal() {
	if a.term != nil {
		a.readTerminalPane(a.term)
	}
}

// terminalPollDelay is how long the terminal view waits before re-reading a
// pane's screen when no live control stream is attached. A local socket answers
// in microseconds; a screen read over SSH or a relay is a full round trip, so
// remote panes poll several times slower and still refresh quickly after input.
func (a *App) terminalPollDelay(t *termPane) time.Duration {
	local := true
	if t != nil {
		src := t.source
		local = !(src.Remote || src.ViaHub != "" || src.Transport != "")
	}
	if t != nil && t.inputReceived {
		if local {
			return 40 * time.Millisecond
		}
		return 150 * time.Millisecond
	}
	if local {
		return 250 * time.Millisecond
	}
	return time.Second
}

func (a *App) readTerminalPane(t *termPane) {
	if t == nil || !t.original || !a.termOpen.Get() || t.loading || !a.termLive(t) {
		return
	}
	t.seq++
	seq, cl := t.seq, a.client
	t.err = nil
	if s, ok := a.client.Session(t.key); !ok || identityOf(s) != identityOf(t.pane) {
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
	tryPhone := a.phone() && t.phone == nil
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
			if a.client != cl || !a.termLive(t) || t.seq != seq || !a.termOpen.Get() {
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
			t.snapshotCached = false
			a.rememberTermScreen(t)
			if tryNative {
				t.nativeTried = true
				if renderErr == nil {
					t.native, _ = a.newTerminalScreen(t)
				}
			}
			if tryPhone {
				t.resizeErr = nil
				t.phone = a.newPhoneTerminal(t)
			}
		})
	}()
}

// closeTermPane releases one pane's live view and keeps any draft it had.
func (a *App) closeTermPane(t *termPane) {
	if t == nil {
		return
	}
	if t.input != nil && t.input.text.Get() != "" {
		if a.terminalInputs == nil {
			a.terminalInputs = map[terminalIdentity]*terminalInputDraft{}
		}
		a.terminalInputs[identityOf(t.pane)] = t.input
	}
	if t.cancel != nil {
		t.cancel()
		t.seq++
	}
	if t.native != nil {
		t.native.Close()
		t.native = nil
	}
	if t.phone != nil {
		t.phone.Close()
		t.phone = nil
	}
	if t.term != nil {
		t.term.Close()
		t.term = nil
	}
}

// stashTerminal keeps the active terminal's panes warm while another page is
// shown, so switching back does not reconnect.
func (a *App) stashTerminal() { a.detachTerminal(true) }

// detachTerminal leaves the active terminal screen: stash=true keeps its panes
// in the warm cache, while false closes the active panes (the warm cache of
// other sessions stays intact unless closeTerminal was called).
func (a *App) detachTerminal(stash bool) {
	if stash && a.term != nil && a.term.original && len(a.terms) > 0 {
		for _, t := range a.terms {
			a.putWarmTerm(t)
		}
		if cur, ok := a.terms[a.term.key]; !ok || cur != a.term {
			a.closeTermPane(a.term)
		}
	} else {
		for _, t := range a.terms {
			a.closeTermPane(t)
		}
		if a.term != nil {
			if cur, ok := a.terms[a.term.key]; !ok || cur != a.term {
				a.closeTermPane(a.term)
			}
		}
	}
	a.terms = nil
	a.termLayout = adapter.Layout{}
	a.splitDrag = splitDragState{}
	a.splitAreas = nil
	a.splitSeq++
	a.term = nil
	a.termOpen.Set(false)
	a.refresh()
}

func (a *App) closeTerminal() {
	a.closeWarmTerms()
	a.detachTerminal(false)
}
func (a *App) terminalView() {
	if a.term == nil {
		return
	}
	if a.term.original {
		ui.DynamicOn(func() string {
			a.rev.Get()
			return a.terminalDeckKey()
		}, func(_ string) {
			if a.term == nil {
				return
			}
			if a.deckActive() {
				a.originalTerminalDeckView()
			} else {
				a.originalTerminalView()
			}
		})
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
		ui.Row().Style(style.Padding(Space4, Space8), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			a.label(S("terminal.title"), a.pal.Text3)
			if t.cwd != "" {
				ui.Text(t.cwd).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
			ui.Spacer()
			iconSquare("close", S("terminal.close"), a.tapSize(24)).OnClick(func() {
				a.closeTerminal()
			})
		})
		if a.termLive(t) {
			auxiliaryTerminalView(t.term)
		}
	})
}

// terminalSideInset is the gutter around the terminal glass: a phone's glass
// pane keeps a little more air from the edge.
func (a *App) terminalSideInset() float32 {
	if a.phone() {
		return Space8
	}
	return Space4
}
func (a *App) originalTerminalView() {
	t := a.term
	state := a.watchTerminalScreen(t)
	inset := a.terminalSideInset()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, inset, paneInset, inset), style.Gap(Space4)).Children(func() {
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
			if !a.termLive(t) {
				return
			}
			if t.phone != nil {
				t.phone.noteSize(t)
			} else if t.native != nil {
				t.native.noteSize(t)
			}
		})
		sheet.Children(func() {
			a.terminalPaneBody(t, state)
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
	case t.snapshotCached:
		message, ink = S("terminal.cached"), a.pal.Working
	case !t.readAt.IsZero() && !current:
		message, ink = S("terminal.cached"), a.pal.Working
	}
	if message != "" {
		ui.Text(message).Style(style.Padding(0, Space8), style.FontSize(FontLabel), style.TextColor(ink)).Selectable()
	}
}
func (a *App) terminalActionState(t *termPane) (hasSnapshot, ready, keyboard bool) {
	online := a.connected(t.key)
	s, exists := a.client.Session(t.key)
	current := exists && identityOf(s) == identityOf(t.pane)
	hasSnapshot = !t.readAt.IsZero()
	ready = online && current && hasSnapshot && t.err == nil && t.keyErr == nil
	conn, _ := a.client.Conn(t.key.Source)
	keyboard = conn != nil && conn.Caps.Has(core.CapTerminal|core.CapKeys)
	if keyboard {
		_, keyboard = conn.Adapter.(adapter.TerminalKeys)
	}
	keyboard = keyboard && t.native != nil
	return
}

// terminalMoreMenu is the phone's terminal overflow menu; the desktop header
// keeps its inline actions.
func (a *App) terminalMoreMenu(m *ui.Menu, t *termPane, keyboard, ready, hasSnapshot bool) {
	if a.terminalCreator(t.key.Source) != nil {
		m.Item(S("terminal.new")).Disabled(a.creatingTerminal).OnClick(func() {
			a.createTerminal(t.pane)
		})
	}
	if a.splitter(t.key.Source) != nil && t.pane.ID != "" {
		disabled := a.splittingPane || a.splitLimitReached(t.pane)
		m.Item(S("pane.splitRight")).Disabled(disabled).OnClick(func() {
			a.splitPane(t.pane, adapter.SplitRight)
		})
		m.Item(S("pane.splitDown")).Disabled(disabled).OnClick(func() {
			a.splitPane(t.pane, adapter.SplitDown)
		})
	}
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
		t.copyErr = a.writeClipboard(snapshotText(t))
		t.copied = t.copyErr == nil
	})
	if a.phone() {
		a.phoneTerminalMenu(m)
	}
	m.Separator()
	m.Item(S("header.settings")).OnClick(func() {
		a.openSettings()
	})
	if a.closable(t.pane) {
		m.Separator()
		m.Item(S("pane.close")).OnClick(func() {
			a.requestCloseSession(t.pane)
		})
	}
}

// terminalMoreButton adds the phone terminal header's overflow button to the
// current header cluster.
func (a *App) terminalMoreButton() {
	t := a.term
	if t == nil || !t.original {
		return
	}
	hasSnapshot, ready, keyboard := a.terminalActionState(t)
	more := bareIconSquare("more", S("header.more"), a.actionSize())
	more.PopoverMenuButton(func(m *ui.Menu) {
		a.terminalMoreMenu(m, t, keyboard, ready, hasSnapshot)
	}, a.glassMenu())
}

func (a *App) terminalHeaderActions() {
	t := a.term
	if t == nil || !t.original {
		return
	}
	hasSnapshot, ready, keyboard := a.terminalActionState(t)
	if a.phone() {
		a.terminalMoreButton()
		return
	}
	c := ui.Current()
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
			bareIconSquare(glyph, S("terminal.copy"), a.actionSize()).Disabled(!hasSnapshot).OnClick(func() {
				t.copyErr = a.writeClipboard(snapshotText(t))
				t.copied = t.copyErr == nil
			})
		} else {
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
					t.copyErr = a.writeClipboard(snapshotText(t))
					t.copied = t.copyErr == nil
				})
			}, a.glassMenu())
		}
		// The close control is always the last in the cluster, at every width.
		if a.closable(t.pane) {
			a.closeButton(t.pane)
		}
	})
}
func (a *App) terminalTextView(t *termPane) {
	padTop, padSide := Space12, Space16
	if a.phone() {
		padTop, padSide = Space8, Space12
	}
	ui.ScrollView().Key(identityOf(t.pane)).Style(style.Grow(1), style.Width(style.Fill), style.Padding(padTop, padSide)).TrackScroll(t.scroll).OnClick(func() {
		a.focusTermPane(t)
	}).Children(func() {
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
	blocked := func() bool {
		a.rev.Get()
		return draft.sending || t.readAt.IsZero() || t.err != nil || strings.TrimSpace(draft.text.Get()) == ""
	}
	ui.Column().Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
		ui.Dynamic(func() {
			a.rev.Get()
			if draft.err != nil {
				ui.Text(draft.err.Error()).Style(style.Padding(0, Space16), style.FontSize(12), style.TextColor(a.pal.Blocked)).Selectable()
			}
		})
		if a.phone() {
			a.terminalQuickKeys(t)
		}
		ui.Row().Style(style.Width(style.Fill), style.Padding(0, Space8, Space4, Space8), style.Gap(Space8), style.Align(style.Center)).Children(func() {
			ui.Row().Key("terminal-input-bar").Style(style.Grow(1), style.MinWidth(0), style.Height(a.actionSize()), style.Padding(0, Space4, 0, Space12), style.Gap(Space8), style.Align(style.Center), style.Radius(RadiusPill)).Material(a.pal.barSurface()).Children(func() {
				in := a.textInput(draft.text)
				t.inputEl = in
				in.Placeholder(S("terminal.input"))
				in.Element = in.Element.Style(style.Grow(1), style.MinWidth(0), style.Height(a.actionSize()), style.Padding(0, Space4, 0, Space4), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent), style.FontSize(FontInput), style.Radius(RadiusPill))
				in.Label(S("terminal.input")).Disabled(func() bool { a.rev.Get(); return draft.sending })
				if a.phone() {
					in.OnSubmit(func() {
						a.submitTerminalInput(t)
					})
				}
			})
			hovered, pressed := ui.NewSignal(false), ui.NewSignal(false)
			b := ui.ButtonBase().Style(style.Width(a.actionSize()), style.Height(a.actionSize()), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill), style.Pressed(style.Scale(.94)), ui.Animate(colourTransition())).Label(S("terminal.submit")).Tooltip(S("terminal.submit")).Disabled(blocked).FocusRing(true)
			b.OnHover(hovered.Set)
			b.OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					pressed.Set(true)
				case ui.PointerRelease, ui.PointerCancel:
					pressed.Set(false)
				}
			})
			b.MaterialFunc(func() ui.Material {
				if blocked() {
					return chromeGlass{tint: a.pal.Text.Alpha(.07), rim: a.pal.Text.Alpha(.10)}
				}
				if pressed.Get() {
					return a.pal.primaryGlassPressed()
				}
				if hovered.Get() {
					return a.pal.primaryGlassHover()
				}
				return a.pal.primaryGlass()
			})
			b = glassSheen(b, a.pal, nil)
			b.Children(func() {
				ui.DynamicOn(blocked, func(disabled bool) {
					ink := a.pal.OnAccent
					if disabled {
						ink = a.pal.Text3
					}
					ui.Icon(icon("send")).Style(style.Width(16), style.Height(16), style.TextColor(ink))
				})
			})
			b.OnClick(func() {
				a.submitTerminalInput(t)
			})
		})
	})
}

// terminalQuickKeys gives a phone's terminal the keys a soft keyboard does not
// carry: Esc, Tab, Ctrl+C and the arrow keys. They are a horizontal glass strip
// above the line editor, touching the runtime's own key entry so TUI prompts
// and menus work without a hardware keyboard.
func (a *App) terminalQuickKeys(t *termPane) {
	if t == nil {
		return
	}
	conn, ok := a.client.Conn(t.key.Source)
	if !ok || !conn.Caps.Has(core.CapTerminal|core.CapKeys) {
		return
	}
	if _, ok := conn.Adapter.(adapter.TerminalKeys); !ok {
		return
	}
	draft := t.input
	keys := []struct {
		label, visual, glyph, key string
	}{
		{S("terminal.keyEsc"), "Esc", "", "esc"},
		{S("terminal.keyTab"), "Tab", "", "tab"},
		{S("terminal.keyCtrlC"), "^C", "", "ctrl+c"},
		{S("terminal.keyEnter"), "Enter", "", "Enter"},
		{S("terminal.keyUp"), "", "arrow-up", "up"},
		{S("terminal.keyDown"), "", "arrow-down", "down"},
		{S("terminal.keyLeft"), "", "arrow-left", "left"},
		{S("terminal.keyRight"), "", "arrow-right", "right"},
	}
	ui.ScrollView().Key("terminal-quick-keys").Style(style.Width(style.Fill), style.Height(a.actionSize())).Children(func() {
		ui.Row().Style(style.Width(style.MaxContent), style.Padding(0, Space8), style.Gap(Space4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			for _, k := range keys {
				k := k
				label := k.label
				b := ui.ButtonBase().Style(
					style.Height(a.actionSize()), style.MinWidth(a.actionSize()), style.Padding(0, Space8),
					style.Radius(RadiusPill), style.NoShrink(true),
					style.Hover(style.Background(a.pal.hoverWash())),
					style.Pressed(style.Background(a.pal.pressWash()), style.Scale(.94)),
					ui.Animate(colourTransition()),
				).Label(label).Tooltip(label).Disabled(func() bool {
					a.rev.Get()
					return draft.sending || t.readAt.IsZero() || t.err != nil
				})
				b.Material(a.pal.controlGlass())
				b.FocusRing(true)
				b.Children(func() {
					if k.glyph != "" {
						ui.Icon(icon(k.glyph)).Style(style.Width(15), style.Height(15), style.TextColor(a.pal.Text2))
						return
					}
					ui.Text(k.visual).Style(style.Font(MonoCode), style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1)).Unselectable()
				})
				b.OnClick(func() { a.sendTerminalKey(t, k.key) })
			}
		})
	})
}

func (a *App) sendTerminalKey(t *termPane, key string) {
	if t == nil || !a.termLive(t) || !a.originalTerminalVisible() || t.input == nil {
		return
	}
	draft := t.input
	if draft.sending || t.readAt.IsZero() || t.err != nil || a.navigationBlocked() {
		return
	}
	cl := a.client
	a.tapHaptic()
	draft.sending, draft.err = true, nil
	t.inputReceived = true
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		err := cl.SendTerminalKeys(ctx, t.pane, "", key)
		a.update(func() {
			if a.client != cl {
				return
			}
			draft.sending = false
			if err != nil {
				draft.err = fmt.Errorf("%s %w", S("terminal.inputFailed"), err)
			}
			a.refresh()
		})
	}()
}
func (a *App) submitTerminalInput(t *termPane) {
	draft := t.input
	if !a.termLive(t) || !a.originalTerminalVisible() || draft.sending || t.readAt.IsZero() || t.err != nil || strings.TrimSpace(draft.text.Get()) == "" || a.navigationBlocked() {
		return
	}
	if strings.ContainsFunc(draft.text.Get(), unicode.IsControl) {
		draft.err = errors.New(S("terminal.singleLine"))
		a.refresh()
		return
	}
	text, cl := draft.text.Get(), a.client
	a.impactHaptic()
	draft.sending, draft.err = true, nil
	t.inputReceived = true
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
	if err := a.writeClipboard(text); err != nil {
		a.toastErr(err.Error())
		return
	}
	a.toast(S("toast.copied"))
}

// reconcileSourceSoon re-lists one source in the background without forcing a
// transcript reload when nothing changed. A changed list still notifies the
// window through the normal reconciliation notice.
func (a *App) reconcileSourceSoon(cl *client.Client, id core.SourceID) {
	if cl == nil || id == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		_ = cl.Reconcile(ctx, id)
	}()
}
