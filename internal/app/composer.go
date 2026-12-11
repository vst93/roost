package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
	"math"
	"runtime"
	"strings"
)

func composerSubmit(key ui.Key, mods ui.Modifiers) bool {
	return key == ui.KeyEnter && (mods == ui.Ctrl || mods == ui.Cmd)
}
func composerKeys() string {
	mod := "Ctrl"
	if runtime.GOOS == "darwin" {
		mod = "⌘"
	}
	return fmt.Sprintf(S("composer.newlineKey"), mod) + " · " + S("composer.recallKey")
}
func composerEditorMaxHeight(height float32) float32 {
	return min(280, max(TouchTarget, height*.45))
}
func (a *App) composerRingShown(editor *ui.TextAreaElement) bool {
	return editor.FocusVisible()
}
func (a *App) composerView() {
	c := ui.Current()
	k := a.selected.Peek()
	if _, isRoom := core.RoomIDOf(k); isRoom {
		return
	}
	online, caps := a.connected(k), a.capsOf(k)
	st := a.local.Get(k)
	asks := a.asksOf(k)
	_, h := windowSize(c)
	ui.Column().Key("composer-area").Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Padding(Space12, 0), style.Gap(Space8)).Children(func() {
		a.requestJumpView(asks)
		if len(st.Queue) > 0 || len(asks) > 0 {
			ui.ScrollView().Key("composer-pending").Style(style.MaxHeight(min(float32(240), h*.24)), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Gap(Space8), style.Width(style.Fill)).Children(func() {
					a.queueStrip()
					for _, ask := range // Plain and Shift+Enter use the native multiline editor.
					// Keep room for the footer and conversation when a long draft scrolls.
					// composerRingShown reports whether the editor has the keyboard focus and
					// should show it, so the ring means "typing goes here" and not "the mouse
					// clicked here". A hidden composer (focus layout) has nothing to ring.
					// The reply stays anchored below a bounded pending-actions area. Expanding the
					// same editor changes only its height, not its identity, buffer or target.
					// A room has no composer. Replying in a group chat is `groups.send`, a
					// write method with its own permissions, and roost is a console rather
					// than a chat client — so the room pane ends at the transcript instead of
					// offering an editor that cannot send.
					// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
					// TODO(mygo 1.0): .Width(a.proseWidth()) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .MaxHeight(min(float32(240), h*.24)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// What is waiting for the turn in front of it sits above the editor, as a
					// stack of bars: the newest at the bottom, nearest the editor it will go
					// into, and each one narrow, because a queue is a list of things that have
					// not happened yet and should not compete with the conversation for room.
					// TODO(mygo 1.0): .Shadow(a.pal.Shadow.Alpha(.18)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// The editor keeps its session identity across footer state changes.
					// TODO(mygo 1.0): .MinHeight(size) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MinHeight(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): composerStopButton no longer takes a context: give the key to the element it makes with .Key
					// The history sits beside the send button, on the right where the
					// actions are, and after the stop button so the two that write
					// stay together.
					// TODO(mygo 1.0): composerHistoryButton no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): composerSubmitButton no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): textArea no longer takes a context: give the key to the element it makes with .Key
					// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
					// The editor's native caret and keyboard focus ring serve different input modes.
					// TODO(mygo 1.0): p.FocusRing takes one radius in 1.0, not four: p.FocusRing(r, radius) (was [4]float32{8, 8, 8, 8})
					// composerContext is the line under the editor: what the session is running on,
					// and how full its context is.
					//
					// The order is the one a person asks the questions in. On the left, the state of
					// the turn — working, or the shortcut that sends it — because that is what a
					// person looks at while typing. On the right, what the turn will run on: the
					// model, the thinking depth, and the context window, in that order, each a
					// button that opens its details. The model came after the provider before, and
					// the agent's own name came last, which put the three facts a person changes in
					// the middle of the line and the one fact they never change at the end.
					//
					// Nothing here is a sentence. A row of "magpie-local · group/dsv41 · high · pi"
					// is four labels competing for the same width, and the one that matters — how
					// full the context is — was the only one with a picture.
					// composerContext is the line under the editor.
					//
					// It reads left to right as the answer to "what is this, and what will it run
					// on". On the left, the agent's own mark and where the turn will happen — the
					// project, the branch, the working directory — because those are the facts a
					// person checks before they send. On the right, the route: the model and the
					// thinking depth in one control, since they are one choice and their panels were
					// repeating each other, and the context ring, which is the only number on the
					// line that changes by itself.
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// Nothing says "working" here. The header already names the status and the
					// transcript already draws its own activity line at the end of the
					// conversation, which is where a person's eyes are while a turn runs; a
					// third copy on the footer was the same word twice more.
					// The live report wins; a saved session that records the depth on its
					// responses is the fallback, which is what makes a read-only history
					// show its model and thinking depth at all.
					// One control, not two. The model, the depth and the context are one
					// answer to one question — what will this run on, and how much room is
					// left — and two chips meant two click targets for one thought and two
					// panels that repeated each other's facts. It is the last thing to give up
					// room: the context ring changes by itself and has to be readable at every
					// width.
					// composerPlace is where the turn will happen: the project, its branch, and the
					// directory.
					//
					// The path is shown from its end, cut to fit: a footer cannot hold
					// /home/tar/workspace/roost/internal/app and should not try, but "internal/app"
					// is exactly the part that says which package a change lands in. The branch is
					// beside the project because two checkouts of one project on two branches are the
					// same name and different work.
					// The room the place has is what the row has: the footer is the width of the
					// composer, and the place is the first thing on it.
					// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
					// TODO(mygo 1.0): .TextColor(a.pal.Text3.Alpha(.8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text3.Alpha(.8)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text3) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// cwdTail is the end of a path, cut to about the room the footer has.
					//
					// The end is the part that says which project and which package, so it is what
					// is kept: a footer shows "workspace/roost" rather than
					// "/home/tar/workspace/roost", because the first three components are the same on
					// every row of every machine. Whole components are dropped from the left, and a
					// single component too long for the room is cut in the middle, keeping both ends.
					// About seven points a character at the label size, with a margin for the
					// icon and the gaps beside it.
					// A leading slash is not a component: "/srv/app" is two parts, not three
					// with an empty one.
					// At most three components, whatever the room: the footer's job is to say
					// which project and which package, and a path with five components on it is
					// a path being printed rather than a place being named.
					// TODO(mygo 1.0): .TextColor(a.pal.Blocked) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .TextColor(ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// previousPrompt prefers the transcript so prompts sent from the runtime's own
					// terminal are available as soon as its transcript catches up.
					// providerLabelJoin is the panel's title for a route: the provider and the model
					// it serves, when both are known.
					// composerSubmitHint is the send key, as a person's keyboard spells it.
					// composerRoute is the model, the thinking depth and the context window as one
					// control.
					//
					// They answer one question — what will this turn run on, and how much room is
					// left — and they were three separate chips with three panels that repeated each
					// other's facts. A person does not think "now let me look at the depth" and then
					// "now the model": the depth means nothing without the model beside it, and the
					// window is the model's window.
					//
					// The provider is a word, not a mark. A vendor's icon beside its own name is the
					// same fact twice, and the name is what a person reads; it is abbreviated when the
					// room is short.
					// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
					// The label is assembled to the room the footer has, longest first: the whole
					// route, then without the provider, then without the depth. The model is the
					// part a person is looking for, so it is the last to go.
					// The panel's title says everything the line could not.
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					// TODO(mygo 1.0): .TextColor(a.pal.contextInk(fraction)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text2) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(a.pal.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// providerShort is a provider's name when the room is short: the vendor's own
					// short form, not a cut one, because "magp…" names nothing.
					// composerPlaceholder is what an empty editor says.
					//
					// It is one sentence, and it says what this conversation is ready for. Gluing the
					// send key onto "Write a message…" made one string of two unrelated things: the
					// sentence trails off into an ellipsis and a shortcut appears where it was going.
					// The key belongs in the field's description, which is what a screen reader
					// announces and what the tooltip shows, and it is there.
					//
					// The sentence is the state's, not a constant: a conversation waiting on an answer
					// cannot take a prompt, one whose connection is down cannot send at all, and a
					// terminal pane takes keys rather than messages. An editor that says "Write a
					// message…" in all three is an editor that has not looked at what it is editing.
					// agentDisplayName is an agent's name as a sentence says it: "pi" and "codex" keep
					// their own spelling, which is how the vendors write them.
					asks {
						a.askCard(ask)
					}
				})
			})
		}
		if session, ok := a.session(); ok && session.Status == core.StatusBlocked && len(asks) == 0 && caps.Has(core.CapTerminal) {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Text(S("terminal.pendingInPane")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1))
				a.button(S("tab.terminal")).OnClick(func() {
					a.openTerminal()
				})
			})
		}
		if !online {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Text(S("composer.offlineDraft")).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.Grow(1))
				if conn, ok := a.client.Conn(k.Source); ok && conn.Adapter != nil {
					a.button(S("source.retry")).Disabled(a.sourceRetrying[k.Source]).OnClick(func() {
						a.retrySource(k.Source)
					})
				}
				a.button(S("header.settings")).OnClick(func() {
					a.openSourceSettings(k.Source)
				})
			})
		} else if !caps.Has(core.CapSend) {
			if reader := a.historyReader(k); reader != nil {
				a.historyResumeView(reader, k)
			} else {
				ui.Text(S("composer.readonly")).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
				ui.Text(S("composer.readonlyHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
			}
			if a.composer.Peek() == "" {
				return
			}
		}
		ui.Show(func() bool { return a.local.Err() != nil || st.Draft != a.composer.Get() }, func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Padding(0, Space12, 0, Space12)).Children(func() {
				ui.Text(S("composer.unsaved")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Blocked), style.Grow(1))
				if a.local.Err() == nil {
					a.button(S("composer.retrySave")).Style(style.FontSize(FontLabel)).OnClick(func() {
						a.saveDraft()
					})
				}
			})
		})
		if st.DraftUnconfirmed && st.Draft == a.composer.Peek() && !a.draining[k] {
			ui.Text(S("composer.sendUnconfirmed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Blocked))
		}
		a.composerQueue(k)
		ui.Column().Key("composer-glass").Style(style.Padding(Space4, Space8, Space8, Space8), style.Gap(Space4), style.Radius(RadiusPanel), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: Space16, Spread: 0, Color: a.pal.Shadow.Alpha(.18)})).Material(a.pal.composerGlass()).Children(func() {
			a.composerEditor(k, composerEditorMaxHeight(h))
			label, hint := S("composer.send"), a.promptBlocked(k)
			busy := a.draining[k] || a.runningCommands[k]
			if busy {
				label, hint = S("composer.sending"), ""
			}
			if hint != "" {
				hint = S(hint)
			}
			stopping := a.stopInFlight(k)
			writable := online && caps.Has(core.CapSend) && a.local.Err() == nil
			size := max(Space32, a.tapMin())
			ui.Row().Key("composer-footer").Style(style.Padding(0, 0, 0, Space8), style.Gap(Space8), style.MinHeight(size), style.Align(style.Center)).Children(func() {
				a.composerContext(size)
				if writable && caps.Has(core.CapInterrupt) && (a.turnRunning() || stopping || a.preview.Peek() != nil && a.preview.Peek().Streaming) {
					a.composerStopButton(size, stopping)
				}
				if writable {
					a.composerHistoryButton(k, size)
				}
				if caps.Has(core.CapSend) || !online && !a.sourceOf(k.Source).Kind.ReadOnly() {
					a.composerSubmitButton(size, label, hint, func() bool {
						a.composer.Get()
						on, cp := a.connected(k), a.capsOf(k)
						w := on && cp.Has(core.CapSend) && a.local.Err() == nil
						return w && strings.TrimSpace(a.composer.Get()) != "" && !busy && hint == ""
					}, busy)
				}
			})
		})
	})
}

