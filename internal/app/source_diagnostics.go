package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"

	"github.com/egoist/mygo/style"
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
func (a *App) sourceDiagnostics(id core.SourceID) {
	conn, ok := a.client.Conn(id)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !ok {
		if !a.settings.Get().Enabled(id) {
			// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("local.disabled")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("local.boundary")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		return
	}
	ui.Column().Style(style.Gap(Space8)).Children(func() {
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("source.savedConnection")+" · "+string(id)).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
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
		// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(title).Style(style.FontSize(12), style.TextColor(col))
		if hint != "" {
			// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(hint).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if conn.State != client.StateConnected && conn.Adapter != nil {
			a.settingsButton(S("source.retry")).Style(style.FontSize(11)).Disabled(a.sourceRetrying[id] || conn.State == client.StateConnecting).OnClick(func() {
				a.retrySource(id)
			})
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("source.retryHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if conn.Adapter != nil {
			// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("source.capabilities")+" · "+view.CapSummary(conn.Caps)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
			_, screen := conn.Adapter.(adapter.ScreenReader)
			if !screen || !conn.Caps.Has(core.CapTerminal) {
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(S("source.noScreen")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
		} else {
			// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("source.capsUnknown")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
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
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf(S("source.localState"), drafts, queued, held).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("source.retainedHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("source.privacyHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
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
