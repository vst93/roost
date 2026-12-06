package app

import (
	"fmt"
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
)

// Scope never follows sidebar filters implicitly. A saved but disabled source
// remains an explicit choice and must not silently broaden to all sources.
func (a *App) paletteSources() []core.Source {
	byID := map[core.SourceID]core.Source{}
	for _, src := range a.settings.Get().Sources {
		byID[src.ID] = src
	}
	for _, conn := range a.client.Conns() {
		byID[conn.Source.ID] = conn.Source
	}
	out := make([]core.Source, 0, len(byID))
	for _, src := range byID {
		out = append(out, src)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func (a *App) paletteCoverage() (available, total int) {
	for _, src := range a.paletteSources() {
		if a.palette.source != "" && src.ID != a.palette.source {
			continue
		}
		total++
		conn, ok := a.client.Conn(src.ID)
		if !ok || conn.State != client.StateConnected {
			continue
		}
		if _, ok := conn.Adapter.(adapter.Searcher); ok {
			available++
		}
	}
	// A removed source selected while the panel was open is unavailable, not all.
	if a.palette.source != "" && total == 0 {
		total = 1
	}
	return
}
func (a *App) setPaletteScope(source core.SourceID, metadataOnly bool) {
	if !a.palette.open {
		return
	}
	a.palette.source = source
	a.palette.metadataOnly = metadataOnly
	a.searchAll(a.palette.query)
}
func (a *App) paletteScopeView(c *ui.Context) {
	ui.Column(c).Padding(Space8, Space16, Space12, Space16).Gap(Space8).Children(func() {
		ui.Row(c).Gap(Space8).AlignItems(ui.Center).Radius(RadiusCard).Material(a.pal.controlGlass()).Padding(Space4, Space8).Children(func() {
			source := a.palette.source
			sel := ui.SelectBase(c.Key("search-source"), &source)
			label := S("sidebar.allSources")
			if source != "" {
				label = string(source) + " · " + a.sourceName(source)
			}
			sel.Trigger.Label(S("palette.sourceScope")).Grow(1).Padding(Space8, Space8).Radius(RadiusControl).
				MinHeight(a.tapMin()).Material(a.pal.controlGlass()).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, label).FontSize(11).TextColor(a.pal.Text2).Grow(1).MaxLines(1)
					ui.Icon(c, icon("chevron-down")).Size(10, 10).TextColor(a.pal.Text3)
				})
			})
			sel.Popup(func(panel ui.Element) {
				a.popoverSurface(c, panel.Padding(Space4).Radius(RadiusControl).Clip())
				_, h := c.Size()
				ui.Scroll(c.Key("search-source-options")).MaxHeight(min(float32(280), h/2)).Children(func() {
					option := func(id core.SourceID, label string) {
						item := sel.Item(id).Label(label).Padding(Space8, Space12).Radius(RadiusControl).MinHeight(a.tapMin())
						if item.Highlighted() {
							item.Background(a.pal.Selected)
						}
						item.Children(func() { ui.Text(c, label).FontSize(12).TextColor(a.pal.Text).MaxLines(1) })
					}
					option("", S("sidebar.allSources"))
					for _, src := range a.paletteSources() {
						option(src.ID, string(src.ID)+" · "+a.sourceName(src.ID))
					}
				})
			})
			if sel.Trigger.Changed() {
				a.setPaletteScope(source, a.palette.metadataOnly)
			}
			metadataOnly := a.palette.metadataOnly
			if ui.Checkbox(c.Key("search-metadata-only"), &metadataOnly, S("palette.metadataOnly")).FontSize(12).MinHeight(a.tapMin()).Changed() {
				a.setPaletteScope(a.palette.source, metadataOnly)
			}
		})
		hint := S("palette.metadataHint")
		if !a.palette.metadataOnly {
			available, total := a.paletteCoverage()
			hint = fmt.Sprintf(S("palette.coverage"), available, total)
		}
		ui.Text(c, hint).FontSize(11).TextColor(a.pal.Text3)
	})
}
