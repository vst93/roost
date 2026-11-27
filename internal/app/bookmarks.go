package app

import (
	"fmt"
	"path/filepath"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

type bookmarkPanel struct {
	key    core.SessionKey
	notice string
	all    bool
	query  string
	event  string // nonempty shows one saved reference; never a deferred jump
	remove bool
}

func (a *App) localBookmarks() *store.Bookmarks {
	if a.bookmarks == nil {
		a.bookmarks = store.OpenBookmarks(filepath.Dir(a.settings.Path()))
	}
	return a.bookmarks
}

// Only Hermes message rows currently carry server-assigned message IDs. The
// other adapters expose line-number or pane/screen identities. Those are not
// stable message references and must not silently become persistent bookmarks.
func bookmarkable(kind core.SourceKind, e core.Event) bool {
	if kind != core.KindHermes || e.Kind != core.EventMessage || e.Streaming {
		return false
	}
	id, err := strconv.ParseInt(e.ID, 10, 64)
	return err == nil && id > 0 && strconv.FormatInt(id, 10) == e.ID
}
func bookmarkIndex(events []core.Event, id string) int {
	if id == "" {
		return -1
	}
	index := -1
	for i, e := range events {
		if e.ID == id {
			if index >= 0 {
				return -1
			}
			index = i
		}
	}
	return index
}
func (a *App) bookmarkLocation(k core.SessionKey, id string) (int, string) {
	if !a.hasSel || a.selected != k || a.loading {
		return -1, "bookmarks.notLoaded"
	}
	if len(a.transcript) == 0 && a.loadErr != nil {
		return -1, "bookmarks.historyFailed"
	}
	if a.sourceOf(k.Source).Kind != core.KindHermes {
		return -1, "bookmarks.unsupported"
	}
	i := bookmarkIndex(a.transcript, id)
	if i < 0 {
		return -1, "bookmarks.missing"
	}
	if !bookmarkable(a.sourceOf(k.Source).Kind, a.transcript[i]) {
		return -1, "bookmarks.noID"
	}
	return i, ""
}
func (a *App) toggleBookmark(k core.SessionKey, id string) {
	b := a.localBookmarks()
	if b.Has(k, id) {
		if err := b.Set(store.Bookmark{Key: k, Event: id}, false); err != nil {
			a.toastErr(S("bookmarks.saveFailed"))
		}
		return
	}
	i, notice := a.bookmarkLocation(k, id)
	if notice != "" {
		a.toastErr(S(notice))
		return
	}
	e := a.transcript[i]
	if err := b.Set(store.Bookmark{Key: k, Event: id, Excerpt: oneLine(e.Text, 180), SavedAt: time.Now()}, true); err != nil {
		a.toastErr(S("bookmarks.saveFailed"))
	}
	a.refresh()
}
func (a *App) openBookmarks() {
	a.shortcutPanel = nil
	a.closeQueues()
	a.drafts = nil
	if !a.hasSel {
		a.openBookmarkLibrary()
		return
	}
	a.closePalette()
	a.groupManager = nil
	a.queueDetail = nil
	a.bookmarkPanel = &bookmarkPanel{key: a.selected}
	a.refresh()
}
func (a *App) closeBookmarks() { a.bookmarkPanel = nil; a.refresh() }
func (a *App) goBookmark(d *bookmarkPanel, id string) {
	if d == nil || a.bookmarkPanel != d || d.all || (d.event != "" && d.event != id) || !a.localBookmarks().Has(d.key, id) {
		return
	}
	i, notice := a.bookmarkLocation(d.key, id)
	if notice != "" {
		d.notice = notice
		return
	}
	// No deferred jump is installed. A load/retry needs a fresh explicit Go.
	// This also makes closing/changing sessions safe while history is in flight.
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.termOpen = false
	a.closeBookmarks()
	a.closeFind()
	a.bookmarkID = id
	a.locateHistoryRow(i)
}
func (a *App) bookmarkAction(c *ui.Context, e core.Event) {
	k := a.selected
	if !bookmarkable(a.sourceOf(k.Source).Kind, e) || bookmarkIndex(a.transcript, e.ID) < 0 {
		return
	}
	label, glyph := S("bookmarks.add"), "☆"
	if a.localBookmarks().Has(k, e.ID) {
		label, glyph = S("bookmarks.remove"), "★"
	}
	if ui.Button(c, glyph).Width(26).Height(24).FontSize(12).
		Label(fmt.Sprintf(label, e.ID)).Disabled(a.loading).Clicked() {
		a.toggleBookmark(k, e.ID)
	}
}
func (a *App) bookmarksView(c *ui.Context) {
	d := a.bookmarkPanel
	if d == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Modal().Background(ui.RGBA(0, 0, 0, .55))
		back.Children(func() {
			ui.Column(c).Width(min(float32(580), w-32)).Height(min(float32(620), h-32)).Padding(16).Gap(10).
				Radius(12).Background(a.pal.Elevated).Border(1, a.pal.Hairline).Role(ui.RoleDialog).Label(S("bookmarks.title")).Children(func() {
				if d.all {
					a.bookmarkLibraryContents(c, d)
					return
				}
				items := a.localBookmarks().For(d.key)
				if d.event != "" {
					filtered := items[:0]
					for _, b := range items {
						if b.Event == d.event {
							filtered = append(filtered, b)
						}
					}
					items = filtered
				}
				current := a.hasSel && a.selected == d.key
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					heading := fmt.Sprintf(S("bookmarks.count"), len(items))
					if a.localBookmarks().Err() != nil {
						heading = S("bookmarks.title")
					}
					ui.Text(c, heading).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, S("settings.done")).AutoFocus().Clicked() {
						a.closeBookmarks()
					}
				})
				ui.Row(c).Gap(8).Wrap().Children(func() {
					if ui.Button(c, S("bookmarks.all")).Clicked() {
						d.all = true
						d.notice = ""
						d.remove = false
					}
					if d.event != "" && ui.Button(c, S("bookmarks.conversation")).Clicked() {
						d.event = ""
						d.remove = false
					}
				})
				title := d.key.ID
				if s, ok := a.client.Session(d.key); ok {
					title = view.Title(s)
				}
				ui.Text(c, title+" · "+a.sourceName(d.key.Source)).FontSize(12).TextColor(a.pal.Text2).MaxLines(2)
				ui.Text(c, string(d.key.Source)+" / "+d.key.ID).FontSize(11).TextColor(a.pal.Text3).MaxLines(2)
				if err := a.localBookmarks().Err(); err != nil {
					ui.Text(c, S("bookmarks.loadFailed")).FontSize(12).TextColor(a.pal.Blocked)
					return
				}
				if !current {
					_, listed := a.client.Session(d.key)
					hint := "bookmarks.openHint"
					if !listed {
						hint = "bookmarks.unlisted"
					}
					ui.Text(c, S(hint)).FontSize(11).TextColor(a.pal.Text3)
					if ui.Button(c, S("drafts.open")).Disabled(!listed).Clicked() {
						a.openBookmarkConversation(d)
					}
				} else if a.sourceOf(d.key.Source).Kind != core.KindHermes {
					ui.Text(c, S("bookmarks.unsupported")).FontSize(12).TextColor(a.pal.Text2)
				} else {
					ui.Text(c, S("bookmarks.hint")).FontSize(11).TextColor(a.pal.Text3)
					eligible := false
					for _, e := range a.transcript {
						if bookmarkable(core.KindHermes, e) && bookmarkIndex(a.transcript, e.ID) >= 0 {
							eligible = true
							break
						}
					}
					if !a.loading && len(a.transcript) > 0 && !eligible {
						ui.Text(c, S("bookmarks.noMessages")).FontSize(11).TextColor(a.pal.Text2)
					}
				}
				if d.notice != "" {
					ui.Text(c, S(d.notice)).FontSize(12).TextColor(a.pal.Blocked)
				}
				if current && a.loading {
					ui.Text(c, S("bookmarks.loading")).FontSize(11).TextColor(a.pal.Text3)
				} else if current && a.loadErr != nil {
					ui.Text(c, S("bookmarks.readFailed")).FontSize(11).TextColor(a.pal.Blocked)
				}
				// Explicit reload; never automatically retarget or scroll on its completion.
				if current && ui.Button(c, S("bookmarks.refresh")).Disabled(a.loading || !a.connected(d.key)).Clicked() {
					d.notice = ""
					a.loading = true
					a.loadErr = nil
					a.load(d.key)
				}
				ui.Scroll(c.Key(struct {
					Key   core.SessionKey
					Event string
				}{d.key, d.event})).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Gap(8).FillWidth().Children(func() {
						if len(items) == 0 && a.sourceOf(d.key.Source).Kind == core.KindHermes {
							ui.Text(c, S("bookmarks.empty")).FontSize(12).TextColor(a.pal.Text3)
						}
						for _, b := range items {
							ui.Column(c.Key(b.Event)).Padding(8, 0).Gap(6).BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
								ui.Text(c, fmt.Sprintf(S("bookmarks.message"), b.Event)).FontSize(11).Bold().TextColor(a.pal.Text2)
								ui.Text(c, b.Excerpt).FontSize(12).TextColor(a.pal.Text).MaxLines(3)
								if d.remove && d.event == b.Event {
									ui.Text(c, S("bookmarks.removeHint")).FontSize(11).TextColor(a.pal.Text2)
									ui.Row(c).Gap(8).Wrap().Children(func() {
										if ui.Button(c, S("settings.cancel")).Clicked() {
											d.remove = false
										}
										if ui.Button(c, S("bookmarks.confirmRemove")).Clicked() {
											a.removeSavedBookmark(d, b)
										}
									})
									return
								}
								ui.Row(c).Gap(8).Wrap().Children(func() {
									if ui.Button(c, S("bookmarks.go")).Label(fmt.Sprintf(S("bookmarks.goLabel"), b.Event)).Disabled(!current || a.loading).Clicked() {
										a.goBookmark(d, b.Event)
									}
									if ui.Button(c, S("bookmarks.removeShort")).Label(fmt.Sprintf(S("bookmarks.remove"), b.Event)).Clicked() {
										if d.event != "" {
											d.remove = true
										} else {
											a.removeSavedBookmark(d, b)
										}
									}
								})
							})
						}
					})
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) {
			a.closeBookmarks()
		}
	})
}
