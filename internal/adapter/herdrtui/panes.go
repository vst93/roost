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
		return &adapter.Unavailable{Addr: "herdr terminal control", Err: errors.New("terminal control stream is not ready")}
	}
	return control.input(data)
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
	return nil
}

// ReleaseTerminal closes the held control stream when its native view leaves.
func (a *Adapter) ReleaseTerminal(s core.Session) {
	a.frameMu.Lock()
	a.terminalFrame, a.terminalClosed = nil, nil
	a.frameMu.Unlock()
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
