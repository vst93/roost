package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/store"
	"runtime"
	"strings"
)

type shortcutHelp struct{ query *ui.Signal[string] }
type shortcutEntry struct {
	id, group, label, keys, hint string
	action                       bool
}

func shortcutEntries(goos string) []shortcutEntry { return shortcutEntriesFor(goos, false) }

func shortcutEntriesFor(goos string, enterSends bool) []shortcutEntry {
	return shortcutEntriesForSettings(goos, enterSends, store.Settings{})
}

func shortcutEntriesForSettings(goos string, enterSends bool, settings store.Settings) []shortcutEntry { // Reference text is platform-specific. Commands are an explicit navigation-only
	// allowlist: typing a query or pressing Enter in the filter never executes one.
	// Re-check known IDs; never dispatch arbitrary names, shell commands or text.

	keys := func(id string) string {
		return shortcutDisplay(goos, effectiveShortcutFor(settings, goos, id))
	}
	// Editing keys are fixed platform interactions, not rebindable commands:
	// they name the platform's own modifier, independent of the primary
	// modifier chosen for the app's shortcuts.
	mod := "Ctrl"
	if goos == "darwin" {
		mod = "Cmd"
	}
	submitKeys, newlineKeys := mod+"+Enter", "Enter / Shift+Enter"
	submitHint, newlineHint := "help.submitHint", "help.newlineHint"
	if enterSends {
		submitKeys = "Enter"
		newlineKeys = mod + "+Enter / Shift+Enter"
		submitHint, newlineHint = "help.submitHintSwap", "help.newlineHintSwap"
	}
	return []shortcutEntry{
		// Frequently used commands first, matching the Settings page order.
		{"search", "essentials", "shortcuts.search", keys("search"), "help.search", true},
		{"find", "essentials", "shortcuts.find", keys("find"), "help.find", true},
		{"newChat", "essentials", "header.new", keys("newChat"), "shortcuts.newChatHint", false},
		{"close", "essentials", "shortcuts.close", keys("close"), "shortcuts.closeHint", false},
		{"closeWindow", "essentials", "shortcuts.closeWindow", keys("closeWindow"), "shortcuts.closeWindowHint", false},
		{"settings", "essentials", "settings.title", keys("settings"), "help.settings", true},
		{"guide", "essentials", "help.title", keys("guide"), "help.guideHint", false},
		// Session switching and navigation.
		{"prevSession", "sessions", "shortcuts.prevSession", keys("prevSession"), "shortcuts.sessionHint", false},
		{"nextSession", "sessions", "shortcuts.nextSession", keys("nextSession"), "shortcuts.sessionHint", false},
		{"number", "sessions", "help.number", sessionNumberKeys(goos, settings), "help.numberHint", false},
		{"back", "sessions", "nav.back", keys("back"), "help.trail", true},
		{"forward", "sessions", "nav.forward", keys("forward"), "help.trail", true},
		{"needs", "sessions", "sidebar.nextNeedsLabel", keys("needs"), "help.needs", true},
		{"inventory", "sessions", "help.inventory", keys("inventory"), "help.inventoryHint", false},
		{"terminal", "sessions", "help.terminal", keys("terminal"), "help.terminalHint", false},
		{"refresh", "sessions", "header.refresh", keys("refresh"), "shortcuts.refreshHint", false},
		// Panels, local data and navigation actions without default chords.
		{"drafts", "panels", "drafts.title", keys("drafts"), "help.drafts", true},
		{"queues", "panels", "queues.title", keys("queues"), "help.queues", true},
		{"title", "panels", "localTitle.title", "", "localTitle.hint", true},
		{"requests", "panels", "requests.title", "", "requests.hint", true},
		// Fixed interaction keys, not rebindable commands.
		{"findNext", "reading", "help.findNext", "Enter / Shift+Enter", "help.findNextHint", false},
		{"result", "reading", "help.result", "↑ / ↓ / Enter", "help.resultHint", false},
		{"answer", "editing", "help.answer", mod + "+Enter", "help.answerHint", false},
		{"submit", "editing", "help.submit", submitKeys, submitHint, false},
		{"newline", "editing", "help.newline", newlineKeys, newlineHint, false},
		{"escape", "editing", "help.escape", "Escape", "help.escapeHint", false},
	}
}

func sessionNumberKeys(goos string, settings store.Settings) string {
	var chords [9]ui.KeyShortcut
	uniform := true
	for i := 0; i < 9; i++ {
		chords[i] = effectiveShortcutFor(settings, goos, fmt.Sprintf("session%d", i+1))
		if chords[i].IsZero() || chords[i].Key != ui.Key(int(ui.Key1)+i) || i > 0 && chords[i].Mods != chords[0].Mods {
			uniform = false
		}
	}
	if uniform {
		prefix := shortcutModsDisplay(goos, chords[0].Mods)
		if prefix != "" {
			return prefix + "+1…9"
		}
		return "1…9"
	}
	var parts []string
	for _, chord := range chords {
		if text := shortcutDisplay(goos, chord); text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) > 4 {
		return strings.Join(parts[:4], " / ") + " …"
	}
	return strings.Join(parts, " / ")
}

