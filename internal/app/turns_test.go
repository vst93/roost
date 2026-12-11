package app

import (
	"fmt"
	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"strings"
	"testing"
	"time"
)

func TestTurnWindowCentersCurrentSelection(t *testing.T) {
	for _, tc := range // Discard connection notices before selecting the fixture transcript.
	[]struct{ current, visible, total, want int }{{0, 5, 12, 0}, {2, 5, 12, 0}, {5, 5, 12, 3}, {11, 5, 12, 7}, {4, 12, 12, 0}} {
		if got := turnWindowStart(tc.current, tc.visible, tc.total); got != tc.want {
			t.Fatalf("turnWindowStart(%d,%d,%d)=%d, want %d", tc.current, tc.visible, tc.total, got, tc.want)
		}
	}
}
func TestTurnPickerJumpsAndTracksScrolling(t *testing.T) {
	var marker turnMarker
	now := time.Now()
	marker.position(now, 16, false)
	marker.position(now, 64, false)
	y := marker.position(now.Add(60*time.Millisecond), 40, false)
	if y <= 16 || y >= 64 || marker.position(now.Add(60*time.Millisecond), 40, false) != y || marker.position(now, 16, true) != 16 {
		t.Fatal("turn marker must retarget from its painted position and respect reduced motion")
	}
	for _, width := range []int{1240, 640, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a := newTest(t)
			waitSessions(t, a)
			a.client.Close()
			a.drainPending()
			a.selected.Set(core.SessionKey{Source: "demo", ID: "s4"})
			a.hasSel.Set(true)
			if width == 390 {
				a.platform = "ios"
			}
			a.following.Set(true)
			for i := 1; i <= 4; i++ {
				a.transcript.Set(append(a.transcript.Get(), core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleUser, Text: fmt.Sprintf("Question %d", i)}, core.Event{ID: fmt.Sprintf("r%d", i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("A paragraph of the reply.\n\n", 30)}))
			}
			tt := ui.NewTester(a.View, float32(width), 820)
			tt.Frame()
			tt.Frame()
			position := func(want int) {
				t.Helper()
				n, ok := tt.AccessNamed(S("turn.title"))
				if !ok || n.Description != fmt.Sprintf(S("turn.position"), want, 4) {
					t.Fatalf("position: got %q (exists=%t), want %d/4", n.Description, ok, want)
				}
			}
			click := func(label string) {
				t.Helper()
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Frame()
			}
			settle := func() {
				for range 65 {
					tt.Advance(16 * time.Millisecond)
					tt.Frame()
					if !a.turnGlide.active {
						return
					}
				}
				t.Fatal("turn scroll did not settle")
			}
			position(4)
			click(S("turn.title"))
			before := a.transcriptScroll.Y()
			click("2 · Question 2")
			tt.Advance(64 * time.Millisecond)
			tt.Frame()
			if !a.turnGlide.active || a.transcriptScroll.Y() >= before {
				t.Fatalf("expected an intermediate scroll offset below %g; got %g, glide=%+v", before, a.transcriptScroll.Y(), a.turnGlide)
			}
			settle()
			position(2)
			if _, ok := tt.Find("Question 2"); !ok || a.following.Get() {
				t.Fatalf("jump did not reveal the prompt; visible=%v glide=%+v scroll=%+v", tt.HasText("Question 2"), a.turnGlide, a.transcriptScroll)
			}
			if width >= turnRailMinWidth {
				click(fmt.Sprintf(S("turn.position"), 1, 4))
				settle()
				position(1)
				click(fmt.Sprintf(S("turn.position"), 2, 4))
				settle()
				position(2)
			}
			tt.Scroll(ui.Point{X: float32(width - 120), Y: 330}, 0, -2000)
			tt.Frame()
			tt.Frame()
			position(1)
			click(S("turn.title"))
			click("4 · Question 4")
			tt.Advance(64 * time.Millisecond)
			tt.Scroll(ui.Point{X: float32(width - 120), Y: 330}, 0, -1200)
			tt.Frame()
			if a.turnGlide.active {
				t.Fatal("user scroll did not cancel the glide")
			}
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
			click(S("turn.title"))
			click("3 · Question 3")
			position(3)
			if a.turnGlide.active || !tt.HasText("Question 3") {
				t.Fatal("Reduce Motion must reveal the target without animating")
			}
		})
	}
}
func TestCommandDiagnosticsKeepRawLineBreaksAndCopy(t *testing.T) {
	a := focusTestApp(t)
	reply := "The command reached the build step.\n\n"
	output := "Command failed with exit code 1\n" + strings.Repeat("  details from stderr\n", 10)
	label := S("event.error") + " · " + fmt.Sprintf(S("event.lines"), 11)
	for _, fenced := range []bool{false, true} {
		t.Run(fmt.Sprintf("fenced=%v", fenced), func(t *testing.T) {
			body := output
			if fenced {
				body = "```text\n" + output + "```\n"
			}
			e := core.Event{ID: "reply", Kind: core.EventMessage, Role: core.RoleAssistant, Text: reply + body + "\n**Next step**: review the settings."}
			tt := ui.NewTester(func() {
				c := ui.Current()
				c.SetTheme(a.theme)
				a.transcriptMarkdown(e)
			}, 390, 820)
			tt.Frame()
			if !tt.HasText("Next step") || tt.HasText("details from stderr") {
				t.Fatal("collapsed log hid surrounding Markdown or leaked its body")
			}
			if err := tt.Click(label); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if !tt.HasText("details from stderr") {
				t.Fatal("expanded output missing")
			}
			if err := tt.Click(S("action.copy")); err != nil {
				t.Fatal(err)
			}
			if got := tt.Clipboard(); strings.TrimRight(got, "\n") != strings.TrimRight(output, "\n") {
				t.Fatalf("copy changed the log: %q", got)
			}
		})
	}
}
