package app

import (
	"fmt"
	"sort"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// The menu owns its received-request snapshots until it closes. Live updates
// cannot silently repurpose a highlighted row; reopening is a new review.
type requestJumpMenu struct {
	open  bool
	items []*requestSnapshot
}

func requestJumpItems(asks []core.Ask) []*requestSnapshot {
	items := make([]*requestSnapshot, 0, len(asks))
	for _, ask := range asks {
		items = append(items, &requestSnapshot{ask: copyRequest(ask)})
	}
	sort.Slice(items, func(i, j int) bool {
		x, y := items[i].ask, items[j].ask
		if !x.At.Equal(y.At) {
			return x.At.Before(y.At)
		}
		return x.ID < y.ID
	})
	return items
}

func (a *App) jumpToRequest(cl *client.Client, d *requestSnapshot) {
	if cl != a.client || d == nil || a.navigationBlocked() || a.readingFocus || a.termOpen ||
		!a.hasSel || a.selected != requestSession(d.ask) || !a.currentRequest(d) {
		return
	}
	ask := copyRequest(d.ask)
	a.requestReveal = &ask // existing one-frame intent; never focus an answer
	a.refresh()
}

func (a *App) requestJumpView(c *ui.Context, asks []core.Ask) {
	if len(asks) < 2 {
		return
	}
	cl := a.client
	row := ui.Row(c.Key(struct {
		Name   string
		Target core.SessionKey
		Client *client.Client
	}{"request-jump", a.selected, cl}))
	state := ui.Local(row, "menu", func() requestJumpMenu { return requestJumpMenu{} })
	blocked := a.navigationBlocked() || a.readingFocus || a.termOpen || !a.hasSel
	if blocked {
		state.open, state.items = false, nil
	}
	row.Children(func() {
		menu := ui.MenuBase(c, &state.open)
		menu.Trigger.Label(S("requests.jump")).Description(fmt.Sprintf(S("requests.jumpCount"), len(asks))).Disabled(blocked).Padding(Space4, Space8).Radius(RadiusPill).
			Background(a.pal.Panel).Children(func() {
			ui.Row(c).Gap(Space4).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf(S("requests.jumpCount"), len(asks))).FontSize(11).TextColor(a.pal.Text2)
				ui.Icon(c, icon("chevron-down")).Size(10, 10).TextColor(a.pal.Text2)
			})
		})
		if !menu.Open() {
			state.items = nil
		} else if state.items == nil {
			state.items = requestJumpItems(asks)
		}
		menu.Popup(func(panel ui.Element) {
			w, h := c.Size()
			a.pal.Elevation(panel.Width(min(float32(400), w-36)).MaxHeight(min(float32(360), h*.55)).
				Padding(Space4).Gap(Space4).Radius(RadiusControl).Background(a.pal.Elevated))
			ui.Text(c, S("requests.jumpHint")).FontSize(11).TextColor(a.pal.Text3).Wrap().Padding(Space4, Space8)
			for _, d := range state.items {
				current := a.currentRequest(d)
				ask := d.ask
				label := fmt.Sprintf(S("requests.jumpTo"), localSessionLabel(requestSession(ask)), ask.ID) + " · " + oneLine(view.AskTitle(ask), 160)
				if !current {
					label += " · " + S("requests.jumpChanged")
				}
				// Rows keep their frozen order for this menu opening. Do not change
				// a MenuBase item's key after construction: its internal click/close
				// bookkeeping already used the original identity.
				item := menu.Item().Label(label).Disabled(!current).Padding(Space8, Space12).Radius(RadiusControl).MinHeight(a.tapMin())
				if item.Highlighted() {
					item.Background(a.pal.Selected)
				}
				item.Children(func() {
					ui.Column(c).Gap(Space4).FillWidth().Children(func() {
						ui.Text(c, S(requestKind(ask))+" · "+ask.ID).FontSize(11).TextColor(a.pal.Text2).MaxLines(1)
						ui.Text(c, oneLine(view.AskTitle(ask), 160)).FontSize(12).TextColor(a.pal.Text).MaxLines(2)
						if !current {
							ui.Text(c, S("requests.jumpChanged")).FontSize(11).TextColor(a.pal.Blocked).Wrap()
						}
					})
				})
				if item.Clicked() {
					a.jumpToRequest(cl, d)
				}
			}
		})
	})
}
