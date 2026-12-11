package app

import (
	"fmt"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type shortcutHelp struct{ query *ui.Signal[string] }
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
		{"title", "navigate", "localTitle.title", "", "localTitle.hint", true},
		{"requests", "navigate", "requests.title", "", "requests.hint", true},
		{"needs", "navigate", "sidebar.nextNeedsLabel", mod + "+Shift+J", "help.needs", true},
		{"back", "navigate", "nav.back", back, "help.trail", true},
		{"forward", "navigate", "nav.forward", forward, "help.trail", true},
		{"settings", "navigate", "settings.title", mod + "+,", "help.settings", true},
		{"inventory", "navigate", "help.inventory", mod + "+Shift+H", "help.inventoryHint", false},
		{"terminal", "navigate", "help.terminal", mod + "+Shift+T", "help.terminalHint", false},
		{"number", "navigate", "help.number", mod + "+1…9", "help.numberHint", false},
		{"find", "reading", "header.search", mod + "+F", "help.find", true},
		{"findNext", "reading", "help.findNext", "Enter / Shift+Enter", "help.findNextHint", false},
		{"result", "reading", "help.result", "↑ / ↓ / Enter", "help.resultHint", false},
		{"answer", "editing", "help.answer", mod + "+Enter", "help.answerHint", false},
		{"submit", "editing", "help.submit", mod + "+Enter", "help.submitHint", false},
		{"newline", "editing", "help.newline", "Enter / Shift+Enter", "help.newlineHint", false},
		{"escape", "editing", "help.escape", "Escape", "help.escapeHint", false},
		{"guide", "editing", "help.title", "F1", "help.guideHint", false},
	}
}
func (a *App) shortcutHelpBlocked() bool {
	return a.requestPanel != nil || a.titlePanel != nil || a.palette.open || a.newChat.open || a.confirm.open || a.queueDetail != nil || a.queues != nil || a.drafts != nil || a.localRecovery
}
func (a *App) openShortcutHelp() {
	if a.shortcutHelpBlocked() {
		return
	}
	a.shortcutPanel = &shortcutHelp{query: ui.NewSignal("")}
	a.refresh()
}
func (a *App) closeShortcutHelp() { a.shortcutPanel = nil; a.refresh() }
func (a *App) shortcutUnavailable(id string) string {
	if a.screen != ScreenChat {
		return "help.returnChat"
	}
	switch id {
	case "find":
		if !a.hasSel || a.termOpen {
			return "help.selectConversation"
		}
	case "title":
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
	case "requests", "title", "palette", "drafts", "queues", "needs", "back", "forward", "settings", "find":
	default:
		return
	}
	a.closeShortcutHelp()
	switch id {
	case "requests":
		a.openRequests()
	case "title":
		a.openLocalTitle(a.selected)
	case "palette":
		a.openPalette()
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
func (a *App) shortcutHelpView() {
	c := ui.Current()
	p := a.shortcutPanel
	if p == nil {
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
			panel = a.overlaySurface(ui.Column().Style(s.Width(min(float32(640), w-32)), s.Height(min(float32(660), h-32)), s.Padding(Space16), s.Gap(Space12), s.Radius(RadiusPanel))).Role(ui.RoleDialog).Label(S("help.title")).Children(func() {
				ui.Row().Style(s.Gap(Space8), s.Align(s.Center)).Children(func() {
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(S("help.title")).Style(s.FontSize(15), s.FontWeight(s.Bold), s.TextColor(a.pal.Text), s.Grow(1))
					a.button(S("settings.done")).OnClick(func() {
						a.closeShortcutHelp()
					})
				})
				a.panelSearch(ui.Row().Key("shortcut-filter").Style(s.NoShrink(true)), p.query, S("help.filter"), S("help.filter")).AutoFocus()
				// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(S("help.hint")).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.Padding(0, Space4))
				items := filteredShortcuts(runtime.GOOS, p.query.Get())
				ui.ScrollView().Key("shortcut-reference").Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
					ui.Column().Style(s.Gap(Space12), s.Width(s.Fill)).Children(func() {
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(items) == 0 {
							// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(S("help.empty")).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
						}
						group := ""
						// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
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
										// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
										ui.Text(S(e.label)).Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(a.pal.Text))
										if e.keys != "" {
											// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
											ui.Text(e.keys).Style(s.FontSize(12), s.TextColor(a.pal.Text2))
										}
									})
									// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
									ui.Text(S(e.hint)).Style(s.FontSize(12), s.TextColor(a.pal.Text3))
									if reason != "" {
										// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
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
		// TODO(mygo 1.0): PressedOutside() is gone: run the code in .OnPressOutside(func() { … })
		close := func() {
			a.closeShortcutHelp()
		}
		back.OverlayShortcut(0, ui.KeyEscape, close)
		panel.OnPressOutside(close)
	})
}
