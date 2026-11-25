package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// One screen at a time means the list *is* the screen (docs/M261-V13.md).
//
// Below `theme.split()`'s 720 points the window draws one pane at a time
// (app/app.asuka's last branch of `Roost`). That branch used to draw the hub's
// address form — a label, a URL field, a token field, a Connect button and its
// help line, ~200 points — above the session list unconditionally, so an
// install whose hub had already answered paid a fifth of its only screen for a
// form about a question that was not being asked. The two-pane layout never had
// this shape: there the form lives in the empty right pane, and the list is
// always the first thing on the left.
//
// The rule: on the narrow screen the form is the answer to "there is nothing to
// list" — a first run, or a hub that is not answering — and is drawn exactly
// then. Every other moment the hub's address is one gear away in Settings.

// narrowFormCond is the condition the form must sit behind. It is one line on
// purpose: a rule that guessed at a wrapped `if` would pass a block it cannot
// see, the same reason `deadRef` is a literal.
const narrowFormCond = "if (page.value ?? []).isEmpty() {"

// narrowBranch returns the offsets of the one-pane branch: from its `} else if
// !selected.id.isEmpty() {` up to the end of the view (`app {`).
func narrowBranch(src string) (int, int) {
	at := strings.LastIndex(src, "} else if !selected.id.isEmpty() {")
	if at < 0 {
		return -1, -1
	}
	end := strings.Index(src[at:], "\napp {")
	if end < 0 {
		return at, len(src)
	}
	return at, at + end
}

// openLine is the line the block starting at `start` opens with, i.e. the `if`
// or component name that owns the `{`.
func openLine(src string, start int) string {
	from := strings.LastIndex(src[:start], "\n")
	if from < 0 {
		from = 0
	}
	return strings.TrimSpace(src[from : start+1])
}

// narrowFormProblems reads app/app.asuka and answers what still puts the hub
// form in front of the list. The gate and its fixtures share this one copy.
func narrowFormProblems(name, src string) []string {
	var problems []string
	from, to := narrowBranch(src)
	if from < 0 {
		return []string{name + ": no narrow-layout branch (`} else if !selected.id.isEmpty() {`) — this rule is about a screen that is gone"}
	}
	region := src[from:to]

	form := strings.Index(region, "ConnectForm {")
	if form < 0 {
		return []string{name + ": the narrow screen draws no `ConnectForm` at all — a first run would have no way in"}
	}
	start, _ := blockRange(src, from+form)
	if start < 0 || start < from {
		problems = append(problems, name+": the narrow screen's `ConnectForm` is not inside any block, so this rule cannot read what it sits behind")
	} else if line := openLine(src, start); line != narrowFormCond {
		problems = append(problems, name+": the narrow screen's hub form sits behind `"+line+"`, not `"+narrowFormCond+"` — it is drawn over a list that already has something to show")
	}

	// The list must not be inside that block: a form that swallowed the list
	// would hide the sessions exactly when there are none to hide.
	list := strings.Index(region, "SessionPane {")
	if list < 0 {
		problems = append(problems, name+": the narrow screen draws no `SessionPane` — that screen is the list")
	} else if start, _ := blockRange(src, from+list); start >= 0 && start >= from {
		if line := openLine(src, start); line == narrowFormCond {
			problems = append(problems, name+": the narrow screen's `SessionPane` sits inside the hub-form block — the list is the screen, not a footnote to the form")
		}
	}
	return problems
}

func TestTheNarrowScreenIsTheList(t *testing.T) {
	path := filepath.Join("..", "..", "app", "app.asuka")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	for _, p := range narrowFormProblems("app/app.asuka", string(b)) {
		t.Error(p)
	}
}

// The reader must be able to fail, or the gate above is a comment.
func TestTheNarrowScreenGateCanFail(t *testing.T) {
	path := filepath.Join("..", "..", "app", "app.asuka")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	src := string(b)
	from, to := narrowBranch(src)
	if from < 0 {
		t.Fatal("no narrow branch to build fixtures from")
	}
	if strings.Index(src[from:to], "ConnectForm {") < 0 {
		t.Fatal("no form in the narrow branch to build fixtures from")
	}

	cases := []struct {
		name string
		src  string
		want string
	}{
		{
			// The shape this round removed: the form, unconditionally, on top.
			name: "form drawn over every list",
			src:  strings.Replace(src, narrowFormCond+"\n        Text(tr.url())", "if true {\n        Text(tr.url())", 1),
			want: "is drawn over a list that already has something to show",
		},
		{
			// The condition inverted: the form appears only once there are rows.
			name: "form only when the list is full",
			src:  strings.Replace(src, narrowFormCond, "if !(page.value ?? []).isEmpty() {", 1),
			want: "is drawn over a list that already has something to show",
		},
	}
	for _, c := range cases {
		got := narrowFormProblems(c.name, c.src)
		if len(got) == 0 {
			t.Errorf("%s: the gate passed a source it must reject", c.name)
			continue
		}
		if !strings.Contains(strings.Join(got, "\n"), c.want) {
			t.Errorf("%s: said %q, wanted something about %q", c.name, got, c.want)
		}
	}

	// The list moved inside the form block, by hand: take the branch, indent the
	// `SessionPane` call behind the same `if`.
	{
		body := src[from:to]
		moved := strings.Replace(body, narrowFormCond, narrowFormCond, 1)
		moved = strings.Replace(moved, "\n      SessionPane {", "\n        if (page.value ?? []).isEmpty() {\n      SessionPane {", 1)
		moved = strings.Replace(moved, "on created(t) { selected = t; page.reload(); asks.reload() } }", "on created(t) { selected = t; page.reload(); asks.reload() } }\n        }", 1)
		full := src[:from] + moved + src[to:]
		got := narrowFormProblems("list inside the form block", full)
		if !strings.Contains(strings.Join(got, "\n"), "the list is the screen") {
			t.Errorf("list inside the form block: said %q, wanted the gate to notice the list is inside the form's block", got)
		}
	}
}
