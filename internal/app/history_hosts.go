package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/adapter/historyremote"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/i18n"
)

const (
	historyHostLocal      = "local"
	remoteHistorySourcePf = "remote-history-"
)

// historyHostOption is one first-level choice in History: this device, or a
// remote connection that can serve its host's saved conversations.
type historyHostOption struct {
	ID      string
	Name    string
	Local   bool
	Owner   core.SourceID
	Source  core.Source // representative member of the remote connection
	State   client.State
	Enabled bool
}

func remoteHistoryHostID(owner core.SourceID) string {
	return "remote:" + string(owner)
}

func remoteHistorySourceID(owner core.SourceID) core.SourceID {
	return core.SourceID(remoteHistorySourcePf + string(owner))
}

func historyHostOwnerFromSourceID(id core.SourceID) core.SourceID {
	return core.SourceID(strings.TrimPrefix(string(id), remoteHistorySourcePf))
}

// historyNav always returns the History inventory's own navigation state, even
// while another module is active, so host choice and its filters stay scoped.
func (a *App) historyNav() *sidebarState {
	if a.inventory != nil && a.inventory.Peek() == inventoryHistory {
		return &a.sidebarNav
	}
	if a.inventoryFilters[inventoryHistory].querySig != nil || a.inventoryFilters[inventoryHistory].panel != nil || a.inventoryFilters[inventoryHistory].sources != nil {
		return &a.inventoryFilters[inventoryHistory]
	}
	return &a.sidebarNav
}

func connectionCapableOfHistory(sources []core.Source) (core.Source, bool) {
	for _, src := range sources {
		if src.Kind == core.KindHistory {
			continue
		}
		if src.Transport == "ssh" || src.Transport == "relay-http" {
			return src, true
		}
	}
	return core.Source{}, false
}

func remoteConnectionName(sources []core.Source) string {
	for _, src := range sources {
		if name := strings.TrimSpace(src.Name); name != "" {
			return name
		}
	}
	for _, src := range sources {
		if host := strings.TrimSpace(src.SSHHost); host != "" {
			return host
		}
		if addr := strings.TrimSpace(src.Addr); addr != "" {
			return addr
		}
	}
	return i18n.S("history.hostRemote")
}

// historyHosts lists the places History can read: this device (desktop only)
// followed by each enabled remote connection that has a file-capable
// transport. Direct Hermes-only endpoints are runtime services, not hosts
// whose history roost can read.
func (a *App) historyHosts() []historyHostOption {
	var out []historyHostOption
	if !a.phone() {
		out = append(out, historyHostOption{ID: historyHostLocal, Name: i18n.S("history.hostLocal"), Local: true, Enabled: true})
	}
	if a.settings == nil {
		return out
	}
	s := a.settings.Get()
	type group struct {
		owner   core.SourceID
		sources []core.Source
	}
	var order []core.SourceID
	groups := map[core.SourceID]*group{}
	knownOwners := map[core.SourceID]bool{}
	seenGroups := map[core.SourceID]bool{}
	for _, src := range s.Sources {
		owner := secretOwner(src)
		knownOwners[owner] = true
		if src.Kind == core.KindHistory {
			continue
		}
		if src.Transport != "ssh" && src.Transport != "relay-http" {
			continue
		}
		g := groups[owner]
		if g == nil {
			g = &group{owner: owner}
			groups[owner] = g
			order = append(order, owner)
		}
		g.sources = append(g.sources, src)
	}
	for _, owner := range order {
		seenGroups[owner] = true
		g := groups[owner]
		enabled := false
		for _, src := range g.sources {
			if s.Enabled(src.ID) {
				enabled = true
				break
			}
		}
		if !enabled {
			continue
		}
		rep, ok := connectionCapableOfHistory(g.sources)
		if !ok {
			continue
		}
		state := client.State("")
		if a.client != nil {
			for _, src := range g.sources {
				if conn, ok := a.client.Conn(src.ID); ok && conn.State != "" {
					state = conn.State
					if conn.State == client.StateConnected {
						break
					}
				}
			}
			if conn, ok := a.client.Conn(remoteHistorySourceID(owner)); ok && conn.State != "" {
				state = conn.State
			}
		}
		out = append(out, historyHostOption{
			ID:      remoteHistoryHostID(owner),
			Name:    remoteConnectionName(g.sources),
			Owner:   owner,
			Source:  rep,
			State:   state,
			Enabled: true,
		})
	}
	// A test or an external connection manager can connect a remote history
	// source directly without a saved source row. Show it as a host as well
	// so the list still has its first-level switch.
	if a.client != nil {
		for _, conn := range a.client.Conns() {
			src := conn.Source
			if src.Kind != core.KindHistory && src.Transport != "ssh" && src.Transport != "relay-http" {
				continue
			}
			owner := secretOwner(src)
			if src.Kind == core.KindHistory {
				if src.ConnectionID != "" {
					owner = core.SourceID(src.ConnectionID)
				} else {
					owner = historyHostOwnerFromSourceID(src.ID)
				}
			}
			if owner == "" || knownOwners[owner] || seenGroups[owner] {
				continue
			}
			seenGroups[owner] = true
			out = append(out, historyHostOption{
				ID:      remoteHistoryHostID(owner),
				Name:    remoteConnectionName([]core.Source{src}),
				Owner:   owner,
				Source:  src,
				State:   conn.State,
				Enabled: true,
			})
		}
	}
	return out
}

