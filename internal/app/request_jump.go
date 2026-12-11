package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"sort"
)

type requestJumpMenu struct {
	open  bool
	items []* // The menu owns its received-request snapshots until it closes. Live updates
	// cannot silently repurpose a highlighted row; reopening is a new review.
	// existing one-frame intent; never focus an answer
	// TODO(mygo 1.0): ui.MenuBase takes a signal in 1.0, not a pointer: keep state.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	// Rows keep their frozen order for this menu opening. Do not change
	// a MenuBase item's key after construction: its internal click/close
	// bookkeeping already used the original identity.
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
	if cl != a.client || d == nil || a.navigationBlocked() || a.termOpen || !a.hasSel.Get() || a.selected.Get() != requestSession(d.ask) || !a.currentRequest(d) {
		return
	}
	ask := copyRequest(d.ask)
	a.requestReveal = &ask
	a.refresh()
}
func (a *App) requestJumpView(asks []core.Ask) {
	c := ui.Current()
	if len(asks) < 2 {
		return
	}
	cl := a.client
	row := ui.Row().Key(struct {
		Name   string
		Target core.SessionKey
		Client *client.Client
	}{"request-jump", a.selected.Get(), cl})
	open := ui.NewSignal(false)
	items := ui.NewSignalFunc([]*requestSnapshot(nil), nil)
	blocked := a.navigationBlocked() || a.termOpen || !a.hasSel.Get()
	if blocked {
		open.Set(false)
	}
	row.Children(func() {
		menu := ui.MenuBase(open)
		menu.Trigger.Label(S("requests.jump")).Description(fmt.Sprintf(S("requests.jumpCount"), len(asks))).Disabled(blocked).Style(s.Padding(Space4, Space8), s.Radius(RadiusPill), s.Background(a.pal.Panel)).Children(func() {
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
			w, h := windowSize(c)
			panel.Style(s.Width(min(float32(400), w-36)), s.MaxHeight(min(float32(360), h*.55)), s.Padding(Space4), s.Gap(Space4), s.Radius(RadiusControl), s.Overflow(s.Clip))
			a.popoverSurface(panel)
			ui.Text(S("requests.jumpHint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(Space4, Space8))
			for _, d := range items.Get() {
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
							ui.Text(S("requests.jumpChanged")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
						}
					})
				})
				item.OnClick(func() {
					a.jumpToRequest(cl, d)
				})
			}
		})
	})
}
