package app

import (
	"strings"
	"time"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// The number of recent prompts the history button offers.
//
// Six is the default because it is what fits above a composer without the list
// becoming a panel. A person may ask for three to fifteen in Settings: three is the
// fewest that still says something about a habit, and fifteen the most that fits
// above an editor on a laptop before the list is taller than the conversation it
// hangs over.
const (
	promptHistoryLimit    = 6
	promptHistoryLimitMin = 3
	promptHistoryLimitMax = 15
)

// historyLimitOf is how many prompts the list offers for a stored setting: clamped
// to the ends the Settings control itself offers, or six when it was never set.
func historyLimitOf(n int) int {
	if n <= 0 {
		return promptHistoryLimit
	}
	return min(max(n, promptHistoryLimitMin), promptHistoryLimitMax)
}

// historyLinger is how long the list stays open after the pointer has left it.
//
// The button and the list are two boxes with a gap between them, and a pointer
// crossing that gap is over neither for a moment: a list that closed on the first
// frame without a hover could never be reached. It is a time rather than a count of
// frames because a timer is what asks for the frame that closes the list — a count
// of frames waits for a frame nobody asked for, which is how the list used to hang
// on screen after the pointer had gone.
const historyLinger = 160 * time.Millisecond

// historyFold is how long the list takes to fold back into the button, and how
// long the panel stays while the bars lie down: the panel is what holds them, so it
// cannot go before they have.
const historyFold = 140 * time.Millisecond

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
const (
	historyTurn  = 0.9                   // degrees per step
	historyShift = 6                     // DIPs to the right per step, at most
	historyDeal  = 22 * time.Millisecond // how far behind the bar below each one deals
	// historyBarHeight and historyPitch are a bar and one bar plus the gap above
	// it: the pitch is how far each bar has to travel out of the button as the
	// stack deals itself, and the fan's pivot is measured from it.
	historyBarHeight float32 = 30
	historyPitch     float32 = historyBarHeight + Space8
)

// historyList is what the button keeps about its list from frame to frame.
type historyList struct {
	// open is whether the list shows, and dismissed whether the person closed it
	// while the pointer was still on the button: hover opens the list, so without
	// that a click could never mean "not now" while the pointer stayed put.
	open, dismissed bool
	// closing is the list folding back into the button, which takes historyFold
	// and ends with open false at closeAt.
	closing bool
	closeAt time.Time
	// hideAt is when the list goes, once the pointer has left both the button and
	// the bars.
	hideAt time.Time
}

// historyLean is how far each bar sits to the right of the one below it, which is
// what turns the column into a fan.
//
// The room right of the button caps it. The fan is hinged at its bottom bar, so the
// top one is lean×(count−1) further right than the button, and a fan that ran off the
// window would be a list with its top bars cut. In a narrow window the lean goes to
// nothing and the list is a plain column, which is the right answer there.
func historyLean(button ui.Element, c *ui.Context, count int) float32 {
	if count < 2 {
		return 0
	}
	room := float32(0)
	if b := button.Bounds(); b.W > 0 {
		if w, _ := c.Size(); w > 0 {
			room = w - Space16 - (b.X + b.W)
		}
	}
	return max(0, min(historyShift, room/float32(count-1)))
}

// historyPose is where a bar sits in the fan, and where it lifts to under the
// pointer: a Mac dock's tile rises and brightens, and a bar does the same, in the
// direction it already leans.
func historyPose(step int, lean float32, lifted bool) ui.Pose {
	p := ui.Pose{X: lean * float32(step), Rotate: -historyTurn * float32(step)}
	if lifted {
		p.Y, p.Scale = -1, 1.02
	}
	return p
}

// historyFanOrigin puts a bar's transform origin on the button's centre, below the
// list, so the turn each step takes is the swing of a fan around the thing that
// opened it rather than a tilt in place.
//
// The origin is expressed in fractions of the bar's own box, as TransformOrigin
// takes it, so it is the gap under the list plus the bar's own height down to the
// button's centre, over the bar's height.
func historyFanOrigin(step int, buttonSize float32) float32 {
	return 1 + (Space8+buttonSize/2+float32(step)*historyPitch)/historyBarHeight
}

// historyDealt is where a bar starts and historyFolded where it goes: flat, and
// down on the bar nearest the button, which is where the button is. A stack that
// deals itself out of one point is the whole of the dock's motion — the bars appear
// to come out of the button they belong to, one after another, rather than fade into
// a column that was there all along.
func historyDealt(step int) ui.Pose {
	return ui.Pose{Y: historyPitch * float32(step), Fade: .55}
}

func historyFolded(step int) ui.Pose {
	return ui.Pose{Y: historyPitch * float32(step), Fade: 1}
}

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
	for i := len(a.transcript) - 1; i >= 0 && len(newest) < limit; i-- {
		e := a.transcript[i]
		if e.Kind == core.EventMessage && e.Role == core.RoleUser {
			add(e.Text)
		}
	}
	// Collected newest first. The order the list reads in is the person's: the
	// default puts the oldest at the top and the last thing sent at the bottom,
	// nearest the editor it will go into; newest first is the same list with that
	// reversed.
	if !newestFirst {
		for i, j := 0, len(newest)-1; i < j; i, j = i+1, j-1 {
			newest[i], newest[j] = newest[j], newest[i]
		}
	}
	return newest
}

