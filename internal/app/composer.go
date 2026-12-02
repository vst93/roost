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

func composerHeight(height float32, expanded bool) (int, int, float32) {
	if expanded {
		return 3, 12, min(float32(270), height*.32)
	}
	return 1, 4, min(float32(106), height*.18)
}

// composerRingShown reports whether the editor has the keyboard focus and
// should show it, so the ring means "typing goes here" and not "the mouse
// clicked here". A hidden composer (focus layout) has nothing to ring.
func (a *App) composerRingShown(editor ui.Element) bool {
	if a.readingFocus {
		return false
	}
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
	ui.Column(c.Key("composer-area")).Hidden(a.readingFocus).Padding(Space12, Space24, Space12, Space24).Gap(Space8).Children(func() {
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
		// One surface: the shell is the only frame, and the editor inside it
		// paints the same colour so the two never read as nested boxes.
		//
		// The composer is the one place a material earns its cost. It is the
		// biggest thing on screen and it sits over the transcript's last lines,
		// so prose scrolling under it stays visible as it goes: that is the whole
		// argument for glass, and it is spent here rather than sprinkled over
		// every card.
		shell := ui.Column(c).Padding(Space8, Space12).Gap(Space8).Radius(RadiusPanel)
		if a.glass(c) {
			shell = shell.Material(glass.Glass{})
		} else {
			shell = shell.Background(a.pal.Elevated)
		}
		shell.Border(1, a.pal.Hairline).Children(func() {
			lo, hi, maxHeight := composerHeight(h, a.composerExpanded)
			if h < 600 && (len(st.Queue) > 0 || len(asks) > 0) {
				maxHeight = min(maxHeight, 90)
			}
			// TextArea's theme supplies an 80px minimum. Explicitly clear that minimum
			// so Lines can actually grow from one line, then scroll at the bound.
			// The floor comes *after* MinHeight(0): the text area's theme
			// supplies an 80-point minimum that Lines must be able to grow
			// past, and on a phone the visible row still has to be a thumb's.
			// One line at 44 on a phone, one line at 21 on a desktop.
			in := a.textArea(c.Key(struct {
				Name   string
				Target core.SessionKey
			}{"composer", k}), &a.composer).
				Lines(lo, hi).MinHeight(0).MaxHeight(maxHeight).Padding(Space8, Space8).
				MinHeight(a.tapMin()).
				FixedLineHeight(21).FontSize(FontInput).Label(S("composer.label")).Placeholder(S("composer.placeholder")).
				Border(0, ui.Transparent)
			// Over a material the editor paints nothing, so the shell's glass is
			// what shows through; without one it paints the same elevated grey as
			// its shell, so the two never read as nested boxes.
			if !a.glass(c) {
				in.Background(a.pal.Elevated)
			}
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
			if a.composerFocus && !a.readingFocus {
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
				expand := S("composer.expand")
				if a.composerExpanded {
					expand = S("composer.collapse")
				}
				if a.button(c, expand).FontSize(11).Clicked() {
					a.composerExpanded = !a.composerExpanded
					a.composerFocus = true
				}
				if writable && caps.Has(core.CapInterrupt) && (a.turnRunning() || a.stopInFlight(k)) {
					// While a stop is in flight the action stays on screen but
					// disabled, and says what it is doing: the runtime is still
					// reporting the turn as running until the interrupt lands.
					stopping := a.stopInFlight(k)
					label := S("composer.stop")
					if stopping {
						label = S("composer.stopping")
					}
					// A square drawing, not the word "Stop": the two composer
					// actions are the window's primary pair, and one of them
					// being a word beside an icon reads as a mistake. The name
					// stays the label, so the action is still announced.
					if b := iconSquare(c, "stop", label, TouchTarget); b.Disabled(stopping).Clicked() {
						a.stopTurn()
					}
				}
				// A read-only source exposes no send action. An offline connection keeps
				// the normal action disabled while the person's local editor stays usable.
				if caps.Has(core.CapSend) || (!online && !a.sourceOf(k.Source).Kind.ReadOnly()) {
					// The primary action is the accent-filled square with the
					// paper plane in it. Built with an empty label and named
					// explicitly, as every icon button here is: PrimaryButton's
					// own label is its accessible name and its text.
					send := a.primaryButton(c, "").Label(label).Size(TouchTarget, TouchTarget)
					send.Children(func() { ui.Icon(c, icon("send")).Size(16, 16) })
					if send.Disabled(!writable || strings.TrimSpace(a.composer) == "").Clicked() {
						a.send()
					}
				}
			})
		})
	})
	a.readingFocusView(c)
}