func (a *App) selectedHistoryHostOption(hosts []historyHostOption) historyHostOption {
	if len(hosts) == 0 {
		return historyHostOption{ID: historyHostLocal, Name: i18n.S("history.hostLocal"), Local: !a.phone(), Enabled: true}
	}
	want := a.historyNav().host
	if want != "" {
		for _, h := range hosts {
			if h.ID == want {
				return h
			}
		}
	}
	if !a.phone() {
		for _, h := range hosts {
			if h.Local {
				return h
			}
		}
	}
	return hosts[0]
}

func (a *App) activeHistoryHostID() string {
	return a.selectedHistoryHostOption(a.historyHosts()).ID
}

// historyHostOfSource maps any history source back to its host. A remote
// history source carries its connection owner in ConnectionID (and its id),
// while every local history source belongs to this device.
func (a *App) historyHostOfSource(src core.Source) string {
	if strings.HasPrefix(string(src.ID), remoteHistorySourcePf) {
		owner := historyHostOwnerFromSourceID(src.ID)
		if owner != "" {
			return remoteHistoryHostID(owner)
		}
	}
	if src.Kind == core.KindHistory {
		if owner := secretOwner(src); owner != "" {
			return remoteHistoryHostID(owner)
		}
	}
	return historyHostLocal
}

func (a *App) historyHostOfSession(s core.Session) string {
	return a.historyHostOfSource(a.sourceOf(s.Source))
}

func (a *App) remoteHistorySourceFor(h historyHostOption) core.Source {
	src := h.Source
	src.ID = remoteHistorySourceID(h.Owner)
	src.ConnectionID = string(h.Owner)
	src.Kind = core.KindHistory
	src.Name = h.Name
	src.Remote = true
	src.ViaHub = ""
	src.RelayTarget = ""
	src.SSHRemoteAddr = ""
	src.HermesAuth = ""
	return src
}

