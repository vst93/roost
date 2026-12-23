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

type localDraft struct {
	key           core.SessionKey
	title, text   string
	listed, saved bool
}
type draftSnapshot struct {
	draft          localDraft
	stored         string
	stale, confirm bool
	notice         string
}
type draftPanel struct {
	query  *ui.Signal[string]
	detail *draftSnapshot
}

func (a *App) draftText(k core.SessionKey) string {
	if a.selected.Peek() == k && k.ID != "" {
		return a.composer.Peek()
	}
	return a.local.Get(k).Draft
}
func (a *App) localDrafts(query string) []localDraft { // Local drafts include unavailable sessions and removed/disabled sources. A
	// runtime list cannot determine whether the person's unsent text still matters.
	// No invented activity timestamp: deterministic source/session order.
	// Refresh only from the exact key, never a row position or title.
	// Opening is read-only. No creation/reconnect/send fallback for missing keys.
	// header already explains current-memory-only scope

	states := a.local.All()
	if a.selected.Peek().ID != "" {
		st := states[a.selected.Peek()]
		st.Draft = a.composer.Peek()
		states[a.selected.Peek()] = st
	}
	var out []localDraft
	for k, st := range states {
		if st.Draft == "" {
			continue
		}
		d := localDraft{key: k, title: a.titleForKey(k), text: st.Draft, saved: a.local.Err() == nil && st.Draft == a.local.Get(k).Draft}
		if _, ok := a.client.Session(k); ok {
			d.listed = true
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if x.key.Source != y.key.Source {
			return x.key.Source < y.key.Source
		}
		return x.key.ID < y.key.ID
	})
	return a.filterLocalDrafts(out, query)
}
func (a *App) filterLocalDrafts(items []localDraft, query string) []localDraft {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return items
	}
	var out []localDraft
	for _, d := range items {
		hay := strings.ToLower(d.title + " " + a.sourceName(d.key.Source) + " " + string(d.key.Source) + " " + d.key.ID + " " + d.text)
		if strings.Contains(hay, query) {
			out = append(out, d)
		}
	}
	return out
}
func (a *App) openDrafts() {
	a.requestReveal = nil
	a.requestPanel = nil
	a.titlePanel = nil
	a.paneLabelPanel = nil
	a.shortcutPanel = nil
	a.closeQueues()
	a.closeNewChat()
	a.queueDetail = nil
	a.drafts = &draftPanel{query: ui.NewSignal("")}
	a.refresh()
}
func (a *App) closeDrafts() {
	a.drafts = nil
	a.refresh()
}
func (a *App) inspectDraft(d localDraft) {
	if a.drafts == nil {
		return
	}
	d.text = a.draftText(d.key)
	if d.text == "" {
		return
	}
	a.drafts.detail = &draftSnapshot{draft: d, stored: a.local.Get(d.key).Draft}
	a.refresh()
}
func (a *App) draftCurrent(d *draftSnapshot) bool {
	if a.draftText(d.draft.key) != d.draft.text || a.local.Get(d.draft.key).Draft != d.stored {
		d.stale = true
	}
	return !d.stale
}
func (a *App) removeDraft(d *draftSnapshot) {
	if a.drafts == nil || a.drafts.detail != d || !d.confirm || !a.draftCurrent(d) {
		return
	}
	if a.local.Err() != nil {
		d.notice = "drafts.unavailableStore"
		return
	}
	removed := false
	if err := a.local.Update(d.draft.key, func(st *store.SessionLocal) {
		if st.Draft != d.stored {
			return
		}
		st.Draft = ""
		st.DraftUnconfirmed = false
		removed = true
	}); err != nil {
		d.notice = "drafts.saveFailed"
		return
	}
	if !removed {
		d.stale = true
		return
	}
	if a.selected.Get() == d.draft.key {
		a.composer.Set("")
	}
	a.drafts.detail = nil
	a.refresh()
}
func (a *App) openDraftConversation(d *draftSnapshot) {
	if a.drafts == nil || a.drafts.detail != d || !a.draftCurrent(d) {
		return
	}
	if _, ok := a.client.Session(d.draft.key); !ok {
		d.notice = "drafts.unavailableSession"
		return
	}
	if !a.persistDraft() {
		d.notice = "drafts.switchFailed"
		return
	}
	a.open(d.draft.key)
	if a.hasSel.Get() && a.selected.Get() == d.draft.key {
		a.screen.Set(ScreenChat)
		if a.term != nil && a.term.original {
			a.closeTerminal()
		}
		a.termOpen.Set(false)
		a.closeDrafts()
		a.composerFocus.Set(true)
	}
}
func localSessionLabel(k core.SessionKey) string {
	return string(k.Source) + " / " + k.ID
}

