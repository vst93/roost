package ui

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The switch registry (docs/DESIGN.md §4, M237-U3).
//
// A "switch" here is one of N: a control that says which single option is the
// answer. Before the round the window had four of them and three different
// implementations — `Segmented` on the settings page, `Button` with a
// `.filled`/`.gray` variant flip in the channel bar, and a fold chevron that is
// its own thing. The channel bar is now `Segmented` too (app/app.asuka's
// `ChannelBar`), so the window says "one of N" one way.
//
// The other half of the round's claim is that flipping one of these takes effect
// as it is pressed and is written to the file — not on a Save, not on a restart.
// That is not something a regex can see, so it is held in two places:
//
//   - here, the *shape*: every switch is a `Segmented` (no second
//     implementation), and each one is on the registry below with the key it
//     writes;
//   - in the app's own tests (`asuka test app`): `theme.apply` and `locale.apply`
//     change the screen *and* return the file's refusal instead of reverting —
//     theme.asuka's "switching the theme repaints the window" and app.asuka's
//     "a language switch that could not be saved says so where the person
//     pressed". This file's job is to make sure a fifth switch cannot be added
//     in a sixth style.

// switchSpec is one "one of N" control on the registry: where it is drawn, what
// it writes, and whether the round's instant-and-persisted rule applies to it.
type switchSpec struct {
	where   string // file, for a person reading a failure
	label   string // the words the control shows, as the source spells them
	writes  string // the settings.json key it lands on, or "" for a view-only switch
	instant bool   // takes effect on the press, and the file is written then
}

// The registry. A switch that is not here is a switch nobody decided about, and
// the test below fails on it rather than letting it be added quietly.
var switchRegistry = []switchSpec{
	{"app/send.asuka", "Segmented([tr.queuedAutoMode(), tr.queuedManualMode()])", "", false},
	{"app/views/settings.asuka", "Segmented([tr.themeBlack(), tr.themeWhite(), tr.themeGray()])", "ui.theme", true},
	{"app/views/settings.asuka", "Segmented([tr.languageEnglish(), tr.languageChinese()])", "ui.language", true},
	{"app/views/settings.asuka", "Segmented([tr.hermesAuthAuto(), tr.hermesAuthToken(), tr.hermesAuthPassword()])", "", false},
	{"app/approvals.asuka", "Segmented(approve.choiceLabels(q))", "", false},
	{"app/newchatview.asuka", "Segmented(channelNames(able))", "", false},
	{"app/app.asuka", "Segmented(channelWords(channels))", "", false},
}

// segCall is a `Segmented(...)` call, read up to its closing parenthesis so a
// call whose argument wraps or is built (`channelWords(channels)`) is one entry
// rather than half of one.
var segCall = regexp.MustCompile(`(?m)^[ \t]*Segmented\(`)

// segCalls is every `Segmented(...)` call in one file, read from the line that
// opens it to the `)` that closes the argument — a call whose words are built
// (`channelWords(channels)`) or wrapped is one entry rather than half of one.
// The argument list is read by counting parentheses, so the calls' own closing
// parens are what ends it.
func segCalls(src string) []string {
	var out []string
	for _, m := range segCall.FindAllStringIndex(src, -1) {
		depth := 0
		for i := m[1] - 1; i < len(src); i++ {
			if src[i] == '(' {
				depth++
			} else if src[i] == ')' {
				depth--
				if depth == 0 {
					out = append(out, strings.TrimSpace(src[m[0]:i+1]))
					break
				}
			}
		}
	}
	return out
}

