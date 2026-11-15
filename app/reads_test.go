package main

// The rule this file checks: a closure handed to signal.Func must read every
// signal it depends on, on every run.
//
// signal.Func does not memoise: Func.Get calls the closure, and the reads
// inside it subscribe whichever computation is evaluating it (ui.Show's effect,
// a widget's props). The framework then drops the dependencies a run did not
// read (signal/endTracking). So `a.Get() && b.Get()` on a run where a is false
// stops listening to b — and if nothing else changes, b's change never brings
// the value back. That is exactly the M61-H31 bug: the "Full output" switch
// disappeared for good after switching to an agent whose read does not cut,
// because the selection was never read on that run.
//
// Reads are therefore hoisted into locals and combined afterwards. This test
// parses the package and reports any read a run can skip. No allow-list: a new
// conditional read fails it.

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// readsFuncs is the set of package functions whose bodies read a signal,
// directly or through another one of them (fixpoint). A call to one of them
// counts as a read at the call site: in a conditional position, the read can be
// skipped too.
func readsFuncs(t *testing.T, files []*ast.File) map[string]bool {
	t.Helper()
	reads := map[string]bool{}
	callsOf := map[string][]string{}

	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			name := fd.Name.Name
			var calls []string
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if c, ok := n.(*ast.CallExpr); ok {
					if isGet(c) {
						reads[name] = true
					}
					if callee, ok := calleeName(c); ok {
						calls = append(calls, callee)
					}
				}
				return true
			})
			callsOf[name] = calls
		}
	}
	for changed := true; changed; {
		changed = false
		for name, calls := range callsOf {
			if reads[name] {
				continue
			}
			for _, c := range calls {
				if reads[c] {
					reads[name] = true
					changed = true
					break
				}
			}
		}
	}
	return reads
}

func isGet(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Get" && len(c.Args) == 0
}

// calleeName names an in-package call by its bare name: `foo()`, `s.foo()`,
// `a.b.foo()`. Package calls (`ui.Show`) come back as their own name, which by
// construction is not a name this package declares.
func calleeName(c *ast.CallExpr) (string, bool) {
	switch f := c.Fun.(type) {
	case *ast.Ident:
		return f.Name, true
	case *ast.SelectorExpr:
		return f.Sel.Name, true
	}
	return "", false
}

// TestSignalFuncReadsAreUnconditional reports every read inside a signal.Func
// closure that a run can skip (a later operand of && / ||, or anything inside
// an if / for / switch).
func TestSignalFuncReadsAreUnconditional(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", n), nil, 0)
		if err != nil {
			t.Fatalf("%s: %v", n, err)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		t.Fatal("parsed no files")
	}
	reads := readsFuncs(t, files)

	var bad []string
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || !isSignalFunc(call) {
				return true
			}
			for _, arg := range call.Args {
				lit, ok := arg.(*ast.FuncLit)
				if !ok {
					continue
				}
				for _, pos := range skippedReads(reads, lit.Body) {
					bad = append(bad, fmt.Sprintf("%s: %s",
						fset.Position(pos).String(), line(fset, pos)))
				}
			}
			return true
		})
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("a run can skip this read, so its signal stops being watched: %s", b)
	}
}

func isSignalFunc(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Func" {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "signal"
}

func line(fset *token.FileSet, pos token.Pos) string {
	p := fset.Position(pos)
	src, err := os.ReadFile(p.Filename)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(src), "\n")
	if p.Line < 1 || p.Line > len(lines) {
		return ""
	}
	return strings.TrimSpace(lines[p.Line-1])
}

// skippedReads walks one closure body and returns the position of every read
// that is not evaluated on every run.
func skippedReads(reads map[string]bool, body *ast.BlockStmt) []token.Pos {
	var out []token.Pos

	// isRead reports whether evaluating e reads a signal. Func literals are
	// lazy and are checked on their own when they are passed to signal.Func.
	isRead := func(e ast.Expr) bool {
		found := false
		ast.Inspect(e, func(n ast.Node) bool {
			if found {
				return false
			}
			switch x := n.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				if isGet(x) {
					found = true
					return false
				}
				if name, ok := calleeName(x); ok && reads[name] {
					found = true
					return false
				}
			}
			return true
		})
		return found
	}

	var walk func(e ast.Expr, guaranteed bool)
	var walkStmts func(list []ast.Stmt, guaranteed bool)

	walk = func(e ast.Expr, guaranteed bool) {
		if e == nil {
			return
		}
		switch x := e.(type) {
		case *ast.FuncLit:
			return
		case *ast.BinaryExpr:
			if x.Op == token.LAND || x.Op == token.LOR {
				// The left operand always runs; the right one may not.
				walk(x.X, guaranteed)
				walk(x.Y, false)
				return
			}
			walk(x.X, guaranteed)
			walk(x.Y, guaranteed)
		case *ast.ParenExpr:
			walk(x.X, guaranteed)
		case *ast.UnaryExpr:
			walk(x.X, guaranteed)
		case *ast.StarExpr:
			walk(x.X, guaranteed)
		case *ast.SelectorExpr:
			walk(x.X, guaranteed)
		case *ast.IndexExpr:
			walk(x.X, guaranteed)
			walk(x.Index, guaranteed)
		case *ast.SliceExpr:
			walk(x.X, guaranteed)
			walk(x.Low, guaranteed)
			walk(x.High, guaranteed)
		case *ast.CompositeLit:
			for _, el := range x.Elts {
				walk(el, guaranteed)
			}
		case *ast.KeyValueExpr:
			walk(x.Value, guaranteed)
		case *ast.CallExpr:
			if !guaranteed && isRead(x) {
				// One report per subtree: the read is the call, not its
				// arguments too.
				out = append(out, x.Pos())
				return
			}
			for _, a := range x.Args {
				walk(a, guaranteed)
			}
		}
	}

	walkStmts = func(list []ast.Stmt, guaranteed bool) {
		for _, st := range list {
			switch s := st.(type) {
			case *ast.ReturnStmt:
				for _, e := range s.Results {
					walk(e, guaranteed)
				}
			case *ast.AssignStmt:
				for _, e := range s.Rhs {
					walk(e, guaranteed)
				}
			case *ast.ExprStmt:
				walk(s.X, guaranteed)
			case *ast.IfStmt:
				walk(s.Cond, guaranteed)
				walkStmts(s.Body.List, false)
				switch e := s.Else.(type) {
				case *ast.BlockStmt:
					walkStmts(e.List, false)
				case *ast.IfStmt:
					walkStmts([]ast.Stmt{e}, false)
				}
			// A loop body is reached whenever the closure runs, and what it
			// iterates is read on the way in: per-item signals cannot exist for
			// items that are not there. A branch inside it is still conditional.
			case *ast.ForStmt:
				walkStmts(s.Body.List, guaranteed)
			case *ast.RangeStmt:
				walk(s.X, guaranteed)
				walkStmts(s.Body.List, guaranteed)
			case *ast.SwitchStmt:
				walk(s.Tag, guaranteed)
				walkStmts(s.Body.List, false)
			case *ast.TypeSwitchStmt:
				walkStmts(s.Body.List, false)
			case *ast.SelectStmt:
				walkStmts(s.Body.List, false)
			case *ast.BlockStmt:
				walkStmts(s.List, guaranteed)
			case *ast.LabeledStmt:
				walkStmts([]ast.Stmt{s.Stmt}, guaranteed)
			}
		}
	}
	walkStmts(body.List, true)
	return out
}
