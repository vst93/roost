package app

import (
	"fmt"
	"math"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/view"
)

// Plain and Shift+Enter use the native multiline editor.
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
	// Keep room for the footer and conversation when a long draft scrolls.
	return min(280, max(TouchTarget, height*.45))
}

// composerRingShown reports whether the editor has the keyboard focus and
// should show it, so the ring means "typing goes here" and not "the mouse
// clicked here". A hidden composer (focus layout) has nothing to ring.
func (a *App) composerRingShown(editor ui.Element) bool {
	return editor.FocusVisible()
}

// The reply stays anchored below a bounded pending-actions area. Expanding the
// same editor changes only its height, not its identity, buffer or target.
func (a *App) composerView(c *ui.Context) {
	k := a.selected
	// A room has no composer. Replying in a group chat is `groups.send`, a
	// write method with its own permissions, and roost is a console rather
	// than a chat client — so the room pane ends at the transcript instead of
	// offering an editor that cannot send.
	if _, isRoom := core.RoomIDOf(k); isRoom {
		return
	}
	online, caps := a.connected(k), a.capsOf(k)
	st := a.local.Get(k)
	asks := a.asksOf(k)
	_, h := c.Size()
	ui.Column(c.Key("composer-area")).Width(a.proseWidth(c)).AlignSelf(ui.Center).Padding(Space12, 0).Gap(Space8).Children(func() {
		a.requestJumpView(c, asks)
		if len(st.Queue) > 0 || len(asks) > 0 {
			ui.Scroll(c.Key("composer-pending")).MaxHeight(min(float32(240), h*.24)).FillWidth().Children(func() {
				ui.Column(c).Gap(Space8).FillWidth().Children(func() {
					a.queueStrip(c)
					for _, ask := range asks {
						a.askCard(c, ask)
					}
				})
			})
		}
		if session, ok := a.session(); ok &&
			session.Status == core.StatusBlocked && len(asks) == 0 && caps.Has(core.CapTerminal) {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, S("terminal.pendingInPane")).FontSize(12).TextColor(a.pal.Text2).Grow(1).Wrap()
				if a.button(c, S("tab.terminal")).Clicked() {
					a.openTerminal()
				}
			})
		}

		if !online {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, S("composer.offlineDraft")).FontSize(11).TextColor(a.pal.Text2).Grow(1)
				if conn, ok := a.client.Conn(k.Source); ok && conn.Adapter != nil {
					if a.button(c, S("source.retry")).Disabled(a.sourceRetrying[k.Source]).Clicked() {
						a.retrySource(k.Source)
					}
				}
				if a.button(c, S("header.settings")).Clicked() {
					a.openSourceSettings(k.Source)
				}
			})
		} else if !caps.Has(core.CapSend) {
			if reader := a.historyReader(k); reader != nil {
				a.historyResumeView(c, reader, k)
			} else {
				ui.Text(c, S("composer.readonly")).FontSize(11).TextColor(a.pal.Text2)
				ui.Text(c, S("composer.readonlyHint")).FontSize(11).TextColor(a.pal.Text3)
			}
			if a.composer == "" {
				return
			}
		}
		unsaved := a.local.Err() != nil || st.Draft != a.composer
		if unsaved {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).PaddingX(Space12).Children(func() {
				ui.Text(c, S("composer.unsaved")).FontSize(FontLabel).TextColor(a.pal.Blocked).Grow(1).Wrap()
				if a.local.Err() == nil && a.button(c, S("composer.retrySave")).FontSize(FontLabel).Clicked() {
					a.saveDraft()
				}
			})
		}
		if st.DraftUnconfirmed && st.Draft == a.composer && !a.draining[k] {
			ui.Text(c, S("composer.sendUnconfirmed")).FontSize(FontLabel).TextColor(a.pal.Blocked).Wrap()
		}
		// What is waiting for the turn in front of it sits above the editor, as a
		// stack of bars: the newest at the bottom, nearest the editor it will go
		// into, and each one narrow, because a queue is a list of things that have
		// not happened yet and should not compete with the conversation for room.
		a.composerQueue(c, k)
		ui.Column(c.Key("composer-glass")).Padding(Space4, Space8, Space8, Space8).Gap(Space4).Radius(RadiusPanel).
			Material(a.pal.composerGlass()).
			Shadow(0, 6, Space16, 0, a.pal.Shadow.Alpha(.18)).Children(func() {
			// The editor keeps its session identity across footer state changes.
			a.composerEditor(c, k, composerEditorMaxHeight(h))
			label, hint := S("composer.send"), a.promptBlocked(k)
			busy := a.draining[k] || a.runningCommands[k]
			if busy {
				label, hint = S("composer.sending"), ""
			}
			if hint != "" {
				hint = S(hint)
			}
			writable := online && caps.Has(core.CapSend) && a.local.Err() == nil
			stopping := a.stopInFlight(k)
			running := a.turnRunning() || stopping || a.preview != nil && a.preview.Streaming
			hasText := strings.TrimSpace(a.composer) != ""
			canStop := writable && caps.Has(core.CapInterrupt) && running
			canSubmit := caps.Has(core.CapSend) || !online && !a.sourceOf(k.Source).Kind.ReadOnly()
			size := max(Space32, a.tapMin())
			ui.Row(c.Key("composer-footer")).Padding(0, 0, 0, Space8).Gap(Space8).MinHeight(size).AlignItems(ui.Center).Children(func() {
				a.composerContext(c, size)
				if canStop {
					a.composerStopButton(c.Key("stop"), size, stopping)
				}
				// The history sits beside the send button, on the right where the
				// actions are, and after the stop button so the two that write
				// stay together.
				if writable {
					a.composerHistoryButton(c.Key("history"), k, size)
				}
				if canSubmit && (!canStop || hasText || busy) {
					a.composerSubmitButton(c.Key("submit"), size, label, hint, writable && hasText && !busy && hint == "", busy)
				}
			})
		})
	})
}

