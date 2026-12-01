package app

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

type shortcutHelp struct{ query string }
type shortcutEntry struct {
	id, group, label, keys, hint string
	action                       bool
}

// Reference text is platform-specific. Commands are an explicit navigation-only
// allowlist: typing a query or pressing Enter in the filter never executes one.
func shortcutEntries(goos string) []shortcutEntry {
	mod, back, forward := "Ctrl", "Alt+←", "Alt+→"
	if goos == "darwin" {
		mod, back, forward = "Cmd", "Cmd+[", "Cmd+]"
	}
	return []shortcutEntry{
		{"palette", "navigate", "palette.title", mod + "+K", "help.palette", true},
		{"drafts", "navigate", "drafts.title", mod + "+Shift+D", "help.drafts", true},
		{"queues", "navigate", "queues.title", mod + "+Shift+O", "help.queues", true},
		{"library", "navigate", "bookmarks.all", "", "help.library", true},
		{"title", "navigate", "localTitle.title", "", "localTitle.hint", true},
		{"groups", "navigate", "groups.title", mod + "+Shift+G", "help.groups", true},
		{"requests", "navigate", "requests.title", "", "requests.hint", true},
		{"needs", "navigate", "sidebar.nextNeedsLabel", mod + "+Shift+J", "help.needs", true},
		{"back", "navigate", "nav.back", back, "help.trail", true},
		{"forward", "navigate", "nav.forward", forward, "help.trail", true},
		{"settings", "navigate", "settings.title", mod + "+,", "help.settings", true},
		{"number", "navigate", "help.number", mod + "+1…9", "help.numberHint", false},
		{"focus", "reading", "readingFocus.title", mod + "+Shift+L", "readingFocus.help", true},
		{"find", "reading", "header.search", mod + "+F", "help.find", true},
		{"bookmarks", "reading", "bookmarks.title", mod + "+Shift+B", "help.bookmarks", true},
		{"findNext", "reading", "help.findNext", "Enter / Shift+Enter", "help.findNextHint", false},
		{"result", "reading", "help.result", "↑ / ↓ / Enter", "help.resultHint", false},
		{"answer", "editing", "help.answer", mod + "+Enter", "help.answerHint", false},
		{"submit", "editing", "help.submit", "Enter / " + mod + "+Enter", "help.submitHint", false},
		{"newline", "editing", "help.newline", "Shift+Enter", "help.newlineHint", false},
		{"escape", "editing", "help.escape", "Escape", "help.escapeHint", false},
		{"guide", "editing", "help.title", "F1", "help.guideHint", false},
	}
}
func (a *App) shortcutHelpBlocked() bool {
	return a.requestPanel != nil || a.titlePanel != nil || a.palette.open || a.newChat.open || a.confirm.open || a.queueDetail != nil || a.queues != nil || a.drafts != nil || a.groupManager != nil || a.bookmarkPanel != nil || a.localRecovery
}
func (a *App) openShortcutHelp() {
	if a.shortcutHelpBlocked() {
		return
	}
	a.shortcutPanel = &shortcutHelp{}
	a.refresh()
}
func (a *App) closeShortcutHelp() { a.shortcutPanel = nil; a.refresh() }
func (a *App) shortcutUnavailable(id string) string {
	if a.screen != ScreenChat {
		return "help.returnChat"
	}
	switch id {
	case "focus":
		return a.readingFocusUnavailable()
	case "find", "title":
		if !a.hasSel {
			return "help.selectConversation"
		}
	case "needs":
		if len(a.needsSessions()) == 0 {
			return "sidebar.noNeeds"
		}
	case "back", "forward":
		delta := -1
		if id == "forward" {
			delta = 1
		}
		k, _, ok := a.navigation.target(delta)
		if !ok {
			return "help.noVisit"
		}
		if _, listed := a.client.Session(k); !listed {
			return "help.targetMissing"
		}
	}
	return ""
}
func (a *App) runShortcutAction(p *shortcutHelp, id string) {
	if p == nil || a.shortcutPanel != p || a.shortcutHelpBlocked() || a.shortcutUnavailable(id) != "" {
		return
	}
	// Re-check known IDs; never dispatch arbitrary names, shell commands or text.
	switch id {
	case "requests", "focus", "title", "palette", "drafts", "queues", "library", "groups", "needs", "back", "forward", "settings", "find", "bookmarks":
	default:
		return
	}
	a.closeShortcutHelp()
	switch id {
	case "requests":
		a.openRequests()
	case "focus":
		a.toggleReadingFocus()
	case "title":
		a.openLocalTitle(a.selected)
	case "palette":
		a.openPalette()
	case "drafts":
		a.openDrafts()
	case "queues":
		a.openQueues()
	case "library":
		a.openBookmarkLibrary()
	case "groups":
		k := core.SessionKey{}
		if a.hasSel {
			k = a.selected
		}
		a.openGroupManager(k)
	case "needs":
		a.nextNeeds()
	case "back":
		a.navigateConversation(-1)
	case "forward":
		a.navigateConversation(1)
	case "settings":
		a.openSettings()
	case "find":
		a.openFind()
	case "bookmarks":
		a.openBookmarks()
	}
}
func filteredShortcuts(goos, query string) []shortcutEntry {
	query = strings.ToLower(strings.TrimSpace(query))
	var out []shortcutEntry
	for _, e := range shortcutEntries(goos) {
		hay := S(e.label) + " " + S(e.hint) + " " + e.keys + " " + S("help."+e.group)
		if query == "" || strings.Contains(strings.ToLower(hay), query) {
			out = append(out, e)
		}
	}
	return out
}
func (a *App) shortcutHelpView(c *ui.Context) {
	p := a.shortcutPanel
	if p == nil {
		return
	}
	w, h := c.Size()
	ui.Overlay(c, func() {
		back := ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center().Modal().Background(ui.RGBA(0, 0, 0, .55))
		back.Children(func() {
			a.overlaySurface(c, ui.Column(c).Width(min(float32(640), w-32)).Height(min(float32(660), h-32)).Padding(16).Gap(Space12).Radius(RadiusPanel)).Border(1, a.pal.Hairline).Role(ui.RoleDialog).Label(S("help.title")).Children(func() {
				ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, S("help.title")).FontSize(15).Bold().TextColor(a.pal.Text).Grow(1)
					if ui.Button(c, S("settings.done")).Clicked() {
						a.closeShortcutHelp()
					}
				})
				ui.TextInput(c.Key("shortcut-filter"), &p.query).Label(S("help.filter")).Placeholder(S("help.filter")).AutoFocus().FillWidth()
				ui.Text(c, S("help.hint")).FontSize(11).TextColor(a.pal.Text3)
				items := filteredShortcuts(runtime.GOOS, p.query)
				ui.Scroll(c.Key("shortcut-reference")).Grow(1).FillWidth().Children(func() {
					ui.Column(c).Gap(Space12).FillWidth().Children(func() {
						if len(items) == 0 {
							ui.Text(c, S("help.empty")).FontSize(12).TextColor(a.pal.Text3)
						}
						group := ""
						for _, e := range items {
							if group != e.group {
								group = e.group
								ui.Text(c, S("help."+group)).FontSize(11).Bold().TextColor(a.pal.Text2).Padding(6, 0)
							}
							ui.Row(c.Key(e.id)).Gap(Space12).AlignItems(ui.Start).Padding(4, 0, 8, 0).BorderWidth(0, 0, 1, 0).BorderColor(a.pal.Hairline).Children(func() {
								reason := ""
								if e.action {
									reason = a.shortcutUnavailable(e.id)
								}
								ui.Column(c).Gap(Space8).Grow(1).Children(func() {
									ui.Row(c).Gap(Space8).Wrap().AlignItems(ui.Center).Children(func() {
										ui.Text(c, S(e.label)).FontSize(13).Bold().TextColor(a.pal.Text)
										if e.keys != "" {
											ui.Text(c, e.keys).FontSize(12).TextColor(a.pal.Text2)
										}
									})
									ui.Text(c, S(e.hint)).FontSize(12).TextColor(a.pal.Text3)
									if reason != "" {
										ui.Text(c, S(reason)).FontSize(11).TextColor(a.pal.Text2)
									}
								})
								if e.action && ui.Button(c, S("help.open")).Label(fmt.Sprintf(S("help.openLabel"), S(e.label))).FontSize(12).Width(62).Disabled(reason != "").Clicked() {
									a.runShortcutAction(p, e.id)
								}
							})
						}
					})
				})
			})
		})
		if back.OverlayShortcut(0, ui.KeyEscape) {
			a.closeShortcutHelp()
		}
	})
}
