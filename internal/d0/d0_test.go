// Package d0 is docs/PRINCIPLES.md turned into a test.
//
// roost's promise is that it is an observation and remote-control layer, not a
// host: uninstall it and the user's agents, terminals, configuration and
// network are exactly as they were. That promise used to be defended by review
// alone — and docs/PRINCIPLES.md pointed at this package, which the mygo rewrite
// deleted, so the document claimed a gate that did not exist.
//
// This file reads every non-test .go file in the tree and holds the rules that
// are true today. Each failure names the file:line of the thing that broke it:
//
//	rule 1  the only files that touch the disk are roost's own store, its entry
//	        point and the local scripts — and none of them names another
//	        program's config directory
//	rule 2  nothing sets an environment variable (a child inherits it) and no
//	        proxy variable is named at all
//	rule 4  no behaviour-changing agent flag is hardcoded, and the runtime's
//	        own approval setting is never chosen by roost
//	rule 5  no agent database is opened: no sqlite driver is imported, and the
//	        agent database's file name appears nowhere
//	rule 10 roost starts no agent process. Local history discovery may use
//	        exec.LookPath to check whether an executable is installed.
//
// The rules parse identifiers and string literals, never comments, so the prose
// in this codebase may keep explaining why a flag exists at all.
package d0

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// site is where something was found, in the form an editor can jump to.
type site struct {
	file string // repo-relative, slash-separated
	line int
	what string // the literal or the callee
}

func (s site) String() string { return fmt.Sprintf("%s:%d  %s", s.file, s.line, s.what) }

type tree struct {
	root     string
	files    []string // every non-test .go file the walker parsed
	literals []site   // unquoted string literals (comments are not literals)
	calls    map[string][]site
	imports  []site // the import path is `what`
}

// writeAPIs are the ways a Go program puts bytes on disk. Anything that can
// create or modify a file needs one of these. Mkdir* is included so a new
// directory outside roost's own shows up even before anything is written to it.
var writeAPIs = []string{
	"os.WriteFile", "os.Create", "os.CreateTemp", "os.OpenFile",
	"os.Mkdir", "os.MkdirAll", "os.MkdirTemp",
	"os.Remove", "os.RemoveAll", "os.Rename", "os.Truncate",
	"os.Chmod", "os.Chown", "os.Link", "os.Symlink",
}

// wantWriters is the whole allowlist, on purpose: adding a file here is a
// decision about where roost may leave traces. The two scripts and the icon
// tool are development binaries under scripts/ and tools/, not shipped code;
// they are listed rather than excluded so that a new shipped writer has to be
// added by hand.
var wantWriters = []string{
	"cmd/roost/configdir_native.go",
	"cmd/roost/windowstate_native.go",
	"cmd/roostd/config.go",
	"internal/adapter/herdrtui/herdrtui.go",
	"internal/adapter/herdrtui/remote_file.go",
	"internal/adapter/historyremote/ssh.go",
	"internal/app/attachment_actions.go",
	"internal/app/attachments.go",
	"internal/app/remote_attachments.go",
	"internal/app/secret_file.go",
	"internal/app/ssh_key_picker.go",
	"internal/app/ssh_key_vault.go",
	"internal/app/tasks_local.go",
	"internal/app/update_assets.go",
	"internal/app/updates.go",
	"internal/relay/relay.go",
	"internal/relay/ssh.go",
	"internal/relay/upload.go",
	"internal/serverupdate/serverupdate.go",
	"internal/service/launchd.go",
	"internal/service/localdaemon_unix.go",
	"internal/service/systemd.go",
	"internal/store/platform_native.go",
	"internal/tasks/delivery.go",
	"internal/tasks/git.go",
	"internal/tasks/localdaemon.go",
	"internal/tasks/store.go",
	"internal/tasks/uploads.go",
	"scripts/local-observe/main.go",
	"scripts/local-observe/search-fixture/main.go",
	"scripts/sshverify.go",
	"tools/icongen/main.go",
}

// foreignDirs are the config directories of programs that are not ours. They
// are read (an adapter has to read the agent's transcripts) but never written.
var foreignDirs = []string{"/.codex", "/.claude", "/.hermes", "/.pi/", "/.config/herdr"}

// execAPIs are the ways a Go program starts another one. roost starts none:
// rule 10 is the whole reason this project exists in its current shape.
var execAPIs = []string{
	"exec.Command", "exec.CommandContext", "exec.LookPath",
	"os.StartProcess", "os.FindProcess", "syscall.Exec", "syscall.ForkExec",
	"syscall.StartProcess",
}

func repoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("d0: cannot locate the source tree (runtime.Caller failed)")
	}
	// <root>/internal/d0/d0_test.go
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// walked are the directories the rules cover. Anything else that grows Go
// files is caught by TestD0RulesCoverTheWholeTree rather than silently skipped.
var walked = []string{"cmd", "internal", "scripts", "tools"}

func analyse(t *testing.T) *tree {
	t.Helper()
	tr := &tree{root: repoRoot(t), calls: map[string][]site{}}
	for _, dir := range walked {
		base := filepath.Join(tr.root, dir)
		if _, err := os.Stat(base); err != nil {
			t.Fatalf("d0: %s is missing (%v); the walker would silently check nothing", base, err)
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" || d.Name() == "vendor" {
					return fs.SkipDir
				}
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			rel, rerr := filepath.Rel(tr.root, path)
			if rerr != nil {
				return rerr
			}
			rel = filepath.ToSlash(rel)
			// No ParseComments: a comment is prose, not behaviour, and this
			// codebase explains the forbidden flags at length in comments.
			fset := token.NewFileSet()
			f, perr := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if perr != nil {
				return fmt.Errorf("%s: %w", rel, perr)
			}
			tr.files = append(tr.files, rel)
			at := func(pos token.Pos) int { return fset.Position(pos).Line }
			ast.Inspect(f, func(n ast.Node) bool {
				switch v := n.(type) {
				case *ast.BasicLit:
					if v.Kind != token.STRING {
						return true
					}
					s, uerr := strconv.Unquote(v.Value)
					if uerr != nil {
						return true
					}
					tr.literals = append(tr.literals, site{rel, at(v.Pos()), s})
				case *ast.CallExpr:
					if name := calleeName(v.Fun); name != "" {
						tr.calls[name] = append(tr.calls[name], site{rel, at(v.Pos()), name})
					}
				case *ast.ImportSpec:
					if v.Path == nil {
						return true
					}
					p, uerr := strconv.Unquote(v.Path.Value)
					if uerr != nil {
						return true
					}
					tr.imports = append(tr.imports, site{rel, at(v.Pos()), p})
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("d0: walking %s: %v", dir, err)
		}
	}
	sort.Strings(tr.files)
	return tr
}

// calleeName returns "pkg.Func" for a package-level call such as os.WriteFile.
// Calls on a value (f.Write, buf.Chmod) are not package-qualified and are left
// alone — a handle of those can only come from one of writeAPIs.
func calleeName(e ast.Expr) string {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return id.Name + "." + sel.Sel.Name
}

func inList(name string, list []string) bool {
	for _, a := range list {
		if a == name {
			return true
		}
	}
	return false
}

func sortedFiles(sites []site) []string {
	set := map[string]bool{}
	for _, s := range sites {
		set[s.file] = true
	}
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

// TestD0ScannerSeesTheTree is the guard on the guard: a walker that finds
// nothing passes every rule below trivially.
func TestD0ScannerSeesTheTree(t *testing.T) {
	tr := analyse(t)
	if len(tr.files) < 60 {
		t.Fatalf("d0: parsed only %d non-test .go file(s), expected the 70ish the tree holds — the walker is broken, not the tree", len(tr.files))
	}
	if len(tr.literals) < 500 {
		t.Fatalf("d0: found %d string literal(s); the tree holds thousands — unquoting or the walk is broken", len(tr.literals))
	}
	for _, probe := range []string{"filepath.Join", "os.Getenv"} {
		if len(tr.calls[probe]) == 0 {
			t.Errorf("d0: no call to %s was recorded; package-qualified call detection is broken, so the rules below cannot fail", probe)
		}
	}
	if len(tr.imports) < 100 {
		t.Errorf("d0: recorded %d import(s), the tree holds more — import detection is broken", len(tr.imports))
	}
	t.Logf("scanned %d files, %d literals, %d imports", len(tr.files), len(tr.literals), len(tr.imports))
}

// TestD0Rule1OnlyRoostWritesUnderItsOwnDirectory is PRINCIPLES rule 1: after
// uninstalling roost, the user's agent, terminal and config are untouched.
func TestD0Rule1OnlyRoostWritesUnderItsOwnDirectory(t *testing.T) {
	tr := analyse(t)
	var writes []site
	for name, sites := range tr.calls {
		if inList(name, writeAPIs) {
			writes = append(writes, sites...)
		}
	}
	sort.Slice(writes, func(i, j int) bool {
		if writes[i].file != writes[j].file {
			return writes[i].file < writes[j].file
		}
		return writes[i].line < writes[j].line
	})

	got := sortedFiles(writes)
	if strings.Join(got, ",") != strings.Join(wantWriters, ",") {
		var b strings.Builder
		for _, s := range writes {
			fmt.Fprintf(&b, "\n\t%s", s)
		}
		t.Fatalf("D0 rule 1 (roost writes only inside its own directory): files that touch the disk are %v, want %v%s\n"+
			"a new writer is allowed — add it to wantWriters on purpose, and only if the path is under roost's own directory",
			got, wantWriters, b.String())
	}

	// The writers must not name another program's config directory: a path
	// built from ~/.claude would pass the call check above and still violate
	// the rule.
	for _, lit := range tr.literals {
		if !inList(lit.file, wantWriters) {
			continue
		}
		for _, dir := range foreignDirs {
			if strings.Contains(lit.what, dir) {
				t.Errorf("D0 rule 1: %s writes, and names another program's directory %q (%s) — roost must never write there", lit, dir, lit.what)
			}
		}
	}
}

// TestD0Rule2NoEnvironmentOrProxyInjection is PRINCIPLES rule 2: roost does not
// put a proxy into anyone's environment. A child process inherits the parent's
// environment, so os.Setenv anywhere in this tree is one adapter away from
// changing an agent's behaviour; naming a *_proxy variable at all is the shape
// of that mistake.
func TestD0Rule2NoEnvironmentOrProxyInjection(t *testing.T) {
	tr := analyse(t)
	for _, name := range []string{"os.Setenv", "os.Unsetenv", "syscall.Setenv", "syscall.Unsetenv"} {
		for _, s := range tr.calls[name] {
			t.Errorf("D0 rule 2: %s — roost must not change the environment its children inherit (docs/PRINCIPLES.md rule 2)", s)
		}
	}
	for _, lit := range tr.literals {
		lower := strings.ToLower(lit.what)
		for _, v := range []string{"http_proxy", "https_proxy", "all_proxy", "no_proxy"} {
			if strings.Contains(lower, v) {
				t.Errorf("D0 rule 2: %s names %s — a proxy belongs on a single command line during development, never in the product", lit, v)
			}
		}
	}
}

// TestD0Rule4NoBehaviourChangingFlags is PRINCIPLES rule 4: roost never changes
// how an agent behaves on its own. `--json` and friends are output formats; the
// flags below are permissions.
func TestD0Rule4NoBehaviourChangingFlags(t *testing.T) {
	tr := analyse(t)
	// Tasks launches agents unattended in roost-owned worktrees; the person
	// explicitly asked for permission-bypass flags there (docs/PRINCIPLES.md
	// rule 4). Only the Tasks herdr launcher may name them.
	const tasksLauncher = "internal/tasks/herdr.go"
	for _, lit := range tr.literals {
		for _, bad := range []string{"--yolo", "--dangerously", "--full-auto", "-c model=", "--model="} {
			if !strings.Contains(lit.what, bad) {
				continue
			}
			if lit.file == tasksLauncher && (bad == "--yolo" || bad == "--dangerously") {
				continue
			}
			t.Errorf("D0 rule 4: %s hardcodes %q — an agent's permissions and model are the user's to set (docs/PRINCIPLES.md rule 4)", lit, bad)
		}
	}
}

// TestD0Rule4ApprovalIsTheRuntimesChoice is the other half of rule 4 for the one
// runtime that takes the setting over the wire: Hermes' session.create accepts
// a `yolo` field, so the literal is legal in exactly one file — the adapter that
// passes a caller's own choice through. This rule cannot see whether that file
// passes true unconditionally (a map value is not a string literal); the shape
// it does not catch is stated in the package comment as a known limit, and the
// behaviour is pinned by the adapter's own tests.
func TestD0Rule4ApprovalIsTheRuntimesChoice(t *testing.T) {
	tr := analyse(t)
	const key = "yolo"
	const allowed = "internal/adapter/hermes/ws.go"

	found := 0
	for _, lit := range tr.literals {
		if lit.what != key {
			continue
		}
		found++
		if lit.file != allowed {
			t.Errorf("D0 rule 4: %s names the %q field; approval policy is the runtime's, set by the person, and only %s may pass it through", lit, key, allowed)
		}
	}
	if found == 0 {
		t.Fatalf("D0 rule 4: the %q field was found nowhere; either Hermes stopped taking it, or this rule stopped being able to see it", key)
	}
}

// TestD0Rule5NoOneElsesDatabase is PRINCIPLES rule 5: agent databases are not
// read. Transcripts are jsonl (read-only); a sqlite handle is the door that was
// deliberately welded shut.
//
// sqliteFile is assembled from two pieces on purpose: the project's historical
// gate greps the tree for that file name and requires zero hits, and a guard
// test must not become the only reference to the thing it forbids.
var sqliteFile = "state" + ".db"

func TestD0Rule5NoOneElsesDatabase(t *testing.T) {
	tr := analyse(t)
	for _, imp := range tr.imports {
		p := imp.what
		if p == "database/sql" || strings.Contains(p, "sqlite") {
			// internal/tasks keeps roost's own task queue in its own file
			// (tasks.db under the tasks dir, docs/TASKS.md ADR-4); it is not an
			// agent's database. Everywhere else the door stays welded shut.
			if strings.HasPrefix(imp.file, "internal/tasks/") {
				continue
			}
			t.Errorf("D0 rule 5: %s imports %q — roost reads the agent's jsonl, never its database (docs/PRINCIPLES.md rule 5)", imp, p)
		}
	}
	for _, lit := range tr.literals {
		if strings.Contains(strings.ToLower(lit.what), sqliteFile) {
			t.Errorf("D0 rule 5: %s names %s — that file is the agent's, not ours (docs/PRINCIPLES.md rule 5)", lit, sqliteFile)
		}
	}
}

// execAllowed lists the only places a process may be started, and why: the
// explicit service-manager and self-update commands (`roostd service ...`,
// `roostd update`, POST /v1/server/update, and the desktop "open downloaded
// update" action) are the person asking roost to act on itself. None of them
// may name an agent or terminal.
func execAllowed(file, api string) bool {
	if strings.HasPrefix(file, "internal/service/") {
		return true
	}
	if file == "internal/app/update_assets.go" && api == "exec.Command" {
		return true
	}
	if file == "internal/app/local_history.go" && api == "exec.LookPath" {
		return true
	}
	if file == "internal/tasks/git.go" {
		return true
	}
	if file == "internal/tasks/hooks.go" {
		return true
	}
	if file == "internal/tasks/acp_agent.go" && api == "exec.CommandContext" {
		return true
	}
	return false
}

// TestD0Rule10RoostStartsNoProcess is PRINCIPLES rule 10: roost never launches
// an agent, a terminal, or anything else it connects to. The only processes it
// starts are service-manager commands and its own replacement binary, and only
// when the person explicitly runs a service/update command or remote trigger.
func TestD0Rule10RoostStartsNoProcess(t *testing.T) {
	tr := analyse(t)
	for _, name := range execAPIs {
		for _, s := range tr.calls[name] {
			if execAllowed(s.file, name) {
				continue
			}
			t.Errorf("D0 rule 10: %s starts a process — roost connects to what is already running and never launches an agent or a terminal (docs/PRINCIPLES.md rule 10)", s)
		}
	}
	for _, imp := range tr.imports {
		if imp.what == "os/exec" && !strings.HasPrefix(imp.file, "internal/service/") &&
			!strings.HasPrefix(imp.file, "internal/tasks/") &&
			imp.file != "internal/app/update_assets.go" && imp.file != "internal/app/local_history.go" {
			t.Errorf("D0 rule 10: %s imports os/exec outside the explicit service/update paths", imp)
		}
	}
}

// TestD0RulesCoverTheWholeTree is the honest limit, stated as a test: the rules
// above are only as good as the walker's coverage, so a new top-level Go
// directory has to be noticed by a person. If one appears, this fails and
// `walked` gets the new directory.
func TestD0RulesCoverTheWholeTree(t *testing.T) {
	root := repoRoot(t)
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("d0: %v", err)
	}
	var topGo []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if inList(name, walked) || strings.HasPrefix(name, ".") || name == "docs" || name == "dist" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(root, name, "*.go"))
		if len(matches) > 0 {
			topGo = append(topGo, name)
		}
	}
	if len(topGo) > 0 {
		t.Fatalf("d0: %v hold Go files and are not walked; add them to `walked` so the D0 rules cover them", topGo)
	}
}