func (a *App) composerEditor(c *ui.Context, k core.SessionKey, maxHeight float32) {
	in := a.textArea(c.Key(k), &a.composer).
		FillWidth().Lines(1, 100).MinHeight(TouchTarget).MaxHeight(maxHeight).Padding(Space8).
		FixedLineHeight(21).FontSize(FontInput).Label(S("composer.label")).Placeholder(a.composerPlaceholder(k)).
		Description(composerKeys()).Tooltip(composerKeys()).ReturnKey(ui.ReturnDefault).
		Radius(RadiusControl).Border(0, ui.Transparent).Background(ui.Transparent)
	in.OnChange(a.saveDraft)
	in.OnTextKey(func(key ui.TextKey) bool {
		if key.Key == ui.KeyUp && key.Mods == 0 && a.composer == "" && a.hasSel && a.selected == k && !a.termOpen && a.capsOf(k).Has(core.CapSend) {
			if text := a.previousPrompt(k); text != "" {
				key.SetText(text)
				a.saveDraft()
				return true
			}
		}
		if !composerSubmit(key.Key, key.Mods) {
			return false
		}
		if a.selected == k && a.hasSel {
			a.composer = key.Text()
			a.send()
			key.SetText(a.composer)
		}
		return true
	})
	if a.composerFocus {
		in.Focus()
		a.composerFocus = false
	}
	// The editor's native caret and keyboard focus ring serve different input modes.
	in.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if a.composerRingShown(in) {
			p.FocusRing(r, [4]float32{8, 8, 8, 8})
		}
	})
}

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
func (a *App) composerContext(c *ui.Context, size float32) {
	ui.Row(c).Grow(1).MinWidth(0).Gap(Space8).AlignItems(ui.Center).Children(func() {
		s, hasSession := a.session()
		if hasSession && s.Agent != "" {
			if _, known := agentIcon(s.Agent); known {
				ui.Row(c).Shrink(0).Label(s.Agent).Tooltip(s.Agent).Children(func() {
					agentMark(c, s.Agent, 13)
				})
			}
		}
		// Nothing says "working" here. The header already names the status and the
		// transcript already draws its own activity line at the end of the
		// conversation, which is where a person's eyes are while a turn runs; a
		// third copy on the footer was the same word twice more.
		if hasSession {
			a.composerPlace(c, s)
		}
		ui.Spacer(c)
		if !hasSession {
			return
		}
		model, provider, tokens, historyEffort := latestResponseMetadata(a.transcript, a.preview)
		if s.Model != "" {
			model, provider = s.Model, s.Provider
		}
		// The live report wins; a saved session that records the depth on its
		// responses is the fallback, which is what makes a read-only history
		// show its model and thinking depth at all.
		effort := core.Reasoning{Level: s.ThinkingEffort, Raw: s.ThinkingRaw}
		if effort.Raw == "" && effort.Level == "" {
			effort = historyEffort
		}
		provider = providerLabel(provider)
		// One control, not two. The model, the depth and the context are one
		// answer to one question — what will this run on, and how much room is
		// left — and two chips meant two click targets for one thought and two
		// panels that repeated each other's facts. It is the last thing to give up
		// room: the context ring changes by itself and has to be readable at every
		// width.
		a.composerRoute(c, size, s, model, provider, tokens, effort)
	})
}