func (a *App) shortcutHelpBlocked() bool {
	return a.requestPanel != nil || a.titlePanel != nil || a.paneLabelPanel != nil || a.herdrGuide != nil || a.newChat.open || a.confirm.open || a.queueDetail != nil || a.queues != nil || a.drafts != nil || a.localRecovery
}
func (a *App) openShortcutHelp() {
	if a.shortcutHelpBlocked() {
		return
	}
	a.shortcutPanel = &shortcutHelp{query: ui.NewSignal("")}
	a.refresh()
}
func (a *App) closeShortcutHelp() {
	a.shortcutPanel = nil
	a.refresh()
}
func (a *App) shortcutUnavailable(id string) string {
	if a.screen.Peek() != ScreenChat {
		return "help.returnChat"
	}
	switch id {
	case "find":
		if !a.hasSel.Peek() || a.termOpen.Peek() {
			return "help.selectConversation"
		}
	case "title":
		if !a.hasSel.Peek() {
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
	switch id {
	case "requests", "title", "search", "drafts", "queues", "needs", "back", "forward", "settings", "find":
	default:
		return
	}
	a.closeShortcutHelp()
	switch id {
	case "requests":
		a.openRequests()
	case "title":
		a.openLocalTitle(a.selected.Get())
	case "search":
		a.focusSidebarSearch()
	case "drafts":
		a.openDrafts()
	case "queues":
		a.openQueues()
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
	}
}
func filteredShortcuts(goos, query string) []shortcutEntry {
	return filteredShortcutsFor(goos, query, false)
}

func filteredShortcutsFor(goos, query string, enterSends bool) []shortcutEntry {
	return filterShortcutEntries(shortcutEntriesFor(goos, enterSends), query)
}

func filterShortcutEntries(entries []shortcutEntry, query string) []shortcutEntry {
	query = strings.ToLower(strings.TrimSpace(query))
	var out []shortcutEntry
	for _, e := range entries {
		hay := S(e.label) + " " + S(e.hint) + " " + e.keys + " " + S("help."+e.group)
		if query == "" || strings.Contains(strings.ToLower(hay), query) {
			out = append(out, e)
		}
	}
	return out
}

func (a *App) shortcutEntries() []shortcutEntry {
	return shortcutEntriesForSettings(runtime.GOOS, a.composerEnterSends(), a.shortcutSettings())
}

func (a *App) shortcutHelpView() {
	// The panel opens by a handler setting it, so its identity follows the
	// revision; while it stays open, a revision does not remake the dialog
	// and its controls under the pointer.
	ui.DynamicOn(func() *shortcutHelp {
		a.rev.Get()
		return a.shortcutPanel
	}, func(p *shortcutHelp) {
		if p == nil {
			return
		}
		a.shortcutHelpBodyFor(p)
	})
}

func (a *App) shortcutHelpBody() {
	a.shortcutHelpBodyFor(a.shortcutPanel)
}

func (a *App) shortcutHelpBodyFor(p *shortcutHelp) {
	if p == nil {
		return
	}
	w, h := windowSize()
	ui.Overlay(func() {
		back := a.overlayBack()
		var panel ui.Element
		back.Children(func() {
			panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(660), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("help.title")).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					ui.Text(S("help.title")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
					a.button(S("settings.done")).OnClick(func() {
						a.closeShortcutHelp()
					})
				})
				a.panelSearch(ui.Row().Key("shortcut-filter").Style(s.NoShrink(true)), p.query, S("help.filter"), S("help.filter")).AutoFocus()
				ui.Text(S("help.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
				ui.DynamicOn(func() string {
					a.rev.Get()
					q := p.query.Get()
					items := filterShortcutEntries(a.shortcutEntries(), q)
					var b strings.Builder
					fmt.Fprintf(&b, "%s|", q)
					for _, e := range items {
						reason := ""
						if e.action {
							reason = a.shortcutUnavailable(e.id)
						}
						fmt.Fprintf(&b, "%s:%s:%s|", e.id, e.keys, reason)
					}
					return b.String()
				}, func(_ string) {
					items := filterShortcutEntries(a.shortcutEntries(), p.query.Peek())
					ui.ScrollView().Key("shortcut-reference").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
							if len(items) == 0 {
								ui.Text(S("help.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
							}
							group := ""
							for _, e := range items {
								if group != e.group {
									group = e.group
									a.label(S("help."+group), a.pal.Text2).Style(s.Padding(Space8, 0))
								}
								ui.Row().Key(e.id).Style(s.Gap(Space12), s.Align(s.Start), s.Padding(Space12), s.Radius(RadiusCard)).Material(a.pal.controlGlass()).Children(func() {
									reason := ""
									if e.action {
										reason = a.shortcutUnavailable(e.id)
									}
									ui.Column().Style(s.Gap(Space8), s.Grow(1)).Children(func() {
										ui.Row().Style(s.Gap(Space8), s.Wrap(true), s.Align(s.Center)).Children(func() {
											ui.Text(S(e.label)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
											if e.keys != "" {
												ui.Text(e.keys).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
											}
										})
										ui.Text(S(e.hint)).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
										if reason != "" {
											ui.Text(S(reason)).Style(s.FontSize(11), s.TextColor(a.pal.Text2))
										}
									})
									if e.action {
										a.button(S("help.open")).Label(fmt.Sprintf(S("help.openLabel"), S(e.label))).Style(s.FontSize(12), s.Width(62)).Disabled(reason != "").OnClick(func() {
											a.runShortcutAction(p, e.id)
										})
									}
								})
							}
						})
					})
				})
			})
		})
		close := func() {
			a.closeShortcutHelp()
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
