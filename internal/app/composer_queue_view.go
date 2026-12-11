package app

import (
	"fmt"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"time"
)

func (a *App) composerQueue(k core.SessionKey) {
	queue := a.queuedOf(k)
	if len(queue) == 0 {
		return
	}
	ui.Column().Key("composer-queue").Style(s.Gap(Space4)).Children(func() {
		for i, msg := range // composerQueue draws the messages waiting for the running turn to end.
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
		// composerQueueBar is one waiting message.
		//
		// It lifts and brightens under the pointer, and it can be taken back: a message that
		// has not been sent is a message a person may change their mind about, and the only
		// way to change it before it goes is to take it out.
		// The bar is a group, not a button: it holds two controls, and a button inside a
		// button is one thing a pointer cannot press and assistive technology cannot
		// describe. What the bar says is its own accessible name; what a person does with
		// it is on the controls at its end.
		// A short rule on the left says "not yet": it is the same accent the
		// transcript uses for the live edge, at the size of a mark.
		// TODO(mygo 1.0): .Background(a.pal.AccentText.Alpha(.55)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// The age is the one thing that says this is still waiting rather than
		// arriving: a bar that never changed would look like a message stuck at the
		// top of a conversation.
		// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		// Sending it now is the person overriding this window's judgement about
		// when the runtime is ready. They may know something it does not — that the
		// agent takes prompts mid-turn, that the turn is already finishing — and a
		// queue nobody can push is a queue that thinks it knows better.
		// takeQueuedMessage puts a waiting message back in the editor.
		//
		// Back, not gone: the person wrote it, and taking it out of the queue is how they get
		// to change it. A queue entry that vanished on a press would be a delete button wearing
		// an undo's clothes.
		// The editor takes it back, above whatever is already typed: the person may have
		// started the next message while this one waited.
		// firstLine is a message as one bar's worth: its first line, cut at a word.
		// sendQueuedNow sends a waiting message at once, whatever the turn is doing.
		//
		// It is the person's decision, not this window's: the queue waits because the runtime
		// has no queue and a message written into a pane's input buffer mid-turn may never be
		// read. A person who says "send it anyway" is saying they know something about this
		// agent that the runtime does not report — and the honest answer to that is to send it
		// and let them see what happens, rather than to keep it in a bar they cannot move.
		//
		// Only the named message goes: sending one is not an instruction to empty the queue.
		// The rest keep waiting for their own turn, and the ones behind it would otherwise be
		// written into the same buffer this one was.
		queue {
			a.composerQueueBar(k, msg, i, len(queue))
		}
	})
}
func (a *App) composerQueueBar(k core.SessionKey, msg queuedMessage, index, total int) {
	label := S("queue.waiting")
	bar := ui.Row().Key(fmt.Sprintf("queue-%d", index)).Style(s.Width(s.Fill), s.Height(26), s.Padding(0, Space8), s.Gap(Space8), s.Align(s.Center), s.Radius(RadiusControl)).Material(a.pal.queueGlass()).Role(ui.RoleGroup).Label(label + ": " + msg.text).Tooltip(barTip(msg.text) + "\n\n" + label)
	hovered := ui.NewSignal(false)
	bar.OnHover(hovered.Set)
	bar.MaterialFunc(func() ui.Material {
		if hovered.Get() {
			return a.pal.queueGlassHover()
		}
		return a.pal.queueGlass()
	})
	bar.Children(func() {
		ui.Box().Style(s.Width(2), s.Height(12), s.Radius(RadiusPill), s.Background(a.pal.AccentText.Alpha(.55)), s.NoShrink(true))
		ui.Text(firstLine(msg.text)).Style(s.FontSize(FontLabel), s.TextColor(a.pal.Text2), s.MaxLines(1), s.Shrink(1), s.MinWidth(0))
		ui.Spacer()
		ui.Text(view.Ago(msg.at, time.Now())).Style(s.FontSize(11), s.TextColor(a.pal.Text3), s.MaxLines(1), s.NoShrink(true))
		now := bareIconSquare("send", S("queue.sendNow"), 20)
		now.Tooltip(S("queue.sendNowHint"))
		now.Disabled(a.draining[k])
		now.OnClick(func() {
			a.sendQueuedNow(k, index)
		})
		take := bareIconSquare("close", S("queue.take"), 20)
		take.Tooltip(S("queue.take"))
		take.OnClick(func() {
			a.takeQueuedMessage(k, index)
		})
	})
}
func (a *App) takeQueuedMessage(k core.SessionKey, index int) {
	queue := a.queuedOf(k)
	if index < 0 || index >= len(queue) {
		return
	}
	text := queue[index].text
	a.dropQueued(k, index)
	if a.hasSel.Get() && a.selected.Get() == k {
		if a.composer.Get() == "" {
			a.composer.Set(text)
		} else {
			a.composer.Set(text + "\n\n" + a.composer.Get())
		}
		a.saveDraft()
	}
}
func firstLine(text string) string {
	return barLine(text, 72)
}
func (a *App) sendQueuedNow(k core.SessionKey, index int) {
	queue := a.queuedOf(k)
	if index < 0 || index >= len(queue) || a.draining[k] {
		return
	}
	text := queue[index].text
	a.dropQueued(k, index)
	a.deliver(k, text, a.hasSel.Get() && a.selected.Get() == k)
}
