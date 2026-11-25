package ui

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A fold belongs to the list that was pressed (docs/M258-V10.md).
//
// `app/needs.asuka`'s fold set was keyed by the *band's name* alone (`done`,
// `working`, `unknown`), and the window draws three lists — the hub's
// `SessionList`, the local Hermes section and the local herdr section — that all
// have a `done` band. So pressing `Done` in the Hermes column collapsed the
// herdr column and the hub list too, and `settings.json` carried that choice
// into the next window. docs/M222-D1.md §5 filed it as a blind spot.
//
// The rule, in one sentence: every read of the fold set names the list it is
// reading for — `drawnSections(bands, folds, scope)` and
// `foldToggle(folds, scopeKey(scope, band))` — and the one band that can never
// fold (`needs`) is recognised by its band part, not by its whole key.

// foldScopeProblems reads the view and the fold model and answers what would let
// a fold leak between lists. The gate and its fixtures share this one copy.
func foldScopeProblems(view, model string) []string {
	var problems []string

	// 1. Every draw of a list says which list it is drawing.
	calls := callSites(view, "drawnSections(")
	if len(calls) == 0 {
		problems = append(problems, "app/app.asuka: no `drawnSections(` call — this rule is about a draw that is gone")
	}
	scopes := map[string]bool{}
	for _, c := range calls {
		args, ok := callArgs(view, c)
		if !ok {
			problems = append(problems, "app/app.asuka: a `drawnSections(` call does not close — this rule cannot read it")
			continue
		}
		if len(args) != 3 {
			problems = append(problems, "app/app.asuka: `drawnSections(` takes "+strconv.Itoa(len(args))+" arguments — a list that does not name its scope reads another list's folds")
			continue
		}
		// The scope is the list's own name, never a band: `hubScope` for the hub's
		// list, the source's key for a local one. A band key here (`band.key`)
		// would make the third argument say what is being folded instead of who.
		switch args[2] {
		case "hubScope", "source.key":
			scopes[args[2]] = true
		default:
			problems = append(problems, "app/app.asuka: `drawnSections(` is scoped by `"+args[2]+"` — the scope must be the list (`hubScope` / `source.key`)")
		}
	}
	// Both lists have to draw with their own name: a single scope for both would
	// pass every check above and still be the one fold set (M222-D1's bug).
	for _, want := range []string{"hubScope", "source.key"} {
		if !scopes[want] {
			problems = append(problems, "app/app.asuka: no `drawnSections(` is scoped by `"+want+"` — the two lists share one fold set")
		}
	}

	// 2. Every toggle writes the key through `scopeKey`, so the two lists that
	// both have a `done` band write two different words.
	toggles := callSites(view, "foldToggle(")
	for _, c := range toggles {
		args, ok := callArgs(view, c)
		if !ok || len(args) != 2 {
			problems = append(problems, "app/app.asuka: a `foldToggle(` call is not `foldToggle(folds, scopeKey(scope, band))`")
			continue
		}
		if !strings.HasPrefix(args[1], "scopeKey(") {
			problems = append(problems, "app/app.asuka: `foldToggle(` is given `"+args[1]+"` — a bare band key is shared by every list that has that band")
		}
	}

	// 3. The model: the scope words exist, and the band rules look at the band,
	// not at the whole (possibly prefixed) key.
	for _, want := range []string{
		`pub let hubScope = "hub"`,
		"pub fn scopeKey(",
		"pub fn bandOf(",
		"pub let foldScopes = [",
		"fn canonicalFold(",
	} {
		if !strings.Contains(model, want) {
			problems = append(problems, "app/needs.asuka: no `"+want+"` — the scope would have nowhere to come from")
		}
	}
	// `needs` still cannot fold, and a prefix must not be a way around it.
	foldable := declBody(model, "pub fn foldable(")
	if !strings.Contains(foldable, "bandOf(key)") {
		problems = append(problems, "app/needs.asuka: `foldable` no longer reads `bandOf(key)` — `hermes:needs` would fold the rows that want a person")
	}
	// A file's words: old bare keys are the hub's (folds landed in M219-U18 with
	// the hub's list as the only list; the local sections arrived in M222-D1),
	// and an unknown list is dropped rather than carried.
	parse := declBody(model, "pub fn parseFolds(")
	if !strings.Contains(parse, "canonicalFold(word)") {
		problems = append(problems, "app/needs.asuka: `parseFolds` no longer canonicalises — an old file's `done` would read as no list's")
	}
	if !strings.Contains(parse, "foldable(word)") {
		problems = append(problems, "app/needs.asuka: `parseFolds` no longer refuses a row's band — `hermes:needs` would come back")
	}
	encode := declBody(model, "pub fn encodeFolds(")
	if !strings.Contains(encode, "for scope in foldScopes") {
		problems = append(problems, "app/needs.asuka: `encodeFolds` no longer walks `foldScopes` — the file would lose the list's name on the way out")
	}
	return problems
}

// callSites answers where each occurrence of `name` (with its paren) starts.
func callSites(src, name string) []int {
	var out []int
	for from := 0; ; {
		at := strings.Index(src[from:], name)
		if at < 0 {
			return out
		}
		out = append(out, from+at)
		from += at + len(name)
	}
}

