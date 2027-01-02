package app

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/adapter"
	"github.com/vst93/roost/internal/adapter/herdrtui"
	"github.com/vst93/roost/internal/adapter/history"
	"github.com/vst93/roost/internal/client"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
	"github.com/vst93/roost/internal/view"
	"runtime"
	"strings"
	"sync"
	"time"
)

func composerSubmit(key ui.Key, mods ui.Modifiers) bool {
	return key == ui.KeyEnter && (mods == ui.Ctrl || mods == ui.Cmd)
}

// composerEnterSends reports whether the composer's Enter chords are swapped:
// plain Enter sends, the platform's modifier+Enter makes a new line.
func (a *App) composerEnterSends() bool {
	return a.settings != nil && a.settings.Get().EnterSends
}

// composerSubmitChord is the send chord for the current setting: the platform's
// Ctrl/Cmd+Enter by default, or plain Enter when the swap is on.
func (a *App) composerSubmitChord(key ui.Key, mods ui.Modifiers) bool {
	if key != ui.KeyEnter {
		return false
	}
	if a.composerEnterSends() {
		return mods == 0
	}
	return composerSubmit(key, mods)
}

func composerModifierLabel() string {
	if runtime.GOOS == "darwin" {
		return "⌘"
	}
	return "Ctrl"
}

func composerKeys() string { return composerKeysFor(false) }

func composerKeysFor(enterSends bool) string {
	if enterSends {
		return fmt.Sprintf(S("composer.sendKey"), composerModifierLabel()) + " · " + S("composer.recallKey")
	}
	return fmt.Sprintf(S("composer.newlineKey"), composerModifierLabel()) + " · " + S("composer.recallKey")
}

func (a *App) composerKeys() string { return composerKeysFor(a.composerEnterSends()) }
func composerEditorMaxHeight(height float32) float32 {
	return min(280, max(TouchTarget, height*.45))
}

// The footer is reference, not prose: its metadata sits one step below the
// label size so the line under the editor stays quiet and short.
const composerFooterFont float32 = 10

// composerFooterControl is the footer's control height on desktop. A phone
// keeps its TouchTarget through tapMin.
const composerFooterControl float32 = 28

func (a *App) composerRingShown(editor *ui.TextAreaElement) bool {
	return editor.FocusVisible()
}

type composerPendingKey struct {
	queue string
	asks  string
}

type composerAccessKey struct {
	online   bool
	send     bool
	retrying bool
}

type composerHistoryKey struct {
	history string
	show    bool
}

type composerDraftKey struct {
	dirty bool
	err   bool
}

// placePollInterval is how often the open session's local place (its branch)
// is re-read while the window is showing. Reading one small HEAD file is cheap;
// it is not a source refresh and touches no connection.
const placePollInterval = 2 * time.Second

// composerResponseMeta is the response metadata the footer needs, derived from
// the transcript and preview so a place tick does not rescan the transcript.
type composerResponseMeta struct {
	model, provider        string
	effortLevel, effortRaw string
	usage                  core.TokenUsage
	hasUsage               bool
}

type composerContextKey struct {
	key         core.SessionKey
	hasSession  bool
	agent       string
	cwd         string
	branch      string
	model       string
	provider    string
	modelLive   bool
	effortLevel string
	effortRaw   string
	tokenUsage  core.TokenUsage
	hasUsage    bool
	hasContext  bool
	used        int64
	size        int64
	// contextUnmeasured is set when the runtime reported only the window
	// size: the details say so rather than reading as an empty window.
	contextUnmeasured bool
	// contextCountOnly is set when the runtime reported used tokens but no
	// context window at all.
	contextCountOnly bool
}

func pendingQueueKey(st store.SessionLocal) string {
	if len(st.Queue) == 0 && st.FailErr == "" && !st.QueuePaused && !st.QueueSending {
		return ""
	}
	return fmt.Sprintf("%q|%t|%t|%q", st.Queue, st.QueuePaused, st.QueueSending, st.FailErr)
}