func TestEverySwitchIsOnTheRegistry(t *testing.T) {
	found := map[string][]string{}
	for rel, src := range asukaFiles(t) {
		found[rel] = segCalls(src)
	}

	// Every `Segmented` in app/ is a registered one, in the file the registry
	// says it is in. The direction matters: a switch added without a registry
	// entry is the thing this test exists for.
	registered := map[string]bool{}
	for _, s := range switchRegistry {
		registered[s.where+"\x00"+s.label] = true
	}
	var total int
	for rel, lines := range found {
		for _, line := range lines {
			total++
			if !registered[rel+"\x00"+line] {
				t.Errorf("%s: `%s` is not on the switch registry; add it with the key it writes "+
					"(and use `Segmented`, not a second implementation)", rel, line)
			}
		}
	}
	if total < 6 {
		t.Fatalf("only %d `Segmented` controls found; the window has six", total)
	}

	// And the other direction: a registry entry whose control is gone is a
	// registry that describes a window nobody has.
	for _, s := range switchRegistry {
		src, ok := asukaFiles(t)[s.where]
		if !ok {
			t.Errorf("the registry names %s, which does not exist", s.where)
			continue
		}
		if !strings.Contains(src, s.label) {
			t.Errorf("%s: the registry says `%s` is drawn here, and it is not", s.where, s.label)
		}
	}

	// The window says "one of N" one way. A `Button` whose `variant` flips
	// between two looks as the selection moves is the second implementation this
	// round removed; `variant:` on a `Button` is how it was spelled.
	for rel, src := range asukaFiles(t) {
		if strings.Contains(src, "variant: if ") {
			line := 1 + strings.Count(src[:strings.Index(src, "variant: if ")], "\n")
			t.Errorf("%s:%d: a `Button` variant standing in for a selection; that is the second "+
				"implementation of \"one of N\" — use `Segmented`", rel, line)
		}
	}
}

// The two switches the round is about: they take effect on the press and write
// the file then. Both halves are visible in the source and both are asserted at
// runtime by the app's own tests; what is checked here is that the *code* still
// has the shape those tests assume.
func TestTheThemeAndLanguageSwitchesAreInstantAndPersisted(t *testing.T) {
	files := asukaFiles(t)

	// The theme: `apply` sets the state first, then writes. The order is the
	// claim — a switch that wrote first and repainted after would freeze for the
	// length of a disk write, and one that reverted on a full disk would be a lie
	// about what the person just did.
	theme := files["app/theme/theme.asuka"]
	apply := funcBody(t, theme, "pub fn apply(next: string) -> string", "app/theme/theme.asuka")
	state := strings.Index(apply, "id = known(next)")
	write := strings.Index(apply, "config.save(")
	if state < 0 || write < 0 {
		t.Fatalf("`theme.apply` no longer both sets the state and writes the file")
	}
	if state > write {
		t.Errorf("`theme.apply` writes the file before it repaints; the screen must follow the press")
	}
	if !strings.Contains(apply, "palette = paletteFor(id)") {
		t.Errorf("`theme.apply` does not re-read the palette; the window would keep the old colors")
	}
	if !strings.Contains(apply, "return e.message") {
		t.Errorf("`theme.apply` swallows a refused write; the settings page prints that sentence")
	}

	// The language: the same shape, in its own package.
	locale := files["app/locale/locale.asuka"]
	lang := funcBody(t, locale, "pub fn apply(next: string) -> string", "app/locale/locale.asuka")
	if lstate, lwrite := strings.Index(lang, "id = known(next)"), strings.Index(lang, "config.save("); lstate < 0 || lwrite < 0 || lstate > lwrite {
		t.Errorf("`locale.apply` does not set the language before it writes; the sheet must follow the press")
	}

	// Both write through the same document, and neither drops the other's key:
	// `withUi` takes both, so a theme save cannot forget the language (and the
	// reverse), which is the bug a two-writer file invites.
	for name, body := range map[string]string{"theme.apply": apply, "locale.apply": lang} {
		if !strings.Contains(body, "config.withUi(") {
			t.Errorf("`%s` does not write through `config.withUi`; a save that names one key drops the other", name)
		}
	}
	if !strings.Contains(theme, `theme: id, language: loaded.doc.ui?.language ?? ""`) {
		t.Errorf("`theme.apply` does not carry the language it found into the write")
	}
	if !strings.Contains(locale, `theme: loaded.doc.ui?.theme ?? "", language: id`) {
		t.Errorf("`locale.apply` does not carry the theme it found into the write")
	}
}

// funcBody is one function's body, from its signature to the closing brace.
func funcBody(t *testing.T, src, signature, file string) string {
	t.Helper()
	at := strings.Index(src, signature)
	if at < 0 {
		t.Fatalf("%s does not declare `%s`", file, signature)
	}
	depth := 0
	for i := at; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[at : i+1]
			}
		}
	}
	t.Fatalf("`%s` in %s is never closed", signature, file)
	return ""
}

