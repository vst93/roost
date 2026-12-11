package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/discovery"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

type discoveryState struct {
	results []discovery.Result
	loading bool
	cancel  context.CancelFunc
	seq     uint64
}

func (a *App) stopDiscovery() {
	if a.discovery.cancel != nil {
		a.discovery.cancel()
		a.discovery.cancel = nil
	}
	a.discovery.seq++
	a.discovery.loading = false
}

func (a *App) discoverLocal() {
	a.stopDiscovery()
	a.discovery.loading = true
	seq := a.discovery.seq
	ctx, cancel := context.WithCancel(a.ctx)
	a.discovery.cancel = cancel
	home, _ := os.UserHomeDir()
	a.historyInstalled = detectHistoryTools(home)
	a.syncLocalHistory()
	endpoints := discoveryEndpoints()
	a.refresh()
	go func() {
		results := discovery.Scan(ctx, endpoints)
		a.update(func() {
			if seq != a.discovery.seq || ctx.Err() != nil {
				return
			}
			cancel()
			a.discovery.cancel = nil
			a.discovery.results, a.discovery.loading = results, false
			a.refresh()
		})
	}()
}

func sourceEndpoint(src core.Source) discovery.Endpoint {
	if src.ViaHub != "" || src.Remote {
		return discovery.Endpoint{}
	}
	e := discovery.Endpoint{Kind: src.Kind, Addr: src.Addr}
	if e.Addr == "" {
		for _, def := range discoveryEndpoints() {
			if def.Kind == e.Kind {
				return def
			}
		}
	}
	return e
}

func matchingSources(s store.Settings, e discovery.Endpoint) []core.Source {
	key := discovery.Key(e)
	if key == "" {
		return nil
	}
	var out []core.Source
	for _, src := range s.Sources {
		// A manually configured localhost may resolve to IPv6 (or custom
		// hosts data), unlike discovery's pinned IPv4 localhost. Do not infer
		// that these two configurations identify the same listener.
		if src.Kind == core.KindHermes && src.Addr != "" {
			u, err := url.Parse(src.Addr)
			if err == nil && u.Hostname() == "localhost" {
				continue
			}
		}
		if discovery.Key(sourceEndpoint(src)) == key {
			out = append(out, src)
		}
	}
	return out
}

// Local access changes reuse the app's conservative replacement lifecycle:
// persist drafts and pause all retained queues BEFORE changing saved access.
// A failed settings save leaves access unchanged (queues may be safer/paused).
func (a *App) setLocalAccess(src core.Source, enabled bool) {
	s := a.settings.Get()
	if src.ID == "" {
		return
	}
	if !a.prepareReconnect() {
		return
	}
	if s.Access == nil {
		s.Access = map[core.SourceID]store.SourceAccess{}
	}
	access := s.Access[src.ID]
	if !hasSource(s.Sources, src.ID) {
		e, ok := discovery.Normalize(sourceEndpoint(src))
		if !ok || len(matchingSources(s, e)) != 0 {
			return
		}
		src.Addr = e.Addr
		s.Sources = append(s.Sources, src)
		access.Local = true
	}
	access.Disabled = !enabled
	s.Access[src.ID] = access
	if err := a.settings.Save(s); err != nil {
		a.toastErr(S("local.saveFailed"))
		return
	}
	a.replaceConnections()
}

func (a *App) enableCandidate(e discovery.Endpoint) {
	s := a.settings.Get()
	if len(matchingSources(s, e)) != 0 {
		return
	}
	e, ok := discovery.Normalize(e)
	if !ok {
		return
	}
	a.setLocalAccess(core.Source{
		ID:   core.SourceID(fmt.Sprintf("s%d", time.Now().UnixNano())),
		Kind: e.Kind, Addr: e.Addr, Name: view.KindLabel(e.Kind) + " · " + S("local.name"),
	}, true)
}

func (a *App) localServices() {
	a.settingsHeading(S("local.title"))
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(S("local.intro")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
	ui.Row().Style(style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.discovery.loading {
			ui.Spinner()
			// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(S("local.scanning")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			a.settingsButton(S("settings.cancel")).OnClick(func() {
				a.stopDiscovery()
			})
		} else {
			a.settingsButton(S("local.rescan")).OnClick(func() {
				a.discoverLocal()
			})
		}
		a.settingsButton(S("local.advanced")).OnClick(func() {
			a.editSource(core.Source{Kind: core.KindHermes})
		})
	})
	a.localHistoryServices()
	a.sectionTitle(S("local.runtimeTitle"))
	s := a.settings.Get()
	results := append([]discovery.Result(nil), a.discovery.results...)
	for _, src := range s.Sources {
		if !s.Access[src.ID].Local {
			continue
		}
		e, ok := discovery.Normalize(sourceEndpoint(src))
		if !ok {
			continue
		}
		found := false
		for _, r := range results {
			if discovery.Key(r.Endpoint) == discovery.Key(e) {
				found = true
				break
			}
		}
		if !found {
			results = append(results, discovery.Result{Endpoint: e})
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(results) == 0 && !a.discovery.loading {
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("local.empty")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
	}
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, r := range results {
		r := r
		// TODO(mygo 1.0): .Border(a.pal.Stroke) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Key(discovery.Key(r.Endpoint)).Style(style.Gap(Space8), style.Padding(Space16), style.Radius(RadiusCard), style.BorderWidth(1), style.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).
			Children(func() {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(view.KindLabel(r.Kind)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(discoveryLabel(r.State)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
				})
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(r.Addr).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				matches := matchingSources(s, r.Endpoint)
				if len(matches) == 0 {
					a.settingsButton(S("local.enable")).Label(S("local.enable") + " · " + r.Addr).
						Disabled(a.discovery.loading || (r.State != discovery.Reachable && r.State != discovery.AuthRequired && r.State != discovery.Denied)).OnClick(func() {
						a.enableCandidate(r.Endpoint)
					})
				}
				for _, src := range matches {
					src := src
					managed := s.Access[src.ID].Local
					label := S("local.existing")
					if managed {
						label = S("local.enabled")
						if !s.Enabled(src.ID) {
							label = S("local.disabled")
						}
					}
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(label+" · "+view.SourceLabel(src)+" · "+string(src.ID)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
					if conn, ok := a.client.Conn(src.ID); ok {
						title := S("conn.connecting")
						if conn.State == client.StateConnected {
							title = S("conn.connected")
						} else if conn.State != client.StateConnecting {
							title, _ = sourceFailure(conn.Err)
						}
						// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(title).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
					}
					ui.Row().Style(style.Gap(Space8), style.Wrap(true)).Children(func() {
						if managed {
							action := S("local.enable")
							if s.Enabled(src.ID) {
								action = S("local.disable")
							}
							a.settingsButton(action).Label(action + " · " + string(src.ID)).OnClick(func() {
								a.setLocalAccess(src, !s.Enabled(src.ID))
							})
						}
						a.settingsButton(S("local.configure")).Label(S("local.configure") + " · " + string(src.ID)).OnClick(func() {
							a.editSource(src)
						})
					})
				}
			})
	}
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(S("local.boundary")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
}

func discoveryLabel(s discovery.State) string {
	switch s {
	case discovery.Reachable:
		return S("local.reachable")
	case discovery.AuthRequired:
		return S("local.auth")
	case discovery.Denied:
		return S("local.denied")
	case discovery.Unavailable:
		return S("local.unavailable")
	case discovery.Unrecognized:
		return S("local.unrecognized")
	default:
		return S("local.unchecked")
	}
}
