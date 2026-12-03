package app

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func TestTurnPickerJumpsAndTracksScrolling(t *testing.T) {
	for _, width := range []int{1240, 390} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			a := newTest(t)
			t.Cleanup(a.client.Close)
			waitSessions(t, a)
			a.open(core.SessionKey{Source: "demo", ID: "s4"})
			waitLoad(t, a)
			a.transcript = nil
			if width == 390 {
				a.platform = "ios"
			}
			a.following = true
			for i := 1; i <= 4; i++ {
				a.transcript = append(a.transcript,
					core.Event{ID: fmt.Sprint(i), Kind: core.EventMessage, Role: core.RoleUser, Text: fmt.Sprintf("Question %d", i)},
					core.Event{ID: fmt.Sprintf("r%d", i), Kind: core.EventMessage, Role: core.RoleAssistant, Text: strings.Repeat("A paragraph of the reply.\n\n", 30)},
				)
			}
			tt := ui.NewTester(a.View, width, 820)
			tt.Frame()
			tt.Frame()
			position := func(want int) {
				t.Helper()
				n, ok := tt.Access(S("turn.title"))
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
			position(4)
			click(S("turn.title"))
			click("2 · Question 2")
			position(2)
			if _, ok := tt.Find("Question 2"); !ok || a.following {
				t.Fatal("jump did not reveal the prompt and leave end-following")
			}
			if width == 1240 {
				click(S("turn.previous"))
				position(1)
				click(S("turn.next"))
				position(2)
			}
			tt.Scroll(float32(width-120), 330, 0, -2000)
			tt.Frame()
			tt.Frame()
			position(1)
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
			tt := ui.NewTester(func(c *ui.Context) {
				c.SetTheme(a.theme)
				a.transcriptMarkdown(c, e)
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
