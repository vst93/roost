package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"sort"
	"strings"
)

type queueOverview struct {
	query  *ui.Signal[string]
	notice string
}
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
	a.renamePanel = nil
	a.shortcutPanel = nil
	a.queueDetail = nil
	a.queues = &queueOverview{query: ui.NewSignal("")}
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
	if a.hasSel.Get() && a.selected.Get() == k {
		a.screen.Set(ScreenChat)
		if a.term != nil && a.term.original {
			a.closeTerminal()
		}
		a.termOpen.Set(false)
		a.queueExpanded = true
		a.closeQueues()
	}
}

type queuesHeaderKey struct {
	count    int
	localErr bool
}

type queuesListKey struct {
	signature string
}

// queueListSignature changes only when what the queue overview shows changes,
// so an unrelated revision does not remake its rows under the pointer.
func (a *App) queueListSignature(all, items []localQueue, query, notice string, localErr bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t/%d/%s/%s|", localErr, len(all), query, notice)
	for _, q := range all {
		fmt.Fprintf(&b, "a:%s/%s|", string(q.key.Source), q.key.ID)
	}
	for _, q := range items {
		fmt.Fprintf(&b, "i:%s/%s/%t:%s:%s|%s|", string(q.key.Source), q.key.ID, q.listed, q.title, a.queueReason(q.state), strings.Join(q.state.Queue, "\x00"))
	}
	return b.String()
}

func (a *App) queuesView() {
	ui.DynamicOn(func() struct {
		p      *queueOverview
		detail *queueDetailState
	} {
		a.rev.Get()
		return struct {
			p      *queueOverview
			detail *queueDetailState
		}{a.queues, a.queueDetail}
	}, func(k struct {
		p      *queueOverview
		detail *queueDetailState
	}) {
		p := k.p
		if p == nil || k.detail != nil {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(660), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("queues.title")).Children(func() {
					// What the dialog shows is keyed by its own state. The
					// filter field sits between the two halves so that typing
					// changes the list without remaking the field and its undo
					// history, and an unrelated revision does not remake the
					// controls under the pointer.
					ui.DynamicOn(func() queuesHeaderKey {
						a.rev.Get()
						_ = p.query.Get()
						all := a.localQueues("")
						count := 0
						for _, q := range all {
							count += len(q.state.Queue)
						}
						return queuesHeaderKey{count: count, localErr: a.local.Err() != nil}
					}, func(k queuesHeaderKey) {
						all := a.localQueues("")
						ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
							title := fmt.Sprintf(S("queues.count"), len(all), k.count)
							if k.localErr {
								title = S("queues.title")
							}
							ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
							a.glassIconSquare("close", S("settings.done"), a.actionSize()).OnClick(func() {
								a.closeQueues()
							})
						})
						if k.localErr {
							ui.Text(S("queues.unreadable")).Style(s.FontSize(12), s.TextColor(a.pal.Blocked))
							a.glassWordedButton("alert", S("local.review"), 12).OnClick(func() {
								a.openLocalRecovery()
							})
						}
					})
					hidden := func() bool { return a.local.Err() != nil }
					a.panelSearch(ui.Row().Key("queue-filter").Style(s.NoShrink(true)).Hidden(hidden), p.query, S("queues.filter"), S("queues.filter")).AutoFocus()
					ui.Text(S("queues.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4)).Hidden(hidden)
					ui.DynamicOn(func() queuesListKey {
						a.rev.Get()
						q := p.query.Get()
						all := a.localQueues("")
						items := a.filterLocalQueues(all, q)
						return queuesListKey{signature: a.queueListSignature(all, items, q, p.notice, a.local.Err() != nil)}
					}, func(k queuesListKey) {
						all := a.localQueues("")
						count := 0
						for _, q := range all {
							count += len(q.state.Queue)
						}
						items := a.filterLocalQueues(all, p.query.Peek())
						matched := 0
						for _, q := range items {
							matched += len(q.state.Queue)
						}
						summary := fmt.Sprintf(S("queues.matches"), len(items), len(all), matched, count)
						a.localInventoryFilter(p.query, summary, func() {
							items = all
						})
						if p.notice != "" {
							color := a.pal.Text2
							if p.notice == "drafts.switchFailed" {
								color = a.pal.Blocked
							}
							ui.Text(S(p.notice)).Style(s.FontSize(11), s.TextColor(color))
						}
						ui.Show(func() bool { return a.local.Err() == nil }, func() {
							ui.ScrollView().Key("local-queues").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
								ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
									if len(items) == 0 {
										empty := S("queues.empty")
										if len(all) == 0 {
											empty = S("queues.none")
										}
										ui.Text(empty).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
									}
									for _, q := range items {
										ui.Column().Key(q.key).Style(s.Gap(Space8), s.Padding(Space12)).Children(func() {
											ui.Text(q.title).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.MaxLines(1))
											ui.Text(string(q.key.Source)+" / "+q.key.ID+" · "+a.sourceName(q.key.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
											ui.Text(a.queueReason(q.state)).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
											if !q.listed {
												ui.Text(S("queues.unlisted")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
											}
											ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
												a.glassWordedButton("chat", S("drafts.open"), 12).Label(fmt.Sprintf(S("queues.openLabel"), localSessionLabel(q.key))).Disabled(!q.listed).OnClick(func() {
													a.openQueueConversation(p, q.key)
												})
											})
											for i, text := range q.state.Queue {
												ui.Row().Style(s.Gap(Space8), s.Align(s.Start)).Children(func() {
													ui.Text(fmt.Sprint(i+1)).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
													ui.Text(oneLine(text, 180)).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.Grow(1), s.MaxLines(2))
													a.glassIconSquare("eye", fmt.Sprintf(S("queues.viewLabel"), localSessionLabel(q.key), i+1), a.tapSize(24)).OnClick(func() {
														a.inspectOverviewQueue(p, q.key, i, q.state.Queue)
													})
												})
											}
										})
									}
								})
							})
						})
					})
				})
			})
			close := func() {
				a.closeQueues()
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
