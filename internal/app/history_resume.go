package app

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

type historyResumeState struct {
	key     core.SessionKey
	pending bool
	message string
	failed  bool
}

func (a *App) historyReader(k core.SessionKey) adapter.SavedSessionReader {
	if conn, ok := a.client.Conn(k.Source); ok && conn.Source.Kind.ReadOnly() && isLocalSource(conn.Source) {
		reader, _ := conn.Adapter.(adapter.SavedSessionReader)
		return reader
	}
	return nil
}

func (a *App) historyResumeView(c *ui.Context, reader adapter.SavedSessionReader, k core.SessionKey) {
	state := a.historyResume
	label := S("history.continue")
	if state.pending && state.key == k {
		label = S("history.opening")
	}
	ui.Row(c).Gap(Space8).Wrap().AlignItems(ui.Center).Children(func() {
		if a.button(c, label).Tooltip(S("history.continueHint")).Disabled(state.pending).Clicked() {
			a.resumeHistory(reader, k)
		}
		if state.key == k && state.message != "" {
			ink := a.pal.Text2
			if state.failed {
				ink = a.pal.Blocked
			}
			ui.Text(c, S(state.message)).FontSize(12).TextColor(ink).Wrap().Shrink(1).MinWidth(0)
		}
	})
}

func (a *App) resumeHistory(reader adapter.SavedSessionReader, k core.SessionKey) {
	if a.historyResume.pending || a.navigationBlocked() || !a.connected(k) || !a.hasSel || a.selected != k {
		return
	}
	if _, ok := a.client.Session(k); !ok {
		return
	}
	socket := a.resumeHerdrSocket()
	if socket == "" {
		a.historyResume = historyResumeState{key: k, message: "history.herdrDisabled", failed: true}
		a.refresh()
		return
	}
	if !a.historyInstalled[a.sourceOf(k.Source).Kind] {
		a.historyResume = historyResumeState{key: k, message: "history.notInstalled", failed: true}
		a.refresh()
		return
	}
	a.historyResume = historyResumeState{key: k, pending: true}
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 15*time.Second)
		defer cancel()
		message, failed := openHistoryInHerdr(ctx, reader, k.ID, socket)
		a.update(func() {
			a.historyResume = historyResumeState{key: k, message: message, failed: failed}
			a.refresh()
		})
	}()
}

func openHistoryInHerdr(ctx context.Context, reader adapter.SavedSessionReader, id, socket string) (string, bool) {
	s, err := reader.SavedSession(ctx, id)
	if err != nil {
		return "history.sessionMissing", true
	}
	h := herdrtui.New(herdrtui.Config{Socket: socket})
	defer h.Close()
	err = h.OpenSavedSession(ctx, s)
	var dial *net.OpError
	switch {
	case err == nil:
		return "history.openRequested", false
	case errors.As(err, &dial) && dial.Op == "dial":
		return "history.herdrNeeded", true
	case adapter.IsUnsupported(err):
		return "history.herdrUnsupported", true
	default:
		return "history.openFailed", true
	}
}

// Use only local sockets for local files. Honor an explicit opt-out and let a
// running default herdr accept a handoff even if it isn't saved as a source.
func (a *App) resumeHerdrSocket() string {
	defaultSocket := filepath.Clean(herdrtui.Discover())
	settings := a.settings.Get()
	disabled := false
	for _, src := range settings.Sources {
		if src.Kind == core.KindHerdrTUI && isLocalSource(src) &&
			(src.Addr == "" || filepath.Clean(src.Addr) == defaultSocket) && !settings.Enabled(src.ID) {
			disabled = true
		}
	}
	var fallback string
	for _, conn := range a.client.Conns() {
		src := conn.Source
		if src.Kind != core.KindHerdrTUI || !isLocalSource(src) || conn.State != client.StateConnected || !settings.Enabled(src.ID) {
			continue
		}
		if src.Addr == "" || filepath.Clean(src.Addr) == defaultSocket {
			return defaultSocket
		}
		if filepath.IsAbs(src.Addr) && fallback == "" {
			fallback = src.Addr
		}
	}
	if fallback != "" || disabled {
		return fallback
	}
	return defaultSocket
}
