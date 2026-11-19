package main

// The contract §2.5 rule as a test: no user-facing copy is hardcoded in app/*.go
// (M169-U5).
//
// # What "hardcoded" means here
//
// Not "no string literal anywhere" — that is not a rule anyone can keep, and it
// would be the wrong one: a log line, a JSON key, an HTTP header and the command
// a person copies are all strings that must *not* be translated. The rule is
// about the strings that reach a reader of the window:
//
//	ui.Text(ui.Val("Loading…"))            ← a label: must be a key
//	Label: ui.Val("Hermes settings")       ← a control's name: must be a key
//	Placeholder: ui.Val("your answer")     ← a field's hint: must be a key
//	log.Printf("roost: …")                 ← not prose for a reader: allowed
//	req.Header.Set("Authorization", …)     ← wire: allowed
//
// So the scan walks the AST of every non-test file in this package and looks at
// the *arguments of the calls that put words on screen*: ui.Val, ui.Text,
// ui.Label, and the props fields Label/Placeholder/Title whose value is a
// ui.Val. A literal in one of those positions is the failure; a literal
// anywhere else is not this test's business.
//
// # The whitelist
//
// Three shapes are allowed even in those positions, and each has a reason:
//
//	""                 an empty placeholder is "no placeholder", not copy
//	"roost"            the window title: a product name, the same in both languages
//	"%s" / "%d" only   a format verb with no words around it carries no prose
//
// Everything else has to come from app/copy.go, which means it comes from
// internal/i18n. The whitelist is checked by shape, not by line number, so it
// cannot rot when a line moves.

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/egoist/asuka/ui"
	"github.com/egoist/asuka/uitest"

	"github.com/vst93/roost/internal/i18n"
)

// copyCalls are the calls whose string arguments reach a person's eyes.
//
// ui.Val is the accessor every prop takes (ui.Val(sendLabel)); ui.Text shows
// text directly. ui.Label is not a function in this Asuka version — the label is
// a ViewProps field — so the props fields below are checked instead.
var copyCalls = map[string]bool{
	"ui.Val":  true,
	"ui.Text": true,
}

// copyProps are the struct fields whose value is shown to a person.
var copyProps = map[string]bool{
	"Label":       true, // a control's accessibility name (and what automation clicks)
	"Placeholder": true, // a field's hint
	"Title":       true, // a window's or a button's title
}

// allowedLiteral is the whitelist described above.
func allowedLiteral(s string) bool {
	if s == "" {
		return true // "no placeholder" is not copy
	}
	if s == "roost" {
		return true // a product name: the same word in every language
	}
	// A string that is only format verbs and separators carries no words:
	// "%d" in a Sprintf argument list, "%s#%d" as an id. Nothing to translate.
	if regexp.MustCompile(`^[%a-zA-Z0-9 ·—\-_:.#/]*$`).MatchString(s) && !hasWord(s) {
		return true
	}
	return false
}

// hasWord reports whether a literal contains a word a person would read: two or
// more consecutive letters, or any CJK. "%s#%d" has none; "Loading…" has one.
func hasWord(s string) bool {
	if regexp.MustCompile(`[\p{Han}]`).MatchString(s) {
		return true
	}
	return regexp.MustCompile(`[A-Za-z]{2,}`).MatchString(s)
}

// TestNoHardcodedCopy is the scan.
func TestNoHardcodedCopy(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	var findings []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue // a test's expected string is an assertion, not copy
		}
		if name == "copy.go" || name == "main_test.go" {
			continue // the table itself, and the suite's TestMain
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				name := callName(node.Fun)
				if !copyCalls[name] {
					return true
				}
				for _, arg := range node.Args {
					if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						if v := unquote(lit.Value); !allowedLiteral(v) {
							findings = append(findings, position(fset, lit.Pos())+": "+name+"("+lit.Value+")")
						}
					}
				}
			case *ast.KeyValueExpr:
				key, ok := node.Key.(*ast.Ident)
				if !ok || !copyProps[key.Name] {
					return true
				}
				call, ok := node.Value.(*ast.CallExpr)
				if !ok || callName(call.Fun) != "ui.Val" || len(call.Args) != 1 {
					return true
				}
				lit, ok := call.Args[0].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				if v := unquote(lit.Value); !allowedLiteral(v) {
					findings = append(findings, position(fset, lit.Pos())+": "+key.Name+": ui.Val("+lit.Value+")")
				}
			}
			return true
		})
	}
	if len(findings) > 0 {
		sort.Strings(findings)
		t.Errorf("%d user-facing string literal(s) outside app/copy.go:\n  %s",
			len(findings), strings.Join(findings, "\n  "))
	}
}