// barLine is a message as one of the composer's bars says it: one line, made of the
// first lines of the message that say something.
//
// A bar is a single short line, and a prompt is often several paragraphs — or a log
// pasted whole, with blank lines and tabs in front of what it says. Newlines and
// tabs inside that line are folded to single spaces, because a tab has no column to
// line up with in a bar and only shows as a ragged gap; blank lines in front are
// skipped, because a bar that took the first of them would show nothing at all.
//
// A line that holds no letter or digit — the "[" a JSON array opens with, the "---"
// above a heading — is kept, but the bar goes on to the next line, so a row says
// what the message is rather than which bracket it starts with.
func barLine(text string, max int) string {
	var words []string
	for _, line := range strings.Split(text, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			words = append(words, fields...)
			if saysSomething(fields) {
				break
			}
		}
	}
	return core.TrimTitle(strings.Join(words, " "), max)
}

// saysSomething reports whether a line holds a letter or a digit, as "[", "{" or
// "---" do not.
func saysSomething(words []string) bool {
	for _, w := range words {
		if strings.IndexFunc(w, func(r rune) bool {
			return unicode.IsLetter(r) || unicode.IsDigit(r)
		}) >= 0 {
			return true
		}
	}
	return false
}

// barTip is a message as a bar's tip says it: one paragraph, cut at a word where it
// stops being about which message this is.
//
// The tip hangs over the list it describes, so it is two or three lines and never a
// page: a prompt pasted from a terminal ran to six lines of a bubble taller than the
// six bars beside it, and a person hovering a bar is asking which prompt it holds,
// not reading it. The whole of it is still a click away — the bar appends it to the
// editor — and this is the one place it is worth cutting.
const barTipLimit = 100

func barTip(text string) string {
	return core.TrimTitle(text, barTipLimit)
}