// The registry is data, and data drifts: the two switches the round is about
// must stay marked instant, or this file stops checking the thing it exists for.
func TestTheRegistryMarksTheTwoInstantSwitches(t *testing.T) {
	var instant []string
	for _, s := range switchRegistry {
		if s.instant {
			instant = append(instant, s.writes)
		}
	}
	sort.Strings(instant)
	want := []string{"ui.language", "ui.theme"}
	if len(instant) != len(want) || instant[0] != want[0] || instant[1] != want[1] {
		t.Errorf("the registry marks %v instant; the round's two switches are %v", instant, want)
	}
	// A view-only switch is allowed to be view-only, and must say so rather than
	// claiming a key it does not write.
	for _, s := range switchRegistry {
		if s.instant && s.writes == "" {
			t.Errorf("%s: `%s` is marked instant and writes no key", s.where, s.label)
		}
	}
}

// The gate's own fixtures.
func TestTheSwitchGateCanFail(t *testing.T) {
	// A `Segmented` line the pattern must see, including the built-words form.
	for _, line := range []string{
		`          Segmented([tr.languageEnglish(), tr.languageChinese()]) {`,
		`    Segmented(channelWords(channels)) {`,
	} {
		if !segCall.MatchString(line) {
			t.Errorf("the switch pattern does not see %q", line)
		}
	}
	// The second implementation, in the shape the channel bar had it.
	if !strings.Contains("variant: if filter.isEmpty() { .filled } else { .gray }", "variant: if ") {
		t.Errorf("the variant pattern does not see the old channel bar")
	}
}

// Nothing in this file is allowed to be the only copy of a rule: the app's own
// tests assert the runtime half (that a press changes the screen, and that a
// refused write says so instead of reverting). A regex cannot run those, so this
// test at least refuses to let them be deleted: the two `asuka test` cases the
// report names have to still be in the tree.
func TestTheRuntimeHalfOfTheSwitchGateExists(t *testing.T) {
	files := asukaFiles(t)
	for _, want := range []struct{ file, test string }{
		// The theme repaints on the press, and the styles follow the state.
		{"app/theme/theme.asuka", `test "switching the theme repaints the window, and the styles follow it"`},
		// The language changes the whole sheet on the press, both ways.
		{"app/app.asuka", `test "the language group is on screen with each language's own name, and the switch changes the whole sheet"`},
		// A write that was refused is printed where the person pressed.
		{"app/app.asuka", `test "a language switch that could not be saved says so where the person pressed"`},
	} {
		src, ok := files[want.file]
		if !ok {
			t.Errorf("the runtime half of the gate names %s, which does not exist", want.file)
			continue
		}
		if !strings.Contains(src, want.test) {
			t.Errorf("%s: `%s` is gone; the switch gate's runtime half was that test", want.file, want.test)
		}
	}
}

// And the contract still says what a selection looks like, so the style this
// round added is not the only place the answer lives.
func TestTheDesignContractStillNamesTheSelectionTokens(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "docs", "DESIGN.md"))
	if err != nil {
		t.Skipf("docs/DESIGN.md is not readable here: %v", err)
	}
	for _, want := range []string{"hover", "selected"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("docs/DESIGN.md no longer names the `%s` token; the style and the contract drifted", want)
		}
	}
}

