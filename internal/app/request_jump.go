package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"sort"
	"strings"
)

type requestJumpMenu struct {
	open  bool
	items []* // The menu owns its received-request snapshots until it closes. Live updates
	// cannot silently repurpose a highlighted row; reopening is a new review.
	// existing one-frame intent; never focus an answer
	// Rows keep their frozen order for this menu opening. Do not change
	// a MenuBase item's key after construction: its internal click/close
	// bookkeeping already used the original identity.
	requestSnapshot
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
	if cl != a.client || d == nil || a.navigationBlocked() || a.termOpen.Get() || !a.hasSel.Get() || a.selected.Get() != requestSession(d.ask) || !a.currentRequest(d) {
		return
	}
	ask := copyRequest(d.ask)
	a.requestReveal = &ask
	a.refresh()
}
func (a *App) requestJumpView(asks []core.Ask) {
	if len(asks) < 2 {
		return
	}
	cl := a.client
	row := ui.Row().Key(struct {
		Name   string
		Target core.SessionKey
		Client *client.Client
	}{"request-jump", a.selected.Peek(), cl})
	open := ui.NewSignal(false)
	items := ui.NewSignalFunc([]*requestSnapshot(nil), nil)
	blocked := a.navigationBlocked() || a.termOpen.Peek() || !a.hasSel.Peek()
	row.Children(func() {
		menu := ui.MenuBase(open)
		menu.Trigger.Label(S("requests.jump")).Description(fmt.Sprintf(S("requests.jumpCount"), len(asks))).Disabled(blocked).Style(s.Padding(Space4, Space8), s.Radius(RadiusPill), s.Background(a.pal.Panel), s.Pressed(s.Scale(.94)), ui.Animate(colourTransition())).Children(func() {
			ui.Row().Style(s.Gap(Space4), s.Align(s.Center)).Children(func() {
				ui.Textf(S("requests.jumpCount"), len(asks)).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
				ui.Icon(icon("chevron-down")).Style(s.Width(10), s.Height(10), s.TextColor(a.pal.Text2))
			})
		})
		ui.Watch(func() bool {
			return open.Get()
		}, func(v, _ bool) {
			if v {
				items.Set(requestJumpItems(asks))
			} else {
				items.Set(nil)
			}
		})
		menu.Popup(func(panel ui.Element) {
			w, h := windowSize()
			panel.Style(s.Width(min(float32(400), w-36)), s.MaxHeight(min(float32(360), h*.55)), s.Padding(Space4), s.Gap(Space4), s.Radius(RadiusControl), s.Overflow(s.Clip))
			a.popoverSurface(panel)
			ui.Text(S("requests.jumpHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(Space4, Space8))
			// The rows keep the snapshot taken when the menu opened; what
			// moves as the requests change is whether each of them is still
			// the one the client holds. The key changes only when that or the
			// item list changes, so an unrelated revision does not remake a
			// row under the pointer.
			ui.DynamicOn(func() string {
				a.rev.Get()
				var b strings.Builder
				for _, d := range items.Get() {
					fmt.Fprintf(&b, "%s:%t|", d.ask.ID, a.currentRequest(d))
				}
				return b.String()
			}, func(_ string) {
				for _, d := range items.Peek() {
					current := a.currentRequest(d)
					ask := d.ask
					label := fmt.Sprintf(S("requests.jumpTo"), localSessionLabel(requestSession(ask)), ask.ID) + " · " + oneLine(view.AskTitle(ask), 160)
					if !current {
						label += " · " + S("requests.jumpChanged")
					}
					item := menu.Item().Label(label).Disabled(!current).Style(s.Padding(Space8, Space12), s.Radius(RadiusControl), s.MinHeight(a.tapMin()))
					a.popoverItem(item, false, false)
					item.Children(func() {
						ui.Column().Style(s.Gap(Space4), s.Width(s.Fill)).Children(func() {
							ui.Text(S(requestKind(ask))+" · "+ask.ID).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(1))
							ui.Text(oneLine(view.AskTitle(ask), 160)).Style(s.FontSize(12), s.TextColor(a.pal.Text), s.MaxLines(2))
							if !current {
								ui.Text(S("requests.jumpChanged")).Style(s.FontSize(12), s.TextColor(a.pal.Blocked))
							}
						})
					})
					item.OnClick(func() {
						a.jumpToRequest(cl, d)
					})
				}
			})
		})
	})
}