// composerPlace is where the turn will happen: the project, its branch, and the
// directory.
//
// The path is shown from its end, cut to fit: a footer cannot hold
// /home/tar/workspace/roost/internal/app and should not try, but "internal/app"
// is exactly the part that says which package a change lands in. The branch is
// beside the project because two checkouts of one project on two branches are the
// same name and different work.
func (a *App) composerPlace(c *ui.Context, s core.Session) {
	dir := s.Cwd
	if dir == "" {
		return
	}
	// The room the place has is what the row has: the footer is the width of the
	// composer, and the place is the first thing on it.
	w, _ := c.Size()
	label := cwdTail(dir, w*0.35)
	if label == "" {
		return
	}
	ui.Row(c).Shrink(1).MinWidth(0).Gap(Space4).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon("folder")).Size(11, 11).TextColor(a.pal.Text3.Alpha(.8)).Shrink(0)
		ui.Text(c, label).FontSize(FontLabel).TextColor(a.pal.Text3).
			MaxLines(1).Shrink(1).MinWidth(0).Tooltip(dir).Selectable()
	})
	if s.GitBranch != "" {
		ui.Row(c).Shrink(1).MinWidth(0).Gap(Space4).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, icon("branch")).Size(11, 11).TextColor(a.pal.Text3.Alpha(.8)).Shrink(0)
			ui.Text(c, s.GitBranch).FontSize(FontLabel).TextColor(a.pal.Text3).
				MaxLines(1).Shrink(1).MinWidth(0).Tooltip(S("composer.branch") + ": " + s.GitBranch)
		})
	}
}