// TestCopyTableIsComplete is the other direction: every word app/copy.go declares
// is loaded by loadCopy. A variable declared and never loaded is a word that
// stays English forever — the failure mode of a table nobody finishes.
func TestCopyTableIsComplete(t *testing.T) {
	// The names loadCopy must assign. It is read out of copy.go's own source so
	// that adding a word to the table and forgetting the loader fails here.
	src, err := os.ReadFile("copy.go")
	if err != nil {
		t.Fatalf("read copy.go: %v", err)
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "copy.go", src, 0)
	if err != nil {
		t.Fatalf("parse copy.go: %v", err)
	}

	declared := map[string]bool{}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range vs.Names {
				// Only the ones filled from the catalogs: en(...) or i18n.S(...).
				declared[name.Name] = true
			}
		}
	}

	// The names loadCopy assigns.
	assigned := map[string]bool{}
	ast.Inspect(file, func(n ast.Node) bool {
		fn, ok := n.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "loadCopy" {
			return true
		}
		ast.Inspect(fn.Body, func(inner ast.Node) bool {
			if assign, ok := inner.(*ast.AssignStmt); ok {
				for _, lhs := range assign.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						assigned[id.Name] = true
					}
				}
			}
			return true
		})
		return false
	})

	var missing []string
	for name := range declared {
		if !assigned[name] {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("%d word(s) declared in copy.go but never loaded by loadCopy:\n  %s",
			len(missing), strings.Join(missing, "\n  "))
	}
}

// TestCopySwitchesLanguage is the round's own claim, as a unit test: loadCopy
// really changes the words a view would show, in both directions, and the
// switch is not one-way (a window that can go to Chinese and not back is worse
// than one that cannot go at all).
func TestCopySwitchesLanguage(t *testing.T) {
	defer loadCopy(i18nEN())
	loadCopy(i18nEN())
	english := sendLabel
	if english != "Send" {
		t.Fatalf("English sendLabel = %q", english)
	}
	loadCopy(i18nZH())
	if sendLabel == english {
		t.Errorf("switching to Chinese left sendLabel at %q", sendLabel)
	}
	if sendLabel != "发送" {
		t.Errorf("Chinese sendLabel = %q, want 发送", sendLabel)
	}
	// The words a screen reader and the automation read too, not only the visible
	// ones: a control named in English on a Chinese screen is a control a Chinese
	// user's screen reader reads in the wrong language.
	if settingsLabel == "Settings" {
		t.Errorf("switching to Chinese left settingsLabel at %q", settingsLabel)
	}
	if got := appearanceNote; !strings.Contains(got, "窗口") {
		t.Errorf("appearanceNote = %q, want the Chinese sentence", got)
	}

	loadCopy(i18nEN())
	if sendLabel != "Send" {
		t.Errorf("switching back to English left sendLabel at %q", sendLabel)
	}
}

// callName is a call's name as written: "ui.Val" for a selector, "Val" for a
// bare identifier. It is how copyCalls is keyed.
func callName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.SelectorExpr:
		if pkg, ok := f.X.(*ast.Ident); ok {
			return pkg.Name + "." + f.Sel.Name
		}
		return f.Sel.Name
	case *ast.Ident:
		return f.Name
	}
	return ""
}

// unquote strips a string literal's quotes and backslashes.
func unquote(raw string) string {
	if len(raw) < 2 {
		return raw
	}
	return raw[1 : len(raw)-1]
}

// position is a finding's "file:line:col", for a message a person can act on.
func position(fset *token.FileSet, pos token.Pos) string {
	p := fset.Position(pos)
	return p.String()
}

// i18nEN and i18nZH are the two locales, named for this file's readers.
func i18nEN() i18n.Locale { return i18n.EN }
func i18nZH() i18n.Locale { return i18n.ZH }

