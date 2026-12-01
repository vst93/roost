package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/hermes"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// Classify only structured evidence. Error bodies, URLs and wrapped Error()
// strings may contain credentials, so diagnostics never display them verbatim.
func sourceFailure(err error) (title, hint string) {
	var httpErr *hermes.HTTPError
	var network net.Error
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
	case errors.As(err, &network):
		if network.Timeout() {
			return S("source.timeout"), S("source.timeoutHint")
		}
		return S("source.unreachable"), S("source.unreachableHint")
	case errors.Is(err, os.ErrNotExist):
		return S("source.missing"), S("source.missingHint")
	case adapter.IsUnsupported(err):
		return S("source.unsupported"), S("source.unsupportedHint")
	default:
		return S("source.unknown"), S("source.unknownHint")
	}
}

func sourceErrorText(err error) string {
	title, hint := sourceFailure(err)
	return title + "\n" + hint
}

func (a *App) openSourceSettings(id core.SourceID) {
	if a.blockQueueEditNavigation() {
		return
	}
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	a.groupManager = nil
	a.bookmarkPanel = nil
	a.queueDetail = nil
	a.screen = ScreenSettings
	a.editSource(a.sourceOf(id))
}

// Retrying a failed source pauses its retained queue before any read can
// announce an idle session. It never clears an uncertain sending marker.
func (a *App) retrySource(id core.SourceID) {
	conn, ok := a.client.Conn(id)
	if !ok || conn.Adapter == nil || a.sourceRetrying[id] {
		return
	}
	for k, st := range a.local.All() {
		if k.Source != id || len(st.Queue) == 0 {
			continue
		}
		if err := a.local.Update(k, func(s *store.SessionLocal) { s.QueuePaused = true }); err != nil {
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
	go func() { _ = cl.Refresh(a.ctx, id) }()
}

// This describes the saved connection, not edits still in the settings form.
func (a *App) sourceDiagnostics(c *ui.Context, id core.SourceID) {
	conn, ok := a.client.Conn(id)
	if !ok {
		if !a.settings.Get().Enabled(id) {
			ui.Text(c, S("local.disabled")).FontSize(12).TextColor(a.pal.Text2)
			ui.Text(c, S("local.boundary")).FontSize(11).TextColor(a.pal.Text3)
		}
		return
	}
	ui.Column(c).Gap(Space8).Children(func() {
		ui.Text(c, S("source.savedConnection")+" · "+string(id)).FontSize(11).TextColor(a.pal.Text3)
		title, hint := S("conn.connected"), ""
		col := a.pal.Text2
		if a.sourceRetrying[id] {
			title = S("source.retrying")
		} else if conn.State == client.StateConnecting {
			title, hint = S("conn.connecting"), S("source.connectingHint")
		} else if conn.State != client.StateConnected {
			title, hint = sourceFailure(conn.Err)
			col = a.pal.Blocked
		}
		ui.Text(c, title).FontSize(12).TextColor(col)
		if hint != "" {
			ui.Text(c, hint).FontSize(11).TextColor(a.pal.Text2)
		}
		if conn.State != client.StateConnected && conn.Adapter != nil {
			if ui.Button(c, S("source.retry")).MinHeight(settingsControlHeight(c)).FontSize(11).Disabled(a.sourceRetrying[id] || conn.State == client.StateConnecting).Clicked() {
				a.retrySource(id)
			}
			ui.Text(c, S("source.retryHint")).FontSize(11).TextColor(a.pal.Text3)
		}
		if conn.Adapter != nil {
			ui.Text(c, S("source.capabilities")+" · "+view.CapSummary(conn.Caps)).FontSize(11).TextColor(a.pal.Text2)
			_, screen := conn.Adapter.(adapter.ScreenReader)
			if !screen || !conn.Caps.Has(core.CapTerminal) {
				ui.Text(c, S("source.noScreen")).FontSize(11).TextColor(a.pal.Text3)
			}
		} else {
			ui.Text(c, S("source.capsUnknown")).FontSize(11).TextColor(a.pal.Text3)
		}
		drafts, queued, held := 0, 0, 0
		for k, st := range a.local.All() {
			if k.Source != id {
				continue
			}
			if st.Draft != "" {
				drafts++
			}
			queued += len(st.Queue)
			if st.QueuePaused || st.QueueSending || st.QueueWait {
				held += len(st.Queue)
			}
		}
		ui.Text(c, fmt.Sprintf(S("source.localState"), drafts, queued, held)).FontSize(11).TextColor(a.pal.Text2)
		ui.Text(c, S("source.retainedHint")).FontSize(11).TextColor(a.pal.Text3)
		ui.Text(c, S("source.privacyHint")).FontSize(11).TextColor(a.pal.Text3)
	})
}

func (a *App) historyErrorText(err error) string {
	if conn, ok := a.client.Conn(a.selected.Source); ok && conn.State != client.StateConnected {
		if a.sourceRetrying[a.selected.Source] {
			return S("source.retrying")
		}
		return sourceErrorText(conn.Err)
	}
	return sourceErrorText(err)
}
