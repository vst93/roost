package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A local section that is down says it once (docs/M256-V8.md).
//
// `LocalSection` draws a search box and a create form per source, gated on the
// source's *capability* bits (`sources.caps(key).search` / `.new`). Those bits
// are facts about what the source can do, never about whether this computer has
// one running — so on a machine with no `hermes serve` and no herdr socket the
// window drew, for each of the two sections, a box and a form whose every
// possible answer was the failure sentence already printed underneath them. The
// address line above them repeated the same URL that sentence carries.
//
// The contract is explicit twice over (docs/DESIGN.md §5 "don't draw an
// unsupported ability as available"; PLAN.md D0 rule 8 "a missing answer is not
// a no"), and the price was vertical space: two dead sections cost ~90 points
// each, which is why three separate smoke probes had to scroll the wheel to find
// a hub row (M245-U11 §3, M250-U16 §4, M255-V7B §2).
//
// The rule, in one sentence: where `app/fresh.sight` says `failed` — read, failed,
// nothing on screen to keep — the section draws its header, its help line and
// that failure, and nothing that could only fail again. `stale` is not `failed`:
// a section that kept rows across a bad tick still has something worth searching.

// deadRef is the condition each of the three draws must sit behind.
const deadRef = "deadSection(readYet, reason, rows.count())"

// deadSectionProblems reads app/app.asuka and answers what still draws an
// ability over a dead runtime. The gate and its fixtures share this one copy.
func deadSectionProblems(name, src string) []string {
	var problems []string
	helper := strings.Index(src, "fn deadSection(")
	if helper < 0 {
		return []string{name + ": no `fn deadSection(` — nothing names the state this rule is about"}
	}
	// The helper must be `.failed` and only `.failed`, with a false fallback: a
	// helper that answered `true` for everything would switch the boxes off on a
	// healthy section, and one that folded `.stale` in would take the box away
	// from the rows that survived a bad tick.
	body := src[helper:]
	if next := strings.Index(body, "\nfn "); next > 0 {
		body = body[:next]
	}
	if !strings.Contains(body, ".failed(_) => return true") {
		problems = append(problems, name+": `deadSection` does not answer true for `fresh.sight`'s `.failed`")
	}
	for _, wrong := range []string{".stale(_) => return true", ".rows => return true", ".waiting => return true"} {
		if strings.Contains(body, wrong) {
			problems = append(problems, name+": `deadSection` takes `"+wrong+"` — a section with rows to keep still has something to search")
		}
	}
	if !strings.Contains(body, "_ => return false") {
		problems = append(problems, name+": `deadSection` has no false fallback")
	}

	// The three draws, and the shape the rule reads: each call sits inside a block
	// whose opening line carries the condition. Conditions are one line here on
	// purpose — a rule that guessed at a wrapped `if` would pass a block it cannot
	// see.
	for _, site := range []string{
		"Text(source.endpoint)",
		"LocalSearchBox(source)",
		"LocalNewChat(source)",
	} {
		at := strings.Index(src, site)
		if at < 0 {
			problems = append(problems, name+": no `"+site+"` — this rule is about a draw that is gone")
			continue
		}
		start, _ := blockRange(src, at)
		if start < 0 {
			problems = append(problems, name+": `"+site+"` is not inside any block, so this rule cannot read it")
			continue
		}
		head := lineBefore(src, start)
		if !strings.Contains(head, deadRef) {
			problems = append(problems, name+": `"+site+"` is drawn without `"+deadRef+"` — a dead section offers an ability whose only answer is the failure below it")
		}
	}

	// The failure itself must still be on screen: switching the boxes off is only
	// honest while the section still says why.
	if !strings.Contains(src, "sectionNote(readYet, reason, rows.count())") {
		problems = append(problems, name+": the section's own failure line is gone — a section that dropped its boxes and its sentence would be a blank panel")
	}
	return problems
}

// lineBefore is the text on the line that opens the block at `at` — for
// `if a && !b {`, everything from the previous newline up to the brace.
func lineBefore(src string, at int) string {
	from := strings.LastIndexByte(src[:at], '\n')
	if from < 0 {
		from = 0
	}
	return strings.TrimSpace(src[from:at])
}

func readDeadSectionSource(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "app", "app.asuka"))
	if err != nil {
		t.Fatalf("read app/app.asuka: %v", err)
	}
	return string(b)
}

func TestDeadLocalSectionsDrawNothingThatCanOnlyFail(t *testing.T) {
	if problems := deadSectionProblems("app/app.asuka", readDeadSectionSource(t)); len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

// The gate's own teeth: each fixture is one way the rule could be given up, and
// each must be reported. A rule that cannot fail is a comment.
func TestTheDeadSectionGateCanFail(t *testing.T) {
	src := readDeadSectionSource(t)
	searchGate := "if sources.caps(source.key).search && !" + deadRef + " {"
	if !strings.Contains(src, searchGate) {
		t.Fatalf("fixture baseline changed: `%s` not found", searchGate)
	}
	cases := []struct {
		name    string
		mutate  func(string) string
		wantSub string
	}{
		{
			name:    "the search box loses its condition",
			mutate:  func(s string) string { return strings.Replace(s, searchGate, "if sources.caps(source.key).search {", 1) },
			wantSub: "`LocalSearchBox(source)` is drawn without",
		},
		{
			name: "the create form loses its condition",
			mutate: func(s string) string {
				return strings.Replace(s, "sources.caps(source.key).new && !"+deadRef, "sources.caps(source.key).new", 1)
			},
			wantSub: "`LocalNewChat(source)` is drawn without",
		},
		{
			name: "the address line loses its condition",
			mutate: func(s string) string {
				return strings.Replace(s, "if !source.endpoint.isEmpty() && !"+deadRef, "if !source.endpoint.isEmpty()", 1)
			},
			wantSub: "`Text(source.endpoint)` is drawn without",
		},
		{
			name:    "stale counts as dead",
			mutate:  func(s string) string { return strings.Replace(s, "_ => return false", ".stale(_) => return true\n    _ => return false", 1) },
			wantSub: "still has something to search",
		},
		{
			name:    "everything is dead",
			mutate:  func(s string) string { return strings.Replace(s, "_ => return false", "_ => return true", 1) },
			wantSub: "has no false fallback",
		},
		{
			name: "the failure line is gone",
			mutate: func(s string) string {
				return strings.ReplaceAll(s, "sectionNote(readYet, reason, rows.count())", "tr.pending()")
			},
			wantSub: "failure line is gone",
		},
	}
	for _, c := range cases {
		problems := deadSectionProblems("fixture", c.mutate(src))
		joined := strings.Join(problems, "\n")
		if !strings.Contains(joined, c.wantSub) {
			t.Errorf("%s: want a problem containing %q, got %q", c.name, c.wantSub, joined)
		}
	}
}
