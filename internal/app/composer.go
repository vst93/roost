package app

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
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
				a.composerContext(c, size, running, !unsaved && a.composer != "")
				if canStop {
					a.composerStopButton(c.Key("stop"), size, stopping)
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
		FixedLineHeight(21).FontSize(FontInput).Label(S("composer.label")).Placeholder(S("composer.placeholder")).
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

func (a *App) composerContext(c *ui.Context, size float32, running, saved bool) {
	ui.Row(c).Grow(1).MinWidth(0).Gap(Space8).AlignItems(ui.Center).Children(func() {
		if running {
			ui.Row(c).Gap(Space4).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Box(c).Size(6, 6).Radius(RadiusPill).Background(a.pal.Working)
				ui.Text(c, S("composer.working")).FontSize(FontLabel).TextColor(a.pal.Working).
					Tooltip(S("composer.workingHint")).MaxLines(1)
			})
		}
		if s, ok := a.session(); ok {
			model, provider, tokens, historyEffort := latestResponseMetadata(a.transcript, a.preview)
			if s.Model != "" {
				model, provider = s.Model, s.Provider
			}
			// The live report wins; a saved session that records the depth on
			// its responses is the fallback, which is what makes a read-only
			// history show its model and thinking depth at all.
			effort := core.Reasoning{Level: s.ThinkingEffort, Raw: s.ThinkingRaw}
			if effort.Raw == "" && effort.Level == "" {
				effort = historyEffort
			}
			provider = providerLabel(provider)
			var parts []string
			if model != "" {
				if provider != "" {
					parts = append(parts, provider)
				}
				parts = append(parts, model)
			}
			if effort.Level != "" {
				parts = append(parts, effortLabel(effort.Level))
			} else if effort.Raw != "" {
				parts = append(parts, effort.Raw)
			}
			if s.Agent != "" && s.Agent != model {
				parts = append(parts, s.Agent)
			}
			meta := strings.Join(parts, " · ")
			ui.Text(c, meta).FontSize(FontLabel).TextColor(a.pal.Text2).Grow(1).Shrink(1).MinWidth(0).
				SingleLine().Ellipsis("…").Tooltip(meta)
			a.contextDetails(c.Key(a.selected), size, s, model, provider, tokens, effort)
		}
		if saved {
			label := S("composer.saved")
			ui.Icon(c, icon("check")).Size(Space12, Space12).Shrink(0).TextColor(a.pal.Done).Label(label).Tooltip(label)
		}
	})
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
