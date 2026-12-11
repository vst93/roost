package app

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"time"

	"github.com/egoist/mygo/style"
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

func (a *App) historyResumeView(reader adapter.SavedSessionReader, k core.SessionKey) {
	state := a.historyResume
	label := S("history.continue")
	if state.pending && state.key == k {
		label = S("history.opening")
	}
	ui.Column().Style(style.Gap(Space4), style.Width(style.Fill), style.Align(style.End)).Children(func() {
		// TODO(mygo 1.0): .Height(a.actionSize()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		button := ui.ButtonBase().Key("continue-saved-chat").Label(label).Tooltip(S("history.continueHint")).
			Style(style.Height(a.actionSize()), style.Padding(0, Space12), style.Gap(Space8), style.Align(style.Center), style.Justify(style.Center), style.Radius(RadiusPill)).
			Disabled(state.pending).FocusRing(true)
		surface := a.pal.chrome()
		hovered, pressed := surface, surface
		hovered.tint = a.pal.Selected.Alpha(.55)
		pressed.tint = a.pal.Selected.Alpha(.55)
		ink := a.pal.Text2
		if !state.pending {
			button = withGlassMaterial(button, surface, hovered, pressed)
		} else {
			button.Material(surface)
		}
		button.Children(func() {
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(icon("arrow-right")).Style(style.Width(14), style.Height(14), style.TextColor(ink))
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(label).Style(style.FontSize(FontBodySm), style.TextColor(ink), style.MaxLines(1))
		})
		button.OnClick(func() {
			a.resumeHistory(reader, k)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if state.key == k && state.message != "" {
			ink := a.pal.Text2
			if state.failed {
				ink = a.pal.Blocked
			}
			// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S(state.message)).Style(style.FontSize(12), style.TextColor(ink), style.MinWidth(0))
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
		message, failed, pane := openHistoryInHerdr(ctx, reader, k.ID, socket)
		a.update(func() {
			a.historyResume = historyResumeState{key: k, message: message, failed: failed}
			if !failed {
				// Follow the conversation into the pane herdr just opened or
				// focused: the person asked to continue it, so leaving them on
				// the history row they clicked would be the wrong place.
				a.followResumedPane(socket, pane)
			}
			a.refresh()
		})
	}()
}

// openHistoryInHerdr asks herdr to resume the conversation and reports both
// what to tell the person and the pane it ended on, so the window can follow.
func openHistoryInHerdr(ctx context.Context, reader adapter.SavedSessionReader, id, socket string) (string, bool, adapter.ResumedPane) {
	s, err := reader.SavedSession(ctx, id)
	if err != nil {
		return "history.sessionMissing", true, adapter.ResumedPane{}
	}
	h := herdrtui.New(herdrtui.Config{Socket: socket})
	defer h.Close()
	pane, err := h.OpenSavedSession(ctx, s)
	var dial *net.OpError
	switch {
	case err == nil:
		return "history.openRequested", false, pane
	case errors.As(err, &dial) && dial.Op == "dial":
		return "history.herdrNeeded", true, adapter.ResumedPane{}
	case adapter.IsUnsupported(err):
		return "history.herdrUnsupported", true, adapter.ResumedPane{}
	default:
		return "history.openFailed", true, adapter.ResumedPane{}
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

// followResumedPane moves the window to the conversation herdr just opened or
// focused. The person pressed "continue" on a saved conversation, so the place
// to end is that conversation — not the history row it started from.
func (a *App) followResumedPane(socket string, pane adapter.ResumedPane) {
	if pane.Empty() {
		// The runtime accepted the handoff but did not say which pane it used.
		// Nothing to follow, and guessing would select the wrong conversation.
		return
	}
	source, ok := a.localHerdrSource(socket)
	if !ok {
		// No herdr source is connected to that socket, so there is no session
		// list this window could select from. The message already tells the
		// person where the conversation went.
		return
	}
	key := core.SessionKey{Source: source, ID: pane.PaneID}
	if _, ok := a.client.Session(key); ok {
		a.open(key)
		return
	}
	// The pane is new: the session list has to be read again before it can be
	// selected. The read is a round trip, so it stays off the UI thread and the
	// selection happens when it lands.
	cl := a.client
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 10*time.Second)
		defer cancel()
		_ = cl.Refresh(ctx, source)
		a.update(func() {
			if a.client != cl {
				return
			}
			if _, ok := a.client.Session(key); ok {
				a.open(key)
			}
		})
	}()
}

// localHerdrSource names the connected local herdr source that talks to socket.
func (a *App) localHerdrSource(socket string) (core.SourceID, bool) {
	settings := a.settings.Get()
	want := filepath.Clean(socket)
	for _, conn := range a.client.Conns() {
		src := conn.Source
		if src.Kind != core.KindHerdrTUI || !isLocalSource(src) || conn.State != client.StateConnected || !settings.Enabled(src.ID) {
			continue
		}
		if src.Addr == "" || filepath.Clean(src.Addr) == want {
			return src.ID, true
		}
	}
	return "", false
}
