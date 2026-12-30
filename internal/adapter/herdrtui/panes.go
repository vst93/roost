package herdrtui

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/core"
)

func methodUnavailable(err error) bool {
	var rpc *rpcError
	return errors.As(err, &rpc) && (rpc.Code == "unknown_method" || rpc.Code == "method_not_found")
}

func listPanes(ctx context.Context, p *pool) ([]agentEntry, error) {
	var list struct{ Panes []agentEntry }
	err := p.call(ctx, "pane.list", struct{}{}, &list)
	if !methodUnavailable(err) {
		return list.Panes, err
	}
	var legacy struct{ Agents []agentEntry }
	err = p.call(ctx, "agent.list", struct{}{}, &legacy)
	return legacy.Agents, err
}

type inventoryLabel struct {
	Label  string            `json:"label"`
	Order  int               `json:"number"`
	Tokens map[string]string `json:"tokens"`
}

func paneLabels(ctx context.Context, p *pool) (map[string]inventoryLabel, map[string]inventoryLabel, error) {
	var workspaces struct {
		Workspaces []struct {
			ID string `json:"workspace_id"`
			inventoryLabel
		}
	}
	var tabs struct {
		Tabs []struct {
			ID string `json:"tab_id"`
			inventoryLabel
		}
	}
	// Older herdr versions only expose the IDs on the agent list.
	if err := p.call(ctx, "workspace.list", struct{}{}, &workspaces); err != nil && !methodUnavailable(err) {
		return nil, nil, err
	}
	if err := p.call(ctx, "tab.list", struct{}{}, &tabs); err != nil && !methodUnavailable(err) {
		return nil, nil, err
	}
	ws, ts := map[string]inventoryLabel{}, map[string]inventoryLabel{}
	for _, w := range workspaces.Workspaces {
		ws[w.ID] = w.inventoryLabel
	}
	for _, t := range tabs.Tabs {
		ts[t.ID] = t.inventoryLabel
	}
	return ws, ts, nil
}

// SendTerminalInput sends a single explicit input to the existing pane.
func (a *Adapter) SendTerminalInput(ctx context.Context, s core.Session, text string) error {
	return a.SendTerminalKeys(ctx, s, text, "Enter")
}

func (a *Adapter) SendTerminalKeys(ctx context.Context, s core.Session, text string, keys ...string) error {
	p, err := a.rpc()
	if err != nil {
		return err
	}
	panes, err := listPanes(ctx, p)
	if err != nil {
		return err
	}
	for _, pane := range panes {
		if pane.PaneID == s.ID && pane.WorkspaceID == s.Workspace && pane.TabID == s.Tab && pane.TerminalID == s.TerminalID {
			return a.sendKeys(ctx, s.ID, text, keys...)
		}
	}
	return &adapter.NoSession{ID: s.ID}
}

// heldInputLimit bounds the bytes kept for a pane whose control stream has not
// opened yet. A keystroke is a few bytes; a paste can be kilobytes. The bound is
// what stops a broken handshake from growing a queue without one.
const heldInputLimit = 64 << 10

// SendTerminalBytes writes the exact byte sequence produced by the native
// terminal emulator. Herdr's control stream is the only path that preserves
// application mouse reporting and TUI key protocols.
//
// Each pane owns its own control stream, so a split screen's panes can all
// receive input at once. Input that arrives before a pane's stream is writable
// is held for that pane, not refused: the control stream is established by the
// resize handshake, which runs a round trip behind the keystroke that opened
// the terminal. Held bytes are sent in order as soon as that pane's stream is
// ready, and dropped if the pane is released or the adapter closes.
func (a *Adapter) SendTerminalBytes(ctx context.Context, s core.Session, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.resizeMu.Lock()
	var stale *terminalControl
	control := a.controls[s.ID]
	if control != nil && !control.healthy() {
		delete(a.controls, s.ID)
		stale, control = control, nil
	}
	if control == nil {
		if len(a.heldInput[s.ID])+len(data) <= heldInputLimit {
			if a.heldInput == nil {
				a.heldInput = map[string][]byte{}
			}
			a.heldInput[s.ID] = append(a.heldInput[s.ID], append([]byte(nil), data...)...)
		}
		a.resizeMu.Unlock()
		if stale != nil {
			stale.close()
		}
		return nil
	}
	a.resizeMu.Unlock()
	if stale != nil {
		stale.close()
	}
	return control.input(data)
}

