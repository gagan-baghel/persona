package archguard

import (
	"fmt"
	"go/ast"
	"go/build/constraint"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// server/internal/node's tests write their fake tools (a fake gh, agy, claude…) with
// internal/testkit/fakeexe, which makes a program Windows starts too. A #! script written by hand is a file Windows
// can't start, and PowerShell, which a Windows node runs launchers, model lists and probes in, hands it to the
// "Choose an app" dialog on the desktop, once per call (#32726). testdata/node_hand_written_fakes.txt counts, per
// file, the #! scripts written by hand that are left; the counts only go down.

// fakeWriters are the calls that write a fake tool so that Windows starts it: fakeexe's, and internal/node's writers
// that send a #! body through it.
var fakeWriters = map[string]bool{"fakeexe.Write": true, "fakeexe.WriteMode": true, "writeExecutable": true,
	"writePathLauncher": true, "writeFakeCodexBin": true, "writeDeliveryScript": true}

// handWritten counts, per test file in dir built on Windows too, the #! scripts that do not go through fakeWriters.
func fakeHandWritten(t *testing.T, dir string) map[string]int {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]int{}
	for _, file := range files {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(file)
		if !fakeBuiltOnWindows(name, string(b)) {
			continue
		}
		hand, err := scriptsByHand(name, b)
		if err != nil {
			t.Fatal(err)
		}
		if hand > 0 {
			found[name] = hand
		}
	}
	return found
}

// scriptsByHand counts the string literals in src that start with #! and are not on their way into a fake writer: an
// argument of one (in an expression: a concatenation, a fmt.Sprintf), or a variable or constant whose every use is.
func scriptsByHand(name string, src []byte) (int, error) {
	file, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
	if err != nil {
		return 0, err
	}
	// Each node's parent, and what each name is used in.
	parents := map[ast.Node]ast.Node{}
	var stack []ast.Node
	ast.Inspect(file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return false
		}
		if len(stack) > 0 {
			parents[n] = stack[len(stack)-1]
		}
		stack = append(stack, n)
		return true
	})
	// routed: n reaches a fake writer's arguments through expressions only.
	var routed func(n ast.Node, seen map[string]bool) bool
	routed = func(n ast.Node, seen map[string]bool) bool {
		for p := parents[n]; p != nil; n, p = p, parents[p] {
			switch p := p.(type) {
			case *ast.CallExpr:
				if fakeWriters[fakeCallName(p.Fun)] && n != p.Fun {
					return true
				}
			case *ast.BinaryExpr, *ast.ParenExpr, *ast.CompositeLit, *ast.KeyValueExpr:
			case *ast.ValueSpec, *ast.AssignStmt:
				return fakeNamesRouted(file, fakeAssigned(p, n), routed, seen)
			default:
				return false
			}
		}
		return false
	}
	hand := 0
	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if ok && lit.Kind == token.STRING && strings.HasPrefix(strings.TrimLeft(lit.Value, "\"`"), "#!") && !routed(lit, map[string]bool{}) {
			hand++
		}
		return true
	})
	return hand, nil
}

// fakeAssigned is the name a value spec or assignment gives the expression holding n ("" when it can't tell).
func fakeAssigned(stmt ast.Node, n ast.Node) string {
	var names, values []ast.Expr
	switch s := stmt.(type) {
	case *ast.ValueSpec:
		for _, id := range s.Names {
			names = append(names, id)
		}
		values = s.Values
	case *ast.AssignStmt:
		names, values = s.Lhs, s.Rhs
	}
	for i, v := range values {
		if v == n && i < len(names) {
			if id, ok := names[i].(*ast.Ident); ok {
				return id.Name
			}
		}
	}
	return ""
}

// fakeNamesRouted says whether every use of name in file reaches a fake writer (a name it is fakeAssigned to in turn counts
// by its own uses).
func fakeNamesRouted(file *ast.File, name string, routed func(ast.Node, map[string]bool) bool, seen map[string]bool) bool {
	if name == "" || name == "_" {
		return false
	}
	if seen[name] {
		return true
	}
	seen[name] = true
	uses := 0
	ok := true
	ast.Inspect(file, func(n ast.Node) bool {
		id, isID := n.(*ast.Ident)
		if !isID || id.Name != name || !ok {
			return ok
		}
		if fakeIsDefinition(file, id) {
			return true
		}
		uses++
		ok = routed(id, seen)
		return ok
	})
	return ok && uses > 0
}

// fakeIsDefinition says whether id is the name being declared or fakeAssigned, not a use.
func fakeIsDefinition(file *ast.File, id *ast.Ident) bool {
	def := false
	ast.Inspect(file, func(n ast.Node) bool {
		switch s := n.(type) {
		case *ast.ValueSpec:
			for _, name := range s.Names {
				def = def || name == id
			}
		case *ast.AssignStmt:
			for _, lhs := range s.Lhs {
				def = def || lhs == id
			}
		}
		return !def
	})
	return def
}

func fakeCallName(fun ast.Expr) string {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name
	case *ast.SelectorExpr:
		if x, ok := f.X.(*ast.Ident); ok {
			return x.Name + "." + f.Sel.Name
		}
	}
	return ""
}

