package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"strings"
	"time"
	"unicode"
)

const (
	promptHistoryLimit    = 6
	promptHistoryLimitMin = 3
	promptHistoryLimitMax = 15
)

func historyLimitOf(n int) int {
	if n <= 0 {
		return promptHistoryLimit
	}
	return min(max(n, promptHistoryLimitMin), promptHistoryLimitMax)
}

const historyLinger = 160 * time.Millisecond
const historyFold = 140 * time.Millisecond
const (
	historyTurn              = 0.9
	historyShift             = 6
	historyDeal              = 22 * time.Millisecond
	historyBarHeight float32 = 30
	historyPitch     float32 = historyBarHeight + Space8
)

type historyList struct {
	open, dismissed bool
	closing         bool
	closeAt         time.Time
	hideAt          time.Time
}

func historyLean(button ui.Element, count int) float32 {
	c := ui.Current()
	if count < 2 {
		return 0
	}
	room := float32(0)
	if b := button.Bounds(); b.W > 0 {
		if w, _ := windowSize(c); w > 0 {
			room = w - Space16 - (b.X + b.W)
		}
	}
	return max(0, min(historyShift, room/float32(count-1)))
}
func historyPose(step int, lean float32, lifted bool) s.Transform {
	p := s.Transform{X: lean * float32(step), Rotate: -historyTurn * float32(step)}
	if lifted {
		p.Y, p.Scale = -1, 1.02
	}
	return p
}
func historyFanOrigin(step int, buttonSize float32) float32 {
	return 1 + (Space8+buttonSize/2+float32(step)*historyPitch)/historyBarHeight
}
func historyDealt(step int) s.Transform {
	return s.Transform{Y: historyPitch * float32(step)}
}
func historyFolded(step int) s.Transform {
	return s.Transform{Y: historyPitch * float32(step)}
}
func (a *App) promptHistory(k core.SessionKey) []string { // The number of recent prompts the history button offers.
	//
	// Six is the default because it is what fits above a composer without the list
	// becoming a panel. A person may ask for three to fifteen in Settings: three is the
	// fewest that still says something about a habit, and fifteen the most that fits
	// above an editor on a laptop before the list is taller than the conversation it
	// hangs over.
	// historyLimitOf is how many prompts the list offers for a stored setting: clamped
	// to the ends the Settings control itself offers, or six when it was never set.
	// historyLinger is how long the list stays open after the pointer has left it.
	//
	// The button and the list are two boxes with a gap between them, and a pointer
	// crossing that gap is over neither for a moment: a list that closed on the first
	// frame without a hover could never be reached. It is a time rather than a count of
	// frames because a timer is what asks for the frame that closes the list — a count
	// of frames waits for a frame nobody asked for, which is how the list used to hang
	// on screen after the pointer had gone.
	// historyFold is how long the list takes to fold back into the button, and how
	// long the panel stays while the bars lie down: the panel is what holds them, so it
	// cannot go before they have.
	// The fan the bars open in.
	//
	// A bar is a step further from the button than the one below it, and each step
	// turns it a little and moves it a little to the right, so the list opens like a
	// hand of cards dealt upward and to the right rather than as a column of rows. The
	// nearest bar — the last prompt sent — lies flat, which is what ties the fan to the
	// button it came out of.
	//
	// The turn is small on purpose: a bar is as wide as the list, and a degree per step
	// lifts its far end further than the gap between two bars, so the bars would cross
	// instead of fanning.
	// degrees per step
	// DIPs to the right per step, at most
	// how far behind the bar below each one deals
	// historyBarHeight and historyPitch are a bar and one bar plus the gap above
	// it: the pitch is how far each bar has to travel out of the button as the
	// stack deals itself, and the fan's pivot is measured from it.
	// historyList is what the button keeps about its list from frame to frame.
	// open is whether the list shows, and dismissed whether the person closed it
	// while the pointer was still on the button: hover opens the list, so without
	// that a click could never mean "not now" while the pointer stayed put.
	// closing is the list folding back into the button, which takes historyFold
	// and ends with open false at closeAt.
	// hideAt is when the list goes, once the pointer has left both the button and
	// the bars.
	// historyLean is how far each bar sits to the right of the one below it, which is
	// what turns the column into a fan.
	//
	// The room right of the button caps it. The fan is hinged at its bottom bar, so the
	// top one is lean×(count−1) further right than the button, and a fan that ran off the
	// window would be a list with its top bars cut. In a narrow window the lean goes to
	// nothing and the list is a plain column, which is the right answer there.
	// historyPose is where a bar sits in the fan, and where it lifts to under the
	// pointer: a Mac dock's tile rises and brightens, and a bar does the same, in the
	// direction it already leans.
	// historyFanOrigin puts a bar's transform origin on the button's centre, below the
	// list, so the turn each step takes is the swing of a fan around the thing that
	// opened it rather than a tilt in place.
	//
	// The origin is expressed in fractions of the bar's own box, as TransformOrigin
	// takes it, so it is the gap under the list plus the bar's own height down to the
	// button's centre, over the bar's height.
	// historyDealt is where a bar starts and historyFolded where it goes: flat, and
	// down on the bar nearest the button, which is where the button is. A stack that
	// deals itself out of one point is the whole of the dock's motion — the bars appear
	// to come out of the button they belong to, one after another, rather than fade into
	// a column that was there all along.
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
	// Collected newest first. The order the list reads in is the person's: the
	// default puts the oldest at the top and the last thing sent at the bottom,
	// nearest the editor it will go into; newest first is the same list with that
	// reversed.
	// barLine is a message as one of the composer's bars says it: one line of its
	// first words, cut at a word.
	//
	// A bar is one short line, and a message is often several paragraphs or a pasted
	// log. So the control characters that would break the line — newlines, tabs, and
	// the rest of the invisibles a terminal or an editor leaves in a paste — are folded
	// into single spaces, and what is left is the beginning of the message, cut where
	// the bar ends. Nothing else about it is interpreted: a JSON prompt reads "[ { \"a\":
	// 1" like the text it is.
	// barPlain folds the control characters out of a message: the newlines, tabs and
	// invisibles a paste leaves behind become single spaces, so what comes out is one
	// paragraph of the message's own words.
	// barTip is a message as a bar's tip says it: one paragraph, cut at a word where it
	// stops being about which message this is.
	//
	// The tip hangs over the list it describes, so it is two or three lines and never a
	// page: a prompt pasted from a terminal ran to six lines of a bubble taller than the
	// six bars beside it, and a person hovering a bar is asking which prompt it holds,
	// not reading it. The whole of it is still a click away — the bar appends it to the
	// editor — and this is the one place it is worth cutting.
	// promptHistorySummary is one prompt as a history bar: its first line, cut at a
	// word. The whole prompt is in the tip, cut where it runs long.
	// composerHistoryButton is the history button on the composer's footer, with the
	// list it opens on hover.
	//
	// The list comes up out of the button and is read top to bottom, oldest first by
	// default, with the last prompt sent as the bottom bar nearest the editor it goes
	// into; a person may turn that around in Settings. It has no panel behind it: each
	// prompt is its own bar of glass, so the conversation stays visible between the
	// bars and the list reads as a stack of things rather than a dialog about them.
	//
	// It is the button's list in where it is as well as in what it holds: the bars are
	// lined up with the button's right edge and the fan is hinged on the bottom bar, so
	// the stack deals out of the button's top. A list that hovered anywhere else on the
	// window would be a list that merely appeared at the same time.
	//
	// A click appends. A person with half a sentence typed is reaching for the rest of
	// it, and a list that replaced what they had written would throw away the words
	// they were in the middle of.
	// The bar nearest the button is the last row of the list — the
	// last prompt sent, unless the person reads them newest first.
	// promptHistoryRow is one prompt as a bar of glass.
	// appendComposer adds a prompt to the end of what is typed, rather than replacing
	// it: a person with half a sentence in the editor is reaching for the rest of it.

	stored := a.settings.Get()
	limit, newestFirst := historyLimitOf(stored.HistoryLimit), stored.HistoryNewestFirst
	var newest []string
	seen := map[string]bool{}
	add := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" || seen[text] || len(newest) >= limit {
			return
		}
		seen[text] = true
		newest = append(newest, text)
	}
	if sent := a.sent[k]; sent != nil {
		add(sent.Text)
	}
	if st := a.local.Get(k); st.LastSent != "" {
		add(st.LastSent)
	}
	for i := len(a.transcript.Peek()) - 1; i >= 0 && len(newest) < limit; i-- {
		e := a.transcript.Peek()[i]
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			add(e.Text)
		}
	}
	if !newestFirst {
		for i, j := 0, len(newest)-1; i < j; i, j = i+1, j-1 {
			newest[i], newest[j] = newest[j], newest[i]
		}
	}
	return newest
}
func barLine(text string, max int) string {
	return core.TrimTitle(barPlain(text), max)
}
func barPlain(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, text)
}