// SendTerminalPointer forwards one pointer report for a controlled pane.
//
// The report is structured, not encoded: Herdr owns the pane's terminal and so
// owns the answer to "does this program take the mouse". It encodes the report
// for the mode the program asked for and drops it when the program asked for
// none. Encoding it here instead would put SGR bytes on a shell's prompt, which
// is exactly what a terminal that never sees the pane's mouse modes does.
//
// A pointer report that arrives before the pane's stream is open is held with
// the keystrokes, in order: a click on a full-screen program's first frame is as
// time-sensitive as a key.
func (a *Adapter) SendTerminalPointer(ctx context.Context, s core.Session, ev adapter.PointerEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.resizeMu.Lock()
	var stale *terminalControl
	control := a.controls[s.ID]
	if control != nil && !control.healthy() {
		delete(a.controls, s.ID)
		stale, control = control, nil
	}
	a.resizeMu.Unlock()
	if stale != nil {
		stale.close()
	}
	if control == nil {
		// Nothing is open yet. Holding an encoded report would mean choosing a
		// wire shape before knowing the stream exists, so it is dropped rather
		// than queued: a stale click delivered minutes later is worse than one
		// that never arrives, and the frame it was aimed at is gone.
		return nil
	}
	return sendPointer(control, ev)
}

// sendPointer hands one pointer event to an open control stream.
//
// A sideways wheel is not forwarded: Herdr's AttachScroll carries an up or down
// direction only, and a terminal has nothing to scroll sideways anyway.
func sendPointer(control *terminalControl, ev adapter.PointerEvent) error {
	switch ev.Kind {
	case adapter.PointerScrollUp:
		return control.scroll(true, ev.Lines, ev.Column, ev.Row, ev.Modifiers)
	case adapter.PointerScrollDown:
		return control.scroll(false, ev.Lines, ev.Column, ev.Row, ev.Modifiers)
	case adapter.PointerScrollLeft, adapter.PointerScrollRight:
		return nil
	}
	mods := 0
	if ev.Modifiers&1 != 0 {
		mods |= 1
	}
	if ev.Modifiers&2 != 0 {
		mods |= 2
	}
	if ev.Modifiers&4 != 0 {
		mods |= 4
	}
	mouse := TerminalMouseEvent{Button: pointerButton(ev.Button), Column: ev.Column, Row: ev.Row, Modifiers: mods}
	switch ev.Kind {
	case adapter.PointerDown:
		mouse.Kind = MouseDown
	case adapter.PointerDrag:
		mouse.Kind = MouseDrag
	case adapter.PointerMove:
		mouse.Kind = MouseMoved
	case adapter.PointerUp:
		mouse.Kind = MouseUp
	default:
		return nil
	}
	return control.mouse(mouse)
}

// pointerButton maps the adapter's button names onto the wire's.
func pointerButton(b adapter.PointerButton) int {
	switch b {
	case adapter.PointerRight:
		return MouseRight
	case adapter.PointerMiddle:
		return MouseMiddle
	}
	return MouseLeft
}

// acquirePaneOp serializes control-stream setup and resizing for one pane
// without taking a lock shared by the other panes or the window thread. The
// returned release must be called once done.
func (a *Adapter) acquirePaneOp(ctx context.Context, pane string) (func(), error) {
	a.resizeMu.Lock()
	if a.paneOps == nil {
		a.paneOps = map[string]chan struct{}{}
	}
	lock := a.paneOps[pane]
	if lock == nil {
		lock = make(chan struct{}, 1)
		a.paneOps[pane] = lock
	}
	a.resizeMu.Unlock()
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.terminalCtx.Done():
		return nil, &adapter.Unavailable{Err: errors.New("herdr terminal connection is closed")}
	}
}

