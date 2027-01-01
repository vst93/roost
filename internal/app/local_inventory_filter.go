package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// The stable hidden row does not recreate the query editor or list when a
	// filter becomes active. Clear changes only this window's filter, never local
	// drafts/queues, selection, runtime state or sidebar filters.
)

func (a *App) localInventoryFilter(query *ui.Signal[string], summary string, onClear func()) {
	ui.Row().Key("local-inventory-filter-summary").Hidden(func() bool { return query.Get() == "" }).Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
		ui.Text(summary).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.Grow(1))
		a.glassIconSquare("close", S("localInventory.clear"), a.tapSize(22)).OnClick(func() {
			query.Set("")
			if onClear != nil {
				onClear()
			}
		})
	})
}
