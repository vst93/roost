package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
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
	query  string
	detail *draftSnapshot
}

func (a *App) draftText(k core.SessionKey) string {
	if a.selected == k && k.ID != "" {
		return a.composer
	}
	return a.local.Get(k).Draft
}

// Local drafts include unavailable sessions and removed/disabled sources. A
// runtime list cannot determine whether the person's unsent text still matters.
func (a *App) localDrafts(query string) []localDraft {
	states := a.local.All()
	if a.selected.ID != "" {
		st := states[a.selected]
		st.Draft = a.composer
		states[a.selected] = st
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
	// No invented activity timestamp: deterministic source/session order.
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
	a.shortcutPanel = nil
	a.closeQueues()
	a.closePalette()
	a.closeNewChat()
	a.groupManager = nil
	a.queueDetail = nil
	a.drafts = &draftPanel{}
	a.refresh()
}
func (a *App) closeDrafts() { a.drafts = nil; a.refresh() }
func (a *App) inspectDraft(d localDraft) {
	if a.drafts == nil {
		return
	}
	// Refresh only from the exact key, never a row position or title.
	d.text = a.draftText(d.key)
	if d.text == "" {
		return
	}
	a.drafts.detail = &draftSnapshot{draft: d, stored: a.local.Get(d.key).Draft}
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
		removed = true
	}); err != nil {
		d.notice = "drafts.saveFailed"
		return
	}
	if !removed {
		d.stale = true
		return
	}
	if a.selected == d.draft.key {
		a.composer = ""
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
	// Opening is read-only. No creation/reconnect/send fallback for missing keys.
	a.open(d.draft.key)
	if a.hasSel && a.selected == d.draft.key {
		a.screen = ScreenChat
		if a.term != nil && a.term.original {
			a.closeTerminal()
		}
		a.termOpen = false
		a.closeDrafts()
		a.composerFocus = true
	}
}
func localSessionLabel(k core.SessionKey) string { return string(k.Source) + " / " + k.ID }
func (a *App) draftsView(c *ui.Context) {
	d := a.drafts
	if d == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := a.overlayBack(c)
		var panel ui.Element
		back.Children(func() {
			panel = a.overlaySurface(c, ui.Column(c).Width(min(float32(640), w-32)).Height(min(float32(660), h-32)).Padding(Space16).Gap(Space12).
				Radius(RadiusPanel)).Role(ui.RoleDialog).Label(S("drafts.title")).Children(func() {
				all := a.localDrafts("")
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					title := S("drafts.title")
					if d.detail == nil {
						title = fmt.Sprintf(S("drafts.count"), len(all))
						if a.local.Err() != nil {
							title = S("drafts.currentOnly")
						}
					}
					ui.Text(c, title).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if d.detail != nil && a.button(c, S("drafts.back")).Clicked() {
						d.detail = nil
					}
					if a.button(c, S("settings.done")).Clicked() {
						a.closeDrafts()
					}
				})
				if a.local.Err() != nil {
					ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, S("drafts.unavailableStore")).FontSize(11).TextColor(a.pal.Blocked).Grow(1)
						if a.button(c, S("local.review")).Clicked() {
							a.closeDrafts()
							a.openLocalRecovery()
						}
					})
				}
				if detail := d.detail; detail != nil {
					a.draftDetailView(c, detail)
					return
				}
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Radius(RadiusCard).Material(a.pal.controlGlass()).Padding(Space4, Space8).Children(func() {
					ui.Icon(c, icon("search")).Size(15, 15).TextColor(a.pal.AccentText)
					a.dialogInput(c.Key("draft-filter"), &d.query).Label(S("drafts.filter")).Placeholder(S("drafts.filter")).AutoFocus().FillWidth()
				})
				ui.Text(c, S("drafts.hint")).FontSize(11).TextColor(a.pal.Text3).Padding(0, Space4)
				items := a.filterLocalDrafts(all, d.query)
				summary := fmt.Sprintf(S("drafts.matches"), len(items), len(all))
				if a.local.Err() != nil {
					summary = ""
				} // header already explains current-memory-only scope
				if a.localInventoryFilter(c, &d.query, summary) {
					items = all
				}
				ui.Scroll(c.Key("draft-list")).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Gap(Space8).FillWidth().Children(func() {
						if len(items) == 0 {
							empty := S("drafts.empty")
							if len(all) == 0 {
								empty = S("drafts.none")
							}
							if a.local.Err() != nil {
								empty = S("drafts.noMemory")
							}
							ui.Text(c, empty).FontSize(12).TextColor(a.pal.Text3)
						}
						for _, draft := range items {
							ui.Column(c.Key(draft.key)).Padding(Space12).Gap(Space8).Radius(RadiusCard).Material(a.pal.controlGlass()).Children(func() {
								ui.Text(c, draft.title).FontSize(13).TextColor(a.pal.Text).MaxLines(1)
								ui.Text(c, localSessionLabel(draft.key)+" · "+a.sourceName(draft.key.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
								status := S("drafts.saved")
								if !draft.listed {
									status = S("drafts.unlisted")
								}
								if !draft.saved {
									status = S("drafts.memory")
								}
								ui.Text(c, status).FontSize(11).TextColor(a.pal.Text3)
								text := oneLine(draft.text, 180)
								if text == "" {
									text = S("drafts.whitespace")
								}
								ui.Text(c, text).FontSize(12).TextColor(a.pal.Text2).MaxLines(2)
								if a.button(c, S("drafts.view")).Label(fmt.Sprintf(S("drafts.viewLabel"), localSessionLabel(draft.key))).Clicked() {
									a.inspectDraft(draft)
								}
							})
						}
					})
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) || panel.PressedOutside() {
			if d.detail != nil {
				d.detail = nil
			} else {
				a.closeDrafts()
			}
		}
	})
}
func (a *App) draftDetailView(c *ui.Context, d *draftSnapshot) {
	current := a.draftCurrent(d)
	ui.Text(c, d.draft.title).FontSize(13).TextColor(a.pal.Text).MaxLines(1)
	ui.Text(c, localSessionLabel(d.draft.key)+" · "+a.sourceName(d.draft.key.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
	if !d.draft.saved {
		ui.Text(c, S("drafts.memory")).FontSize(11).TextColor(a.pal.Blocked)
	}
	ui.Scroll(c.Key(struct {
		key  core.SessionKey
		part string
	}{d.draft.key, "draft-body"})).Grow(1).FillWidth().Children(func() {
		ui.Text(c, d.draft.text).FontSize(13).LineHeight(1.5).TextColor(a.pal.Text).Selectable()
	})
	if !current {
		ui.Text(c, S("drafts.changed")).FontSize(11).TextColor(a.pal.Blocked)
	}
	if d.notice != "" {
		color := a.pal.Blocked
		if d.notice == "drafts.copied" {
			color = a.pal.Text2
		}
		ui.Text(c, S(d.notice)).FontSize(11).TextColor(color)
	}
	_, listed := a.client.Session(d.draft.key)
	if !listed {
		ui.Text(c, S("drafts.unavailableSession")).FontSize(11).TextColor(a.pal.Text3)
	}
	if d.confirm {
		ui.Text(c, S("drafts.removeHint")).FontSize(12).TextColor(a.pal.Text2)
		ui.Row(c).Gap(Space8).Wrap().Children(func() {
			if a.button(c, S("settings.cancel")).Clicked() {
				d.confirm = false
				d.notice = ""
			}
			if a.button(c, S("drafts.confirmRemove")).TextColor(a.pal.Blocked).Disabled(!current || a.local.Err() != nil).Clicked() {
				a.removeDraft(d)
			}
		})
	} else {
		ui.Row(c).Gap(Space8).Wrap().Children(func() {
			if a.button(c, S("action.copyText")).Clicked() {
				if err := mygo.Clipboard.Write(transfer.TextData(d.draft.text), mygo.ClipboardOptions{}); err != nil {
					d.notice = "drafts.copyFailed"
				} else {
					d.notice = "drafts.copied"
				}
			}
			if a.button(c, S("drafts.open")).Disabled(!current || !listed).Clicked() {
				a.openDraftConversation(d)
			}
			if a.button(c, S("drafts.remove")).Disabled(!current || a.local.Err() != nil).Clicked() {
				d.confirm = true
				d.notice = ""
			}
		})
	}
}