// promptHistorySummary is one prompt as a history bar: its first line, cut at a
// word. The whole prompt is in the tip, cut where it runs long.
func promptHistorySummary(text string) string {
	return barLine(text, 58)
}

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
func (a *App) composerHistoryButton(c *ui.Context, k core.SessionKey, size float32) {
	history := a.promptHistory(k)
	if len(history) == 0 {
		return
	}
	label := S("composer.history")
	button := ui.ButtonBase(c).Size(size, size).Center().Shrink(0).Radius(RadiusPill).
		Label(label).Tooltip(label).FocusRing(true)
	list := ui.Local(button, "history-list", func() historyList { return historyList{} })
	now := c.Now()
	over := button.Hovered() || button.Pressed()

	// The fold ends when its timer says: the panel is what holds the bars, so it
	// goes once they have landed, not before.
	if list.closing && !now.Before(list.closeAt) {
		list.open, list.closing = false, false
	}
	// A click says which the person wants, and it beats the hover: the pointer is
	// on the button either way, so only a click can mean "not now". The list then
	// stays shut while the pointer stays there, which is what makes the second
	// click feel like it closed something rather than like a hover that flickered.
	if button.Clicked() {
		if list.open {
			list.dismissed = true
			a.closeHistory(c, list)
		} else {
			list.dismissed, list.open = false, true
			c.Invalidate()
		}
	}
	if !over {
		list.dismissed = false
	}
	if over && !list.open && !list.dismissed && !list.closing {
		list.open = true
		c.Invalidate()
	}
	switch {
	case list.open:
		button.Material(a.pal.controlGlassPressed())
	case over:
		button.Material(a.pal.controlGlassHover())
	}
	button.Expanded(list.open).HasPopup(ui.PopupListBox)
	if button.FocusVisible() {
		button.FocusRing(true)
	}
	button.Children(func() {
		ui.Icon(c, icon("history")).Size(15, 15).TextColor(a.pal.Text2)
	})

	inside := over && !list.dismissed
	pop := ui.PopoverBase(c, button, &list.open, func(panel ui.Element) {
		w, _ := c.Size()
		// The panel is a bare column: no background, no border, no shadow. What a
		// person sees is the bars, and a panel behind them would be a dialog with
		// cards in it.
		//
		// Its bottom-right corner sits on the button's top-right corner, so the
		// nearest bar is directly above the button and lines up with it; the fan
		// then leans away to the right from there.
		stack := panel.AttachTo(button, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(Space8).
			Width(min(320, w-2*Space16)).Gap(Space8)
		lean := historyLean(button, c, len(history))
		stack.Children(func() {
			for i, prompt := range history {
				// The bar nearest the button is the last row of the list — the
				// last prompt sent, unless the person reads them newest first.
				a.promptHistoryRow(c, k, prompt, len(history)-1-i, lean, size, list)
			}
		})
		inside = inside || panel.Hovered()
	})
	if list.closing && !list.dismissed && over {
		// The pointer came back while the bars were folding: they go out again
		// rather than finish a fold nobody asked for and pop open after it.
		list.closing = false
		c.Invalidate()
	}
	if pop.Dismissed() {
		// A press outside or Escape: the panel is gone already, so the fold is put
		// back for its own duration — the bars lie down into the button instead of
		// the list vanishing on the frame the person clicked away.
		list.dismissed = true
		if !c.Preferences().ReduceMotion {
			list.open, list.closing = true, true
			list.closeAt, list.hideAt = now.Add(historyFold), time.Time{}
			c.After(historyFold)
			c.Invalidate()
		}
	}
	switch {
	case !list.open, inside:
		list.hideAt = time.Time{}
	case list.closing:
		// The fold has its own end; the pointer leaving does not shorten it.
	case list.hideAt.IsZero():
		list.hideAt = now.Add(historyLinger)
		c.After(historyLinger)
	case now.Before(list.hideAt):
		c.After(list.hideAt.Sub(now))
	default:
		a.closeHistory(c, list)
	}
}

// closeHistory folds the bars back into the button and then takes the list away.
//
// The fold is the fan's own motion played backwards: the bars lie down on the
// button one after another, and the panel goes once the last of them has landed.
// Without it the list vanished on the frame the pointer left, which is what made a
// list of six bars read as a flicker.
func (a *App) closeHistory(c *ui.Context, list *historyList) {
	if list.closing {
		return
	}
	if c.Preferences().ReduceMotion {
		list.open, list.closing, list.hideAt = false, false, time.Time{}
		c.Invalidate()
		return
	}
	list.closing, list.hideAt = true, time.Time{}
	list.closeAt = c.Now().Add(historyFold)
	c.After(historyFold)
}

// promptHistoryRow is one prompt as a bar of glass.
//
// It is its own surface rather than a row in a panel, and it reacts on hover the
// way a Mac dock's tile does: it lifts a little and its glass brightens, so the
// pointer always has an answer to where it is. The lift is a pose, which the
// toolkit draws without rebuilding the view, so six bars can all follow the pointer
// without the transcript behind them being laid out again.
func (a *App) promptHistoryRow(c *ui.Context, k core.SessionKey, prompt string, step int, lean, size float32, list *historyList) {
	row := ui.Row(c).Key(prompt).FillWidth().Height(historyBarHeight).Padding(0, Space12).Gap(Space8).
		AlignItems(ui.Center).Radius(RadiusCard).TransformOrigin(.5, historyFanOrigin(step, size)).
		Focusable().Role(ui.RoleButton).
		Label(S("composer.historyUse") + ": " + prompt).Tooltip(barTip(prompt))
	hovered := row.Hovered() && !list.closing
	material := a.pal.historyGlass()
	if hovered {
		material = a.pal.historyGlassHover()
	}
	row.Material(material).Shadow(0, 2, Space8, 0, a.pal.Shadow.Alpha(.16))
	if row.FocusVisible() {
		row.FocusRing(true)
	}
	// The bars deal out of the button one after another: each starts flat and low
	// on it, and goes to its place in the fan a step behind the bar below it. The
	// delay is spent once — a hover that arrived later must not wait for it again.
	type fanState struct{ dealt, fanned bool }
	fan := ui.Local(row, "fan", func() fanState { return fanState{} })
	switch {
	case list.closing:
		row.AnimatePose(historyFolded(step), ui.Animation{Duration: historyFold})
	case !fan.dealt:
		fan.dealt = true
		row.AnimatePose(historyDealt(step), ui.Animation{Duration: MotionQuick})
		c.Invalidate()
	case !fan.fanned:
		fan.fanned = true
		row.AnimatePose(historyPose(step, lean, hovered),
			ui.Animation{Duration: MotionQuick, Delay: time.Duration(step) * historyDeal})
	default:
		row.AnimatePose(historyPose(step, lean, hovered), ui.Animation{Duration: MotionQuick})
	}
	row.Children(func() {
		ui.Text(c, promptHistorySummary(prompt)).FontSize(FontBodySm).
			TextColor(a.pal.Text).MaxLines(1).Shrink(1).MinWidth(0)
	})
	if row.Clicked() {
		a.appendComposer(prompt)
		a.closeHistory(c, list)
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