// callArgs splits the arguments of the call whose `(` is at `at` (`at` points at
// the name, not the paren). One level of nesting is enough: the third argument
// of every call this rule reads is `hubScope`, `source.key` or `scopeKey(...)`.
func callArgs(src string, at int) ([]string, bool) {
	open := strings.IndexByte(src[at:], '(')
	if open < 0 {
		return nil, false
	}
	open += at
	depth, start := 0, open+1
	var args []string
	for i := open; i < len(src); i++ {
		switch src[i] {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				args = append(args, strings.TrimSpace(src[start:i]))
				return args, true
			}
		case ',':
			if depth == 1 {
				args = append(args, strings.TrimSpace(src[start:i]))
				start = i + 1
			}
		}
	}
	return nil, false
}

// funcBody is a declaration's text, up to the next top-level declaration (a
// `fn`, `pub fn`, `let` or `struct` that starts in column 0).
func declBody(src, decl string) string {
	at := strings.Index(src, decl)
	if at < 0 {
		return ""
	}
	body := src[at:]
	end := len(body)
	for _, marker := range []string{"\nfn ", "\npub fn ", "\npub let ", "\nlet ", "\nstruct "} {
		if i := strings.Index(body[1:], marker); i > 0 && i+1 < end {
			end = i + 1
		}
	}
	return body[:end]
}

// replaceLast is `strings.Replace` on the last occurrence: the model's two
// fold-set loops are written the same way, so a fixture has to name which one it
// is breaking, and a silent miss would make the fixture pass for the wrong
// reason (it would change nothing).
func replaceLast(src, old, new string) string {
	at := strings.LastIndex(src, old)
	if at < 0 {
		return src
	}
	return src[:at] + new + src[at+len(old):]
}

func readFoldScopeSources(t *testing.T) (string, string) {
	t.Helper()
	view, err := os.ReadFile(filepath.Join("..", "..", "app", "app.asuka"))
	if err != nil {
		t.Fatalf("read app/app.asuka: %v", err)
	}
	model, err := os.ReadFile(filepath.Join("..", "..", "app", "needs.asuka"))
	if err != nil {
		t.Fatalf("read app/needs.asuka: %v", err)
	}
	return string(view), string(model)
}

func TestAFoldBelongsToTheListThatWasPressed(t *testing.T) {
	view, model := readFoldScopeSources(t)
	if problems := foldScopeProblems(view, model); len(problems) > 0 {
		t.Fatal(strings.Join(problems, "\n"))
	}
}

// The gate's own teeth: each fixture is one way the rule could be given up, and
// each must be reported. A rule that cannot fail is a comment.
func TestTheFoldScopeGateCanFail(t *testing.T) {
	view, model := readFoldScopeSources(t)
	cases := []struct {
		name    string
		view    func(string) string
		model   func(string) string
		wantSub string
	}{
		{
			name:    "the local section draws with the hub's scope",
			view:    func(s string) string { return strings.Replace(s, ", folds, source.key) key", ", folds, hubScope) key", 1) },
			model:   func(s string) string { return s },
			wantSub: "the two lists share one fold set",
		},
		{
			name:    "a draw forgets its scope",
			view:    func(s string) string { return strings.Replace(s, "drawnSections(bands, folds, hubScope)", "drawnSections(bands, folds)", 1) },
			model:   func(s string) string { return s },
			wantSub: "takes 2 arguments",
		},
		{
			name:    "a toggle passes the bare band",
			view:    func(s string) string { return strings.Replace(s, "foldToggle(folds, scopeKey(hubScope, band.key))", "foldToggle(folds, band.key)", 1) },
			model:   func(s string) string { return s },
			wantSub: "a bare band key is shared by every list",
		},
		{
			name:    "the model stops reading the band part",
			view:    func(s string) string { return s },
			model:   func(s string) string { return strings.Replace(s, "bandOf(key) != \"needs\"", "key != \"needs\"", 1) },
			wantSub: "`foldable` no longer reads `bandOf(key)`",
		},
		{
			name:    "an old file's bare word is dropped",
			view:    func(s string) string { return s },
			model:   func(s string) string { return strings.Replace(s, "canonicalFold(word)", "word", 1) },
			wantSub: "`parseFolds` no longer canonicalises",
		},
		{
			name:    "the file is written without its lists",
			view:    func(s string) string { return s },
			model:   func(s string) string { return replaceLast(s, "for scope in foldScopes", "for scope in [\"\"]") },
			wantSub: "`encodeFolds` no longer walks `foldScopes`",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mutatedView, mutatedModel := c.view(view), c.model(model)
			if mutatedView == view && mutatedModel == model {
				t.Fatalf("fixture changed nothing — the baseline moved and this fixture is now a comment")
			}
			problems := foldScopeProblems(mutatedView, mutatedModel)
			for _, p := range problems {
				if strings.Contains(p, c.wantSub) {
					return
				}
			}
			t.Fatalf("mutation not caught (wanted %q):\n%s", c.wantSub, strings.Join(problems, "\n"))
		})
	}
}
