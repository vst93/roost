package app

import (
	"fmt"
	"sort"

	s "github.com/egoist/mygo/style"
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
		if a.palette.source.Get() != "" && src.ID != a.palette.source.Get() {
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
	if a.palette.source.Get() != "" && total == 0 {
		total = 1
	}
	return
}
func (a *App) setPaletteScope(source core.SourceID, metadataOnly bool) {
	if !a.palette.open {
		return
	}
	a.palette.source.Set(source)
	a.palette.metadataOnly.Set(metadataOnly)
	a.searchAll(a.palette.query.Get())
}
func (a *App) paletteScopeView() {
	c := ui.Current()
	ui.Column().Style(s.Padding(Space8, Space16, Space12, Space16), s.Gap(Space8)).Children(func() {
		ui.Row().Style(s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusCard), s.Padding(Space4, Space8)).Material(a.pal.controlGlass()).Children(func() {
			source := a.palette.source
			sel := ui.SelectBase(source)
			label := S("sidebar.allSources")
			if source.Peek() != "" {
				label = string(source.Peek()) + " · " + a.sourceName(source.Peek())
			}
			sel.Trigger.Label(S("palette.sourceScope")).Style(s.Grow(1), s.Padding(Space8, Space8), s.Radius(RadiusControl), s.MinHeight(a.tapMin())).Material(a.pal.controlGlass()).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.Grow(1), s.MaxLines(1))
					ui.Icon(icon("chevron-down")).Style(s.Width(10), s.Height(10), s.TextColor(a.pal.Text3))
				})
			})
			sel.Popup(func(panel ui.Element) {
				panel.Style(s.Padding(Space4), s.Radius(RadiusControl), s.Overflow(s.Clip))
				a.popoverSurface(panel)
				_, h := windowSize(c)
				ui.ScrollView().Key("search-source-options").Style(s.MaxHeight(min(float32(280), h/2))).Children(func() {
					option := func(id core.SourceID, label string) {
						item := sel.Item(id).Label(label).Style(s.Padding(Space8, Space12), s.Radius(RadiusControl), s.MinHeight(a.tapMin()))
						a.popoverItem(item, false, false)
						item.Children(func() {
							ui.Text(label).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(1))
						})
					}
					option("", S("sidebar.allSources"))
					for _, src := range a.paletteSources() {
						option(src.ID, string(src.ID)+" · "+a.sourceName(src.ID))
					}
				})
			})
			// A watch runs once as it is made: the value it holds is the one
			// already searched, so only a change starts another search.
			lastSource := source.Peek()
			ui.Watch(func() core.SourceID { return source.Get() }, func(v, _ core.SourceID) {
				if v == lastSource {
					return
				}
				lastSource = v
				a.setPaletteScope(v, a.palette.metadataOnly.Peek())
			})
			metadataOnly := a.palette.metadataOnly
			ui.Checkbox(metadataOnly, S("palette.metadataOnly")).Key("search-metadata-only").Style(s.FontSize(12), s.MinHeight(a.tapMin()))
			lastMetadata := metadataOnly.Peek()
			ui.Watch(func() bool { return metadataOnly.Get() }, func(v, _ bool) {
				if v == lastMetadata {
					return
				}
				lastMetadata = v
				a.setPaletteScope(a.palette.source.Peek(), v)
			})
		})
		hint := S("palette.metadataHint")
		if !a.palette.metadataOnly.Peek() {
			available, total := a.paletteCoverage()
			hint = fmt.Sprintf(S("palette.coverage"), available, total)
		}
		ui.Text(hint).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	})
}