// TestLanguageSwitchPersists is the round's persistence claim as a unit test: a
// press on the picker writes `ui.language` to roost's settings document, the
// first run does not (nobody chose), and choosing the environment's own language
// back is still a choice.
func TestLanguageSwitchPersists(t *testing.T) {
	defer loadCopy(i18n.EN)
	var saved []appSettings
	cfg := appConfig{
		src: fixture(),
		settings: appSettings{
			Hermes: defaultSettings().Hermes,
			// No ui.language: a first run with no preference.
		},
		saveSettings: func(a appSettings) error {
			saved = append(saved, a)
			return nil
		},
	}
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(refreshLabel)
	if len(saved) != 0 {
		t.Fatalf("a first run wrote %d document(s) before anyone chose", len(saved))
	}

	// Open the panel and pick the other language.
	a.Tap(settingsLabel)
	a.WaitFor(languageSectionName)
	other := langSegments()[1]
	a.Tap(other)
	a.WaitFor(langName(langAt(1)))
	if len(saved) == 0 {
		t.Fatal("choosing a language wrote nothing")
	}
	if got := saved[len(saved)-1].UI.Language; got != string(langAt(1)) {
		t.Errorf("saved ui.language = %q, want %q", got, langAt(1))
	}
}

// TestLanguageFirstRunFollowsEnvironment is the other half: with no saved
// preference the window speaks the environment's language, and it does not
// write that choice down — a file saying "en" would pin the window against a
// $LANG that says zh on the next run.
func TestLanguageFirstRunFollowsEnvironment(t *testing.T) {
	defer loadCopy(i18n.EN)
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "zh_CN.UTF-8")
	if got := i18n.Resolve(""); got != i18n.ZH {
		t.Fatalf("Resolve(\"\") under LANG=zh = %q", got)
	}

	var saved int
	cfg := appConfig{
		src:          fixture(),
		settings:     appSettings{Hermes: defaultSettings().Hermes},
		saveSettings: func(appSettings) error { saved++; return nil },
	}
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(i18n.T(i18n.ZH, i18n.KeyRefresh))
	a.Settle()
	if saved != 0 {
		t.Errorf("the first run wrote %d document(s) for a language nobody chose", saved)
	}
}

// TestLanguageSavedWinsOverEnvironment is the third case: a saved choice beats
// $LANG, which is what makes the picker mean anything on a machine whose
// environment says otherwise.
func TestLanguageSavedWinsOverEnvironment(t *testing.T) {
	defer loadCopy(i18n.EN)
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	t.Setenv("LANG", "en_US.UTF-8")
	if got := i18n.Resolve("zh"); got != i18n.ZH {
		t.Fatalf("Resolve(zh) under LANG=en = %q", got)
	}

	cfg := appConfig{
		src:      fixture(),
		settings: appSettings{Hermes: defaultSettings().Hermes, UI: uiSettings{Language: "zh"}},
	}
	a := uitest.Mount(t, func() ui.Node { return newApp(cfg) }, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(i18n.T(i18n.ZH, i18n.KeyRefresh))
	a.ExpectNo(i18n.T(i18n.EN, i18n.KeyRefresh))
}

// TestLanguageSectionHasTwoSegments is the panel's shape: the group is named,
// both segments name themselves (so a reader who cannot read the current
// language can still find theirs), and there is one line under the picker
// saying where the choice goes (contract §2.6 — inline, never a tooltip).
func TestLanguageSectionHasTwoSegments(t *testing.T) {
	defer loadCopy(i18n.EN)
	// A settings path, because the note under the picker says where the choice
	// goes and that differs by build: the desktop writes roost's settings file,
	// the browser has only its own storage.
	a := uitest.Mount(t, func() ui.Node {
		return newApp(appConfig{src: fixture(), settingsPath: "/tmp/roost/settings.json"})
	}, uitest.Platform(ui.PlatformMacOS))
	a.WaitFor(refreshLabel)
	a.Tap(settingsLabel)
	a.WaitFor(languageSectionName)
	a.Expect(langName(i18n.EN), langName(i18n.ZH), languageNote)

	// [x, y, w, h]: the note is *under* the picker, not beside or over it — the
	// contract's "inline, never a tooltip" (§5) as a position.
	picker := absFrame(a.Get(langName(i18n.EN)))
	note := absFrame(a.Get(languageNote))
	if note[1] < picker[1]+picker[3] {
		t.Errorf("the language note is at y=%v, above the picker's bottom edge y=%v",
			note[1], picker[1]+picker[3])
	}
}
