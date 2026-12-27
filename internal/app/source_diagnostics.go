package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/relay"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"net"
	"net/url"
	"os"
	"strings"
)

func sourceFailure(err error) (title, hint string) {
	var httpErr *hermes.HTTPError
	var network net.Error
	var unavailable *adapter.Unavailable
	switch {
	case errors.As(err, &httpErr):
		key := "source.unknown"
		switch {
		case httpErr.Status == 401:
			key = "source.auth"
		case httpErr.Status == 403:
			key = "source.denied"
		case httpErr.Status >= 500 && httpErr.Status <= 599:
			key = "source.server"
		}
		return fmt.Sprintf("%s · HTTP %d", S(key), httpErr.Status), S(key + "Hint")
	case errors.Is(err, context.DeadlineExceeded):
		return S("source.timeout"), S("source.timeoutHint")
	case errors.Is(err, relay.ErrSSHAuth):
		return S("source.sshAuth"), S("source.sshAuthHint")
	case errors.Is(err, relay.ErrSSHHostKey):
		return S("source.sshHostKey"), S("source.sshHostKeyHint")
	case errors.Is(err, relay.ErrSSHRemote):
		return S("source.sshRemote"), S("source.sshRemoteHint")
	case errors.Is(err, relay.ErrSSHHandshake):
		return S("source.sshHandshake"), S("source.sshHandshakeHint")
	case errors.Is(err, os.ErrPermission):
		// A refused socket is not an unreachable runtime: on phones the OS (or
		// an OEM's per-app network switch) can deny network access outright.
		return S("source.networkBlocked"), S("source.networkBlockedHint")
	case errors.As(err, &network):
		if network.Timeout() {
			return S("source.timeout"), S("source.timeoutHint")
		}
		return S("source.unreachable"), S("source.unreachableHint")
	case errors.Is(err, os.ErrNotExist):
		return S("source.missing"), S("source.missingHint")
	case adapter.IsUnsupported(err):
		return S("source.unsupported"), S("source.unsupportedHint")
	case errors.As(err, &unavailable):
		return S("source.unreachable"), S("source.unreachableHint")
	default:
		return S("source.unknown"), S("source.unknownHint")
	}
}
func sourceErrorText(err error) string {
	title, hint := sourceFailure(err)
	if detail := sshErrorDetail(err); detail != "" {
		return title + "\n" + hint + "\n" + detail
	}
	return title + "\n" + hint
}

