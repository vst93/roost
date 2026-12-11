package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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
	query  *ui.Signal[string]
	detail *draftSnapshot
}

func (a *App) draftText(k core.SessionKey) string {
	if a.selected == k && k.ID != "" {
		return a.composer.Get()
	}
	return a.local.Get(k).Draft
}

// Local drafts include unavailable sessions and removed/disabled sources. A
// runtime list cannot determine whether the person's unsent text still matters.
func (a *App) localDrafts(query string) []localDraft {
	states := a.local.All()
	if a.selected.ID != "" {
		st := states[a.selected]
		st.Draft = a.composer.Get()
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
	a.queueDetail = nil
	a.drafts = &draftPanel{query: ui.NewSignal("")}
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
	if a.selected == d.draft.key {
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
func (a *App) draftsView() {
	c := ui.Current()
	d := a.drafts
	if d == nil {
		return
	}
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	w, h := windowSize(c)
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			// TODO(mygo 1.0): .Width(min(float32(640), w-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(min(float32(660), h-32)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(660), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("drafts.title")).Children(func() {
				all := a.localDrafts("")
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					title := S("drafts.title")
					if d.detail == nil {
						title = fmt.Sprintf(S("drafts.count"), len(all))
						if a.local.Err() != nil {
							title = S("drafts.currentOnly")
						}
					}
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(title).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
					if d.detail != nil {
						a.button(S("drafts.back")).OnClick(func() {
							d.detail = nil
						})
					}
					a.button(S("settings.done")).OnClick(func() {
						a.closeDrafts()
					})
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if a.local.Err() != nil {
					ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(S("drafts.unavailableStore")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked), s.Grow(1))
						a.button(S("local.review")).OnClick(func() {
							a.closeDrafts()
							a.openLocalRecovery()
						})
					})
				}
				if detail := d.detail; detail != nil {
					a.draftDetailView(detail)
					return
				}
				a.panelSearch(ui.Row().Key("draft-filter").Style(s.NoShrink(true)), d.query, S("drafts.filter"), S("drafts.filter")).AutoFocus()
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(S("drafts.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
				items := a.filterLocalDrafts(all, d.query.Get())
				summary := fmt.Sprintf(S("drafts.matches"), len(items), len(all))
				if a.local.Err() != nil {
					summary = ""
				} // header already explains current-memory-only scope
				a.localInventoryFilter(d.query, summary, func() { items = all })
				ui.ScrollView().Key("draft-list").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Width(s.Fill)).Dividers(s.Rule{Width: 1, Color: a.pal.Stroke}).Children(func() {
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(items) == 0 {
							empty := S("drafts.empty")
							if len(all) == 0 {
								empty = S("drafts.none")
							}
							if a.local.Err() != nil {
								empty = S("drafts.noMemory")
							}
							// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(empty).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
						}
						// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						for _, draft := range items {
							ui.Column().Key(draft.key).Style(s.Padding(Space12), s.Gap(Space8)).Children(func() {
								// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(draft.title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1))
								// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(localSessionLabel(draft.key)+" · "+a.sourceName(draft.key.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
								status := S("drafts.saved")
								if !draft.listed {
									status = S("drafts.unlisted")
								}
								if !draft.saved {
									status = S("drafts.memory")
								}
								// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Text(status).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
								text := oneLine(draft.text, 180)
								if text == "" {
									text = S("drafts.whitespace")
								}
								// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		close := func() {
			if d.detail != nil {
				d.detail = nil
			} else {
				a.closeDrafts()
			}
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
func (a *App) draftDetailView(d *draftSnapshot) {
	current := a.draftCurrent(d)
	// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(d.draft.title).Style(s.FontSize(13), s.TextColor(a.pal.Text), s.MaxLines(1))
	// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Text(localSessionLabel(d.draft.key)+" · "+a.sourceName(d.draft.key.Source)).Style(s.FontSize(11), s.TextColor(a.pal.Text2), s.MaxLines(2))
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !d.draft.saved {
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("drafts.memory")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
	}
	ui.ScrollView().Key(struct {
		key  core.SessionKey
		part string
	}{d.draft.key, "draft-body"}).Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(d.draft.text).Style(s.FontSize(13), s.LineHeight(1.5), s.TextColor(a.pal.Text)).Selectable()
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !current {
		// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("drafts.changed")).Style(s.FontSize(11), s.TextColor(a.pal.Blocked))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.notice != "" {
		color := a.pal.Blocked
		if d.notice == "drafts.copied" {
			color = a.pal.Text2
		}
		// TODO(mygo 1.0): .TextColor(color) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S(d.notice)).Style(s.FontSize(11), s.TextColor(color))
	}
	_, listed := a.client.Session(d.draft.key)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !listed {
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("drafts.unavailableSession")).Style(s.FontSize(11), s.TextColor(a.pal.Text3))
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if d.confirm {
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(S("drafts.removeHint")).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
		ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
			// TODO(mygo 1.0): this handler changes d.confirm, d.notice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			a.button(S("settings.cancel")).OnClick(func() {
				d.confirm = false
				d.notice = ""
			})
			// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			a.button(S("drafts.confirmRemove")).Style(s.TextColor(a.pal.Blocked)).Disabled(!current || a.local.Err() != nil).OnClick(func() {
				a.removeDraft(d)
			})
		})
	} else {
		ui.Row().Style(s.Gap(Space8), s.Wrap(true)).Children(func() {
			a.button(S("action.copyText")).OnClick(func() {
				if err := mygo.Clipboard.Write(transfer.TextData(d.draft.text), mygo.ClipboardOptions{}); err != nil {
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
