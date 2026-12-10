package app

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// promptHistoryLimit is how many recent prompts the history button offers.
//
// Six is what fits above a composer without the list becoming a panel: a person
// looking for "that thing I asked earlier" is looking for something recent, and a
// list long enough to need its own scrollbar is a different feature.
const promptHistoryLimit = 6

// promptHistory is the prompts this conversation has been sent, newest first.
//
// It is read from the transcript rather than kept in a second store: the runtime
// already has every prompt, the transcript is what this window shows, and a copy
// would be a second answer to the same question that could disagree with the first.
// The window's own last send is folded in because a prompt sent a second ago is
// not in the transcript yet, and that is exactly the one a person wants back.
//
// Consecutive duplicates collapse: sending the same prompt twice is one entry in
// the list a person reads, not two identical rows.
func (a *App) promptHistory(k core.SessionKey) []string {
	var out []string
	seen := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] || len(out) >= promptHistoryLimit {
			return
		}
		seen[text] = true
		out = append(out, text)
	}
	if a.sent != nil && a.selected == k {
		add(a.sent.Text)
	}
	if st := a.local.Get(k); st.LastSent != "" {
		add(st.LastSent)
	}
	for i := len(a.transcript) - 1; i >= 0 && len(out) < promptHistoryLimit; i-- {
		e := a.transcript[i]
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			add(e.Text)
		}
	}
	return out
}

// promptHistorySummary is one prompt as a list row: its first line, cut at a word,
// with the whole text in the tooltip.
//
// A prompt is often several paragraphs, and a list row is one line. Cutting at the
// first newline keeps the part that says what the prompt was about, which is what
// a person is scanning for; cutting at a word keeps it from ending mid-word.
func promptHistorySummary(text string) string {
	line := text
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	line = strings.Join(strings.Fields(line), " ")
	return core.TrimTitle(line, 58)
}

// composerHistoryButton is the history button on the composer's footer, with the
// list it opens on hover.
//
// The list stacks upward out of the button, as a phone's action sheet does, because
// the composer is at the bottom of the window and the space above it is the
// conversation. It is drawn as a column of glass rows rather than a menu: each row
// is a prompt, they are read as one stack, and a menu's separators would make six
// prompts look like six commands.
//
// A click appends. A person with half a sentence typed is reaching for the rest of
// it, and a list that replaced what they had written would throw away the words
// they were in the middle of.
func (a *App) composerHistoryButton(c *ui.Context, k core.SessionKey, size float32) {
	history := a.promptHistory(k)
	if len(history) == 0 {
		return
	}
	label := S("composer.history")
	button := ui.ButtonBase(c).Size(size, size).Center().Shrink(0).Radius(RadiusPill).
		Label(label).Tooltip(label).FocusRing(true)
	if button.Hovered() || button.Pressed() {
		button.Material(a.pal.controlGlassHover())
	}
	if button.FocusVisible() {
		button.FocusRing(true)
	}
	button.Children(func() {
		ui.Icon(c, icon("history")).Size(15, 15).TextColor(a.pal.Text2)
	})
	// The list shows while the pointer is over the button or over the list, and
	// hides when it leaves both. A hover that ended the moment the pointer left
	// the button could never be clicked, and one that ended on leaving the list
	// would close under the pointer as it travelled.
	shown := ui.Local(button, "history-open", func() bool { return false })
	if button.Hovered() || button.Pressed() {
		*shown = true
	}
	pop := ui.PopoverBase(c, button, shown, func(panel ui.Element) {
		panelW, _ := c.Size()
		stack := panel.AttachTo(button, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(Space8).
			Width(min(340, panelW-2*Space16))
		a.floatingSurface(stack.Radius(RadiusPanel).Padding(Space4), a.pal.glassSurface(.82, .76))
		// The list rises out of the button and sinks back into it. A Transition
		// rather than a hand-rolled pose: it is the same motion on the way in and on
		// the way out, it reverses from wherever it had got to, and it already
		// holds still while the desktop asks for less motion.
		stack.Transition(ui.ElementTransition{
			Duration: motion(c, MotionQuick),
			// It arrives from below its own place, small and transparent, and
			// leaves the same way: the stack is being pulled out of the button
			// and pushed back into it, not merely appearing.
			Enter: &ui.Motion{Y: 10, Scale: .97, Opacity: 0},
			Exit:  &ui.Motion{Y: 8, Scale: .98, Opacity: 0},
		})
		stack.Children(func() {
			for i, prompt := range history {
				row := ui.Row(c).FillWidth().Padding(Space8, Space12).Gap(Space8).AlignItems(ui.Center).
					Radius(RadiusControl).Focusable().Role(ui.RoleButton).
					Label(S("composer.historyUse") + ": " + prompt).Tooltip(prompt)
				if row.Hovered() {
					row.Background(a.pal.hoverWash())
				}
				if row.FocusVisible() {
					row.FocusRing(true)
				}
				row.Children(func() {
					// The most recent prompt carries a dot: it is the one a person
					// usually wants, and the one whose absence from the transcript
					// would otherwise be invisible.
					if i == 0 {
						ui.Box(c).Size(4, 4).Radius(RadiusPill).Background(a.pal.AccentText).Shrink(0)
					}
					ui.Text(c, promptHistorySummary(prompt)).FontSize(12).
						TextColor(a.pal.Text2).MaxLines(1).Shrink(1).MinWidth(0)
				})
				if row.Clicked() {
					a.appendComposer(prompt)
					*shown = false
					a.refresh()
				}
			}
		})
	})
	if pop.Dismissed() {
		*shown = false
	}
	if !button.Hovered() && !pop.Hovered() {
		*shown = false
	}
}

// appendComposer adds a prompt to the end of what is typed, rather than replacing
// it: a person with half a sentence in the editor is reaching for the rest of it.
func (a *App) appendComposer(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if strings.TrimSpace(a.composer) == "" {
		a.composer = text
	} else {
		a.composer = strings.TrimRight(a.composer, " \t\n") + "\n\n" + text
	}
	a.saveDraft()
}
