package app

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/vst93/roost/internal/core"
)

func TestMarkdownPlainText(t *testing.T) {
	src := "# Title\n\nHello **bold** and [link](https://example.com).\n\n" +
		"- one\n- two\n\n1. first\n2. second\n\n" +
		"```go\nfmt.Println(\"hi\")\n```\n\n" +
		"| A | B |\n| - | - |\n| 1 | 2 |\n\n> quoted"
	got := markdownPlainText(src)
	for _, want := range []string{
		"Title",
		"Hello bold and link.",
		"- one\n- two",
		"1. first\n2. second",
		"fmt.Println(\"hi\")",
		"A | B\n1 | 2",
		"quoted",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("plain text missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"**", "](https://", "```", "# Title"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("plain text kept markup %q:\n%s", unwanted, got)
		}
	}
}

func TestAssistantReplyCopyTextAndMarkdown(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	source := "**Bold** reply\n\n- one\n- two\n\n```go\nfmt.Println(\"hi\")\n```"
	e := core.Event{ID: "reply", Kind: core.EventMessage, Role: core.RoleAssistant, Text: source, Tokens: &core.Tokens{In: 1200, Out: 345}}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.eventRow(e, core.Event{}, 640)
	}, 640, 820)
	tt.Frame()
	if err := tt.Click(S("action.copyText")); err != nil {
		t.Fatalf("copy text button: %v", err)
	}
	if got := tt.Clipboard(); got != "Bold reply\n\n- one\n- two\n\nfmt.Println(\"hi\")" {
		t.Fatalf("copied plain text = %q", got)
	}
	if err := tt.Click(S("action.copyMarkdown")); err != nil {
		t.Fatalf("copy Markdown button: %v", err)
	}
	if got := tt.Clipboard(); got != source {
		t.Fatalf("copied Markdown = %q, want %q", got, source)
	}
}

func TestUserMessageCopyFollowsTimestamp(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	e := core.Event{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "keep **this** exactly"}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.eventRow(e, core.Event{}, 640)
	}, 640, 820)
	tt.Frame()
	if err := tt.Click(S("action.copy")); err != nil {
		t.Fatalf("copy button: %v", err)
	}
	if got := tt.Clipboard(); got != e.Text {
		t.Fatalf("copied user message = %q, want %q", got, e.Text)
	}
}

func TestPhoneMessageCopyActionsStayCompact(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	a.platform = "ios"
	e := core.Event{ID: "reply", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "**Bold** reply", Tokens: &core.Tokens{In: 1200, Out: 345}}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		a.eventRow(e, core.Event{}, 390)
	}, 390, 844)
	tt.Frame()
	for _, label := range []string{S("action.copyText"), S("action.copyMarkdown")} {
		btn, ok := tt.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("phone copy action %q missing: %v", label, tt.Texts())
		}
		if btn.Bounds.H > Space32+0.5 || btn.Bounds.H >= TouchTarget {
			t.Errorf("phone copy action %q is %g high, want a compact 32-point control", label, btn.Bounds.H)
		}
	}
}

// One answer split by tool calls has one pair of copy actions at its end, and
// copies every text segment of the answer, not just the last one.
func TestAnswerSplitByToolsCopiesAsOneReply(t *testing.T) {
	a := focusTestApp(t)
	t.Cleanup(a.client.Close)
	events := []core.Event{
		{ID: "u1", Kind: core.EventMessage, Role: core.RoleUser, Text: "fix it"},
		{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "First **part**."},
		{ID: "t1", Kind: core.EventTool, Role: core.RoleTool, Tool: "Read", Text: "x"},
		{ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "Second part."},
		{ID: "t2", Kind: core.EventTool, Role: core.RoleTool, Tool: "Bash", Text: "y"},
		{ID: "a3", Kind: core.EventMessage, Role: core.RoleAssistant, Text: "Third part.", Tokens: &core.Tokens{In: 100, Out: 20}},
	}
	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(a.theme)
		var prev core.Event
		for _, e := range events {
			a.eventRowReply(e, prev, 640, replySpans(events, -1)[indexOfEvent(events, e.ID)])
			prev = e
		}
	}, 640, 1400)
	tt.Frame()
	var copyBtns []ui.AccessInfo
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == S("action.copyText") {
			copyBtns = append(copyBtns, info)
		}
	}
	if len(copyBtns) != 1 {
		t.Fatalf("got %d copy-text buttons, want one for the whole answer: %v", len(copyBtns), tt.Texts())
	}
	last, ok := tt.Find("Third part.")
	if !ok {
		t.Fatalf("the answer's last text is missing: %v", tt.Texts())
	}
	if copyBtns[0].Bounds.Y < last.Y+last.H-2 {
		t.Errorf("copy button y=%g is not below the last text (y=%g h=%g)", copyBtns[0].Bounds.Y, last.Y, last.H)
	}
	if err := tt.Click(S("action.copyText")); err != nil {
		t.Fatal(err)
	}
	if got, want := tt.Clipboard(), "First part.\n\nSecond part.\n\nThird part."; got != want {
		t.Fatalf("copied text = %q, want %q", got, want)
	}
	if err := tt.Click(S("action.copyMarkdown")); err != nil {
		t.Fatal(err)
	}
	if got, want := tt.Clipboard(), "First **part**.\n\nSecond part.\n\nThird part."; got != want {
		t.Fatalf("copied markdown = %q, want %q", got, want)
	}
}

func indexOfEvent(events []core.Event, id string) int {
	for i, e := range events {
		if e.ID == id {
			return i
		}
	}
	return 0
}

// A group chat has several speakers: one answer ends where the speaker changes.
func TestAnswerCopySplitsAtSpeakerChange(t *testing.T) {
	events := []core.Event{
		{ID: "a1", Kind: core.EventMessage, Role: core.RoleAssistant, Speaker: "alpha", Text: "one"},
		{ID: "t1", Kind: core.EventTool, Role: core.RoleTool, Text: "x"},
		{ID: "a2", Kind: core.EventMessage, Role: core.RoleAssistant, Speaker: "alpha", Text: "two"},
		{ID: "a3", Kind: core.EventMessage, Role: core.RoleAssistant, Speaker: "beta", Text: "three"},
	}
	spans := replySpans(events, -1)
	if spans[0] != nil && spans[0].text != "" {
		t.Errorf("first row should hold only a marker, got %+v", spans[0])
	}
	if spans[2] == nil || spans[2].text != "one\n\ntwo" {
		t.Errorf("alpha's last row = %+v, want the two segments", spans[2])
	}
	if spans[3] == nil || spans[3].text != "three" {
		t.Errorf("beta's row = %+v, want only beta's text", spans[3])
	}
}