func pendingAskKey(asks []core.Ask) string {
	if len(asks) == 0 {
		return ""
	}
	var b strings.Builder
	for _, ask := range asks {
		fmt.Fprintf(&b, "%s|%s|%s|%d|%t;", ask.ID, ask.Kind, ask.Title, len(ask.Options), ask.CanDismiss)
	}
	return b.String()
}

func queuedSignature(q []queuedMessage) string {
	if len(q) == 0 {
		return ""
	}
	var b strings.Builder
	for _, msg := range q {
		fmt.Fprintf(&b, "%d|%d|%s|%s|%s;", msg.id, msg.state, msg.err, msg.text, attachmentSignature(msg.attachments))
	}
	return b.String()
}

func promptHistorySignature(history []string) string {
	if len(history) == 0 {
		return ""
	}
	return strings.Join(history, "\x00")
}

func (a *App) composerView() {
	k := a.selected.Peek()
	if _, isRoom := core.RoomIDOf(k); isRoom {
		return
	}
	_, h := windowSize()
	ui.Column().Key("composer-area").Style(style.Width(a.proseWidth()), style.AlignSelf(style.Center), style.Padding(Space8, 0), style.Gap(Space4)).Children(func() {
		a.requestJumpView(a.asksOf(k))
		ui.DynamicOn(func() composerPendingKey {
			a.rev.Get()
			return composerPendingKey{queue: pendingQueueKey(a.local.Get(k)), asks: pendingAskKey(a.asksOf(k))}
		}, func(pk composerPendingKey) {
			if pk.queue == "" && pk.asks == "" {
				return
			}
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
					// What is waiting for the turn in front of it sits above the editor, as a
					// stack of bars: the newest at the bottom, nearest the editor it will go
					// into, and each one narrow, because a queue is a list of things that have
					// not happened yet and should not compete with the conversation for room.
					// The editor keeps its session identity across footer state changes.
					// The history sits beside the send button, on the right where the
					// actions are, and after the stop button so the two that write
					// stay together.
					// The editor's native caret and keyboard focus ring serve different input modes.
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
					// The label is assembled to the room the footer has, longest first: the whole
					// route, then without the provider, then without the depth. The model is the
					// part a person is looking for, so it is the last to go.
					// The panel's title says everything the line could not.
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
					a.asksOf(k) {
						a.askCard(ask)
					}
				})
			})
		})
		ui.Show(func() bool {
			a.rev.Get()
			s, ok := a.session()
			return ok && s.Status == core.StatusBlocked && len(a.asksOf(k)) == 0 && a.capsOf(k).Has(core.CapTerminal)
		}, func() {
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
				ui.Text(S("terminal.pendingInPane")).Style(style.FontSize(12), style.TextColor(a.pal.Text2), style.Grow(1))
				a.button(S("tab.terminal")).OnClick(func() {
					a.openTerminal()
				})
			})
		})
		ui.DynamicOn(func() composerAccessKey {
			a.rev.Get()
			on, cp := a.reachable(k), a.capsOf(k)
			return composerAccessKey{
				online: on, send: cp.Has(core.CapSend),
				retrying: a.sourceRetrying[k.Source],
			}
		}, func(access composerAccessKey) {
			if !access.online {
				ui.Row().Style(style.Gap(Space8), style.Align(style.Center)).Children(func() {
					ui.Text(S("composer.offlineDraft")).Style(style.FontSize(11), style.TextColor(a.pal.Text2), style.Grow(1))
					if conn, ok := a.client.Conn(k.Source); ok && conn.Adapter != nil {
						a.button(S("source.retry")).Disabled(access.retrying).OnClick(func() {
							a.retrySource(k.Source)
						})
					}
					a.button(S("header.settings")).OnClick(func() {
						a.openSourceSettings(k.Source)
					})
				})
			} else if !access.send {
				if reader := a.historyReader(k); reader != nil {
					a.historyResumeView(reader, k)
				} else {
					ui.Text(S("composer.readonly")).Style(style.FontSize(11), style.TextColor(a.pal.Text2))
					ui.Text(S("composer.readonlyHint")).Style(style.FontSize(11), style.TextColor(a.pal.Text3))
				}
			}
		})
		ui.DynamicOn(func() composerDraftKey {
			a.rev.Get()
			a.composer.Get()
			st := a.local.Get(k)
			return composerDraftKey{dirty: a.local.Err() != nil || st.Draft != a.composer.Get(), err: a.local.Err() != nil}
		}, func(dk composerDraftKey) {
			if !dk.dirty {
				return
			}
			ui.Row().Style(style.Gap(Space8), style.Align(style.Center), style.Padding(0, Space12, 0, Space12)).Children(func() {
				ui.Text(S("composer.unsaved")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Blocked), style.Grow(1))
				if !dk.err {
					a.button(S("composer.retrySave")).Style(style.FontSize(FontLabel)).OnClick(func() {
						a.saveDraft()
					})
				}
			})
		})
		ui.Show(func() bool {
			a.rev.Get()
			a.composer.Get()
			st := a.local.Get(k)
			return st.DraftUnconfirmed && st.Draft == a.composer.Get() && !a.draining[k]
		}, func() {
			ui.Text(S("composer.sendUnconfirmed")).Style(style.FontSize(FontLabel), style.TextColor(a.pal.Blocked))
		})
		ui.DynamicOn(func() string {
			a.rev.Get()
			sig := queuedSignature(a.queuedOf(k))
			if a.queuePausedAt(k) {
				sig += "|paused"
			}
			if a.queueBacklogExpanded {
				sig += "|expanded"
			}
			return sig
		}, func(string) {
			a.composerQueue(k)
		})
		ui.DynamicOn(func() commandMenuKey {
			a.rev.Get()
			return a.commandMenuKey(k)
		}, func(key commandMenuKey) {
			if !key.active {
				return
			}
			a.commandMenuView(k)
		})
		ui.Show(func() bool {
			a.rev.Get()
			a.composer.Get()
			on, cp := a.reachable(k), a.capsOf(k)
			return !(on && !cp.Has(core.CapSend) && a.composer.Get() == "")
		}, func() {
			ui.Column().Key("composer-glass").Style(style.Padding(Space4, Space8, Space4, Space8), style.Gap(Space4), style.Radius(RadiusPanel), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: Space16, Spread: 0, Color: a.pal.Shadow.Alpha(.18)})).Material(a.pal.composerGlass()).OnFileDrop(func(files []string) {
				a.addAttachmentPaths(k, files)
			}).Children(func() {
				ui.DynamicOn(func() string {
					a.rev.Get()
					return attachmentSignature(a.attachmentsOf(k))
				}, func(sig string) {
					if sig == "" {
						return
					}
					a.composerAttachmentStrip(k)
				})
				a.composerEditor(k, composerEditorMaxHeight(h))
				size := max(composerFooterControl, a.tapMin())
				footerGap := Space8
				if a.phone() {
					footerGap = Space4
				}
				ui.Row().Key("composer-footer").Style(style.Gap(footerGap), style.MinHeight(size), style.Align(style.Center)).Children(func() {
					if a.capsOf(k).Has(core.CapSend) {
						a.composerAttachButton(k, size)
					}
					a.composerContext(size)
					ui.DynamicOn(func() composerHistoryKey {
						a.rev.Get()
						a.transcript.Get()
						on, cp := a.reachable(k), a.capsOf(k)
						return composerHistoryKey{
							history: promptHistorySignature(a.promptHistory(k)),
							show:    on && cp.Has(core.CapSend) && a.local.Err() == nil,
						}
					}, func(hk composerHistoryKey) {
						if hk.show {
							a.composerHistoryButton(k, size)
						}
					})
					ui.Show(func() bool {
						a.rev.Get()
						a.preview.Get()
						on, cp := a.reachable(k), a.capsOf(k)
						if a.composerActionKind(k) != composerActionSend {
							return true
						}
						return cp.Has(core.CapSend) || !on && !a.sourceOf(k.Source).Kind.ReadOnly()
					}, func() {
						a.composerActionButton(k, size)
					})
				})
			})
		})
	})
}