// fakeBuiltOnWindows says whether a Go file named name is compiled for windows/amd64: by its file name's OS suffix and its
// //go:build line.
func fakeBuiltOnWindows(name, src string) bool {
	stem := strings.TrimSuffix(strings.TrimSuffix(name, ".go"), "_test")
	for _, goos := range []string{"aix", "android", "darwin", "dragonfly", "freebsd", "illumos", "ios", "js", "linux",
		"netbsd", "openbsd", "plan9", "solaris", "wasip1"} {
		if strings.HasSuffix(stem, "_"+goos) {
			return false
		}
	}
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if !constraint.IsGoBuild(line) {
			continue
		}
		expr, err := constraint.Parse(line)
		if err != nil {
			return true
		}
		return expr.Eval(func(tag string) bool {
			return tag == "windows" || tag == "amd64" || tag == "gc" || strings.HasPrefix(tag, "go1.")
		})
	}
	return true
}

func TestNodeFakeToolsGuardCountsHandWrittenScripts(t *testing.T) {
	for _, body := range []string{
		"os.WriteFile(p, []byte(\"#!/bin/sh\\nexit 0\\n\"), 0o755)",
		"script := `#!/bin/sh\necho hi\n`\n\tos.WriteFile(bin, []byte(script), 0o700)",
		"writeFile(t, p, \"#!/bin/sh\\n\")",
		"script := \"#!/bin/sh\\n\"\n\tfakeexe.Write(t, p, script)\n\twriteFile(t, q, script)", // one use by hand
		"_ = os.WriteFile(p, []byte(fmt.Sprintf(\"#!/bin/sh\\necho %s\\n\", v)), 0o755)",
	} {
		if hand, err := scriptsByHand("x_test.go", []byte("package node\n\nfunc f() {\n\t"+body+"\n}\n")); err != nil || hand != 1 {
			t.Errorf("the guard misses a hand-written fake (%v):\n%s", err, body)
		}
	}
	for _, body := range []string{
		"fakeexe.Write(t, filepath.Join(bin, \"gh\"), \"#!/bin/sh\\nexit 0\\n\")",
		"writeExecutable(t, p, \"#!/bin/sh\\nexit 0\\n\")",
		"fakeexe.Write(t, p, fmt.Sprintf(\"#!/bin/sh\\necho %s\\n\", v))",
		"fakeexe.WriteMode(t, p, \"#!/bin/sh\\n\"+body, 0o700)",
		"script := `#!/bin/sh\necho hi\n`\n\tbin := fakeexe.Write(t, p, script)",
		"os.WriteFile(p, b, 0o755) // a #! line",
	} {
		if hand, err := scriptsByHand("x_test.go", []byte("package node\n\nfunc f() {\n\t"+body+"\n}\n")); err != nil || hand != 0 {
			t.Errorf("the guard flags what is no hand-written fake (%v):\n%s", err, body)
		}
	}
	for name, src := range map[string]string{
		"a_linux_test.go":   "package node\n",
		"a_darwin_test.go":  "package node\n",
		"b_other_test.go":   "//go:build !windows\n\npackage node\n",
		"c_test.go":         "//go:build linux || darwin\n\npackage node\n",
		"d_unix_test.go":    "//go:build unix\n\npackage node\n",
		"herdrlive_test.go": "//go:build herdrlive\n\npackage node\n",
	} {
		if fakeBuiltOnWindows(name, src) {
			t.Errorf("%s is not built on Windows", name)
		}
	}
	for name, src := range map[string]string{
		"a_test.go":         "package node\n",
		"a_windows_test.go": "//go:build windows\n\npackage node\n",
		"b_test.go":         "//go:build windows || linux\n\npackage node\n",
	} {
		if !fakeBuiltOnWindows(name, src) {
			t.Errorf("%s is built on Windows", name)
		}
	}
}

// internal/node's tests write their fake tools with fakeexe, which makes a program Windows starts too, not as a #! file
// written by hand (#32726); a file that writes fewer of them by hand lowers its count in the baseline.
func TestNodeTestsWriteFakeToolsWithFakeexe(t *testing.T) {
	handWrittenFakes := map[string]int{}
	for _, line := range strings.Split(readTestdata(t, "node_hand_written_fakes.txt"), "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, count, ok := strings.Cut(line, " ")
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if !ok || err != nil {
			t.Fatalf("testdata/node_hand_written_fakes.txt: %q is no \"<file> <count>\"", line)
		}
		handWrittenFakes[name] = n
	}
	found := fakeHandWritten(t, filepath.Join(serverDir, "internal", "node"))
	var more, fewer []string
	for name, n := range found {
		if n > handWrittenFakes[name] {
			more = append(more, fmt.Sprintf("%s (%d, allowed %d)", name, n, handWrittenFakes[name]))
		}
	}
	for name, n := range handWrittenFakes {
		if found[name] < n {
			fewer = append(fewer, fmt.Sprintf("%s %d", name, found[name]))
		}
	}
	slices.Sort(more)
	slices.Sort(fewer)
	if len(more) > 0 {
		t.Error(guardDiagnostic(t.Name(), "RULE node-fake-tools internal/node test files write #! scripts by hand (#32726): "+
			strings.Join(more, ", "), "Write the fake with fakeexe.Write (or a writer of fakeWriters), or skip the test on "+
			"Windows with skipPOSIXOnWindows before it writes one"))
	}
	if len(fewer) > 0 {
		t.Error(guardDiagnostic(t.Name(), "RULE node-fake-tools these write fewer #! scripts by hand now: "+
			strings.Join(fewer, ", "), "Lower their counts in testdata/node_hand_written_fakes.txt (0 takes a file off)"))
	}
}
