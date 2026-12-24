package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/discovery"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// localDiscoveryScan is the bounded discovery pass; tests replace it with
// fixture results without opening sockets or loopback ports.
var localDiscoveryScan = discovery.Scan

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
	if a.phone() {
		// A phone has no local Hermes or herdr runtime to find: the Android and
		// iOS apps are remote clients. Scanning loopback only filled the
		// services page with rows that could never connect.
		a.discovery.results = nil
		a.discovery.loading = false
		a.refresh()
		return
	}
	s := a.settings.Get()
	home, _ := os.UserHomeDir()
	// Detect tools even while History is hidden so the settings switches stay
	// truthful; syncLocalHistory still skips adapters for a hidden module, so
	// no transcript files are listed or polled.
	a.historyInstalled = detectHistoryTools(home)
	a.syncLocalHistory()
	var endpoints []discovery.Endpoint
	for _, e := range discoveryEndpoints() {
		if inventoryVisibleIn(s, inventoryOf(e.Kind)) {
			endpoints = append(endpoints, e)
		}
	}
	if len(endpoints) == 0 {
		a.discovery.results = nil
		a.discovery.loading = false
		a.refresh()
		return
	}
	a.discovery.loading = true
	seq := a.discovery.seq
	ctx, cancel := context.WithCancel(a.ctx)
	a.discovery.cancel = cancel
	a.refresh()
	go func() {
		results := localDiscoveryScan(ctx, endpoints)
		a.update(func() {
			if seq != a.discovery.seq || ctx.Err() != nil {
				return
			}
			cancel()
			a.discovery.cancel = nil
			a.discovery.results, a.discovery.loading = results, false
			a.autoEnableLocal(results)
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

func autoConnectState(st discovery.State) bool {
	return st == discovery.Reachable || st == discovery.AuthRequired || st == discovery.Denied
}

// localSourceID derives a stable, reproducible source id from the normalized
// endpoint key so a user's disable choice survives rescans and restarts.
func localSourceID(e discovery.Endpoint) core.SourceID {
	n, ok := discovery.Normalize(e)
	if !ok {
		return ""
	}
	sum := sha256.Sum256([]byte(discovery.Key(n)))
	return core.SourceID(fmt.Sprintf("local-%s-%s", n.Kind, hex.EncodeToString(sum[:6])))
}

// autoEnableLocal silently connects newly found running services. A matching
// source, even a disabled one, is left untouched; the scan callback runs on the
// main thread and reuses the conservative reconnect lifecycle.
func (a *App) autoEnableLocal(results []discovery.Result) {
	if a.phone() {
		return
	}
	s := a.settings.Get()
	seen := map[string]bool{}
	var candidates []discovery.Endpoint
	for _, r := range results {
		if !autoConnectState(r.State) {
			continue
		}
		e, ok := discovery.Normalize(r.Endpoint)
		if !ok {
			continue
		}
		key := discovery.Key(e)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		if len(matchingSources(s, e)) != 0 || hasSource(s.Sources, localSourceID(e)) {
			continue
		}
		candidates = append(candidates, e)
	}
	if len(candidates) == 0 {
		return
	}
	if !a.prepareReconnect() {
		return
	}
	s = a.settings.Get()
	if s.Access == nil {
		s.Access = map[core.SourceID]store.SourceAccess{}
	}
	added := false
	for _, e := range candidates {
		if len(matchingSources(s, e)) != 0 {
			continue
		}
		id := localSourceID(e)
		if id == "" || hasSource(s.Sources, id) {
			continue
		}
		s.Sources = append(s.Sources, core.Source{
			ID: id, Kind: e.Kind, Addr: e.Addr, Name: view.KindLabel(e.Kind) + " · " + S("local.name"),
		})
		access := s.Access[id]
		access.Local = true
		access.Disabled = false
		s.Access[id] = access
		added = true
	}
	if !added {
		return
	}
	if err := a.settings.Save(s); err != nil {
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
	id := localSourceID(e)
	if id == "" {
		return
	}
	a.setLocalAccess(core.Source{
		ID:   id,
		Kind: e.Kind, Addr: e.Addr, Name: view.KindLabel(e.Kind) + " · " + S("local.name"),
	}, true)
}

func (a *App) localServices() {
	a.settingsHeading(S("local.title"))
	ui.Text(S("local.intro")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
	ui.Row().Style(style.Gap(Space8), style.Wrap(true), style.Align(style.Center)).Children(func() {
		if a.discovery.loading {
			ui.Spinner()
			ui.Text(S("local.scanning")).Style(style.FontSize(12), style.TextColor(a.pal.Text2))
			a.settingsButton(S("settings.cancel")).OnClick(func() {
				a.stopDiscovery()
				a.refresh()
			})
		} else {
			a.settingsButton(S("local.rescan")).OnClick(func() {
				a.discoverLocal()
			})
		}
		a.settingsButton(S("local.advanced")).OnClick(func() {
			a.editSource(core.Source{Kind: core.KindHermes})
		})
		a.settingsButton(S("herdr.guideOpen")).OnClick(func() {
			a.openHerdrGuide()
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
	if len(results) == 0 && !a.discovery.loading {
		ui.Text(S("local.empty")).Style(style.FontSize(12), style.TextColor(a.pal.Text3))
	}
	for _, r := range results {
		r := r
		ui.Column().Key(discovery.Key(r.Endpoint)).Style(style.Gap(Space8), style.Padding(Space16), style.Radius(RadiusCard), style.BorderWidth(1), style.BorderColor(a.pal.Stroke)).Material(a.pal.controlGlass()).
			Children(func() {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					ui.Text(view.KindLabel(r.Kind)).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(a.pal.Text), style.Grow(1))
					ui.Text(discoveryLabel(r.State)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
				})
				ui.Text(r.Addr).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				matches := matchingSources(s, r.Endpoint)
				if len(matches) == 0 {
					a.settingsButton(S("local.enable")).Label(S("local.enable") + " · " + r.Addr).
						Disabled(a.discovery.loading || !autoConnectState(r.State)).OnClick(func() {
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
					ui.Text(label+" · "+view.SourceLabel(src)+" · "+string(src.ID)).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
					if conn, ok := a.client.Conn(src.ID); ok {
						title := S("conn.connecting")
						if conn.State == client.StateConnected {
							title = S("conn.connected")
						} else if conn.State != client.StateConnecting {
							title, _ = sourceFailure(conn.Err)
						}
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

// localServicesKey is the local page's identity: discovery results, access,
// connection state and local history choices each change what it draws.
func (a *App) localServicesKey() string {
	var b strings.Builder
	if a.discovery.loading {
		b.WriteString("L|")
	}
	for _, r := range a.discovery.results {
		fmt.Fprintf(&b, "%s:%v:%s|", discovery.Key(r.Endpoint), r.State, r.Addr)
	}
	s := a.settings.Get()
	for _, src := range s.Sources {
		if !s.Access[src.ID].Local {
			continue
		}
		fmt.Fprintf(&b, "s:%s:%s:%s:%s:%v|", src.ID, src.Kind, src.Name, src.Addr, s.Enabled(src.ID))
		if conn, ok := a.client.Conn(src.ID); ok {
			fmt.Fprintf(&b, "%v|", conn.State)
		}
	}
	for _, kind := range localHistoryKinds() {
		fmt.Fprintf(&b, "h:%s:%v:%v|", kind, a.historyInstalled[kind], s.Enabled(defaultHistoryID(kind)))
		for _, src := range s.Sources {
			if src.Kind == kind && defaultHistorySource(src) {
				fmt.Fprintf(&b, "c:%s:%v|", src.ID, s.Enabled(src.ID))
			}
		}
	}
	return b.String()
}
