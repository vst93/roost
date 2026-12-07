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
	return fmt.Sprintf(S("composer.newlineKey"), mod)
}

func composerEditorMaxHeight(height float32) float32 {
	// The editor grows with its content. Once the whole input module reaches
	// about 60% of the viewport, only the text area scrolls.
	return max(TouchTarget, height*.60-Space16)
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
			ui.Text(c, S("composer.readonly")).FontSize(11).TextColor(a.pal.Text2)
			if reader := a.historyReader(k); reader != nil {
				a.historyResumeView(c, reader, k)
			} else {
				ui.Text(c, S("composer.readonlyHint")).FontSize(11).TextColor(a.pal.Text3)
			}
			if a.composer == "" {
				return
			}
		}
		label, hint := a.composerDelivery(k, st)
		writable := online && caps.Has(core.CapSend) && a.local.Err() == nil
		unsaved := a.local.Err() != nil || st.Draft != a.composer
		if unsaved {
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).PaddingX(Space12).Children(func() {
				ui.Text(c, S("composer.unsaved")).FontSize(11).TextColor(a.pal.Blocked)
				if a.local.Err() == nil && a.button(c, S("composer.retrySave")).FontSize(11).Clicked() {
					a.saveDraft()
				}
			})
		}
		running := a.turnRunning() || a.stopInFlight(k) || a.preview != nil && a.preview.Streaming
		ui.Column(c).Padding(Space8).Gap(Space4).Radius(RadiusPanel).
			Border(1, a.pal.fieldRim()).Material(a.pal.composerGlass()).
			Shadow(0, 6, Space16, 0, a.pal.Shadow.Alpha(.18)).Children(func() {
			if running {
				ui.Row(c).Padding(Space4, Space8).Gap(Space8).AlignItems(ui.Center).
					Radius(RadiusPill).Background(a.pal.Working.Alpha(.10)).Children(func() {
					if !c.Preferences().ReduceMotion {
						ui.Spinner(c)
					} else {
						ui.Box(c).Size(6, 6).Radius(3).Background(a.pal.Working)
					}
					ui.Text(c, S("composer.working")).FontSize(11).Bold().TextColor(a.pal.Working)
					ui.Text(c, S("composer.workingHint")).FontSize(11).TextColor(a.pal.Text3).Grow(1).MaxLines(1)
				})
			}
			ui.Row(c).Gap(Space4).AlignItems(ui.End).FillWidth().Children(func() {
				maxHeight := composerEditorMaxHeight(h)
				// Replace the theme's tall minimum with one thumb-sized line.
				in := a.textArea(c.Key(struct {
					Name   string
					Target core.SessionKey
				}{"composer", k}), &a.composer).
					Grow(1).MinWidth(0).Lines(1, 100).MinHeight(TouchTarget).MaxHeight(maxHeight).Padding(Space8).
					FixedLineHeight(21).FontSize(FontInput).Label(S("composer.label")).Placeholder(S("composer.placeholder")).
					Description(composerKeys()).Tooltip(composerKeys()).ReturnKey(ui.ReturnDefault).
					Radius(RadiusCard).Border(0, ui.Transparent).Background(ui.Transparent)
				in.OnChange(a.saveDraft)
				in.OnTextKey(func(key ui.TextKey) bool {
					if composerSubmit(key.Key, key.Mods) {
						if a.selected == k && a.hasSel {
							a.composer = key.Text()
							a.send()
							key.SetText(a.composer)
						}
						return true
					}
					return false
				})
				if a.composerFocus {
					in.Focus()
					a.composerFocus = false
				}
				// The toolkit rings every focusable element but a text input, which
				// it marks with a caret alone; on a 14px editor inside a dark shell
				// that caret is easy to miss. Ring the editor here instead, in the
				// theme's ring colour, so Tab into the composer is visible.
				in.DrawOver(func(p *ui.Painter, r ui.Rect) {
					if a.composerRingShown(in) {
						p.FocusRing(r, [4]float32{8, 8, 8, 8})
					}
				})
				if !unsaved && a.composer != "" {
					ui.Box(c).Height(TouchTarget).Center().Children(func() {
						ui.Icon(c, icon("check")).Size(11, 11).TextColor(a.pal.Done).Label(S("composer.saved"))
					})
				}
				if writable && caps.Has(core.CapInterrupt) && running {
					// While a stop is in flight the action stays on screen but
					// disabled, and says what it is doing: the runtime is still
					// reporting the turn as running until the interrupt lands.
					stopping := a.stopInFlight(k)
					label := S("composer.stop")
					if stopping {
						label = S("composer.stopping")
					}
					// Stop is a state action. Give it a quiet warm surface and the
					// same circular footprint as send, instead of a second generic
					// button competing with the editor's primary action.
					b := ui.ButtonBase(c).Size(TouchTarget, TouchTarget).Center().Radius(RadiusPill).
						Label(label).Tooltip(label)
					b.Background(a.pal.Blocked.Alpha(0.14))
					if stopping {
						b.Disabled(true)
					} else if b.Hovered() || b.Pressed() {
						b.Background(a.pal.Blocked.Alpha(0.24))
					}
					b.Children(func() { ui.Icon(c, icon("stop")).Size(15, 15).TextColor(a.pal.Blocked) })
					if b.Clicked() {
						a.stopTurn()
					}
				}
				// A read-only source exposes no send action. An offline connection keeps
				// the normal action disabled while the person's local editor stays usable.
				showSend := strings.TrimSpace(a.composer) != "" || !running
				if showSend && (caps.Has(core.CapSend) || (!online && !a.sourceOf(k.Source).Kind.ReadOnly())) {
					tooltip := label
					if writable {
						tooltip += "\n" + composerKeys()
						if hint != "" {
							tooltip += "\n" + hint
						}
					}
					send := a.primaryButton(c, "").Label(label).Description(hint).Tooltip(tooltip).
						Padding(0, Space12).MinWidth(TouchTarget).Height(TouchTarget).Radius(RadiusPill)
					send.Children(func() {
						if label == S("composer.send") {
							ui.Icon(c, icon("send")).Size(16, 16)
						} else {
							ui.Text(c, S("composer.queue")).FontSize(FontLabel).Bold()
						}
					})
					if send.Disabled(!writable || strings.TrimSpace(a.composer) == "").Clicked() {
						a.send()
					}
				}
			})
			a.composerMetaBar(c)
		})
	})
}

func (a *App) composerMetaBar(c *ui.Context) {
	s, ok := a.session()
	if !ok {
		return
	}
	var chips []string
	if s.Agent != "" {
		chips = append(chips, s.Agent)
	}
	if s.Model != "" {
		chips = append(chips, s.Model)
	}
	if s.ThinkingEffort != "" {
		chips = append(chips, s.ThinkingEffort)
	} else {
		for _, ev := range a.transcript {
			if ev.Kind == core.EventThinking {
				chips = append(chips, S("event.thinking"))
				break
			}
		}
	}
	if s.Runtime != "" {
		chips = append(chips, s.Runtime)
	}
	if len(chips) == 0 {
		return
	}
	ui.Row(c).Padding(0, Space4, 0, Space4).Gap(Space4).AlignItems(ui.Center).FillWidth().Wrap().Children(func() {
		for _, chip := range chips {
			ui.Row(c).Padding(Space4, Space8).Radius(RadiusPill).Border(1, a.pal.Stroke).
				Material(a.pal.chrome()).Children(func() {
				ui.Text(c, chip).FontSize(FontLabel).TextColor(a.pal.Text2).MaxLines(1)
			})
		}
	})
}