// cwdTail is the end of a path, cut to about the room the footer has.
//
// The end is the part that says which project and which package, so it is what
// is kept: a footer shows "workspace/roost" rather than
// "/home/tar/workspace/roost", because the first three components are the same on
// every row of every machine. Whole components are dropped from the left, and a
// single component too long for the room is cut in the middle, keeping both ends.
func cwdTail(dir string, room float32) string {
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if dir == "" {
		return ""
	}
	// About seven points a character at the label size, with a margin for the
	// icon and the gaps beside it.
	budget := int(max(8, room/7))
	// A leading slash is not a component: "/srv/app" is two parts, not three
	// with an empty one.
	parts := strings.Split(strings.TrimPrefix(dir, "/"), "/")
	tail := parts[len(parts)-1]
	// At most three components, whatever the room: the footer's job is to say
	// which project and which package, and a path with five components on it is
	// a path being printed rather than a place being named.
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

func (a *App) composerStopButton(c *ui.Context, size float32, stopping bool) {
	label := S("composer.stop")
	if stopping {
		label = S("composer.stopping")
	}
	button := ui.ButtonBase(c).Size(size, size).Center().Shrink(0).Radius(RadiusPill).
		Label(label).Tooltip(label).Disabled(stopping).FocusRing(true)
	tint := a.pal.Blocked.Alpha(.14)
	if !stopping && (button.Hovered() || button.Pressed()) {
		tint = a.pal.Blocked.Alpha(.24)
	}
	button.Background(tint).Children(func() {
		ui.Icon(c, icon("stop")).Size(15, 15).TextColor(a.pal.Blocked)
	})
	if button.Clicked() {
		a.stopTurn()
	}
}

func (a *App) composerSubmitButton(c *ui.Context, size float32, label, hint string, enabled, busy bool) {
	tooltip := label + "\n" + composerKeys()
	if hint != "" {
		tooltip += "\n" + hint
	}
	button := ui.ButtonBase(c).Height(size).MinWidth(size).Center().Shrink(0).Radius(RadiusPill).
		Label(label).Description(hint).Tooltip(tooltip).Disabled(!enabled).FocusRing(true)
	ink := a.pal.OnAccent
	if enabled {
		surface := a.pal.primaryGlass()
		if button.Pressed() {
			surface = a.pal.primaryGlassPressed()
		} else if button.Hovered() {
			surface = a.pal.primaryGlassHover()
		}
		button.Material(surface)
	} else {
		button.Background(a.pal.Text.Alpha(.08))
		ink = a.pal.Text2
	}
	button.Width(size).Children(func() {
		if busy && !c.Preferences().ReduceMotion {
			ui.Spinner(c).Size(Space16, Space16)
		} else {
			ui.Icon(c, icon("send")).Size(Space16, Space16).TextColor(ink)
		}
	})
	if button.Clicked() {
		a.send()
	}
}

// previousPrompt prefers the transcript so prompts sent from the runtime's own
// terminal are available as soon as its transcript catches up.
func (a *App) previousPrompt(k core.SessionKey) string {
	for i := len(a.transcript) - 1; i >= 0; i-- {
		e := a.transcript[i]
		if e.Kind == core.EventMessage && e.Role == core.RoleUser && strings.TrimSpace(e.Text) != "" {
			return e.Text
		}
	}
	return a.local.Get(k).LastSent
}

// providerLabelJoin is the panel's title for a route: the provider and the model
// it serves, when both are known.
func providerLabelJoin(provider, model string) string {
	if provider == "" {
		return model
	}
	if model == "" {
		return provider
	}
	return provider + " · " + model
}

// composerSubmitHint is the send key, as a person's keyboard spells it.
func composerSubmitHint() string {
	mod := "Ctrl"
	if runtime.GOOS == "darwin" {
		mod = "⌘"
	}
	return mod + "+Enter"
}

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
func (a *App) composerRoute(c *ui.Context, size float32, s core.Session, model, provider string, tokens *core.Tokens, effort core.Reasoning) {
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
	w, _ := c.Size()
	// The label is assembled to the room the footer has, longest first: the whole
	// route, then without the provider, then without the depth. The model is the
	// part a person is looking for, so it is the last to go.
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
	// The panel's title says everything the line could not.
	detail := providerLabelJoin(provider, label)
	if known {
		detail += "\n" + fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(u.Used)), view.Tokens(int(u.Size)))
	} else {
		detail += "\n" + S("composer.contextUnavailable")
	}
	trigger := ui.ButtonBase(c).Height(size).Padding(0, Space8).Gap(Space4).Center().Shrink(0).
		Label(S("composer.route") + ": " + summary).Tooltip(detail).Radius(RadiusPill)
	open := ui.Local(trigger, "route-open", func() bool { return false })
	if trigger.Clicked() {
		*open = !*open
	}
	trigger.Expanded(*open)
	if *open || trigger.Pressed() {
		trigger.Material(a.pal.controlGlassPressed())
	} else if trigger.Hovered() {
		trigger.Material(a.pal.controlGlassHover())
	}
	if trigger.FocusVisible() {
		trigger.FocusRing(true)
	}
	trigger.Children(func() {
		a.contextRing(c, fraction, known)
		if known && w >= 440 {
			ui.Text(c, percent).FontSize(FontLabel).TextColor(a.pal.contextInk(fraction)).Unselectable()
		}
		if summary != "" {
			ui.Text(c, summary).FontSize(FontLabel).TextColor(a.pal.Text2).MaxLines(1).Shrink(1).MinWidth(0)
		}
	})
	pick := ui.PopoverBase(c, trigger, open, func(panel ui.Element) {
		panelW, _ := c.Size()
		a.popoverSurface(panel.AttachTo(trigger, ui.AnchorTopEnd, ui.AnchorBottomEnd).MarginBottom(Space8).
			Width(min(340, panelW-2*Space16)).Radius(RadiusPanel).Padding(Space16).Gap(Space12))
		field := func(title, value string) {
			if value == "" {
				return
			}
			ui.Column(c).Gap(Space4).Children(func() {
				ui.Text(c, title).FontSize(FontLabel).TextColor(a.pal.Text2)
				ui.Text(c, value).FontSize(FontBodySm).TextColor(a.pal.Text).Wrap().Selectable()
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
			field(fmt.Sprintf(S("composer.contextPercent"), math.Round(fraction*100)),
				fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(u.Used)), view.Tokens(int(u.Size))))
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
	})
	if pick.Dismissed() {
		trigger.Focus()
	}
}

// providerShort is a provider's name when the room is short: the vendor's own
// short form, not a cut one, because "magp…" names nothing.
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

// agentDisplayName is an agent's name as a sentence says it: "pi" and "codex" keep
// their own spelling, which is how the vendors write them.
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