type draftsHeaderKey struct {
	detail   *draftSnapshot
	count    int
	localErr bool
	notice   string
	confirm  bool
	current  bool
	listed   bool
}

type draftsListKey struct {
	signature string
	detailNil bool
}

// draftListSignature changes only when what the draft list shows changes, so
// an unrelated revision does not remake its rows under the pointer.
func (a *App) draftListSignature(all, items []localDraft, query string, detailNil bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%t/%t/%d|%s|", detailNil, a.local.Err() != nil, len(all), query)
	for _, d := range all {
		fmt.Fprintf(&b, "a:%s/%s|", string(d.key.Source), d.key.ID)
	}
	for _, d := range items {
		fmt.Fprintf(&b, "i:%s/%s/%t/%t:%s:%s|", string(d.key.Source), d.key.ID, d.listed, d.saved, d.title, d.text)
	}
	return b.String()
}

func (a *App) draftsView() {
	ui.DynamicOn(func() *draftPanel {
		a.rev.Get()
		return a.drafts
	}, func(d *draftPanel) {
		if d == nil {
			return
		}
		w, h := windowSize()
		ui.Overlay(func() {
			back := a.overlayBack()
			var panel ui.Element
			back.Children(func() {
				panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(660), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("drafts.title")).Children(func() {
					// What the dialog shows is keyed by its own state. The
					// filter field sits between the two halves so that typing
					// changes the list without remaking the field and its undo
					// history, and an unrelated revision does not remake the
					// controls under the pointer.
					ui.DynamicOn(func() draftsHeaderKey {
						a.rev.Get()
						_ = d.query.Get()
						all := a.localDrafts("")
						k := draftsHeaderKey{
							detail:   d.detail,
							count:    len(all),
							localErr: a.local.Err() != nil,
						}
						if detail := d.detail; detail != nil {
							k.notice = detail.notice
							k.confirm = detail.confirm
							k.current = a.draftCurrent(detail)
							_, k.listed = a.client.Session(detail.draft.key)
						}
						return k
					}, func(k draftsHeaderKey) {
						ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
							title := S("drafts.title")
							if d.detail == nil {
								title = fmt.Sprintf(S("drafts.count"), k.count)
								if k.localErr {
									title = S("drafts.currentOnly")
								}
							}
							ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
							if d.detail != nil {
								a.button(S("drafts.back")).OnClick(func() {
									d.detail = nil
									a.refresh()
								})
							}
							a.button(S("settings.done")).OnClick(func() {
								a.closeDrafts()
							})
						})
						if k.localErr {
							ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
								ui.Text(S("drafts.unavailableStore")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked), s.Grow(1))
								a.button(S("local.review")).OnClick(func() {
									a.closeDrafts()
									a.openLocalRecovery()
								})
							})
						}
						if detail := d.detail; detail != nil {
							a.draftDetailView(detail)
						}
					})
					hidden := func() bool { return d.detail != nil || a.local.Err() != nil }
					a.panelSearch(ui.Row().Key("draft-filter").Style(s.NoShrink(true)).Hidden(hidden), d.query, S("drafts.filter"), S("drafts.filter")).AutoFocus()
					ui.Text(S("drafts.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4)).Hidden(hidden)
					ui.DynamicOn(func() draftsListKey {
						a.rev.Get()
						q := d.query.Get()
						all := a.localDrafts("")
						items := a.filterLocalDrafts(all, q)
						return draftsListKey{signature: a.draftListSignature(all, items, q, d.detail == nil), detailNil: d.detail == nil}
					}, func(k draftsListKey) {
						all := a.localDrafts("")
						items := a.filterLocalDrafts(all, d.query.Peek())
						summary := fmt.Sprintf(S("drafts.matches"), len(items), len(all))
						if a.local.Err() != nil {
							summary = ""
						}
						a.localInventoryFilter(d.query, summary, func() {
							items = all
						})
						ui.Show(func() bool { return d.detail == nil }, func() {
							ui.ScrollView().Key("draft-list").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
								ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
									if len(items) == 0 {
										empty := S("drafts.empty")
										if len(all) == 0 {
											empty = S("drafts.none")
										}
										if a.local.Err() != nil {
											empty = S("drafts.noMemory")
										}
										ui.Text(empty).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
									}
									for _, draft := range items {
										ui.Column().Key(draft.key).Style(s.Padding(Space12), s.Gap(Space8)).Children(func() {
											ui.Text(draft.title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1))
											ui.Text(localSessionLabel(draft.key)+" · "+a.sourceName(draft.key.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
											status := S("drafts.saved")
											if !draft.listed {
												status = S("drafts.unlisted")
											}
											if !draft.saved {
												status = S("drafts.memory")
											}
											ui.Text(status).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
											text := oneLine(draft.text, 180)
											if text == "" {
												text = S("drafts.whitespace")
											}
											ui.Text(text).Style(s.FontSize(12), s.TextColor(a.pal.Text2), s.MaxLines(2))
											a.button(S("drafts.view")).Label(fmt.Sprintf(S("drafts.viewLabel"), localSessionLabel(draft.key))).OnClick(func() {
												a.inspectDraft(draft)
											})
										})
									}
								})
							})
						})
					})
				})
			})
			close := func() {
				if d.detail != nil {
					d.detail = nil
					a.refresh()
				} else {
					a.closeDrafts()
				}
			}
			back.OverlayShortcut(0, ui.KeyEscape, close)
			panel.OnPressOutside(close)
		})
	})
}
func (a *App) draftDetailView(d *draftSnapshot) {
	current := a.draftCurrent(d)
	ui.Text(d.draft.title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1))
	ui.Text(localSessionLabel(d.draft.key)+" · "+a.sourceName(d.draft.key.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
	if !d.draft.saved {
		ui.Text(S("drafts.memory")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
	}
	ui.ScrollView().Key(struct {
		key  core.SessionKey
		part string
	}{d.draft.key, "draft-body"}).Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Text(d.draft.text).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(a.pal.Text)).Selectable()
	})
	if !current {
		ui.Text(S("drafts.changed")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
	}
	if d.notice != "" {
		color := a.pal.Blocked
		if d.notice == "drafts.copied" {
			color = a.pal.Text2
		}
		ui.Text(S(d.notice)).Style(s.FontSize(11), s.TextColor(color))
	}
	_, listed := a.client.Session(d.draft.key)
	if !listed {
		ui.Text(S("drafts.unavailableSession")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	}
	if d.confirm {
		ui.Text(S("drafts.removeHint")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
			a.button(S("settings.cancel")).OnClick(func() {
				d.confirm = false
				d.notice = ""
			})
			a.button(S("drafts.confirmRemove")).Style(s.TextColor(a.pal.Blocked)).Disabled(!current || a.local.Err() != nil).OnClick(func() {
				a.removeDraft(d)
			})
		})
	} else {
		ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
			a.button(S("action.copyText")).OnClick(func() {
				if err := a.writeClipboard(d.draft.text); err != nil {
					d.notice = "drafts.copyFailed"
				} else {
					d.notice = "drafts.copied"
				}
			})
			a.button(S("drafts.open")).Disabled(!current || !listed).OnClick(func() {
				a.openDraftConversation(d)
			})
			a.button(S("drafts.remove")).Disabled(!current || a.local.Err() != nil).OnClick(func() {
				d.confirm = true
				d.notice = ""
			})
		})
	}
}