// The three settings pickers are one control (M242-U8).
//
// The switch registry above says every "one of N" is a `Segmented`. This says
// what the settings sheet puts *around* one: a label, the row, one line saying
// what the press did, and the explanation. Before this round that shape was
// written three times in one file, and two of the copies only ever spoke when
// the write failed — so a press that worked looked like nothing had happened.
// A fourth picker written the old way, or a state that reverts to "only
// failures speak", is what this test exists to catch.
func TestTheSettingsPickersAreOneControl(t *testing.T) {
	files := asukaFiles(t)
	src, ok := files["app/views/settings.asuka"]
	if !ok {
		t.Fatalf("app/views/settings.asuka is gone; the pickers this round unified are not in the tree")
	}

	// One state name, not one per picker.
	for _, gone := range []string{"state themeProblem", "state languageProblem"} {
		if strings.Contains(src, gone) {
			t.Errorf("`%s` is back; a picker's last press is `Picked`, one name for four states", gone)
		}
	}

	lines := strings.Split(src, "\n")
	var sites, rows int
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "Choice(") && !strings.HasPrefix(trimmed, "Choice(label") {
			sites++
		}
		if strings.HasPrefix(trimmed, "Segmented(") {
			rows++
			if !enclosingIsChoice(lines, i) {
				t.Errorf("app/views/settings.asuka:%d: a `Segmented` outside a `Choice` block; the picker's "+
					"label, status line and explanation are the control, and drawing only the row is the "+
					"third copy this round removed", i+1)
			}
		}
	}
	if sites != 3 {
		t.Errorf("the settings sheet has %d `Choice(` pickers; the sheet has three (auth, theme, language)", sites)
	}
	if rows != 3 {
		t.Errorf("the settings sheet draws %d `Segmented` rows; three pickers, one row each", rows)
	}

	// Four states, each reachable and each rendered: `none` (no line), `applied`
	// (written), `unsaved` (the file's refusal), `staged` (form only).
	enum := funcBody(t, src, "pub enum Picked {", "app/views/settings.asuka")
	for _, want := range []string{"\n  none\n", "\n  applied\n", "\n  unsaved(reason: string)\n", "\n  staged\n"} {
		if !strings.Contains(enum, want) {
			t.Errorf("`Picked` no longer has the %q state; the picker has four", strings.TrimSpace(want))
		}
	}
	for _, want := range []string{"tr.pickApplied()", "tr.pickUnsaved(reason: reason)", "tr.pickStaged()"} {
		if !strings.Contains(src, want) {
			t.Errorf("no picker renders `%s`; a press that worked must say so where the person pressed", want)
		}
	}

	// Instant and persisted, both halves: the two instant pickers take the
	// file's answer and say which half it was.
	for _, name := range []string{"themePick", "languagePick"} {
		applied := regexp.MustCompile(`(?s)` + name + ` = if problem\.isEmpty\(\) \{ \.applied \} else \{ \.unsaved\(reason: problem\) \}`)
		if !applied.MatchString(src) {
			t.Errorf("`%s` does not record whether the write landed; a picker that only reports failure is "+
				"the half this round added", name)
		}
	}
	// The staged one is honest about not being on disk yet.
	if !regexp.MustCompile(`(?s)hermesPick = \.staged`).MatchString(src) {
		t.Errorf("the auth picker no longer says its choice is staged until Save")
	}
}

// enclosingIsChoice reports whether the block a line at index i sits in was
// opened by a `Choice(` line. Brace depth is counted per line, so a nested
// `Segmented` block inside the `Choice` does not make the parent invisible.
func enclosingIsChoice(lines []string, at int) bool {
	before := make([]int, len(lines))
	after := make([]int, len(lines))
	depth := 0
	for i, line := range lines {
		before[i] = depth
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		after[i] = depth
	}
	want := before[at] - 1
	for j := at - 1; j >= 0; j-- {
		if before[j] == want && after[j] == want+1 {
			return strings.HasPrefix(strings.TrimSpace(lines[j]), "Choice(")
		}
	}
	return false
}

// The gate's own fixtures: both readings above must be able to fail.
func TestThePickerGateCanFail(t *testing.T) {
	lines := strings.Split("Choice(tr.themeLabel(), help, themePick) {\n  Segmented([tr.themeBlack()]) {\n  }\n}\nSegmented([tr.languageEnglish()]) {\n}", "\n")
	if !enclosingIsChoice(lines, 1) {
		t.Errorf("the brace walk does not see the `Segmented` inside `Choice`")
	}
	if enclosingIsChoice(lines, 4) {
		t.Errorf("the brace walk thinks a `Segmented` after the block is inside it")
	}
	if regexp.MustCompile(`(?s)themePick = if problem\.isEmpty\(\) \{ \.applied \} else \{ \.unsaved\(reason: problem\) \}`).
		MatchString("themePick = if problem.isEmpty() { .applied }") {
		t.Errorf("the instant-picker pattern matches without the refusal half")
	}
}