// syncHistoryHosts keeps only the selected remote host's history source
// connected while History is the active module. The source is seeded from the
// local cache first, so switching back to a host paints its rows before the
// first network read finishes; its live List replaces them when it lands.
func (a *App) syncHistoryHosts() {
	if a.client == nil || a.settings == nil {
		return
	}
	active := a.inventory != nil && a.inventory.Peek() == inventoryHistory && a.inventoryVisible(inventoryHistory)
	var want core.Source
	if active {
		hosts := a.historyHosts()
		h := a.selectedHistoryHostOption(hosts)
		if !h.Local && h.Source.ID != "" {
			want = a.remoteHistorySourceFor(h)
		}
	}
	for _, conn := range a.client.Conns() {
		if conn.Source.Kind != core.KindHistory {
			continue
		}
		if want.ID != "" && conn.Source.ID == want.ID {
			continue
		}
		// Keep a source that still backs the open conversation readable until
		// the person moves somewhere else; the History list itself is filtered
		// to the chosen host regardless.
		if a.hasSel.Get() && a.selected.Get().Source == conn.Source.ID {
			continue
		}
		a.client.RemoveHistory(conn.Source.ID)
	}
	if want.ID == "" {
		return
	}
	if _, ok := a.client.Conn(want.ID); ok {
		return
	}
	a.seedCachedSources([]core.Source{want})
	a.addSource(a.client, want)
}

func (a *App) selectHistoryHost(id string) {
	if id == "" {
		return
	}
	n := a.historyNav()
	if n.host == id {
		return
	}
	n.host = id
	a.sidebarScrollAnchor = ""
	if a.sidebarList != nil {
		a.sidebarList.ScrollTo(0, style.Start)
	}
	a.syncHistoryHosts()
	a.resolveWorkspaceSource()
	if a.inventory != nil && a.inventory.Peek() == inventoryHistory {
		a.saveSidebarPreferences(false)
		if strings.TrimSpace(n.query) != "" {
			a.runSidebarSearch(n.query)
		} else {
			a.refresh()
		}
	} else {
		a.refresh()
	}
}

// historyMoreSource is the selected remote host's history source when it has
// older rows left beyond the page it loaded.
func (a *App) historyMoreSource() core.SourceID {
	if a.client == nil || a.inventory == nil || a.inventory.Peek() != inventoryHistory {
		return ""
	}
	host := a.selectedHistoryHostOption(a.historyHosts())
	if host.Local || host.Source.ID == "" {
		return ""
	}
	id := remoteHistorySourceID(host.Owner)
	if !a.client.ListHasMore(id) {
		return ""
	}
	return id
}

// loadMoreHistory fetches the next page of the selected remote host's archive.
func (a *App) loadMoreHistory() {
	if a.historyMoreBusy || a.client == nil {
		return
	}
	id := a.historyMoreSource()
	if id == "" {
		return
	}
	cl := a.client
	a.historyMoreBusy = true
	a.refresh()
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 90*time.Second)
		defer cancel()
		_, err := cl.LoadMore(ctx, id)
		a.update(func() {
			a.historyMoreBusy = false
			if a.client == cl {
				if err != nil {
					a.toastErr(S("history.loadMoreFailed"))
				}
				a.rememberSourceSessions(id)
			}
			a.refresh()
		})
	}()
}

func (a *App) historyHostsKey() string {
	if a.inventory == nil || a.inventory.Peek() != inventoryHistory {
		return ""
	}
	hosts := a.historyHosts()
	if len(hosts) == 0 {
		return ""
	}
	sel := a.selectedHistoryHostOption(hosts)
	var b strings.Builder
	for _, h := range hosts {
		fmt.Fprintf(&b, "%s:%s:%v:%s|", h.ID, h.Name, h.Enabled, h.State)
	}
	fmt.Fprintf(&b, "=%s", sel.ID)
	return b.String()
}

