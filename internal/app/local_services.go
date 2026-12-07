package app

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"time"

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

func (a *App) localServices(c *ui.Context) {
	a.settingsHeading(c, S("local.title"))
	ui.Text(c, S("local.intro")).FontSize(12).TextColor(a.pal.Text2)
	ui.Row(c).Gap(Space8).Wrap().AlignItems(ui.Center).Children(func() {
		if a.discovery.loading {
			ui.Spinner(c)
			ui.Text(c, S("local.scanning")).FontSize(12).TextColor(a.pal.Text2)
			if a.settingsButton(c, S("settings.cancel")).Clicked() {
				a.stopDiscovery()
			}
		} else if a.settingsButton(c, S("local.rescan")).Clicked() {
			a.discoverLocal()
		}
		if a.settingsButton(c, S("local.advanced")).Clicked() {
			a.editSource(core.Source{Kind: core.KindHermes})
		}
	})
	a.localHistoryServices(c)
	a.sectionTitle(c, S("local.runtimeTitle"))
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
	if len(results) == 0 && !a.discovery.loading {
		ui.Text(c, S("local.empty")).FontSize(12).TextColor(a.pal.Text3)
	}
	for _, r := range results {
		r := r
		ui.Column(c.Key(discovery.Key(r.Endpoint))).Gap(Space8).Padding(Space16).
			Radius(RadiusCard).Border(1, a.pal.Stroke).Material(a.pal.controlGlass()).
			Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, view.KindLabel(r.Kind)).FontSize(13).Bold().TextColor(a.pal.Text).Grow(1)
					ui.Text(c, discoveryLabel(r.State)).FontSize(11).TextColor(a.pal.Text2)
				})
				ui.Text(c, r.Addr).FontSize(11).TextColor(a.pal.Text3)
				matches := matchingSources(s, r.Endpoint)
				if len(matches) == 0 {
					if a.settingsButton(c, S("local.enable")).Label(S("local.enable") + " · " + r.Addr).
						Disabled(a.discovery.loading || (r.State != discovery.Reachable && r.State != discovery.AuthRequired && r.State != discovery.Denied)).Clicked() {
						a.enableCandidate(r.Endpoint)
					}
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
					ui.Text(c, label+" · "+view.SourceLabel(src)+" · "+string(src.ID)).FontSize(11).TextColor(a.pal.Text2)
					if conn, ok := a.client.Conn(src.ID); ok {
						title := S("conn.connecting")
						if conn.State == client.StateConnected {
							title = S("conn.connected")
						} else if conn.State != client.StateConnecting {
							title, _ = sourceFailure(conn.Err)
						}
						ui.Text(c, title).FontSize(11).TextColor(a.pal.Text2)
					}
					ui.Row(c).Gap(Space8).Wrap().Children(func() {
						if managed {
							action := S("local.enable")
							if s.Enabled(src.ID) {
								action = S("local.disable")
							}
							if a.settingsButton(c, action).Label(action + " · " + string(src.ID)).Clicked() {
								a.setLocalAccess(src, !s.Enabled(src.ID))
							}
						}
						if a.settingsButton(c, S("local.configure")).Label(S("local.configure") + " · " + string(src.ID)).Clicked() {
							a.editSource(src)
						}
					})
				}
			})
	}
	ui.Text(c, S("local.boundary")).FontSize(11).TextColor(a.pal.Text3).Wrap()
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