const barTipLimit = 100

func barTip(text string) string {
	return core.TrimTitle(barPlain(text), barTipLimit)
}
func promptHistorySummary(text string) string {
	return barLine(text, 58)
}
func (a *App) composerHistoryButton(k core.SessionKey, size float32) {
	c := ui.Current()
	history := a.promptHistory(k)
	if len(history) == 0 {
		return
	}
	label := S("composer.history")
	button := ui.ButtonBase().Style(s.Width(size), s.Height(size), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Radius(RadiusPill), s.Pressed(s.Scale(.94)), ui.Animate(colourTransition())).Label(label).Tooltip(label).FocusRing(true)
	open := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	inside := ui.NewSignal(false)
	// A phone has no hover: the list opens on a tap and closes on a choice or
	// a press outside it. On desktop the pointer opens it as before.
	if !a.phone() {
		button.OnHover(func(in bool) {
			hovered.Set(in)
			if in {
				open.Set(true)
			}
		})
	}
	button.OnClick(func() {
		open.Set(!open.Peek())
	})
	button.Expanded(open).HasPopup(ui.PopupListBox)
	button.Children(func() {
		ui.Icon(icon("history")).Style(s.Width(15), s.Height(15), s.TextColor(a.pal.Text2))
	})
	ui.PopoverBase(button, open, func(panel ui.Element) {
		w, _ := windowSize(ui.Current())
		if a.phone() {
			// The fan of glass bars is a pointer's toy; a finger gets a plain
			// column of rows, full width, each a thumb target.
			panel.Style(s.Gap(Space4), s.Width(min(float32(420), w-2*Space16)), s.Padding(Space8), s.Radius(RadiusPanel), s.Margin(0, 0, Space8, 0))
			a.popoverSurface(panel)
			panel.Children(func() {
				for i := len(history) - 1; i >= 0; i-- {
					prompt := history[i]
					row := ui.Row().Style(s.Width(s.Fill), s.MinHeight(TouchTarget), s.Padding(Space4, Space12), s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusControl), s.Hover(s.Background(a.pal.hoverWash())), ui.Animate(colourTransition())).Focusable().Role(ui.RoleButton).Label(S("composer.historyUse") + ": " + prompt)
					row.Children(func() {
						ui.Text(promptHistorySummary(prompt)).Style(s.FontSize(FontBodySm), s.TextColor(a.pal.Text), s.MaxLines(1), s.Shrink(1), s.MinWidth(0), s.Ellipsis("…"))
					})
					row.OnClick(func() {
						a.appendComposer(prompt)
						open.Set(false)
						a.refresh()
					})
				}
			})
			return
		}
		panel.Style(s.Gap(Space8), s.Width(min(320, w-2*Space16)), s.Margin(0, 0, Space8, 0))
		panel.OnHover(func(in bool) {
			inside.Set(in)
			if in {
				open.Set(true)
			}
		})
		lean := historyLean(button, len(history))
		panel.Children(func() {
			for i, prompt := range history {
				a.promptHistoryRow(k, prompt, len(history)-1-i, lean, size, open)
			}
		})
	}, ui.Placement{Side: ui.SideTop, Align: s.End, Offset: Space8})
	if a.phone() {
		// The desktop list closes when the pointer leaves it; a phone has no
		// pointer resting on it, so the tap alone decides when it closes.
		return
	}
	closeTimer := newLocal(func() func() { return func() {} })
	ui.Watch(func() bool {
		return hovered.Get() || inside.Get()
	}, func(over, _ bool) {
		(*closeTimer)()
		if over {
			return
		}
		*closeTimer = c.After(historyLinger, func() {
			if !hovered.Peek() && !inside.Peek() {
				open.Set(false)
			}
		})
	})
}
func (a *App) promptHistoryRow(k core.SessionKey, prompt string, step int, lean, size float32, open *ui.Signal[bool]) {
	hovered := ui.NewSignal(false)
	row := ui.Row().Key(prompt).Style(s.Width(s.Fill), s.Height(historyBarHeight), s.Padding(0, Space12), s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusCard),
		s.Origin(.5, historyFanOrigin(step, size)),
		s.Pose(historyPose(step, lean, false)),
		s.Hover(s.Pose(historyPose(step, lean, true))),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: MotionQuick, Delay: time.Duration(step) * historyDeal}, Pose: true, Colors: true}),
		s.Enter(s.Pose(historyDealt(step)))).
		Focusable().Role(ui.RoleButton).Label(S("composer.historyUse") + ": " + prompt).Tooltip(barTip(prompt))
	row.OnHover(hovered.Set)
	row.MaterialFunc(func() ui.Material {
		if hovered.Get() {
			return a.pal.historyGlassHover()
		}
		return a.pal.historyGlass()
	})
	row.Style(s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: Space8, Spread: 0, Color: a.pal.Shadow.Alpha(.16)}))
	row.FocusRing(true)
	row.Children(func() {
		ui.Text(promptHistorySummary(prompt)).Style(s.FontSize(FontBodySm), s.TextColor(a.pal.Text), s.MaxLines(1), s.Shrink(1), s.MinWidth(0))
	})
	row.OnClick(func() {
		a.appendComposer(prompt)
		open.Set(false)
		a.refresh()
	})
}
func (a *App) appendComposer(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if strings.TrimSpace(a.composer.Get()) == "" {
		a.composer.Set(text)
	} else {
		a.composer.Set(strings.TrimRight(a.composer.Get(), " \t\n") + "\n\n" + text)
	}
	a.saveDraft()
}