// historyHostBar draws the first-level switch above the History list. It is
// the same control on desktop and phone because a phone has no local history
// at all and must choose among its remote hosts.
func (a *App) historyHostBar() {
	hosts := a.historyHosts()
	if len(hosts) == 0 {
		return
	}
	selected := a.selectedHistoryHostOption(hosts)
	ui.Row().Key("history-host-bar").Style(
		style.Width(style.Fill), style.Padding(Space4, Space12, Space4, Space12),
		style.Gap(Space8), style.Align(style.Center), style.NoShrink(true),
	).Children(func() {
		ui.Text(S("history.host")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.NoShrink(true))
		ui.Row().Key("history-host-choices").Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center), style.Overflow(style.ScrollX)).Children(func() {
			for _, h := range hosts {
				h := h
				on := h.ID == selected.ID
				chip := withTip(ui.ButtonBase().Key("history-host-"+h.ID).Label(h.Name).Role(ui.RoleTab).
					AccessSelected(func() bool { return h.ID == selected.ID }), h.Name).
					Style(
						style.Height(max(Space24, a.actionSize())), style.Padding(0, Space12), style.Gap(Space4),
						style.Align(style.Center), style.Justify(style.Center), style.Radius(RadiusPill),
						style.NoShrink(true), ui.Animate(colourTransition()),
						style.Dynamic(func() style.Attr {
							if h.ID == selected.ID {
								return style.Of(style.Background(a.pal.AccentTint), style.TextColor(a.pal.AccentText))
							}
							return style.Of(style.Background(style.Transparent), style.Hover(style.Background(a.pal.hoverWash())), style.TextColor(a.pal.Text2))
						}),
					).FocusRing(true).OnClick(func() {
					a.selectHistoryHost(h.ID)
				})
				chip.Children(func() {
					if !h.Local {
						ui.Icon(icon("remote")).Style(style.Width(11), style.Height(11), style.TextColor(func() style.Color {
							if on {
								return a.pal.AccentText
							}
							return a.pal.Text3
						}), style.NoShrink(true))
					}
					ui.Text(h.Name).Style(style.FontSize(FontLabel), style.MaxLines(1), style.SingleLine(true), style.NoShrink(true))
					if !h.Local && (h.State == client.StateError || h.State == client.StateOffline || h.State == client.StateReconnecting) {
						ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(a.pal.Blocked), style.NoShrink(true))
					}
				})
			}
		})
	})
}

func (a *App) buildRemoteHistory(src core.Source) (adapter.Adapter, error) {
	switch src.Transport {
	case "relay-http":
		if strings.TrimSpace(src.Addr) == "" {
			return nil, &adapter.Unsupported{What: "history without a relay address"}
		}
		token := a.secret(secretOwner(src), "token")
		return historyremote.NewRelay(historyremote.RelayConfig{Endpoint: src.Addr, Token: token, SourceID: src.ID}), nil
	case "ssh":
		if strings.TrimSpace(src.SSHHost) == "" {
			return nil, &adapter.Unsupported{What: "history without an SSH host"}
		}
		return historyremote.NewSSH(historyremote.SSHConfig{SSH: a.sshConfig(src, "", ""), SourceID: src.ID}), nil
	}
	return nil, &adapter.Unsupported{What: "history for this connection"}
}

// relayHistoryKinds reports the host's enabled local history tools, so a
// phone connecting through the built-in relay sees the same history switches
// as the desktop.
func (a *App) relayHistoryKinds() []history.Kind {
	if a.settings == nil {
		return nil
	}
	s := a.settings.Get()
	var out []history.Kind
	seen := map[history.Kind]bool{}
	for _, src := range enabledSources(s, a.historyInstalled) {
		if !src.Kind.ReadOnly() || src.Kind == core.KindHistory || !isLocalSource(src) {
			continue
		}
		kind, ok := history.KindForSourceKind(src.Kind)
		if !ok || seen[kind] {
			continue
		}
		seen[kind] = true
		out = append(out, kind)
	}
	return out
}

// relayHistoryRoot returns a configured local history folder when a local
// source names one, so a relay shares the same folder the desktop reads.
func (a *App) relayHistoryRoot(kind history.Kind) string {
	if a.settings == nil {
		return ""
	}
	want, ok := history.AgentBySourceKindForKind(kind)
	if !ok {
		return ""
	}
	s := a.settings.Get()
	for _, src := range s.Sources {
		if src.Kind != want || !isLocalSource(src) || !s.Enabled(src.ID) {
			continue
		}
		if defaultHistorySource(src) && !a.historyInstalled[src.Kind] {
			continue
		}
		if strings.TrimSpace(src.Addr) != "" {
			return src.Addr
		}
	}
	return ""
}