// terminalSinks are the callbacks one pane's control stream feeds. Each pane
// has its own, so two panes of a split screen never deliver frames, mouse
// modes or clipboard writes into each other's views.
type terminalSinks struct {
	frame     func([]byte)
	closed    func(error)
	mouse     func(bool)
	clipboard func(string)
}

func (a *Adapter) paneSinks(pane string) terminalSinks {
	a.frameMu.RLock()
	defer a.frameMu.RUnlock()
	return a.sinks[pane]
}

func (a *Adapter) setPaneSinks(pane string, fn func(*terminalSinks)) {
	a.frameMu.Lock()
	if a.sinks == nil {
		a.sinks = map[string]terminalSinks{}
	}
	s := a.sinks[pane]
	fn(&s)
	a.sinks[pane] = s
	a.frameMu.Unlock()
}

// SetTerminalOutput attaches the ANSI frame sink for the selected pane. The
// sink is fed by that pane's control stream and may run on its reader goroutine.
func (a *Adapter) SetTerminalOutput(s core.Session, onFrame func([]byte), onClose func(error)) {
	a.setPaneSinks(s.ID, func(sk *terminalSinks) {
		sk.frame, sk.closed = onFrame, onClose
	})
	a.resizeMu.Lock()
	if control := a.controls[s.ID]; control != nil {
		control.setFrame(onFrame, onClose)
	}
	a.resizeMu.Unlock()
}

// SetTerminalMouse attaches the sink for whether the controlled pane's program
// takes the mouse. Herdr sends ServerMessage::MouseCapture on that pane's
// control stream whenever it changes, which is the only way a client can learn
// it: the terminal frames are already-rendered rows and never carry the
// program's own mouse modes.
func (a *Adapter) SetTerminalMouse(s core.Session, onMouse func(bool)) {
	a.setPaneSinks(s.ID, func(sk *terminalSinks) { sk.mouse = onMouse })
	a.resizeMu.Lock()
	if control := a.controls[s.ID]; control != nil {
		control.setMouse(onMouse)
	}
	a.resizeMu.Unlock()
}

// SetTerminalClipboard attaches the sink for OSC 52 clipboard writes the
// runtime forwards from the controlled pane. Herdr sends ServerMessage::Clipboard
// on that pane's control stream, so a program's copy reaches this client as a
// side effect of the pane's PTY rather than a rendered row.
func (a *Adapter) SetTerminalClipboard(s core.Session, onCopy func(string)) {
	a.setPaneSinks(s.ID, func(sk *terminalSinks) { sk.clipboard = onCopy })
	a.resizeMu.Lock()
	if control := a.controls[s.ID]; control != nil {
		control.setClipboard(onCopy)
	}
	a.resizeMu.Unlock()
}

