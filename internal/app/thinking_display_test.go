package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
	"github.com/vst93/roost/internal/store"
)

func thinkingEvents() []core.Event {
	return []core.Event{
		{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "why?"},
		{ID: "t1", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "first thought"},
		{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "first answer"},
		{ID: "t2", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "second thought"},
		{ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "second answer"},
	}
}

func countThinkingNamed(tt *ui.Tester, name string) int {
	n := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == name {
			n++
		}
	}
	return n
}

func TestThinkingDisplayModes(t *testing.T) {
	a := r11App(t, 3, thinkingEvents()...)
	a.refreshTranscript()
	waitLoad(t, a)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	// Default: inline thinking rows, one per block.
	if got := countThinkingNamed(tt, S("event.thinking")); got != 2 {
		t.Fatalf("inline thinking rows = %d, want 2: %v", got, tt.Texts())
	}

	a.setSettings(func(st *store.Settings) { st.ThinkingDisplay = "hidden" })
	tt.Frame()
	if got := countThinkingNamed(tt, S("event.thinking")); got != 0 {
		t.Fatalf("hidden mode still drew %d thinking rows", got)
	}
	if tt.HasText("first thought") || tt.HasText("second thought") {
		t.Fatal("hidden mode showed thinking text")
	}

	a.setSettings(func(st *store.Settings) { st.ThinkingDisplay = "unified" })
	tt.Frame()
	label := S("event.thinking") + " · 2"
	group, ok := tt.AccessByRole(ui.RoleButton, label)
	if !ok {
		t.Fatalf("unified mode has no single thinking group: %v", tt.Texts())
	}
	if countThinkingNamed(tt, S("event.thinking")) != 0 {
		t.Fatal("unified mode kept inline thinking rows")
	}
	if tt.HasText("first thought") {
		t.Fatal("the unified thinking block is not collapsed by default")
	}
	answer, ok := tt.AccessNamed("first answer")
	if !ok {
		t.Fatalf("answer missing: %v", tt.Texts())
	}
	if group.Bounds.Y >= answer.Bounds.Y {
		t.Errorf("thinking group is not above the answer: group=%+v answer=%+v", group.Bounds, answer.Bounds)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("first thought") || !tt.HasText("second thought") {
		t.Errorf("opening the thinking group did not show its content: %v", tt.Texts())
	}
}

func TestAppearanceOffersThinkingDisplay(t *testing.T) {
	a := newTest(t)
	waitSessions(t, a)
	a.openSettings()
	a.showPreferences(settingsChatPage)
	tt := ui.NewTester(a.View, 1240, 820)
	tt.Frame()
	for _, label := range []string{S("settings.thinking"), S("settings.thinkingInline"), S("settings.thinkingHidden"), S("settings.thinkingUnified")} {
		if !tt.HasText(label) {
			t.Errorf("appearance does not offer %q: %v", label, tt.Texts())
		}
	}
}

// A multi-line prompt keeps its lines in the transcript instead of running
// together as one paragraph.
func TestUserMessageKeepsItsLineBreaks(t *testing.T) {
	height := func(text string) float32 {
		a := r11App(t, 3, core.Event{ID: "u", Kind: core.EventMessage, Role: core.RoleUser, Text: text})
		a.refreshTranscript()
		waitLoad(t, a)
		tt := ui.NewTester(a.View, 1240, 820)
		tt.Frame()
		for _, info := range tt.AccessAll() {
			if info.Role == ui.RoleText && strings.Contains(info.Name, "alpha") {
				return info.Bounds.H
			}
		}
		t.Fatalf("the message text was not rendered: %v", tt.Texts())
		return 0
	}
	one := height("alpha beta gamma delta")
	many := height("alpha\nbeta\ngamma\ndelta")
	if many <= one {
		t.Errorf("a four-line prompt is %g tall, one line is %g: the newlines were lost", many, one)
	}
}

// A collapsed merged thinking header sits directly above its answer rather
// than leaving a blank line between them, including when the turn's thinking
// came after its first message.
func TestUnifiedThinkingHeaderSitsTightAboveAnswer(t *testing.T) {
	base := time.Date(2026, 1, 2, 12, 0, 0, 0, time.Local)
	events := []core.Event{
		{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "first question", At: base},
		{ID: "t1", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "first thought", At: base.Add(time.Second)},
		{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "first answer", At: base.Add(2 * time.Second)},
		{ID: "u2", Kind: core.EventMessage, Role: core.RoleUser, Text: "second question", At: base.Add(10 * time.Second)},
		{ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "second answer", At: base.Add(11 * time.Second)},
		{ID: "t2", Kind: core.EventThinking, Role: core.RoleAssistant, Text: "second thought", At: base.Add(12 * time.Second)},
		{ID: "a3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "third answer", At: base.Add(13 * time.Second)},
	}
	for _, tc := range []struct {
		name  string
		phone bool
		width float32
	}{
		{"desktop", false, 1240},
		{"phone", true, 390},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := r11App(t, 3, events...)
			if tc.phone {
				a.platform = "ios"
			}
			a.setSettings(func(st *store.Settings) { st.ThinkingDisplay = "unified" })
			a.refreshTranscript()
			waitLoad(t, a)
			tt := ui.NewTester(a.View, tc.width, 820)
			tt.Frame()
			var headers []ui.AccessInfo
			for _, info := range tt.AccessAll() {
				if info.Role == ui.RoleButton && info.Name == S("event.thinking") {
					headers = append(headers, info)
				}
			}
			if len(headers) != 2 {
				t.Fatalf("merged thinking headers = %d, want 2: %v", len(headers), tt.Texts())
			}
			for i, answer := range []string{"first answer", "second answer"} {
				info, ok := tt.AccessNamed(answer)
				if !ok {
					t.Fatalf("%s missing: %v", answer, tt.Texts())
				}
				headerBottom := headers[i].Bounds.Y + headers[i].Bounds.H
				gap := info.Bounds.Y - headerBottom
				if gap < 0 || gap > Space8 {
					t.Errorf("%s starts %g below its thinking header, want 0..%g", answer, gap, Space8)
				}
			}
		})
	}
}
