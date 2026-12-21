package lark

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"testing"
)

// The tables in the migration guide are the inventory. Keep just the
// vocabulary here. Neither an unsplit B-L12 nor the B-L14 deletion step
// can own live behavior.
var migrationDomains = map[string]string{
	"A-L02":  "Command classification",
	"A-L03":  "CLI execution",
	"A-L04":  "Identity and login",
	"A-L05":  "Connector formats",
	"A-L06":  "Bot codecs",
	"A-L07":  "Sync algorithms",
	"B-L01":  "Inbox visibility",
	"B-L02":  "Addressed delivery",
	"B-L03":  "Incremental sync",
	"B-L04":  "Content and search",
	"B-L05":  "Sync bindings",
	"B-L06":  "Bot transport",
	"B-L07":  "Interaction receipts",
	"B-L08":  "Meeting sessions",
	"B-L09":  "Meeting records",
	"B-L10":  "Thread bindings",
	"B-L11":  "Workbench projections",
	"B-L12a": "Chat dispatch",
	"B-L12b": "Turn streaming",
	"B-L12c": "Push delivery",
	"B-L13":  "Provider activation",
}

func declaredLarkOwners(t *testing.T) map[string]string {
	t.Helper()
	doc, err := os.ReadFile("../../../../docs/extensions/lark-migration-inventory.md")
	if err != nil {
		t.Fatal(err)
	}
	owners := map[string]string{}
	for i, line := range strings.Split(string(doc), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "| ") || strings.HasPrefix(line, "| Step ") || strings.HasPrefix(line, "| -") {
			continue
		}
		cols := strings.Split(strings.Trim(line, "| "), " | ")
		if len(cols) != 4 || migrationDomains[cols[0]] == "" {
			t.Fatalf("invalid inventory row or step at line %d: %s", i+1, line)
		}
		step, scope, items := cols[0], cols[1], cols[2]
		prefix := ""
		if strings.HasSuffix(scope, ".go") {
			prefix = scope + "#"
		} else if scope != migrationDomains[step] {
			t.Errorf("line %d: %s must own %q, got %q", i+1, step, migrationDomains[step], scope)
		}
		for _, item := range strings.Split(items, ", ") {
			key := prefix + item
			if prev := owners[key]; prev != "" {
				t.Errorf("duplicate ownership of %s: %s and %s", key, prev, step)
			}
			owners[key] = step
		}
	}

	return owners
}

func TestLarkMigrationInventory(t *testing.T) {
	owners := declaredLarkOwners(t)
	// Consume exactly once. A second registration fails even if it is identical.
	seen := map[string]bool{}
	check := func(key string) {
		if seen[key] {
			t.Errorf("duplicate Lark registration: %s", key)
		} else if owners[key] == "" {
			t.Errorf("missing Lark owner for %s in lark-migration-inventory.md", key)
		}
		seen[key] = true
		delete(owners, key)
	}
	// Walk source, including files excluded by build tags on this machine.
	for _, root := range []string{"internal/modules/lark", "extensions/lark", "internal/extmgr", "internal/modules/all"} {
		err := fs.WalkDir(os.DirFS("../../.."), root, func(src string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if root == "internal/extmgr" && src != root && d.IsDir() {
				return fs.SkipDir
			}
			if d.IsDir() || !strings.HasSuffix(src, ".go") || strings.HasSuffix(src, "_test.go") {
				return nil
			}
			if root == "internal/extmgr" && !strings.HasPrefix(d.Name(), "lark") && src != "internal/extmgr/bots_chat.go" {
				return nil
			}
			f, err := parser.ParseFile(token.NewFileSet(), "../../../"+src, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			file := strings.TrimPrefix(strings.TrimPrefix(src, "internal/"), "modules/")
			if root == "internal/modules/all" && file != "all/lark.go" && file != "all/node/lark.go" {
				if importsLark(f) || strings.HasPrefix(d.Name(), "lark") {
					t.Errorf("unexpected Lark composition root %s: keep one registration per port", src)
				}
				return nil
			}
			file = strings.TrimPrefix(file, "lark/")
			if file != "extmgr/bots_chat.go" {
				check(file)
			}
			larkEntries(f, file, func(name string) { check(file + "#" + name) })
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for key, step := range owners {
		t.Errorf("stale Lark ownership: %s has no source for %s", step, key)
	}
}

func importsLark(f *ast.File) bool {
	for _, imp := range f.Imports {
		pkg := strings.Trim(imp.Path.Value, "\"`")
		if strings.Contains(pkg, "/modules/lark/") {
			return true
		}
		switch path.Base(pkg) {
		case "lark", "larkhost", "larkgateport", "cliport", "botport":
			return true
		}
	}
	return false
}

func larkEntries(f *ast.File, file string, add func(string)) {
	root := strings.HasPrefix(file, "all/")
	// Only the event switch in bots_chat.go belongs to this inventory.
	dispatch := map[string]string{
		"extmgr/bots_chat.go":          "botEventFrom",
		"card_actions.go":              "botCardAction",
		"connector/larkcli/larkcli.go": "Call",
	}
	ast.PreorderStack(f, nil, func(n ast.Node, parents []ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			if x.Name.Name == dispatch[file] {
				larkDispatchCases(x, add)
			}
			if file == "extmgr/bots_chat.go" {
				return false
			}
			if strings.HasPrefix(file, "extmgr/") || x.Name.IsExported() || x.Name.Name == "init" {
				name := x.Name.Name
				if x.Recv != nil {
					name = strings.TrimPrefix(types.ExprString(x.Recv.List[0].Type), "*") + "." + name
				}
				add(name)
			}
		case *ast.CallExpr:
			name := types.ExprString(x.Fun)
			switch {
			case len(x.Args) > 0 && (strings.HasSuffix(name, ".HandleFunc") || strings.HasSuffix(name, ".Handle")):
				add(name + "(" + types.ExprString(x.Args[0]) + ")")
			case strings.HasSuffix(name, ".Provide"), strings.HasSuffix(name, ".AddHubRoute"), strings.HasSuffix(name, ".Register"):
				add(name)
			case root && !strings.HasSuffix(name, ".Info"):
				// Factory bodies can call the same constructor in alternative branches.
				inFactory := slices.ContainsFunc(parents, func(p ast.Node) bool {
					_, ok := p.(*ast.FuncLit)
					return ok
				})
				if !inFactory {
					add(name)
				}
			}
		case *ast.CompositeLit:
			if root {
				for _, field := range x.Elts {
					if pair, ok := field.(*ast.KeyValueExpr); ok {
						add(types.ExprString(x.Type) + "." + types.ExprString(pair.Key))
					}
				}
			}
			// Module.Register installs one hub route per element of its dispatch table.
			if file == "module.go" && x.Type == nil && len(x.Elts) == 2 {
				add(types.ExprString(x.Elts[0]) + "=" + types.ExprString(x.Elts[1]))
			}
		}
		return true
	})
}

// The outer switches select distinct entry points behind one method.
func larkDispatchCases(fn *ast.FuncDecl, add func(string)) {
	for _, stmt := range fn.Body.List {
		sw, ok := stmt.(*ast.SwitchStmt)
		if !ok {
			continue
		}
		for _, clause := range sw.Body.List {
			for _, label := range clause.(*ast.CaseClause).List {
				add(fn.Name.Name + "/" + strings.Trim(types.ExprString(label), "\""))
			}
		}
	}
}