// ResizeTerminal follows the versioned Herdr terminal-control protocol. Every
// pane shown keeps its own control stream, sized for its own grid: a split
// screen has several panes live at once, and one shared stream could only
// carry input and frames for one of them.
//
// The network handshake and the resize write run outside resizeMu, so a slow
// or half-open transport on one pane cannot hold up another pane's input or
// block the window thread when it attaches a terminal sink.
func (a *Adapter) ResizeTerminal(ctx context.Context, s core.Session, cols, rows, cellWidth, cellHeight int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.terminalCtx.Err() != nil {
		return &adapter.Unavailable{Err: errors.New("herdr terminal connection is closed")}
	}
	unlock, err := a.acquirePaneOp(ctx, s.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.terminalCtx.Err() != nil {
		return &adapter.Unavailable{Err: errors.New("herdr terminal connection is closed")}
	}
	a.resizeMu.Lock()
	gen := a.controlGen[s.ID]
	control := a.controls[s.ID]
	var stale *terminalControl
	if control != nil && !control.healthy() {
		delete(a.controls, s.ID)
		stale, control = control, nil
	}
	a.resizeMu.Unlock()
	if stale != nil {
		a.closeControlAsync(stale)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.terminalCtx.Err() != nil {
		return &adapter.Unavailable{Err: errors.New("herdr terminal connection is closed")}
	}
	if control == nil {
		dial := a.cfg.TerminalDial
		if dial == nil {
			if a.cfg.Dial != nil {
				return &adapter.Unsupported{What: "herdr terminal resize on this transport"}
			}
			socket, ok := ClientSocketPath(a.socket)
			if !ok {
				return &adapter.Unsupported{What: "herdr terminal control socket"}
			}
			dial = func(ctx context.Context) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
			}
		}
		handshake, cancel := context.WithCancel(ctx)
		stop := context.AfterFunc(a.terminalCtx, cancel)
		opened, err := openTerminalControl(handshake, dial, s.ID, cols, rows, cellWidth, cellHeight)
		stop()
		cancel()
		if err != nil {
			return &adapter.Unavailable{Addr: "herdr terminal control", Err: err}
		}
		// A release while the handshake was in flight owns the pane now: do
		// not install a stream nobody will close.
		a.resizeMu.Lock()
		if a.terminalCtx.Err() != nil {
			a.resizeMu.Unlock()
			a.closeControlAsync(opened)
			return &adapter.Unavailable{Err: errors.New("herdr terminal connection is closed")}
		}
		if a.controlGen[s.ID] != gen {
			a.resizeMu.Unlock()
			a.closeControlAsync(opened)
			return &adapter.Unavailable{Err: errors.New("herdr terminal released")}
		}
		if a.controls == nil {
			a.controls = map[string]*terminalControl{}
		}
		control = opened
		a.controls[s.ID] = control
		sinks := a.paneSinks(s.ID)
		control.setFrame(sinks.frame, sinks.closed)
		control.setMouse(sinks.mouse)
		control.setClipboard(sinks.clipboard)
		control.setReport(func(report OSC7501Report) { a.handleOSC7501(s.ID, report) })
		a.resizeMu.Unlock()
	}
	if err := control.resize(cols, rows, cellWidth, cellHeight); err != nil {
		a.resizeMu.Lock()
		if a.controls[s.ID] == control {
			delete(a.controls, s.ID)
		}
		a.resizeMu.Unlock()
		a.closeControlAsync(control)
		return &adapter.Unavailable{Addr: "herdr terminal resize", Err: err}
	}
	// The pane's stream is writable now: send what was typed while it was
	// opening, outside the map lock so a slow write cannot block other panes.
	a.resizeMu.Lock()
	var held []byte
	if a.controlGen[s.ID] == gen {
		held = a.heldInput[s.ID]
		delete(a.heldInput, s.ID)
	}
	a.resizeMu.Unlock()
	if len(held) > 0 && control.healthy() {
		_ = control.input(held)
	}
	return nil
}

// ReleaseTerminal closes one pane's control stream when its native view leaves,
// leaving every other pane's stream alone. Closing is handed to a goroutine so
// a view teardown on the window thread cannot wait on a slow transport.
func (a *Adapter) ReleaseTerminal(s core.Session) {
	a.frameMu.Lock()
	delete(a.sinks, s.ID)
	a.frameMu.Unlock()
	a.resizeMu.Lock()
	// Anything queued for this pane is dropped; after release, nothing should
	// arrive in it. The generation bump makes an in-flight resize drop a stream
	// it opened before the release.
	delete(a.heldInput, s.ID)
	if a.controlGen == nil {
		a.controlGen = map[string]uint64{}
	}
	a.controlGen[s.ID]++
	var control *terminalControl
	if a.controls != nil {
		control = a.controls[s.ID]
		delete(a.controls, s.ID)
	}
	a.resizeMu.Unlock()
	if control == nil {
		return
	}
	control.setFrame(nil, nil)
	control.setMouse(nil)
	control.setClipboard(nil)
	control.setReport(nil)
	a.closeControlAsync(control)
}

// ForegroundProgram reports the program a pane's foreground process group runs.
//
// A pane can be another terminal multiplexer: a nested herdr selects text in
// its own emulator and copies it through OSC 52. Herdr forwards that write to
// its foreground client only, and a client attached through the control stream
// is not one, so the copy never arrives here. Knowing the program lets the app
// read the same range back for itself.
//
// The answer is best-effort: a runtime too old to answer, or a pane with no
// foreground process, reports "" and no error.
func (a *Adapter) ForegroundProgram(ctx context.Context, s core.Session) (string, error) {
	p, err := a.rpc()
	if err != nil {
		return "", err
	}
	var res struct {
		ProcessInfo struct {
			ForegroundProcesses []struct {
				Name    string   `json:"name"`
				Argv0   string   `json:"argv0"`
				Argv    []string `json:"argv"`
				Cmdline string   `json:"cmdline"`
			} `json:"foreground_processes"`
		} `json:"process_info"`
	}
	if err := p.call(ctx, "pane.process_info", map[string]any{"pane_id": s.ID}, &res); err != nil {
		if methodUnavailable(err) {
			return "", nil
		}
		return "", err
	}
	for _, proc := range res.ProcessInfo.ForegroundProcesses {
		for _, name := range append([]string{proc.Name, proc.Argv0}, proc.Argv...) {
			if name != "" {
				return name, nil
			}
		}
		if proc.Cmdline != "" {
			return proc.Cmdline, nil
		}
	}
	return "", nil
}

// ReadTerminalSelection reads the text of a range of a pane's terminal.
//
// The caller addresses cells it drew, so rows and columns are viewport cells.
// The runtime's own selection counts rows from the top of its buffer, so the
// viewport's top row is added here: with no scrollback scrolled away that is
// the whole buffer, and with the pane scrolled back it is the row the person
// sees first. Columns need no such offset — the pane is drawn at the size the
// client resized it to.
func (a *Adapter) ReadTerminalSelection(ctx context.Context, s core.Session, anchorRow, anchorCol, cursorRow, cursorCol int) (string, error) {
	p, err := a.rpc()
	if err != nil {
		return "", err
	}
	top, err := paneViewportTop(ctx, p, s.ID)
	if err != nil {
		return "", err
	}
	var res struct {
		Text string `json:"text"`
	}
	params := map[string]any{
		"pane_id": s.ID,
		"anchor":  map[string]int{"row": top + max(anchorRow, 0), "col": max(anchorCol, 0)},
		"cursor":  map[string]int{"row": top + max(cursorRow, 0), "col": max(cursorCol, 0)},
	}
	if err := p.call(ctx, "pane.selection.read", params, &res); err != nil {
		if methodUnavailable(err) {
			return "", &adapter.Unsupported{What: "reading a pane's selection"}
		}
		return "", err
	}
	return res.Text, nil
}

// paneViewportTop is the buffer row a pane shows first: the scrollback above
// the screen, minus how far the pane is scrolled back from the bottom. A
// runtime that does not report scroll metrics has no scrollback to count, so
// its viewport starts at the top of the buffer.
func paneViewportTop(ctx context.Context, p *pool, paneID string) (int, error) {
	var res struct {
		Pane struct {
			Scroll *struct {
				OffsetFromBottom    int `json:"offset_from_bottom"`
				MaxOffsetFromBottom int `json:"max_offset_from_bottom"`
			} `json:"scroll"`
		} `json:"pane"`
	}
	if err := p.call(ctx, "pane.get", map[string]any{"pane_id": paneID}, &res); err != nil {
		if methodUnavailable(err) {
			return 0, nil
		}
		return 0, err
	}
	if res.Pane.Scroll == nil {
		return 0, nil
	}
	return max(res.Pane.Scroll.MaxOffsetFromBottom-res.Pane.Scroll.OffsetFromBottom, 0), nil
}
