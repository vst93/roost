package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

type queueOverview struct{ query, notice string }
type localQueue struct {
	key    core.SessionKey
	title  string
	listed bool
	state  store.SessionLocal
}

func (a *App) localQueues(query string) []localQueue {
	var out []localQueue
	for k, st := range a.local.All() {
		if len(st.Queue) == 0 {
			continue
		}
		q := localQueue{key: k, title: a.titleForKey(k), state: st}
		if _, ok := a.client.Session(k); ok {
			q.listed = true
		}
		out = append(out, q)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].key.Source != out[j].key.Source {
			return out[i].key.Source < out[j].key.Source
		}
		return out[i].key.ID < out[j].key.ID
	})
	return a.filterLocalQueues(out, query)
}
func (a *App) filterLocalQueues(items []localQueue, query string) []localQueue {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return items
	}
	var out []localQueue
	for _, q := range items {
		hay := q.title + " " + string(q.key.Source) + " " + q.key.ID + " " + a.sourceName(q.key.Source) + " " + strings.Join(q.state.Queue, "\n")
		if strings.Contains(strings.ToLower(hay), query) {
			out = append(out, q)
		}
	}
	return out
}
func (a *App) openQueues() {
	if a.blockQueueEditNavigation() {
		return
	}
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.shortcutPanel = nil
	a.closePalette()
	a.closeNewChat()
	a.groupManager = nil
	a.drafts = nil
	a.queueDetail = nil
	a.queues = &queueOverview{}
	a.refresh()
}
func (a *App) closeQueues() {
	if a.blockQueueEditNavigation() {
		return
	}
	if a.queues == nil && (a.queueDetail == nil || a.queueDetail.overview == nil) {
		return
	}
	if a.queueDetail != nil && a.queueDetail.overview != nil {
		a.queueDetail = nil
	}
	a.queues = nil
	a.refresh()
}
func (a *App) inspectOverviewQueue(p *queueOverview, k core.SessionKey, index int, expected []string) {
	if a.queues != p || index < 0 || index >= len(expected) {
		return
	}
	d := &queueDetailState{key: k, index: index, text: expected[index], queue: append([]string(nil), expected...), overview: p, stale: a.draining[k]}
	a.queueDetail = d
	a.queueDetailCurrent(d)
	a.refresh()
}
func (a *App) pauseOverviewQueue(p *queueOverview, k core.SessionKey) {
	if a.queues != p {
		return
	}
	if err := a.local.Update(k, func(s *store.SessionLocal) {
		if len(s.Queue) > 0 {
			s.QueuePaused = true
		}
	}); err != nil {
		p.notice = "queues.saveFailed"
	} else {
		p.notice = "queues.paused"
	}
	a.refresh()
}
func (a *App) openQueueConversation(p *queueOverview, k core.SessionKey) {
	if a.queues != p {
		return
	}
	if _, ok := a.client.Session(k); !ok {
		p.notice = "queues.unlisted"
		return
	}
	if !a.persistDraft() {
		p.notice = "drafts.switchFailed"
		return
	}
	a.open(k)
	if a.hasSel && a.selected == k {
		a.screen = ScreenChat
		if a.term != nil && a.term.original {
			a.closeTerminal()
		}
		a.termOpen = false
		a.queueExpanded = true
		a.closeQueues()
	}
}
func (a *App) queuesView(c *ui.Context) {
	p := a.queues
	if p == nil || a.queueDetail != nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := a.overlayBack(c)
		var panel ui.Element
		back.Children(func() {
			panel = a.overlaySurface(c, ui.Column(c).Width(min(float32(640), w-32)).Height(min(float32(660), h-32)).Padding(Space16).Gap(Space12).
				Radius(RadiusPanel)).Role(ui.RoleDialog).Label(S("queues.title")).Children(func() {
				all := a.localQueues("")
				count := 0
				for _, q := range all {
					count += len(q.state.Queue)
				}
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					title := fmt.Sprintf(S("queues.count"), len(all), count)
					if a.local.Err() != nil {
						title = S("queues.title")
					}
					ui.Text(c, title).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if a.button(c, S("settings.done")).Clicked() {
						a.closeQueues()
					}
				})
				if a.local.Err() != nil {
					ui.Text(c, S("queues.unreadable")).FontSize(12).TextColor(a.pal.Blocked)
					if a.button(c, S("local.review")).Clicked() {
						a.openLocalRecovery()
					}
					return
				}
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Radius(RadiusCard).Material(a.pal.controlGlass()).Padding(Space4, Space8).Children(func() {
					ui.Icon(c, icon("search")).Size(15, 15).TextColor(a.pal.AccentText)
					a.dialogInput(c.Key("queue-filter"), &p.query).Label(S("queues.filter")).Placeholder(S("queues.filter")).AutoFocus().FillWidth()
				})
				ui.Text(c, S("queues.hint")).FontSize(11).TextColor(a.pal.Text3).Padding(0, Space4)
				items := a.filterLocalQueues(all, p.query)
				matched := 0
				for _, q := range items {
					matched += len(q.state.Queue)
				}
				summary := fmt.Sprintf(S("queues.matches"), len(items), len(all), matched, count)
				if a.localInventoryFilter(c, &p.query, summary) {
					items = all
				}
				if p.notice != "" {
					color := a.pal.Text2
					if p.notice == "queues.saveFailed" || p.notice == "drafts.switchFailed" {
						color = a.pal.Blocked
					}
					ui.Text(c, S(p.notice)).FontSize(11).TextColor(color)
				}
				ui.Scroll(c.Key("local-queues")).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Gap(Space12).FillWidth().Children(func() {
						if len(items) == 0 {
							empty := S("queues.empty")
							if len(all) == 0 {
								empty = S("queues.none")
							}
							ui.Text(c, empty).FontSize(12).TextColor(a.pal.Text3)
						}
						for _, q := range items {
							ui.Column(c.Key(q.key)).Gap(Space8).Padding(Space12).Radius(RadiusCard).Material(a.pal.controlGlass()).Children(func() {
								ui.Text(c, q.title).FontSize(13).Bold().TextColor(a.pal.Text).MaxLines(1)
								ui.Text(c, string(q.key.Source)+" / "+q.key.ID+" · "+a.sourceName(q.key.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
								ui.Text(c, a.queueReason(q.key, q.state)).FontSize(11).TextColor(a.pal.Text2)
								if !q.listed {
									ui.Text(c, S("queues.unlisted")).FontSize(11).TextColor(a.pal.Text3)
								}
								ui.Row(c).Gap(Space8).Wrap().Children(func() {
									if a.button(c, S("drafts.open")).Label(fmt.Sprintf(S("queues.openLabel"), localSessionLabel(q.key))).Disabled(!q.listed).Clicked() {
										a.openQueueConversation(p, q.key)
									}
									if a.button(c, S("queues.pause")).Label(fmt.Sprintf(S("queues.pauseLabel"), localSessionLabel(q.key))).Disabled(q.state.QueuePaused).Clicked() {
										a.pauseOverviewQueue(p, q.key)
									}
								})
								for i, text := range q.state.Queue {
									ui.Row(c).Gap(Space8).AlignItems(ui.Start).Children(func() {
										ui.Text(c, fmt.Sprint(i+1)).FontSize(11).TextColor(a.pal.Text3)
										ui.Text(c, oneLine(text, 180)).FontSize(12).TextColor(a.pal.Text2).Grow(1).MaxLines(2)
										if a.button(c, S("queue.view")).Label(fmt.Sprintf(S("queues.viewLabel"), localSessionLabel(q.key), i+1)).Clicked() {
											a.inspectOverviewQueue(p, q.key, i, q.state.Queue)
										}
									})
								}
							})
						}
					})
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			a.closeQueues()
		}
	})
}
