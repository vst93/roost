package app

import "github.com/egoist/mygo/ui"

// The stable hidden row does not recreate the query editor or list when a
// filter becomes active. Clear changes only this window's filter, never local
// drafts/queues, selection, runtime state or sidebar filters.
func (a *App) localInventoryFilter(c *ui.Context, query *string, summary string) bool {
	cleared := false
	ui.Row(c.Key("local-inventory-filter-summary")).Hidden(*query == "").Gap(Space8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, summary).FontSize(11).TextColor(a.pal.Text2).Grow(1)
		if ui.Button(c, S("localInventory.clear")).Clicked() {
			*query = ""
			cleared = true
		}
	})
	return cleared
}
