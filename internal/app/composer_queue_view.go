package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// composerQueue draws the messages waiting for the running turn to end.
//
// They are bars of glass above the editor rather than rows in the transcript,
// because they have not happened: the transcript is what the agent said and the person
// sent, and a queued message is neither yet. Above the editor is where a person's own
// pending words belong — it is the same place they were typed, one line higher.
//
// The stack grows upward and is drawn newest-last, so the bar nearest the editor is the
// one that will go out last. That is the order they were pressed in, and the order a
// person reads their own intentions back in.
//
// Each bar is narrow: the message's first line, cut, with the whole text in the
// tooltip. A queue is a reminder of what is coming, not a second transcript.
func (a *App) composerQueue(c *ui.Context, k core.SessionKey) {
	queue := a.queuedOf(k)
	if len(queue) == 0 {
		return
	}
	ui.Column(c).Key("composer-queue").Gap(Space4).Children(func() {
		for i, msg := range queue {
			a.composerQueueBar(c, k, msg, i, len(queue))
		}
	})
}

// composerQueueBar is one waiting message.
//
// It lifts and brightens under the pointer, and it can be taken back: a message that
// has not been sent is a message a person may change their mind about, and the only
// way to change it before it goes is to take it out.
func (a *App) composerQueueBar(c *ui.Context, k core.SessionKey, msg queuedMessage, index, total int) {
	label := S("queue.waiting")
	bar := ui.Row(c).Key(fmt.Sprintf("queue-%d", index)).FillWidth().Height(26).
		Padding(0, Space8).Gap(Space8).AlignItems(ui.Center).Radius(RadiusControl).
		Material(a.pal.queueGlass()).Role(ui.RoleButton).Focusable().
		Label(label + ": " + msg.text).Tooltip(msg.text + "\n\n" + label)
	if bar.Hovered() || bar.FocusVisible() {
		bar.Material(a.pal.queueGlassHover())
	}
	if bar.FocusVisible() {
		bar.FocusRing(true)
	}
	bar.Children(func() {
		// A short rule on the left says "not yet": it is the same accent the
		// transcript uses for the live edge, at the size of a mark.
		ui.Box(c).Width(2).Height(12).Radius(RadiusPill).
			Background(a.pal.AccentText.Alpha(.55)).Shrink(0)
		ui.Text(c, firstLine(msg.text)).FontSize(FontLabel).TextColor(a.pal.Text2).
			MaxLines(1).Shrink(1).MinWidth(0)
		ui.Spacer(c)
		// The age is the one thing that says this is still waiting rather than
		// arriving: a bar that never changed would look like a message stuck at the
		// top of a conversation.
		ui.Text(c, view.Ago(msg.at, time.Now())).FontSize(11).TextColor(a.pal.Text3).
			MaxLines(1).Shrink(0)
		take := bareIconSquare(c, "close", S("queue.take"), 20)
		take.Tooltip(S("queue.take"))
		if take.Clicked() {
			a.takeQueuedMessage(k, index)
		}
	})
}

// takeQueuedMessage puts a waiting message back in the editor.
//
// Back, not gone: the person wrote it, and taking it out of the queue is how they get
// to change it. A queue entry that vanished on a press would be a delete button wearing
// an undo's clothes.
func (a *App) takeQueuedMessage(k core.SessionKey, index int) {
	queue := a.queuedOf(k)
	if index < 0 || index >= len(queue) {
		return
	}
	text := queue[index].text
	a.dropQueued(k, index)
	// The editor takes it back, above whatever is already typed: the person may have
	// started the next message while this one waited.
	if a.hasSel && a.selected == k {
		if a.composer == "" {
			a.composer = text
		} else {
			a.composer = text + "\n\n" + a.composer
		}
		a.saveDraft()
	}
}

// firstLine is a message as one bar's worth: its first line, cut at a word.
func firstLine(text string) string {
	line := text
	for i, r := range line {
		if r == '\n' {
			line = line[:i]
			break
		}
	}
	return core.TrimTitle(line, 72)
}