func (a *App) composerEditor(k core.SessionKey, maxHeight float32) {
	in := a.textArea(a.composer)
	in.Lines(1, 100).Placeholder(a.composerPlaceholder(k)).ReturnKey(ui.ReturnDefault)
	in.Element = in.Element.Style(style.Width(style.Fill), style.MinHeight(TouchTarget), style.MaxHeight(maxHeight), style.Padding(Space8), style.FixedLineHeight(21), style.FontSize(FontInput), style.Radius(RadiusControl), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
	in.Label(S("composer.label")).Description(composerKeys())
	in.OnChange(a.saveDraft)
	in.OnTextKey(func(key ui.TextKey) bool {
		if key.Key == ui.KeyUp && key.Mods == 0 && a.composer.Get() == "" && a.hasSel.Get() && a.selected.Get() == k && !a.termOpen.Get() && a.capsOf(k).Has(core.CapSend) {
			if text := a.previousPrompt(k); text != "" {
				key.SetText(text)
				a.saveDraft()
				return true
			}
		}
		if !composerSubmit(key.Key, key.Mods) {
			return false
		}
		if a.selected.Get() == k && a.hasSel.Get() {
			a.composer.Set(key.Text())
			a.send()
			key.SetText(a.composer.Get())
		}
		return true
	})
	// A focus asked for by a handler runs once, as the request lands: the
	// composer is not rebuilt for it, so a watch on the request hands the
	// keyboard back.
	if a.composerFocus.Peek() {
		// Consumed by the watch below, which runs in the same frame.
		in.AutoFocus()
	}
	ui.Watch(func() bool { return a.composerFocus.Get() }, func(v, _ bool) {
		if v {
			a.composerFocus.Set(false)
			in.Focus()
		}
	})
	in.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if a.composerRingShown(in) {
			p.FocusRing(r, 8)
		}
	})
}
func (a *App) composerContext(size float32) {
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space8), style.Align(style.Center)).Children(func() {
		s, hasSession := a.session()
		if hasSession && s.Agent != "" {
			if _, known := agentIcon(s.Agent); known {
				ui.Row().Style(style.NoShrink(true)).Label(s.Agent).Tooltip(s.Agent).Children(func() {
					agentMark(s.Agent, 13)
				})
			}
		}
		if hasSession {
			a.composerPlace(s)
		}
		ui.Spacer()
		if !hasSession {
			return
		}
		model, provider, tokens, historyEffort := latestResponseMetadata(a.transcript.Peek(), a.preview.Peek())
		if s.Model != "" {
			model, provider = s.Model, s.Provider
		}
		effort := core.Reasoning{Level: s.ThinkingEffort, Raw: s.ThinkingRaw}
		if effort.Raw == "" && effort.Level == "" {
			effort = historyEffort
		}
		provider = providerLabel(provider)
		a.composerRoute(size, s, model, provider, tokens, effort)
	})
}
func (a *App) composerPlace(s core.Session) {
	c := ui.Current()
	dir := s.Cwd
	if dir == "" {
		return
	}
	w, _ := windowSize(c)
	label := cwdTail(dir, w*0.35)
	if label == "" {
		return
	}
	ui.Row().Style(style.Shrink(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center)).Children(func() {
		ui.Icon(icon("folder")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3.Alpha(.8)), style.NoShrink(true))
		ui.Text(label).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Shrink(1), style.MinWidth(0)).Tooltip(dir).Selectable()
	})
	if s.GitBranch != "" {
		ui.Row().Style(style.Shrink(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center)).Children(func() {
			ui.Icon(icon("branch")).Style(style.Width(11), style.Height(11), style.TextColor(a.pal.Text3.Alpha(.8)), style.NoShrink(true))
			ui.Text(s.GitBranch).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Shrink(1), style.MinWidth(0)).Tooltip(S("composer.branch") + ": " + s.GitBranch)
		})
	}
}
func cwdTail(dir string, room float32) string {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if dir == "" {
		return ""
	}
	budget := int(max(8, room/7))
	parts := strings.Split(strings.TrimPrefix(dir, "/"), "/")
	tail := parts[len(parts)-1]
	added := 0
	for i := len(parts) - 2; i >= 0 && added < 2; i-- {
		if len(tail)+len(parts[i])+1 > budget {
			break
		}
		tail = parts[i] + "/" + tail
		added++
	}
	if len(tail) > budget && budget > 4 {
		keep := budget - 1
		head, end := keep/2, keep-keep/2
		if head < len(tail) && end < len(tail) {
			tail = tail[:head] + "…" + tail[len(tail)-end:]
		}
	}
	return tail
}
func (a *App) composerStopButton(size float32, stopping bool) {
	// The stop is in flight as soon as it is asked for, so its label and its
	// state follow the request rather than being read when the composer is
	// made: the button stays and says it is stopping.
	label := func() string {
		a.rev.Get()
		if a.stopInFlight(a.selected.Peek()) {
			return S("composer.stopping")
		}
		return S("composer.stop")
	}
	button := ui.ButtonBase().Style(style.Width(size), style.Height(size), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Label(label).Tooltip(label).Disabled(func() bool {
		a.rev.Get()
		return a.stopInFlight(a.selected.Peek())
	}).FocusRing(true)
	tint := a.pal.Blocked.Alpha(.14)
	button.Style(style.Background(tint))
	if !stopping {
		button.Style(style.Hover(style.Background(a.pal.Blocked.Alpha(.24))), style.Pressed(style.Background(a.pal.Blocked.Alpha(.24))))
	}
	button.Children(func() {
		ui.Icon(icon("stop")).Style(style.Width(15), style.Height(15), style.TextColor(a.pal.Blocked))
	})
	button.OnClick(func() {
		a.stopTurn()
	})
}
func (a *App) composerSubmitButton(size float32, label, hint string, enabled func() bool, busy bool) {
	c := ui.Current()
	tooltip := label + "\n" + composerKeys()
	if hint != "" {
		tooltip += "\n" + hint
	}
	on := enabled()
	button := ui.ButtonBase().Style(style.Height(size), style.MinWidth(size), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Label(label).Description(hint).Tooltip(tooltip).Disabled(func() bool { return !enabled() }).FocusRing(true)
	ink := a.pal.OnAccent
	if on {
		button = withGlassMaterial(button, a.pal.primaryGlass(), a.pal.primaryGlassHover(), a.pal.primaryGlassPressed())
	} else {
		button.Style(style.Background(a.pal.Text.Alpha(.08)))
		ink = a.pal.Text2
	}
	button.Style(style.Width(size)).Children(func() {
		if busy && !ui.Untrack(c.Preferences).ReduceMotion {
			ui.Spinner().Style(style.Width(Space16), style.Height(Space16))
		} else {
			ui.Icon(icon("send")).Style(style.Width(Space16), style.Height(Space16), style.TextColor(ink))
		}
	})
	button.OnClick(func() {
		a.send()
	})
}
func (a *App) previousPrompt(k core.SessionKey) string {
	for i := len(a.transcript.Get()) - 1; i >= 0; i-- {
		e := a.transcript.Get()[i]
		if e.Kind == core.EventMessage && e.Role == core.RoleUser && strings.TrimSpace(e.Text) != "" {
			return e.Text
		}
	}
	return a.local.Get(k).LastSent
}
func providerLabelJoin(provider, model string) string {
	if provider == "" {
		return model
	}
	if model == "" {
		return provider
	}
	return provider + " · " + model
}
func composerSubmitHint() string {
	mod := "Ctrl"
	if runtime.GOOS == "darwin" {
		mod = "⌘"
	}
	return mod + "+Enter"
}
func (a *App) composerRoute(size float32, s core.Session, model, provider string, tokens *core.Tokens, effort core.Reasoning) {
	c := ui.Current()
	depth := effortLabel(effort.Level)
	if depth == "" {
		depth = effort.Raw
	}
	u := s.ContextUsage
	known := u != nil && u.Used >= 0 && u.Size > 0
	fraction := float64(0)
	percent := ""
	if known {
		fraction = float64(u.Used) / float64(u.Size)
		percent = fmt.Sprintf("%g%%", math.Round(fraction*100))
	}
	w, _ := windowSize(c)
	label := model
	if depth != "" && label != "" {
		label += " · " + depth
	} else if depth != "" {
		label = depth
	}
	summary := label
	if provider != "" && label != "" && w >= 700 {
		summary = providerShort(provider) + " · " + label
	}
	if w < 560 {
		summary = label
	}
	if summary == "" && !known {
		return
	}
	detail := providerLabelJoin(provider, label)
	if known {
		detail += "\n" + fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(u.Used)), view.Tokens(int(u.Size)))
	} else {
		detail += "\n" + S("composer.contextUnavailable")
	}
	trigger := ui.ButtonBase().Style(style.Height(size), style.Padding(0, Space8), style.Gap(Space4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Label(S("composer.route") + ": " + summary).Tooltip(detail)
	open := ui.NewSignal(false)
	trigger.OnClick(func() {
		open.Set(!open.Peek())
	})
	trigger.Expanded(open)
	trigger = withOpenGlassMaterial(trigger, open, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	trigger.FocusRing(true)
	trigger.Children(func() {
		a.contextRing(fraction, known)
		if known && w >= 440 {
			ui.Text(percent).Style(style.FontSize(FontLabel), style.TextColor(a.pal.contextInk(fraction))).Unselectable()
		}
		if summary != "" {
			ui.Text(summary).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2), style.MaxLines(1), style.Shrink(1), style.MinWidth(0))
		}
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panelW, _ := windowSize(c)
		panel.Style(style.Width(min(340, panelW-2*Space16)), style.Radius(RadiusPanel), style.Padding(Space16), style.Gap(Space12), style.Margin(0, 0, Space8, 0))
		a.popoverSurface(panel)
		field := func(title, value string) {
			if value == "" {
				return
			}
			ui.Column().Style(style.Gap(Space4)).Children(func() {
				ui.Text(title).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Text2))
				ui.Text(value).Style(style.FontSize(FontBodySm), style.TextColor(a.pal.Text)).Selectable()
			})
		}
		modelKey := "composer.model"
		if s.Model == "" {
			modelKey = "composer.lastModel"
		}
		field(S(modelKey), model)
		field(S("composer.provider"), provider)
		field(S("composer.effort"), effortValue(effort.Level, effort.Raw))
		if known {
			field(fmt.Sprintf(S("composer.contextPercent"), math.Round(fraction*100)), fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(u.Used)), view.Tokens(int(u.Size))))
		} else {
			field(S("composer.contextWindow"), S("composer.contextUnavailable"))
		}
		if tokens != nil {
			field(S("composer.lastResponse"), fmt.Sprintf(S("composer.responseTokens"), view.Tokens(tokens.In), view.Tokens(tokens.Out)))
		}
		field(S("composer.cwd"), s.Cwd)
		if s.GitBranch != "" {
			field(S("composer.branch"), s.GitBranch)
		}
	}, ui.Placement{Side: ui.SideTop, Align: style.End, Offset: Space8})
	ui.Watch(func() bool {
		return open.Get()
	}, func(v, wasOpen bool) {
		// The watch runs once as it is made: only a menu that closes hands
		// the keyboard back, not one that was never open.
		if !v && wasOpen {
			trigger.Focus()
		}
	})
}
func providerShort(provider string) string {
	switch strings.ToLower(provider) {
	case "magpie-local":
		return "magpie"
	case "openai-codex":
		return "codex"
	case "google-gemini":
		return "google"
	}
	return provider
}
func (a *App) composerPlaceholder(k core.SessionKey) string {
	s, ok := a.client.Session(k)
	if !ok {
		return S("composer.placeholder")
	}
	switch {
	case len(a.asksOf(k)) > 0 || s.Status == core.StatusBlocked:
		return S("composer.placeholderAnswer")
	case !a.connected(k):
		return S("composer.placeholderOffline")
	case s.Status == core.StatusWorking && a.sourceOf(k.Source).Kind == core.KindACP:
		return S("composer.placeholderWaiting")
	}
	if s.Agent != "" {
		return fmt.Sprintf(S("composer.placeholderTo"), agentDisplayName(s.Agent))
	}
	return S("composer.placeholder")
}
func agentDisplayName(agent string) string {
	switch strings.ToLower(agent) {
	case "claude", "claude-code":
		return "Claude"
	case "codex":
		return "Codex"
	case "pi":
		return "Pi"
	case "copilot", "github-copilot":
		return "Copilot"
	}
	return agent
}
