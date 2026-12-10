package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func TestComposerReportsContextAtNarrowWidths(t *testing.T) {
	for _, reported := range []bool{false, true} {
		a := r11App(t, 3, core.Event{ID: "reply", Role: core.RoleAssistant, Kind: core.EventMessage,
			Model: "last-recorded-model", Provider: "openai", Tokens: &core.Tokens{In: 300, Out: 40}})
		a.selected.ID, a.platform = "b", "ios"
		s, _ := a.session()
		s.Status, s.Cwd = core.StatusWorking, "/workspace/project"
		label, want, provider := S("composer.context"), S("composer.contextUnavailable"), "OpenAI"
		if reported {
			s.Model, s.Provider, provider = "a-long-model-identifier", "openrouter", "OpenRouter"
			s.ContextUsage = &core.ContextUsage{Used: 42000, Size: 100000}
			label = fmt.Sprintf(S("composer.contextPercent"), 42.0)
			want = fmt.Sprintf(S("composer.contextTokens"), 42000, 100000)
		}
		a.client.Apply(core.Notice{Source: s.Source, Session: s.ID, SessionInfo: &s, Status: s.Status})
		a.composer = "Saved follow-up"
		a.saveDraft()
		a.refreshTranscript()
		waitLoad(t, a)
		tt := ui.NewTester(a.View, 320, 740)
		tt.Frame()
		b, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok || b.Bounds.H < TouchTarget || !rectInside(b.Bounds, 320, 740) {
			t.Fatalf("context trigger unavailable: %+v (%v)", b, tt.Texts())
		}
		if b.Description != want {
			t.Fatalf("context ring should expose token usage to assistive technology: %+v", b)
		}
		for _, action := range []string{S("composer.stop")} {
			btn, ok := tt.AccessByRole(ui.RoleButton, action)
			if !ok || !rectInside(btn.Bounds, 320, 740) {
				t.Fatalf("%s squeezed out by footer context: %+v", action, btn)
			}
		}
		if _, ok := tt.Find("42%"); reported && ok {
			t.Fatal("the ring should stand alone at phone width")
		}
		tt.ClickAt(b.Bounds.X+b.Bounds.W/2, b.Bounds.Y+b.Bounds.H/2)
		tt.Frame()
		// The provider moved into the model's panel; the window and the route's
		// own numbers are what the ring's panel answers with.
		for _, text := range []string{want, providerLabel(provider), s.Cwd, fmt.Sprintf(S("composer.responseTokens"), "300", "40")} {
			if rect, ok := tt.Find(text); !ok || !rectInside(rect, 320, 740) || rect.Y+rect.H > b.Bounds.Y {
				t.Fatalf("context detail %q unavailable above composer: %+v (%v)", text, rect, tt.Texts())
			}
		}
		if reported {
			a.platform = "linux"
			desktop := ui.NewTester(a.View, 1240, 820)
			desktop.Frame()
			// The model is its own chip now, and the percentage still rides
			// beside the ring.
			if !desktop.HasText("a-long-model-identifier") || !desktop.HasText("42%") {
				t.Fatalf("desktop footer omitted the model or the percentage: %v", desktop.Texts())
			}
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
			ink      ui.Color
		}{{.3, pal.AccentText}, {.75, pal.Working}, {.95, pal.Blocked}} {
			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(pal.Theme(!pal.isLight()))
				c.Root().Background(pal.conversationCanvas())
				a.contextRing(c, tc.fraction, true)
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
			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(a.theme)
				c.Root().Background(a.pal.Panel)
				a.eventRow(c, e, core.Event{}, float32(width))
			}, width, 820)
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