// sourceLoopback reports whether a source points at this device's own loopback.
// On a phone 127.0.0.1 is the phone itself, not the computer running Hermes.
func sourceLoopback(src core.Source) bool {
	if src.Transport == "ssh" || src.ViaHub != "" {
		return false
	}
	addr := strings.TrimSpace(src.Addr)
	if addr == "" {
		return src.Kind == core.KindHermes
	}
	u, err := url.Parse(addr)
	if err != nil || u.Hostname() == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sourceHint adds the phone's own explanation when a loopback source cannot
// work there, without hiding the classified failure.
func (a *App) sourceHint(src core.Source, hint string) string {
	if a.phone() && sourceLoopback(src) {
		return S("source.phoneLoopbackHint")
	}
	return hint
}
func (a *App) openSourceSettings(id core.SourceID) {
	if a.blockQueueEditNavigation() {
		return
	}
	a.requestReveal = nil
	a.requestPanel = nil
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.queueDetail = nil
	a.screen.Set(ScreenSettings)
	a.editSource(a.sourceOf(id))
}
func (a *App) retrySource(id core.SourceID) {
	conn, ok := a.client.Conn(id)
	if !ok || conn.Adapter == nil || a.sourceRetrying[id] {
		return
	}
	for k, st := range // Classify only structured evidence. Error bodies, URLs and wrapped Error()
	// strings may contain credentials, so diagnostics never display them verbatim.
	// Retrying a failed source pauses its retained queue before any read can
	// announce an idle session. It never clears an uncertain sending marker.
	// This describes the saved connection, not edits still in the settings form.
	a.local.All() {
		if k.Source != id || len(st.Queue) == 0 {
			continue
		}
		if err := a.local.Update(k, func(s *store.SessionLocal) {
			s.QueuePaused = true
		}); err != nil {
			a.queueSaveError(err)
			return
		}
	}
	if a.sourceRetrying == nil {
		a.sourceRetrying = map[core.SourceID]bool{}
	}
	a.sourceRetrying[id] = true
	cl := a.client
	a.refresh()
	go func() {
		_ = cl.Refresh(a.ctx, id)
		a.update(func() {
			if a.client != cl {
				return
			}
			delete(a.sourceRetrying, id)
			a.refresh()
		})
	}()
}

// refreshAllSources refreshes every connected source of the current inventory,
// which is what a pull-to-refresh on the phone list asks for.
func (a *App) refreshAllSources() {
	conns := a.inventoryConnections()
	if len(conns) == 0 {
		a.refreshing.Set(false)
		return
	}
	cl := a.client
	go func() {
		for _, conn := range conns {
			if conn.State != client.StateConnected {
				continue
			}
			_ = cl.Refresh(a.ctx, conn.Source.ID)
		}
		a.update(func() {
			if a.client == cl {
				a.refreshing.Set(false)
			}
		})
	}()
}

func (a *App) refreshSource(id core.SourceID) {
	conn, ok := a.client.Conn(id)
	if !ok {
		return
	}
	if conn.State != client.StateConnected {
		a.retrySource(id)
		return
	}
	cl := a.client
	go func() {
		_ = cl.Refresh(a.ctx, id)
	}()
}
func (a *App) sourceDiagnostics(id core.SourceID) {
	if !a.settings.Get().Enabled(id) {
		ui.Column().Style(style.Gap(Space8)).Children(func() {
			ui.Text(S("source.disabled")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			ui.Text(S("source.disabledHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		})
		return
	}
	conn, ok := a.client.Conn(id)
	if !ok {
		return
	}
	ui.Column().Style(style.Gap(Space8)).Children(func() {
		ui.Text(S("source.savedConnection")+" · "+string(id)).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		title, hint, detail := S("conn.connected"), "", ""
		col := a.pal.Text2
		if a.sourceRetrying[id] {
			title = S("source.retrying")
		} else if conn.State == client.StateConnecting {
			title, hint = S("conn.connecting"), S("source.connectingHint")
		} else if conn.State != client.StateConnected {
			title, hint = sourceFailure(conn.Err)
			hint = a.sourceHint(conn.Source, hint)
			detail = sshErrorDetail(conn.Err)
			col = a.pal.Blocked
		}
		ui.Text(title).Style(style.FontSize(12), style.TextColor(col))
		if hint != "" {
			ui.Text(hint).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		}
		if detail != "" {
			ui.Text(detail).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		}
		ui.Text(a.latencyValueText(id)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		if manual := a.latencyManualText(id); manual != "" {
			col := a.pal.Text2
			if r, ok := a.latencyResult[id]; ok && r.err != nil {
				col = a.pal.Blocked
			}
			ui.Text(manual).Style(style.FontSize(11), style.TextColor(col))
		}
		measuring := a.latencyTesting[id] || a.client.LatencyMeasuring(id)
		ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
			a.settingsButton(S("source.testLatency")).Style(style.FontSize(11)).Disabled(measuring).OnClick(func() {
				a.testSourceLatency(id)
			})
			if measuring {
				ui.Spinner()
			}
		})
		if conn.State != client.StateConnected && conn.Adapter != nil {
			a.settingsButton(S("source.retry")).Style(style.FontSize(11)).Disabled(a.sourceRetrying[id] || conn.State == client.StateConnecting).OnClick(func() {
				a.retrySource(id)
			})
			ui.Text(S("source.retryHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		if conn.Adapter != nil {
			ui.Text(S("source.capabilities")+" · "+view.CapSummary(conn.Caps)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
			_, screen := conn.Adapter.(adapter.ScreenReader)
			if !screen || !conn.Caps.Has(core.CapTerminal) {
				ui.Text(S("source.noScreen")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		} else {
			ui.Text(S("source.capsUnknown")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		if conn.Source.Transport == "relay-http" || conn.Source.Transport == "ssh" {
			cp := a.taskCaps[id]
			if !cp.Checked {
				a.probeTasks()
			}
			status := S("source.tasksMissing")
			col := style.TextColor(a.pal.Text3)
			switch {
			case !cp.Checked:
				status = S("source.tasksChecking")
			case cp.OK:
				status = S("source.tasksReady")
				if cp.Hostname != "" {
					status += " · " + cp.Hostname
				}
				col = style.TextColor(a.pal.Text2)
			case cp.ModuleOff:
				status = S("source.tasksModuleOff")
				col = style.TextColor(a.pal.Danger)
			case cp.Supported && !cp.Enabled:
				status = S("source.tasksDisabled")
			}
			ui.Text(S("source.tasks")+" · "+status).Style(style.FontSize(11), col)
			if cp.ModuleOff {
				ui.Text(S("source.tasksModuleOffHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		}
		drafts, queued, held := 0, 0, 0
		for k, st := range a.local.All() {
			if k.Source != id {
				continue
			}
			if st.Draft != "" {
				drafts++
			}
			queued += len(st.Queue) + len(st.Pending)
			if st.QueuePaused || st.QueueSending || st.QueueWait {
				held += len(st.Queue)
			}
			for _, msg := range st.Pending {
				if st.PendingPaused || msg.State == "sending" || msg.State == "failed" {
					held++
				}
			}
		}
		ui.Textf(S("source.localState"), drafts, queued, held).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		ui.Text(S("source.retainedHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		ui.Text(S("source.privacyHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
	})
}
func (a *App) historyErrorText(err error) string {
	src := a.selected.Peek().Source
	if conn, ok := a.client.Conn(src); ok && conn.State != client.StateConnected {
		if a.sourceRetrying[src] {
			return S("source.retrying")
		}
		return sourceErrorText(conn.Err)
	}
	return sourceErrorText(err)
}
