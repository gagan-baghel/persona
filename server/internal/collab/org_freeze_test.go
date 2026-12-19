package collab_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The organization / OKR graph is experimental and frozen (doc.go): run scheduling, review panels and work dispatch
// never read it. These guards fail when a dispatch file in this package, or any server package outside collab and
// collabwire, starts to depend on it.

var orgGraphIdent = regexp.MustCompile(`^(Org|OKR|Objective|KeyResult|ReportingEdge|GroupOrg|LinkGroupOrg|AddReportingEdge|ReassignReportingParent|ReassignParent|CreateObjective|UpsertKeyResult|GetKeyResult|ListReportingHistory|CreateOrgNode|GetOrgNode|ListOrgNodes|GroupsForOrgNode|OrgNodesForGroup)`)

// orgGraphFiles may refer to the graph: the graph itself and the store that persists it.
var orgGraphFiles = map[string]bool{"org.go": true, "store.go": true}

func orgGraphRefs(t *testing.T, path string, src []byte) []string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var refs []string
	ast.Inspect(f, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && orgGraphIdent.MatchString(sel.Sel.Name) {
			refs = append(refs, sel.Sel.Name)
		}
		return true
	})
	return refs
}

func TestOrgGraphFrozenOutOfDispatchFiles(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") || orgGraphFiles[path] {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		checked++
		if refs := orgGraphRefs(t, path, src); len(refs) > 0 {
			t.Errorf("%s refers to the frozen organization / OKR graph (%s); run scheduling, review panels and dispatch must not read it (doc.go)",
				path, strings.Join(refs, ", "))
		}
	}
	if checked < 3 {
		t.Fatalf("checked only %d dispatch files; the guard is not reading this package", checked)
	}
}

func TestOrgGraphFrozenOutsideCollab(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("server module root not found at %s: %v", root, err)
	}
	collabPkgs := map[string]bool{
		"github.com/nwverse/persona/server/internal/collab":     true,
		"github.com/nwverse/persona/server/internal/collabwire": true,
	}
	own := []string{filepath.Join(root, "internal", "collab"), filepath.Join(root, "internal", "collabwire")}
	scanned := 0
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			for _, o := range own {
				if path == o {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !strings.Contains(string(src), "internal/collab") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.ImportsOnly)
		if err != nil {
			return err
		}
		imports := false
		for _, imp := range f.Imports {
			if p, _ := strconv.Unquote(imp.Path.Value); collabPkgs[p] {
				imports = true
			}
		}
		if !imports {
			return nil
		}
		scanned++
		if refs := orgGraphRefs(t, path, src); len(refs) > 0 {
			rel, _ := filepath.Rel(root, path)
			t.Errorf("%s uses the frozen organization / OKR graph (%s); it is experimental and not part of work dispatch (server/internal/collab/doc.go)",
				rel, strings.Join(refs, ", "))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("scanned %d importer files outside collab", scanned)
}
