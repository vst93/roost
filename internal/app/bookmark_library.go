package app

import (
	"fmt"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
)

// This is a filter over roost's saved labels, not a runtime history search.
func (a *App) savedBookmarks(query string) []store.Bookmark {
	query = strings.ToLower(strings.TrimSpace(query))
	items := a.localBookmarks().All()
	out := items[:0]
	for _, b := range items {
		title := ""
		if s, ok := a.client.Session(b.Key); ok {
			title = view.Title(s)
		}
		hay := localSessionLabel(b.Key) + " " + a.sourceName(b.Key.Source) + " " + title + " " + b.Event + " " + b.Excerpt
		if query == "" || strings.Contains(strings.ToLower(hay), query) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		x, y := out[i], out[j]
		if !x.SavedAt.Equal(y.SavedAt) {
			return x.SavedAt.After(y.SavedAt)
		}
		if x.Key.Source != y.Key.Source {
			return x.Key.Source < y.Key.Source
		}
		if x.Key.ID != y.Key.ID {
			return x.Key.ID < y.Key.ID
		}
		return x.Event < y.Event
	})
	return out
}
func (a *App) openBookmarkLibrary() {
	a.shortcutPanel = nil
	if a.screen != ScreenChat || a.newChat.open || a.confirm.open || a.localRecovery {
		return
	}
	a.closePalette()
	a.closeQueues()
	a.drafts = nil
	a.groupManager = nil
	a.queueDetail = nil
	a.bookmarkPanel = &bookmarkPanel{all: true}
	a.refresh()
}
func (a *App) inspectSavedBookmark(d *bookmarkPanel, b store.Bookmark) {
	if d == nil || a.bookmarkPanel != d || !d.all || !a.localBookmarks().Has(b.Key, b.Event) {
		return
	}
	a.bookmarkPanel = &bookmarkPanel{key: b.Key, event: b.Event, query: d.query}
	a.refresh()
}
func (a *App) openBookmarkConversation(d *bookmarkPanel) {
	if d == nil || a.bookmarkPanel != d || d.all || (d.event != "" && !a.localBookmarks().Has(d.key, d.event)) {
		return
	}
	if _, ok := a.client.Session(d.key); !ok {
		d.notice = "bookmarks.unlisted"
		return
	}
	if !a.persistDraft() {
		d.notice = "drafts.switchFailed"
		return
	}
	a.open(d.key)
	if !a.hasSel || a.selected != d.key {
		a.bookmarkPanel = d
		d.notice = "drafts.switchFailed"
		return
	}
	// Open only reads history. Keeping the panel is not a pending Go intent:
	// the user must explicitly locate the ID after the snapshot has arrived.
	a.bookmarkPanel = d
	d.notice = ""
	d.remove = false
	if a.term != nil && a.term.original {
		a.closeTerminal()
	}
	a.termOpen = false
	a.refresh()
}
func (a *App) removeSavedBookmark(d *bookmarkPanel, b store.Bookmark) {
	if d == nil || a.bookmarkPanel != d || d.all || b.Key != d.key || (d.event != "" && (b.Event != d.event || !d.remove)) {
		return
	}
	if err := a.localBookmarks().Set(b, false); err != nil {
		d.notice = "bookmarks.saveFailed"
		return
	}
	d.notice = ""
	d.remove = false
	if d.event != "" {
		d.all = true
		d.event = ""
	}
	a.refresh()
}
func (a *App) bookmarkLibraryContents(c *ui.Context, d *bookmarkPanel) {
	items := a.savedBookmarks(d.query)
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		title := fmt.Sprintf(S("bookmarks.allCount"), len(items))
		if a.localBookmarks().Err() != nil {
			title = S("bookmarks.all")
		}
		ui.Text(c, title).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
		if ui.Button(c, S("settings.done")).Clicked() {
			a.closeBookmarks()
		}
	})
	if a.localBookmarks().Err() != nil {
		ui.Text(c, S("bookmarks.loadFailed")).FontSize(12).TextColor(a.pal.Blocked)
		return
	}
	ui.TextInput(c.Key("saved-bookmark-filter"), &d.query).Label(S("bookmarks.filter")).Placeholder(S("bookmarks.filter")).AutoFocus().FillWidth()
	ui.Text(c, S("bookmarks.libraryHint")).FontSize(11).TextColor(a.pal.Text3)
	ui.Scroll(c.Key("saved-bookmark-list")).Grow(1).FillWidth().Children(func() {
		ui.Column(c).Gap(10).FillWidth().Children(func() {
			if len(items) == 0 {
				ui.Text(c, S("bookmarks.libraryEmpty")).FontSize(12).TextColor(a.pal.Text3)
			}
			for _, b := range items {
				ui.Column(c.Key(struct{ Source, Session, Event string }{string(b.Key.Source), b.Key.ID, b.Event})).Gap(5).Padding(8, 0).BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
					title := b.Key.ID
					if s, ok := a.client.Session(b.Key); ok {
						title = view.Title(s)
					}
					ui.Text(c, title).FontSize(13).Bold().TextColor(a.pal.Text).MaxLines(1)
					ui.Text(c, localSessionLabel(b.Key)+" · "+a.sourceName(b.Key.Source)).FontSize(11).TextColor(a.pal.Text2).MaxLines(2)
					ui.Text(c, fmt.Sprintf(S("bookmarks.message"), b.Event)).FontSize(11).TextColor(a.pal.Text3)
					ui.Text(c, b.Excerpt).FontSize(12).TextColor(a.pal.Text).MaxLines(2)
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						if _, ok := a.client.Session(b.Key); !ok {
							ui.Text(c, S("bookmarks.notListed")).FontSize(11).TextColor(a.pal.Text3).Grow(1)
						} else {
							ui.Spacer(c)
						}
						if ui.Button(c, S("bookmarks.review")).Label(fmt.Sprintf(S("bookmarks.reviewLabel"), localSessionLabel(b.Key), b.Event)).Clicked() {
							a.inspectSavedBookmark(d, b)
						}
					})
				})
			}
		})
	})
}
