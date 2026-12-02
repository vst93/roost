package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

// Only deliberate submit chords send. Shift/Alt+Enter remain editing keys;
// Escape is navigation, never an implicit request to interrupt a runtime.
func composerSubmit(key ui.Key, mods ui.Modifiers) bool {
	return key == ui.KeyEnter && (mods == 0 || mods == ui.Ctrl || mods == ui.Cmd)
}

func composerEditorMaxHeight(height float32) float32 {
	// The editor grows with its content. Once the whole input module reaches
	// about 60% of the viewport, only the text area scrolls.
	return max(float32(44), height*.60-56)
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
		if !a.following {
			ui.Row(c).Justify(ui.Center).Children(func() {
				e := a.pal.Elevation(ui.Row(c).Padding(Space8, Space16).Radius(RadiusPill).
					Background(a.pal.Elevated).Children(func() {
					ui.Text(c, S("chat.latest")).FontSize(12).TextColor(a.pal.Text2)
				}))
				if e.Clicked() {
					a.following = true
					a.list.FollowEnd = true
					a.list.ScrollToEnd()
					a.refresh()
				}
			})
		}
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
			ui.Text(c, S("composer.readonlyHint")).FontSize(11).TextColor(a.pal.Text3)
			if a.composer == "" {
				return
			}
		}
		label, hint := a.composerDelivery(k, st)
		writable := online && caps.Has(core.CapSend) && a.local.Err() == nil
		unsaved := a.local.Err() != nil || st.Draft != a.composer
		// The editor and its tools share one pane on the reading column.
		shell := ui.Column(c).Padding(Space8, Space12).Gap(Space4).Radius(RadiusPanel).
			Material(glass.Glass{Tint: a.pal.Panel.Alpha(0.78)})
		shell.Children(func() {
			maxHeight := composerEditorMaxHeight(h)
			// TextArea's theme supplies an 80px minimum. Explicitly clear that minimum
			// so Lines can actually grow from one line, then scroll at the bound.
			// The floor comes *after* MinHeight(0): the text area's theme
			// supplies an 80-point minimum that Lines must be able to grow
			// past, and on a phone the visible row still has to be a thumb's.
			// The editor is at least one comfortable control row tall and grows
			// from its actual content before becoming internally scrollable.
			in := a.textArea(c.Key(struct {
				Name   string
				Target core.SessionKey
			}{"composer", k}), &a.composer).
				Lines(1, 100).MinHeight(0).MaxHeight(maxHeight).Padding(Space8, Space8).
				MinHeight(maxf(44, a.tapMin())).
				FixedLineHeight(21).FontSize(FontInput).Label(S("composer.label")).Placeholder(S("composer.placeholder")).
				Border(0, ui.Transparent).Background(ui.Transparent)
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
			// Delivery detail lives in the queue/approval panel. Keep only the immediate
			// action and editing shortcut here, rather than repeat a full warning twice.
			if writable && len(st.Queue) == 0 && hint != S("composer.hint") {
				ui.Text(c, hint).FontSize(11).TextColor(a.pal.Text2)
			}
			ui.Row(c).Gap(Space8).AlignItems(ui.Center).Children(func() {
				keys := S("composer.newlineKey")
				if writable {
					keys = fmt.Sprintf(S("composer.editKeys"), label)
				}
				ui.Text(c, keys).FontSize(11).TextColor(a.pal.Text3).Grow(1)
				// A saved draft needs no sentence of its own: the status text
				// only appears when it says something the person must act on.
				unsavedStatus := ""
				if a.local.Err() != nil {
					unsavedStatus = S("composer.unsaved")
				} else if unsaved {
					unsavedStatus = S("composer.unsaved")
				}
				if unsavedStatus != "" {
					ui.Text(c, unsavedStatus).FontSize(11).TextColor(a.pal.Blocked)
					if a.local.Err() == nil && a.button(c, S("composer.retrySave")).FontSize(11).Clicked() {
						a.saveDraft()
					}
				} else if a.composer != "" {
					// Saved: a quiet check instead of a line of text.
					ui.Icon(c, icon("check")).Size(11, 11).TextColor(a.pal.Done).Label(S("composer.saved"))
				}
				running := a.turnRunning() || a.stopInFlight(k)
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
					// The primary action is the accent-filled square with the
					// paper plane in it. Built with an empty label and named
					// explicitly, as every icon button here is: PrimaryButton's
					// own label is its accessible name and its text.
					send := a.primaryButton(c, "").Label(label).Tooltip(label).Padding(0).Size(TouchTarget, TouchTarget).Radius(RadiusPill)
					send.Children(func() { ui.Icon(c, icon("send")).Size(16, 16) })
					if send.Disabled(!writable || strings.TrimSpace(a.composer) == "").Clicked() {
						a.send()
					}
				}
			})
		})
	})
}
