package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// promptHistoryLimit is how many recent prompts the history button offers.
//
// Six is what fits above a composer without the list becoming a panel: a person
// looking for "that thing I asked earlier" is looking for something recent, and a
// list long enough to need its own scrollbar is a different feature.
const promptHistoryLimit = 6

// historyLingerFrames is how long the list stays open after the pointer leaves it.
//
// The button and the list are two boxes with a gap between them, and a pointer
// crossing that gap is over neither: a list that closed on the first frame without
// a hover could never be reached. It is counted in frames rather than milliseconds
// because it exists to bridge a distance, and a distance is crossed in a frame or
// two — the alternative is a timer the view has to schedule and cancel, for a
// pause shorter than a person can perceive.
const historyLingerFrames = 6

// promptHistory is the prompts this conversation has been sent, oldest first.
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
	var newest []string
	seen := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] || len(newest) >= promptHistoryLimit {
			return
		}
		seen[text] = true
		newest = append(newest, text)
	}
	if a.sent != nil && a.selected == k {
		add(a.sent.Text)
	}
	if st := a.local.Get(k); st.LastSent != "" {
		add(st.LastSent)
	}
	for i := len(a.transcript) - 1; i >= 0 && len(newest) < promptHistoryLimit; i-- {
		e := a.transcript[i]
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			add(e.Text)
		}
	}
	// The list is read top to bottom, so the oldest is at the top and the last
	// thing sent is the bottom row, nearest the editor it will go into.
	for i, j := 0, len(newest)-1; i < j; i, j = i+1, j-1 {
		newest[i], newest[j] = newest[j], newest[i]
	}
	return newest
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
// The list comes down out of the button and is read top to bottom, oldest first,
// with the last prompt sent as the bottom row nearest the editor it goes into. It
// has no panel behind it: each prompt is its own bar of glass, so the conversation
// stays visible between the rows and the list reads as a stack of things rather
// than a dialog about them. The bars fan open one after another, as a stack of
// cards dropped on a table, and close back into the button the same way.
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

	// The list stays open while the pointer is over the button, over the list, or
	// crossing the gap between them. That gap is the whole difficulty: the button
	// is one box and the list another, and a pointer moving from one to the other
	// is over neither for a frame or two. A linger counted in frames bridges it —
	// it cannot outlive a pointer that has genuinely left, because six frames is
	// less than a tenth of a second.
	shown := ui.Local(button, "history-open", func() bool { return false })
	linger := ui.Local(button, "history-linger", func() int { return 0 })
	over := button.Hovered() || button.Pressed()
	pop := ui.PopoverBase(c, button, shown, func(panel ui.Element) {
		panelW, _ := c.Size()
		// The panel is a bare column: no background, no border, no shadow. What a
		// person sees is the bars, and a panel behind them would be a dialog with
		// cards in it.
		stack := panel.AttachTo(button, ui.AnchorTopStart, ui.AnchorBottomEnd).MarginBottom(Space4).
			Width(min(320, panelW-2*Space16)).Gap(Space4)
		// The bars come down out of the button one after another, so the list
		// unfolds rather than appearing: each row's own Transition carries the
		// delay, and its Enter is a short fall from the row above.
		stack.Children(func() {
			for i, prompt := range history {
				a.promptHistoryRow(c, k, prompt, i, len(history), shown)
			}
		})
		over = over || panel.Hovered()
	})
	if over {
		*shown, *linger = true, historyLingerFrames
	} else if *linger > 0 {
		*linger--
	} else {
		*shown = false
	}
	if pop.Dismissed() {
		*shown, *linger = false, 0
	}
}

// promptHistoryRow is one prompt as a bar of glass.
//
// It is its own surface rather than a row in a panel, and it reacts on hover the
// way a Mac dock's tile does: it lifts a little and its glass brightens, so the
// pointer always has an answer to where it is. The lift is a pose, which the
// toolkit draws without rebuilding the view, so six bars can all follow the pointer
// without the transcript behind them being laid out again.
func (a *App) promptHistoryRow(c *ui.Context, k core.SessionKey, prompt string, i, total int, shown *bool) {
	row := ui.Row(c).FillWidth().Height(30).Padding(0, Space12).Gap(Space8).AlignItems(ui.Center).
		Radius(RadiusControl).Focusable().Role(ui.RoleButton).
		Label(S("composer.historyUse") + ": " + prompt).Tooltip(prompt)
	// A row opens from just under the one above it, so the stack reads as one
	// thing falling into place.
	row.Transition(ui.ElementTransition{
		Duration: 200 * time.Millisecond,
		Enter:    &ui.Motion{Y: -6, Opacity: 0},
		Exit:     &ui.Motion{Y: -4, Opacity: 0},
	})
	if hovered := row.Hovered(); hovered {
		row.AnimatePose(ui.Pose{Scale: 1.02}, ui.Snappy)
	}
	row.Material(a.pal.glassSurface(.82, .76)).Shadow(0, 2, Space8, 0, a.pal.Shadow.Alpha(.14))
	if row.FocusVisible() {
		row.FocusRing(true)
	}
	row.Children(func() {
		ui.Text(c, promptHistorySummary(prompt)).FontSize(12).
			TextColor(a.pal.Text).MaxLines(1).Shrink(1).MinWidth(0)
	})
	if row.Clicked() {
		a.appendComposer(prompt)
		*shown = false
		a.refresh()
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
