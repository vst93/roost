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
