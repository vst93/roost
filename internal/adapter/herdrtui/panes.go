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
	control.setReport(nil)
	control.close()
}