func (a *App) composerEditor(k core.SessionKey, maxHeight float32) {
	enterSends := a.composerEnterSends()
	in := a.textArea(a.composer)
	returnKey := ui.ReturnDefault
	if enterSends {
		returnKey = ui.ReturnSend
	}
	in.Lines(1, 100).Placeholder(func() string {
		a.rev.Get()
		return a.composerPlaceholder(k)
	}).ReturnKey(returnKey)
	minHeight, padV := float32(36), Space4
	if a.phone() {
		minHeight, padV = 40, Space8
	}
	in.Element = in.Element.Style(style.Width(style.Fill), style.MinHeight(minHeight), style.MaxHeight(maxHeight), style.Padding(padV, Space8), style.FixedLineHeight(21), style.FontSize(FontInput), style.Radius(RadiusControl), style.BorderWidth(0), style.BorderColor(style.Transparent), style.Background(style.Transparent))
	in.Label(S("composer.label")).Description(a.composerKeys())
	in.OnChange(func() {
		a.commandIndex = 0
		a.commandSuppressed = ""
		if a.phone() {
			a.scheduleDraftSave(k, a.composer.Peek())
		} else {
			a.saveDraft()
		}
	})
	in.OnPaste(func(text string) bool {
		return a.pasteIntoComposer(k, text)
	})
	in.OnTextKey(func(key ui.TextKey) bool {
		if a.composerCommandKey(k, key) {
			return true
		}
		if key.Key == ui.KeyUp && key.Mods == 0 && a.composer.Get() == "" && a.hasSel.Get() && a.selected.Get() == k && !a.termOpen.Get() && a.capsOf(k).Has(core.CapSend) {
			if text := a.previousPrompt(k); text != "" {
				key.SetText(text)
				a.saveDraft()
				return true
			}
		}
		if a.composerSubmitChord(key.Key, key.Mods) {
			if a.selected.Get() == k && a.hasSel.Get() {
				a.composer.Set(key.Text())
				a.send()
				key.SetText(a.composer.Get())
			}
			return true
		}
		if enterSends && key.Key == ui.KeyEnter && (key.Mods == ui.Ctrl || key.Mods == ui.Cmd) {
			start, end := in.TextSelection()
			in.ReplaceText(start, end, "\n")
			return true
		}
		if a.handleShortcutKey(key.Mods, key.Key) {
			return true
		}
		return false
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
	open := a.routeOpen
	if open == nil {
		open = ui.NewSignal(false)
	}
	// The response metadata is a memo over the transcript and preview: the
	// place poll below wakes the footer without rescanning a long transcript.
	meta := ui.NewMemo(func() composerResponseMeta {
		events, preview := a.transcript.Get(), a.preview.Get()
		model, provider, _, effort := latestResponseMetadata(events, preview)
		m := composerResponseMeta{model: model, provider: provider, effortLevel: effort.Level, effortRaw: effort.Raw}
		m.usage, m.hasUsage = core.AggregateTokenUsage(events, preview)
		return m
	})
	place := ui.NewSignal(uint64(0))
	// A remote runtime's listing does not carry a branch, and the composer's
	// place tick refreshes it off the UI thread so a switch in a remote
	// terminal reaches the footer like a local one. The maps are touched only
	// on the UI thread: the goroutine hands its answer back through a.update.
	type remoteBranchEntry struct {
		branch, cwd string
		ok          bool
		at          time.Time
	}
	liveBranches := map[core.SessionKey]remoteBranchEntry{}
	var branchMu sync.Mutex
	branchFetching := map[core.SessionKey]bool{}
	placeKey := func() string {
		s, ok := a.session()
		if !ok || a.terminalOnly() || s.Cwd == "" {
			return ""
		}
		branch := s.GitBranch
		src := a.sourceOf(s.Source)
		if isLocalSource(src) && (branch == "" || src.Kind == core.KindHerdrTUI) {
			if b, ok := herdrtui.LocalBranch(s.Cwd); ok {
				branch = b
			}
		} else if e, ok := liveBranches[s.Key()]; ok && e.cwd == s.Cwd && e.ok && e.branch != "" {
			branch = e.branch
		}
		return s.Cwd + "\x00" + branch
	}
	lastPlace := placeKey()
	refreshRemoteBranch := func() {
		s, ok := a.session()
		if !ok || a.terminalOnly() || s.Cwd == "" {
			return
		}
		src := a.sourceOf(s.Source)
		if isLocalSource(src) {
			return
		}
		conn, ok := a.client.Conn(s.Source)
		if !ok || conn.State != client.StateConnected {
			return
		}
		reader, ok := conn.Adapter.(adapter.BranchReader)
		if !ok {
			return
		}
		k := s.Key()
		branchMu.Lock()
		if branchFetching[k] {
			branchMu.Unlock()
			return
		}
		branchFetching[k] = true
		branchMu.Unlock()
		prev, had := liveBranches[k]
		cl := a.client
		go func() {
			ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
			defer cancel()
			branch, found := reader.Branch(ctx, s)
			branchMu.Lock()
			delete(branchFetching, k)
			branchMu.Unlock()
			// A quiet poll that finds the same branch schedules nothing on the
			// UI thread: no update, no repaint, and the open card stays still.
			if had && prev.branch == branch && prev.cwd == s.Cwd && prev.ok == found {
				return
			}
			a.updateQuiet(func() {
				if a.client != cl {
					return
				}
				liveBranches[k] = remoteBranchEntry{branch: branch, cwd: s.Cwd, ok: found, at: time.Now()}
				if key := placeKey(); key != lastPlace {
					lastPlace = key
					place.Set(place.Peek() + 1)
				}
			})
		}()
	}
	// A branch switched in a terminal changes no session notice, so the open
	// session's local place is re-read on a quiet tick while the window shows.
	ui.Watch(func() bool { return ui.Current().WindowHidden().Get() }, func(hidden, _ bool) {
		if hidden {
			return
		}
		c := ui.Current()
		var cancel func()
		stopped := false
		var schedule func()
		schedule = func() {
			cancel = c.After(placePollInterval, func() {
				if stopped {
					return
				}
				if a.hasSel.Peek() && !a.terminalOnly() {
					refreshRemoteBranch()
					a.requestChatChangesRefresh()
					if key := placeKey(); key != lastPlace {
						lastPlace = key
						place.Set(place.Peek() + 1)
					}
				}
				schedule()
			})
		}
		schedule()
		ui.OnCleanup(func() {
			stopped = true
			if cancel != nil {
				cancel()
			}
		})
	})
	ui.Watch(func() bool { return ui.Current().WindowActive().Get() }, func(active, was bool) {
		if active && !was {
			if key := placeKey(); key != lastPlace {
				lastPlace = key
				place.Set(place.Peek() + 1)
			}
		}
	})
	ui.DynamicOn(func() composerContextKey {
		a.rev.Get()
		place.Get()
		m := meta.Get()
		s, has := a.session()
		model, provider := m.model, m.provider
		effort := core.Reasoning{Level: s.ThinkingEffort, Raw: s.ThinkingRaw}
		modelLive := false
		if has && s.Model != "" {
			model, provider = s.Model, s.Provider
			modelLive = true
		}
		if effort.Raw == "" && effort.Level == "" {
			effort = core.Reasoning{Level: m.effortLevel, Raw: m.effortRaw}
		}
		branch := s.GitBranch
		if has && s.Cwd != "" {
			src := a.sourceOf(s.Source)
			// A herdr pane's branch comes from the repository its terminal
			// runs in, so re-reading keeps it current between list refreshes.
			// Local panes read this machine's HEAD; remote panes use the last
			// far-side reading from the adapter. Other runtimes may report
			// their own branch; only fill one they left empty.
			if isLocalSource(src) && (branch == "" || src.Kind == core.KindHerdrTUI) {
				if b, ok := herdrtui.LocalBranch(s.Cwd); ok {
					branch = b
				}
			} else if e, ok := liveBranches[s.Key()]; ok && e.cwd == s.Cwd && e.ok && e.branch != "" {
				branch = e.branch
			}
		}
		rawProvider := provider
		key := composerContextKey{
			key: a.selected.Get(), hasSession: has, agent: s.Agent, cwd: s.Cwd, branch: branch,
			model: model, provider: providerLabel(provider), modelLive: modelLive,
			effortLevel: effort.Level, effortRaw: effort.Raw,
		}
		if has && s.ContextUsage != nil && s.ContextUsage.Size > 0 {
			// Used < 0 means the runtime reported the window but not its
			// occupancy: keep the size so the ring shows an empty window
			// instead of claiming the source reports nothing.
			used := s.ContextUsage.Used
			if used < 0 {
				used = 0
			}
			key.hasContext, key.used, key.size = true, used, s.ContextUsage.Size
			key.contextUnmeasured = s.ContextUsage.Used < 0
		} else if has && s.ContextUsage != nil && s.ContextUsage.Used > 0 {
			// Occupancy with no known window (a runtime that reported tokens
			// without a catalog window): still show the count.
			key.hasContext, key.used, key.size = true, s.ContextUsage.Used, 0
			key.contextCountOnly = true
		}
		if has && s.TokenUsage != nil && s.TokenUsage.HasUsage() {
			key.tokenUsage, key.hasUsage = *s.TokenUsage, true
		} else if m.hasUsage {
			key.tokenUsage, key.hasUsage = m.usage, true
		}
		if key.hasUsage && !key.tokenUsage.CostKnown {
			if kind, ok := history.AgentKind(s.Agent); ok {
				evModel, evProvider := m.model, m.provider
				if evModel == "" {
					evModel, evProvider = model, rawProvider
				}
				key.tokenUsage = history.CostedUsage(kind, evModel, evProvider, key.tokenUsage)
			}
		}
		return key
	}, func(k composerContextKey) {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center)).Children(func() {
			if k.hasSession && k.agent != "" {
				if _, known := agentIcon(k.agent); known {
					withTip(ui.Row().Style(style.NoShrink(true)).Label(k.agent), k.agent).Children(func() {
						agentMark(k.agent, 12)
					})
				}
			}
			if k.hasSession && !a.phone() {
				// A phone's footer has room for the ring, the model and the
				// actions; the project path and branch stay in the desktop line
				// (the session details panel still has them).
				a.composerPlace(k)
			}
			ui.Spacer()
			if !k.hasSession {
				return
			}
			a.composerRoute(size, k, open)
		})
	})
}
func (a *App) composerPlace(k composerContextKey) {
	dir := k.cwd
	if dir == "" {
		return
	}
	w, _ := windowSize()
	label := cwdTail(dir, w*0.35)
	if label == "" {
		return
	}
	ui.Row().Style(style.Shrink(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center)).Children(func() {
		ui.Icon(icon("folder")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3.Alpha(.8)), style.NoShrink(true))
		withTip(ui.Text(label).Style(style.FontSize(composerFooterFont), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Shrink(1), style.MinWidth(0)), dir).Selectable()
	})
	if k.branch != "" {
		ui.Row().Style(style.Shrink(1), style.MinWidth(0), style.Gap(Space4), style.Align(style.Center)).Children(func() {
			ui.Icon(icon("branch")).Style(style.Width(10), style.Height(10), style.TextColor(a.pal.Text3.Alpha(.8)), style.NoShrink(true))
			withTip(ui.Text(k.branch).Style(style.FontSize(composerFooterFont), style.TextColor(a.pal.Text3), style.MaxLines(1), style.Shrink(1), style.MinWidth(0)), S("composer.branch")+": "+k.branch)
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

// composerActionKind is which state the footer's one action button is in:
// Send when the composer can submit, Stop while a turn runs with an empty
// composer, and Stopping while the interrupt is in flight.
type composerActionKind int

const (
	composerActionSend composerActionKind = iota
	composerActionStop
	composerActionStopping
)

// composerSwitchGuard is how long the shared action button refuses a click
// that turns into Stop immediately after a send or queue. A double click on
// Send must not land its second click on Stop and interrupt the turn.
const composerSwitchGuard = 350 * time.Millisecond

// composerActionState is the action button's whole visible state, read fresh
// from the session, preview and composer signals. A running turn only offers
// Stop while the composer is empty: typed text, a draft, or attachments mean
// the person is composing a follow-up to queue, not asking to end the turn.
func (a *App) composerActionState(k core.SessionKey) (kind composerActionKind, label, hint string, enabled, busy, stopping bool) {
	a.rev.Get()
	a.preview.Get()
	a.composer.Get()
	if a.stopInFlight(k) {
		return composerActionStopping, S("composer.stopping"), "", false, false, true
	}
	on, cp := a.reachable(k), a.capsOf(k)
	writable := on && cp.Has(core.CapSend) && a.local.Err() == nil
	// A send or command already in flight owns the button: it stays disabled
	// and says so even while the runtime still reports the previous turn
	// working, instead of offering Stop over a delivery that is not settled.
	if a.draining[k] || a.runningCommands[k] {
		return composerActionSend, S("composer.sending"), "", false, true, false
	}
	s, ok := a.client.Session(k)
	streaming := a.preview.Peek() != nil && a.preview.Peek().Streaming
	// A turn in progress is what the Stop button stops. Background work the
	// turn left behind (a background process, a delegated subagent) is not a
	// turn: session.interrupt would not touch it, and offering Stop for it
	// would promise something it cannot do. The composer stays a Send there,
	// with a placeholder that names what is still running.
	turnRunning := ok && s.Status == core.StatusWorking || streaming
	running := ok && s.Status.Running() || streaming
	atts := a.attachmentsOf(k)
	hasAttachments := len(atts) > 0
	hasContent := strings.TrimSpace(a.composer.Get()) != "" || hasAttachments
	if turnRunning && !hasContent && writable && cp.Has(core.CapInterrupt) {
		return composerActionStop, S("composer.stop"), "", true, false, false
	}
	label = S("composer.send")
	blocked := a.promptBlocked(k)
	if blocked != "" {
		hint = S(blocked)
	}
	unsupported := hasAttachments && !cp.Has(core.CapAttachments)
	if unsupported {
		hint = S("attachment.unsupported")
	}
	if running && hasContent && !unsupported && blocked == "" {
		hint = S("composer.queueHint")
		if !turnRunning {
			// Background work is not a turn: the message starts a new turn
			// rather than waiting behind anything.
			hint = S("composer.backgroundHint")
		}
	}
	enabled = writable && hasContent && !unsupported && blocked == ""
	return composerActionSend, label, hint, enabled, false, false
}

// composerActionKind is the state alone, for visibility checks.
func (a *App) composerActionKind(k core.SessionKey) composerActionKind {
	kind, _, _, _, _, _ := a.composerActionState(k)
	return kind
}

// composerActionButton is the one action at the footer's right edge: Send and
// Stop are two states of the same glass pill, not two buttons that trade
// places as a turn starts and ends.
func (a *App) composerActionButton(k core.SessionKey, size float32) {
	label := func() string {
		_, label, _, _, _, _ := a.composerActionState(k)
		return label
	}
	hint := func() string {
		kind, _, hint, _, _, _ := a.composerActionState(k)
		if kind != composerActionSend {
			return ""
		}
		return hint
	}
	enabled := func() bool {
		_, _, _, enabled, _, _ := a.composerActionState(k)
		return enabled
	}
	tooltip := func() string {
		kind, label, hint, _, _, _ := a.composerActionState(k)
		if kind == composerActionSend {
			t := label + "\n" + a.composerKeys()
			if hint != "" {
				t += "\n" + hint
			}
			return t
		}
		return label
	}
	button := withTip(ui.ButtonBase().Style(style.Height(size), style.MinWidth(size), style.Width(size), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill), style.Hover(style.Scale(1.035)), style.Pressed(style.Scale(.94)), ui.Animate(colourTransition())).Label(label).Description(hint), tooltip).Disabled(func() bool { return !enabled() }).DimDisabled(false).FocusRing(true)
	button.MaterialFunc(func() ui.Material {
		// Reading the tone tracks the session, preview and composer, so a state
		// change repaints the orb even when Reduce Motion holds it still. The
		// shell itself is neutral: the colour is the liquid drawn inside it.
		return orbShellMaterial{shell: a.pal.orbShell(), tone: a.composerOrbTone(k)}
	})
	orb := &composerOrbPaint{}
	button = button.Draw(func(p *ui.Painter, r ui.Rect) {
		orb.paint(p, r, a, k)
	})
	button.OnClick(func() {
		kind, _, _, _, _, _ := a.composerActionState(k)
		switch kind {
		case composerActionStop:
			if a.stopGuarded(k) {
				return
			}
			a.stopTurn()
		case composerActionSend:
			a.send()
		}
	})
}

// noteComposerDispatch records a send or queue for the switch guard.
func (a *App) noteComposerDispatch(k core.SessionKey) {
	if a.lastDispatch == nil {
		a.lastDispatch = map[core.SessionKey]time.Time{}
	}
	a.lastDispatch[k] = time.Now()
}

// stopGuarded reports whether Stop is still inside the brief lockout after
// Send, so a double click cannot end the turn it just queued a message for.
func (a *App) stopGuarded(k core.SessionKey) bool {
	at, ok := a.lastDispatch[k]
	return ok && time.Since(at) < composerSwitchGuard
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
func (a *App) composerRoute(size float32, k composerContextKey, open *ui.Signal[bool]) {
	depth := effortLabel(k.effortLevel)
	if depth == "" {
		depth = k.effortRaw
	}
	known := k.hasContext && !k.contextUnmeasured && !k.contextCountOnly
	fraction := float64(0)
	if known {
		fraction = float64(k.used) / float64(k.size)
	}
	w, _ := windowSize()
	model, provider := k.model, k.provider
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
	if summary == "" {
		summary = S("composer.routeEmpty")
	}
	detail := providerLabelJoin(provider, label)
	if detail == "" {
		detail = S("composer.routeUnset")
	}
	if known {
		detail += "\n" + fmt.Sprintf(S("composer.contextTokens"), view.Tokens(int(k.used)), view.Tokens(int(k.size)))
	} else if k.hasContext && k.contextUnmeasured {
		detail += "\n" + fmt.Sprintf(S("composer.contextWindowTokens"), view.Tokens(int(k.size)))
	} else if k.hasContext && k.contextCountOnly {
		detail += "\n" + fmt.Sprintf(S("composer.contextUsedTokens"), view.Tokens(int(k.used)))
	} else {
		detail += "\n" + S("composer.contextUnavailable")
	}
	trigger := withTip(ui.ButtonBase().Style(style.Height(size), style.Padding(0, Space8), style.Gap(Space4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Radius(RadiusPill)).Label(S("composer.route")+": "+summary), detail)
	trigger.OnClick(func() {
		if open.Peek() {
			open.Set(false)
			return
		}
		a.setRouteStage(routePickerView)
		open.Set(true)
	})
	trigger.Expanded(open)
	trigger = withOpenGlassMaterial(trigger, open, a.pal.controlGlass(), a.pal.controlGlassHover(), a.pal.controlGlassPressed())
	trigger.FocusRing(true)
	trigger.Children(func() {
		// The footer keeps only the ring: the exact percentage and bar belong
		// to the details card, not the line under the editor.
		a.contextRing(fraction, known)
		if summary != "" {
			ui.Text(summary).Style(style.FontSize(composerFooterFont), style.TextColor(a.pal.Text2), style.MaxLines(1), style.Shrink(1), style.MinWidth(0))
		}
	})
	a.popover(trigger, open, func(panel ui.Element) {
		a.routePickerCard(panel, k, open)
	}, ui.Placement{Side: ui.SideTop, Align: style.End, Offset: Space8})
	ui.Watch(func() bool { return open.Get() }, func(v, wasOpen bool) {
		// The watch runs once as it is made: only a menu that closes hands
		// the keyboard back, not one that was never open.
		if !v && wasOpen {
			a.resetRoutePicker()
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
	case !a.reachable(k):
		return S("composer.placeholderOffline")
	case s.Status == core.StatusWorking:
		return S("composer.placeholderWaiting")
	case s.Status == core.StatusBackground:
		return S("composer.placeholderBackground")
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
