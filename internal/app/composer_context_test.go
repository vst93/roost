package app

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"strings"
	"testing"
)

func TestComposerReportsContextAtNarrowWidths(t *testing.T) {
	for _, reported := range // One control carries the route and the window: at a phone's width the
	// ring is what stays, because it is the number that changes by itself.
	[]bool{false, true} {
		a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage, Model: "last-recorded-model", Provider: "openai", Tokens: &core.Tokens{In: 300, Out: 40}})
		k := a.selected.Get()
		k.ID = "b"
		a.selected.Set(k)
		a.platform = "ios"
		s, _ := a.session()
		s.Status, s.Cwd = core.StatusWorking, "/workspace/project"
		want := S("composer.contextUnavailable")
		label := S("composer.route") + ": last-recorded-model"
		if reported {
			s.Model, s.Provider = "a-long-model-identifier", "openrouter"
			s.ContextUsage = &core.ContextUsage{Used: 42000, Size: 100000}
			label = S("composer.route") + ": a-long-model-identifier"
			want = fmt.Sprintf(S("composer.contextTokens"), "42K", "100K")
		}
		a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
		a.composer.Set("Saved follow-up")
		a.saveDraft()
		a.refreshTranscript()
		waitLoad(t, a)
		tt := ui.NewTester(a.View, 320, 740)
		tt.Frame()
		b, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || b.Bounds.H < TouchTarget || !rectInside(b.Bounds, 320, 740) {
			t.Fatalf("route control unavailable: %+v (%v)", b, tt.Texts())
		}
		if !strings.Contains(b.Description, want) {
			t.Fatalf("the route control should expose token usage to assistive technology: %+v", b)
		}
		// A saved follow-up replaces Stop with the queueing Send action.
		send, ok := tt.AccessByRole(ui.RoleButton, S("composer.send"))
		if !ok || send.Disabled || !strings.Contains(send.Description, S("composer.queueHint")) || !rectInside(send.Bounds, 320, 740) {
			t.Fatalf("%s squeezed out by footer context: %+v (%v)", S("composer.send"), send, tt.Texts())
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop")); ok {
			t.Fatalf("a drafted follow-up still offered Stop: %v", tt.Texts())
		}
		a.composer.Set("")
		a.saveDraft()
		a.refresh()
		tt.Frame()
		stop, ok := tt.AccessByRole(ui.RoleButton, S("composer.stop"))
		if !ok || !rectInside(stop.Bounds, 320, 740) {
			t.Fatalf("%s squeezed out by footer context: %+v", S("composer.stop"), stop)
		}
	}
}
func TestContextRingUsesProgressAndSeverityInk(t *testing.T) {
	a := newTestNoSource(t)
	for _, pal := range []Palette{Dark(), Light()} {
		a.pal = pal
		lastPixels := 0
		for _, tc := range []struct {
			fraction float64
			ink      style.Color
		}{{.3, pal.AccentText}, {.75, pal.Working}, {.95, pal.Blocked}} {
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(pal.Theme(!pal.isLight()))
				c.Root().Style(style.Background(pal.conversationCanvas()))
				a.contextRing(tc.fraction, true)
			}, 32, 32)
			img := tt.Image()
			pixels := 0
			for y := range 18 {
				for x := range 18 {
					p := img.RGBAAt(x, y)
					if p.R == tc.ink.R && p.G == tc.ink.G && p.B == tc.ink.B {
						pixels++
					}
				}
			}
			if pixels <= lastPixels {
				t.Fatalf("at %.0f%% the ring painted %d pixels in the expected color after %d", tc.fraction*100, pixels, lastPixels)
			}
			lastPixels = pixels
		}
	}
}
func TestUserBubbleGrowsToNinetyPercentOfReadingColumn(t *testing.T) {
	for _, width := range []int{390, 720, 1040} {
		a := newTestNoSource(t)
		for _, text := range []string{"Hi", strings.Repeat("A wide user message needs space to breathe. ", 20)} {
			e := core.Event{Kind: core.EventMessage, Role: core.RoleUser, Text: text}
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(a.theme)
				c.Root().Style(style.Background(a.pal.Panel))
				a.eventRow(e, core.Event{}, float32(width))
			}, float32(width), 820)
			tt.Frame()
			img := tt.Image()
			widthAtCenter := 0
			for x := 0; x < width; x++ {
				r, g, b, _ := img.At(x, int(Space12)).RGBA()
				if uint8(r>>8) == a.pal.Bubble.R && uint8(g>>8) == a.pal.Bubble.G && uint8(b>>8) == a.pal.Bubble.B {
					widthAtCenter++
				}
			}
			if text == "Hi" && (widthAtCenter < 30 || widthAtCenter >= width/2) {
				t.Errorf("%d: short bubble should fit its text, got %d", width, widthAtCenter)
			}
			if text != "Hi" && (widthAtCenter < width*90/100-4 || widthAtCenter > width*90/100+1) {
				t.Errorf("%d: long bubble width = %d, want 90%%", width, widthAtCenter)
			}
		}
	}
}
