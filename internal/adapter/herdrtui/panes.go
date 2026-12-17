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
	Label string `json:"label"`
	Order int    `json:"number"`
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

// SendTerminalBytes writes the exact byte sequence produced by the native
// terminal emulator. Herdr's control stream is the only path that preserves
// application mouse reporting and TUI key protocols.
//
// Input that arrives before the stream is writable is held, not refused. The
// control stream is established by the resize handshake, which runs a round
// trip behind the keystroke that opened the terminal: a person who starts typing
// immediately used to lose those bytes to an "unavailable" error they could do
// nothing about. Held bytes are sent in order as soon as the stream is ready,
// and dropped if the pane is released or the adapter closes.
func (a *Adapter) SendTerminalBytes(ctx context.Context, s core.Session, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	a.resizeMu.Lock()
	control := a.resizeControl
	valid := control != nil && a.resizeTarget == s.ID && control.healthy()
	a.resizeMu.Unlock()
	if !valid {
		a.holdTerminalInput(s.ID, data)
		return nil
	}
	return control.input(data)
}

// heldInputLimit bounds the bytes kept for a pane whose control stream has not
// opened yet. A keystroke is a few bytes; a paste can be kilobytes. The bound is
// what stops a broken handshake from growing a queue without one.
const heldInputLimit = 64 << 10

