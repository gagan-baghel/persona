package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestUpgradeImportsStayAtInstallationEntryPoints(t *testing.T) {
	const upgrade = "internal/upgrade"
	for _, file := range serverGoFiles(t) {
		if under(file.pkg, upgrade) {
			continue
		}
		switch file.pkg {
		case "cmd/personad", "cmd/persona-hub", "cmd/persona-manager", "internal/hubcli", "internal/managercli":
			continue
		}
		if file.pkg == "internal/manager" && (file.name == "admission.go" || file.name == "admission_test.go") {
			continue
		}
		if file.pkg == "internal/managerupdate" && (strings.HasPrefix(file.name, "controlled") || file.name == "guardian_cutover.go") {
			continue
		}
		// These Hub files are the installation entry points for startup and program replacement.
		if file.pkg == "internal/hub" && (strings.HasPrefix(file.name, "selfupdate_") || file.name == "selfupdate.go" || file.name == "hub_edge.go") {
			continue
		}
		// Hub Stage 2 U1 converged the self-update installation/upgrade-check rules into the existing
		// hub/updateprogram package; it is the same installation entry-point cluster, not a new importer.
		if file.pkg == "internal/hub/updateprogram" {
			continue
		}
		for _, imp := range file.imports {
			if rel, ok := strings.CutPrefix(imp, modulePath); ok && under(rel, upgrade) {
				t.Errorf("%s/%s imports %s: register upgrade checks and migrations at an installation entry point", file.pkg, file.name, rel)
			}
		}
	}
}

func TestControlledMigrationMayOnlyBeInvokedByUpgrade(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, file := range serverGoFiles(t) {
		if file.pkg != "internal/db" && !slices.Contains(file.imports, modulePath+"internal/db") {
			continue
		}
		fset := token.NewFileSet()
		tree, err := parser.ParseFile(fset, filepath.Join(root, file.pkg, file.name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, pos := range controlledMigrationReferences(file, tree) {
			t.Errorf("%s: db.ApplyControlledMigration is reserved for the installation's upgrade runner", fset.Position(pos))
		}
	}
}

// A function value can be invoked indirectly, so guard references as well as calls.
func controlledMigrationReferences(file goFile, tree *ast.File) []token.Pos {
	if file.pkg == "internal/upgrade" || (file.pkg == "internal/db" && file.test) {
		return nil
	}
	const name = "ApplyControlledMigration"
	alias := ""
	if file.pkg == "internal/db" {
		alias = "."
	} else {
		for _, imp := range tree.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if path != modulePath+"internal/db" {
				continue
			}
			alias = "db"
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			break
		}
	}
	var positions []token.Pos
	ast.PreorderStack(tree, nil, func(n ast.Node, parents []ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := node.X.(*ast.Ident); ok && x.Name == alias && x.Obj == nil && node.Sel.Name == name {
				positions = append(positions, node.Sel.Pos())
			}
		case *ast.Ident:
			if alias != "." || node.Name != name || (node.Obj != nil && node.Obj.Kind != ast.Fun) {
				break
			}
			switch parent := parents[len(parents)-1].(type) {
			case *ast.SelectorExpr:
				if parent.Sel == node {
					break
				}
				positions = append(positions, node.Pos())
			case *ast.FuncDecl:
				// This is the function declaration. Calls are below it in the tree.
			default:
				positions = append(positions, node.Pos())
			}
		}
		return true
	})
	return positions
}

func TestControlledMigrationReferencesRejectOutOfScopeCalls(t *testing.T) {
	const dep = ` "github.com/nwverse/persona/server/internal/db"; `
	for _, tc := range []struct {
		pkg, imports, body string
		test, rejected     bool
	}{
		{"internal/upgrade", "", "db.ApplyControlledMigration()", false, false},
		{"internal/db", "_", "ApplyControlledMigration()", true, false},
		{"internal/db", "_", "ApplyControlledMigration()", false, true},
		{"internal/hub", "", "db.ApplyControlledMigration()", false, true},
		{"internal/assistant", "database", "_ = database.ApplyControlledMigration", true, true},
		{"internal/modules/example", ".", "ApplyControlledMigration()", false, true},
		{"internal/hub", "", "db.Attach()", false, false},
		{"internal/hub", "", "db := something; db.ApplyControlledMigration()", false, false},
	} {
		src := "package x; import " + tc.imports + dep + "func run() { " + tc.body + " }"
		tree, err := parser.ParseFile(token.NewFileSet(), "fixture.go", src, 0)
		if err != nil {
			t.Fatal(err)
		}
		found := controlledMigrationReferences(goFile{pkg: tc.pkg, test: tc.test}, tree)
		if (len(found) != 0) != tc.rejected {
			t.Errorf("%s %q: got %d references, reject=%t", tc.pkg, tc.body, len(found), tc.rejected)
		}
	}
}
