// Package app's icon set: sixteen-pixel line drawings, embedded as SVG.
//
// They are roost's own drawings rather than a library's, so they follow this
// window's rules: a 16-point grid, a live area that keeps 2 points of air on
// every side, one 1.5-point stroke, round caps and joins, and no second tone.
// That is the same restraint the palette asks for — one accent, no shadows, no
// decoration — expressed in lines.
//
// Every icon is `currentColor` and takes its colour from the text around it, so
// an icon in the sidebar's muted grey and the same icon in the composer's white
// are the same file. Element.Icon sizes it with FontSize, as text is sized.
//
// Icon-only buttons carry a Label, never a tooltip alone: the glyph is a
// decoration to assistive technology, and a button whose name is a drawing has
// no name at all.
package app

import (
	"embed"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed icons/*.svg
var iconFS embed.FS

// iconSet parses each drawing once, on first use. Parsing on every frame would
// re-read and re-triangulate the same paths sixty times a second.
var iconSet = sync.OnceValue(func() map[string]*ui.SVG {
	names := []string{
		"gear", "help", "info", "plus", "close",
		"chevron-left", "chevron-right", "chevron-down",
		"arrow-left", "arrow-right", "arrow-up", "arrow-down",
		"search", "refresh", "more", "filter", "pencil",
		"send", "stop", "pause", "play", "copy",
		"queue", "inbox", "tasks", "sessions", "chat", "terminal", "panes", "keyboard",
		"alert", "check", "expand", "fold", "lock", "context",
		"monitor", "sun", "moon", "width-narrow", "width-wide", "fold-all", "unfold-all", "agent", "tool", "remote", "sidebar",
		"agent-claude", "agent-codex", "agent-copilot", "agent-openai", "agent-pi",
		"hermes-logo", "herdr-logo",
		"folder", "branch", "history", "unified", "split-right", "split-down",
		"paperclip", "file", "image", "download", "sliders",
		"checkbox", "eye", "trash", "undo", "home",
	}
	set := make(map[string]*ui.SVG, len(names))
	for _, name := range names {
		data, err := iconFS.ReadFile("icons/" + name + ".svg")
		if err != nil {
			// A missing file is a build error: the set is embedded, so this
			// can only mean a name was added to the list and not shipped.
			panic("app: icon " + name + " is not embedded")
		}
		set[name] = ui.MustParseSVG(data)
	}
	return set
})

// agentIcon is the mark of an agent, by the name the runtime gives it.
//
// A few agents have their own: Claude, Codex, GitHub Copilot and OpenAI are the
// ones this window has met, and their marks are the vendors' own drawings, taken
// from the icon set dashboardicons.com serves and reduced to one path in
// currentColor so they sit in the same weight as everything else. A vendor's
// drawing is what a person recognises at a glance, and the point of the mark is
// recognition.
//
// An agent without one gets the generic agent mark and keeps its name beside it,
// which is the honest answer: a wrong logo is worse than no logo, and there are
// more agents than there are drawings.
func agentIcon(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "claude", "claude-code", "claude code":
		return "agent-claude", true
	case "codex":
		return "agent-codex", true
	case "copilot", "github-copilot", "github copilot":
		return "agent-copilot", true
	case "openai", "chatgpt", "gpt":
		return "agent-openai", true
	case "pi", "pi-coding-agent", "pi coding agent":
		return "agent-pi", true
	}
	return "agent", false
}

// icon returns one drawing by name. An unknown name is a programming error, not
// a runtime condition, and panics rather than drawing a blank button.
func icon(name string) *ui.SVG {
	svg, ok := iconSet()[name]
	if !ok {
		panic("app: no icon named " + name)
	}
	return svg
}

// Text-button insets can exceed the width of a compact icon control. Let its
// hit area be sized independently of the centred drawing.
func iconButton(name, label string) ui.Element {
	b := withTip(ui.ButtonBase().Style(s.Padding(0), s.Radius(RadiusPill), s.Hover(s.Background(hoverWashOf())), s.Pressed(s.Background(pressWashOf()))).Label(label), label)
	b.Style(s.Hover(s.Background(hoverWashOf())), s.Pressed(s.Background(pressWashOf()), s.Scale(.94)), ui.Animate(colourTransition()))
	b.FocusRing(true)
	return b.Children(func() {
		ui.Icon(icon(name)).Style(s.Width(16), s.Height(16))
	})
}

func iconSquare(name, label string, size float32) ui.Element {
	return iconButton(name, label).Style(s.Width(size), s.Height(size))
}

// bareIconSquare is intentionally bare: grouped toolbar surfaces provide the
// material, while an icon keeps only a quiet hover/pressed tint. This avoids a
// rounded tile inside another rounded glass group.
func bareIconSquare(name, label string, size float32) ui.Element {
	return bareIconSquareGlyph(func() string { return name }, label, size)
}

// bareIconSquareGlyph is bareIconSquare with a drawing that follows glyph as
// the control's state moves, without the button itself being made again (and
// losing its hover and tooltip).
func bareIconSquareGlyph(glyph func() string, label string, size float32) ui.Element {
	b := withTip(ui.ButtonBase().Style(s.Width(size), s.Height(size), s.Radius(RadiusPill), s.Hover(s.Background(hoverWashOf())), s.Pressed(s.Background(pressWashOf()))).Label(label), label)
	b.Style(s.Hover(s.Background(hoverWashOf())), s.Pressed(s.Background(pressWashOf()), s.Scale(.94)), ui.Animate(colourTransition()))
	b.FocusRing(true)
	return b.Children(func() {
		ui.DynamicOn(glyph, func(name string) {
			ui.Icon(icon(name)).Style(s.Width(16), s.Height(16))
		})
	})
}

// wordedIconButton is an icon followed by its word, as one button.
//
// The button is built with an empty label and given its name explicitly, because
// Button's own label *is* its accessible name: building it with the word and
// then adding a Text element of the same word makes assistive technology read
// the name twice ("Add a source Add a source"), which is what this replaces.
// glassIconSquare is a toolbar icon with the same quiet glass material as the
// search field: it reads as a control on the sidebar lens without drawing a
// second nested pill.
func (a *App) glassIconSquare(name, label string, size float32) ui.Element {
	b := withTip(ui.ButtonBase().Style(s.Width(size), s.Height(size), s.Radius(RadiusPill)).Label(label), label)
	b.Material(iconGlassMaterial{a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed()})
	b.Style(s.Pressed(s.Scale(.94)), ui.Animate(colourTransition()))
	b.FocusRing(true)
	return b.Children(func() { ui.Icon(icon(name)).Style(s.Width(16), s.Height(16)) })
}

// glassWordedButton is the glass button with its drawing beside the word, for
// controls that keep the word while still gaining an icon. It takes the same
// material as a.button so a row of controls stays one surface.
func (a *App) glassWordedButton(iconName, label string, fontSize float32) ui.Element {
	b := a.button("")
	b = withTip(b.Label(label), label)
	b.Children(func() {
		if iconName != "" {
			ui.Icon(icon(iconName)).Style(s.Width(fontSize+1), s.Height(fontSize+1), s.NoShrink(true))
		}
		ui.Text(label).Style(s.FontSize(fontSize), s.SingleLine(true))
	})
	return b
}

func wordedIconButton(name, label string, size float32) ui.Element {
	b := ui.Button("")
	b.Label(label)
	b.Style(s.Hover(s.Background(hoverWashOf())), s.Pressed(s.Background(pressWashOf()), s.Scale(.97)), ui.Animate(colourTransition()))
	b.FocusRing(true)
	return b.Children(func() {
		ui.Icon(icon(name)).Style(s.Width(size), s.Height(size))
		ui.Text(label).Style(s.FontSize(size), s.SingleLine(true))
	})
}

// agentMark draws an agent's mark at a size: its vendor's colours when the window
// knows the agent, and a single-ink drawing when it does not.
//
// A vendor's mark is a logo, and a logo in one colour is a different logo. The
// line set stays single-ink because those drawings are roost's own and belong to
// the interface; an agent's mark belongs to the agent, and the reason to draw it
// at all is that a person recognises it. What is shared is the size and the box,
// which is what makes a row of them look like one row.
func agentMark(agent string, size float32) ui.Element {
	name, known := agentIcon(agent)
	if !known {
		return ui.Icon(icon(name)).Style(s.Width(size), s.Height(size), s.TextColor(s.Transparent))
	}
	return ui.Image(icon(name)).Style(s.Width(size), s.Height(size), s.NoShrink(true))
}