// SendTerminalPointer forwards one pointer report for a controlled pane.
//
// The report is structured, not encoded: Herdr owns the pane's terminal and so
// owns the answer to "does this program take the mouse". It encodes the report
// for the mode the program asked for and drops it when the program asked for
// none. Encoding it here instead would put SGR bytes on a shell's prompt, which
// is exactly what a terminal that never sees the pane's mouse modes does.
//
// A pointer report that arrives before the control stream is open is held with
// the keystrokes, in order: a click on a full-screen program's first frame is as
// time-sensitive as a key.
func (a *Adapter) SendTerminalPointer(ctx context.Context, s core.Session, ev adapter.PointerEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.resizeMu.Lock()
	control := a.resizeControl
	valid := control != nil && a.resizeTarget == s.ID && control.healthy()
	a.resizeMu.Unlock()
	if !valid {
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
	return control.mouse(TerminalMouseEvent{
		Kind:      pointerKind(ev.Kind),
		Button:    pointerButton(ev.Button),
		Column:    ev.Column,
		Row:       ev.Row,
		Modifiers: ev.Modifiers,
	})
}

func pointerKind(k adapter.PointerKind) int {
	switch k {
	case adapter.PointerDown:
		return MouseDown
	case adapter.PointerUp:
		return MouseUp
	case adapter.PointerDrag:
		return MouseDrag
	}
	return MouseMoved
}

func pointerButton(b adapter.PointerButton) int {
	switch b {
	case adapter.PointerRight:
		return MouseRight
	case adapter.PointerMiddle:
		return MouseMiddle
	}
	return MouseLeft
}

// holdTerminalInput keeps input for the pane that is about to open, dropping it
// once the queue reaches its bound rather than holding everything forever.
func (a *Adapter) holdTerminalInput(pane string, data []byte) {
	a.resizeMu.Lock()
	defer a.resizeMu.Unlock()
	if a.resizeTarget != "" && a.resizeTarget != pane {
		// A different pane's stream is open: this input is not for it, and
		// keeping it would type into the wrong terminal later.
		return
	}
	if len(a.heldInput)+len(data) > heldInputLimit {
		return
	}
	a.heldInputPane = pane
	a.heldInput = append(a.heldInput, append([]byte(nil), data...)...)
}

// flushHeldInputLocked sends what arrived before the stream opened, in order.
// It is for a caller that already holds resizeMu, which is the resize path: that
// is the moment the stream becomes writable.
func (a *Adapter) flushHeldInputLocked() {
	held, _, control, valid := a.takeHeldInputLocked()
	if valid {
		_ = control.input(held)
	}
}

// takeHeldInputLocked drains the queue for the pane whose stream is now open.
func (a *Adapter) takeHeldInputLocked() ([]byte, string, *terminalControl, bool) {
	held, pane, control := a.heldInput, a.heldInputPane, a.resizeControl
	a.heldInput, a.heldInputPane = nil, ""
	valid := len(held) > 0 && control != nil && pane == a.resizeTarget && control.healthy()
	return held, pane, control, valid
}

// dropHeldInput forgets queued input for a pane that is going away.
func (a *Adapter) dropHeldInput(pane string) {
	a.resizeMu.Lock()
	if a.heldInputPane == pane {
		a.heldInput, a.heldInputPane = nil, ""
	}
	a.resizeMu.Unlock()
}

// SetTerminalOutput attaches the ANSI frame sink for the selected pane. The
// sink is fed by Herdr's control stream and may run on its reader goroutine.
func (a *Adapter) SetTerminalOutput(s core.Session, onFrame func([]byte), onClose func(error)) {
	a.frameMu.Lock()
	a.terminalFrame, a.terminalClosed = onFrame, onClose
	a.frameMu.Unlock()
	a.resizeMu.Lock()
	control := a.resizeControl
	if control != nil && a.resizeTarget == s.ID {
		control.setFrame(onFrame, onClose)
	}
	a.resizeMu.Unlock()
}

func (a *Adapter) terminalOutput() (func([]byte), func(error)) {
	a.frameMu.RLock()
	defer a.frameMu.RUnlock()
	return a.terminalFrame, a.terminalClosed
}

// SetTerminalMouse attaches the sink for whether the controlled pane's program
// takes the mouse. Herdr sends ServerMessage::MouseCapture on the control stream
// whenever that changes, which is the only way a client can learn it: the
// terminal frames are already-rendered rows and never carry the program's own
// mouse modes.
func (a *Adapter) SetTerminalMouse(s core.Session, onMouse func(bool)) {
	a.frameMu.Lock()
	a.terminalMouse = onMouse
	a.frameMu.Unlock()
	a.resizeMu.Lock()
	control := a.resizeControl
	if control != nil && a.resizeTarget == s.ID {
		control.setMouse(onMouse)
	}
	a.resizeMu.Unlock()
}

// SetTerminalClipboard attaches the sink for OSC 52 clipboard writes the
// runtime forwards from the controlled pane. Herdr sends
// ServerMessage::Clipboard on the control stream, so a program's copy reaches
// this client as a side effect of the pane's PTY rather than as a rendered row.
func (a *Adapter) SetTerminalClipboard(s core.Session, onCopy func(string)) {
	a.frameMu.Lock()
	a.terminalClipboard = onCopy
	a.frameMu.Unlock()
	a.resizeMu.Lock()
	control := a.resizeControl
	if control != nil && a.resizeTarget == s.ID {
		control.setClipboard(onCopy)
	}
	a.resizeMu.Unlock()
}

func (a *Adapter) terminalClipboardSink() func(string) {
	a.frameMu.RLock()
	defer a.frameMu.RUnlock()
	return a.terminalClipboard
}

func (a *Adapter) terminalMouseSink() func(bool) {
	a.frameMu.RLock()
	defer a.frameMu.RUnlock()
	return a.terminalMouse
}

// ResizeTerminal follows the versioned Herdr terminal-control protocol. It
// holds one control stream for the active pane and sends only grid-size updates.
func (a *Adapter) ResizeTerminal(ctx context.Context, s core.Session, cols, rows, cellWidth, cellHeight int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.terminalCtx.Err() != nil {
		return &adapter.Unavailable{Err: errors.New("herdr terminal connection is closed")}
	}
	frame, closed := a.terminalOutput()
	a.resizeMu.Lock()
	defer a.resizeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.resizeControl != nil && (a.resizeTarget != s.ID || !a.resizeControl.healthy()) {
		a.resizeControl.close()
		a.resizeControl, a.resizeTarget = nil, ""
	}
	if a.resizeControl == nil {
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
		control, err := openTerminalControl(handshake, dial, s.ID, cols, rows, cellWidth, cellHeight)
		stop()
		cancel()
		if err != nil {
			return &adapter.Unavailable{Addr: "herdr terminal control", Err: err}
		}
		control.setFrame(frame, closed)
		control.setMouse(a.terminalMouseSink())
		control.setClipboard(a.terminalClipboardSink())
		control.setReport(func(report OSC7501Report) { a.handleOSC7501(s.ID, report) })
		a.resizeControl, a.resizeTarget = control, s.ID
	}
	if err := a.resizeControl.resize(cols, rows, cellWidth, cellHeight); err != nil {
		a.resizeControl.close()
		a.resizeControl, a.resizeTarget = nil, ""
		return &adapter.Unavailable{Addr: "herdr terminal resize", Err: err}
	}
	// The stream is writable now: send what was typed while it was opening.
	a.flushHeldInputLocked()
	return nil
}

// ReleaseTerminal closes the held control stream when its native view leaves.
func (a *Adapter) ReleaseTerminal(s core.Session) {
	a.frameMu.Lock()
	a.terminalFrame, a.terminalClosed = nil, nil
	a.terminalMouse = nil
	a.terminalClipboard = nil
	a.frameMu.Unlock()
	// Anything queued for this pane is dropped whether or not it currently owns
	// the control stream: after release, nothing should arrive in it.
	a.dropHeldInput(s.ID)
	a.resizeMu.Lock()
	if a.resizeTarget != s.ID {
		a.resizeMu.Unlock()
		return
	}
	control := a.resizeControl
	a.resizeControl, a.resizeTarget = nil, ""
	a.resizeMu.Unlock()
	control.setFrame(nil, nil)
	control.setMouse(nil)
	control.setReport(nil)
	control.close()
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
