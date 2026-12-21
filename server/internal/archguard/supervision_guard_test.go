package archguard

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Supervision has one authority: the supervisor registry. Settings.Leaders is a
// compatibility projection, not a role or permission query. Existing projection,
// validation and fixture accesses are frozen individually, including legacy side
// predicates that still serve ordinary conversations. No file-wide exemptions.
//
// Scan syntax, not receiver spelling: aliases of cfg/settings and method values
// must not evade the guard. Conservatively freeze every .Leaders selector under
// assistant (including unrelated projections), plus both old side identifiers.
// Tests are scanned too; comments and string literals are not references.
var supervisionSites = siteList{
	rule: "supervision-site",
	name: "supervision_sites.txt",
	does: "uses a frozen supervision reference",
	gone: "has that exact supervision reference",
	why:  "role, scope, escalation and governance must agree with the supervisor registry",
	fix: "use supervisionRoleOf, activeSupervisor, spaceSupervisorOf, supervisionChainAbove, canGovern or ActiveSupervisors; " +
		"never add a baseline entry for a new access",
	good: "server/internal/assistant/custody_ledger.go",
	doc:  `see docs/assistant/unified-entry.md`,
}

// A key is file|declaration|symbol|expression fingerprint|occurrence. The
// fingerprint ignores formatting and comments; the occurrence stops a second
// identical access in an already listed declaration from borrowing its permission.
// Moving or changing a reference needs its old entry removed, never a new entry.
func supervisionReferences(path string, src []byte) ([]string, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var refs []string
	counts := map[string]int{}
	for _, decl := range f.Decls {
		name := "package"
		switch d := decl.(type) {
		case *ast.FuncDecl:
			name = d.Name.Name
			if d.Recv != nil {
				var receiver bytes.Buffer
				if err := format.Node(&receiver, fset, d.Recv.List[0].Type); err != nil {
					return nil, err
				}
				name = "(" + receiver.String() + ")." + name
			}
		case *ast.GenDecl:
			// Keep top-level values/types distinct, without depending on line numbers.
			if len(d.Specs) > 0 {
				switch spec := d.Specs[0].(type) {
				case *ast.ValueSpec:
					name = spec.Names[0].Name
				case *ast.TypeSpec:
					name = spec.Name.Name
				}
			}
		}
		var scanErr error
		ast.Inspect(decl, func(n ast.Node) bool {
			if scanErr != nil {
				return false
			}
			symbol := ""
			switch v := n.(type) {
			case *ast.SelectorExpr:
				if v.Sel.Name == "Leaders" {
					symbol = "Leaders"
				}
			case *ast.Ident:
				if v.Name == "sideSupervisor" || v.Name == "liveSideSupervisor" {
					symbol = v.Name
				}
			}
			if symbol == "" {
				return true
			}
			var expression bytes.Buffer
			if scanErr = format.Node(&expression, fset, n); scanErr != nil {
				return false
			}
			digest := sha256.Sum256(expression.Bytes())
			key := fmt.Sprintf("%s|%s|%s|%x", path, name, symbol, digest[:8])
			counts[key]++
			refs = append(refs, fmt.Sprintf("%s|%d", key, counts[key]))
			return true
		})
		if scanErr != nil {
			return nil, scanErr
		}
	}
	slices.Sort(refs)
	return refs, nil
}

// Follow scanSites' directory boundaries, but include _test.go so a fixture does
// not silently become a blanket permission to add a new role check in tests.
func scanSupervision(root string) ([]string, error) {
	var refs []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (name == "testdata" || name == "vendor" || name == "node_modules" ||
				strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		found, err := supervisionReferences("internal/assistant/"+filepath.ToSlash(rel), src)
		refs = append(refs, found...)
		return err
	})
	slices.Sort(refs)
	return refs, err
}

func supervisionBaselineGrowth(now, base map[string]string) []string {
	var added []string
	for key := range now {
		if _, ok := base[key]; !ok {
			added = append(added, key)
		}
	}
	slices.Sort(added)
	return added
}

func TestSupervisionReferencesOnlyShrink(t *testing.T) {
	found, err := scanSupervision(filepath.Join(serverDir, "internal", "assistant"))
	if err != nil {
		t.Fatal(err)
	}
	listed := readSites(t, supervisionSites)
	for _, problem := range supervisionSites.judge(found, listed) {
		t.Error(guardDiagnostic(t.Name(), problem, supervisionSites.fix))
	}
	if base := domainMergeBase(t); base != "" {
		if text, exists := testdataAtBase(t, base, supervisionSites.name); exists {
			before, problems, err := supervisionSites.parse(strings.NewReader(text))
			if err != nil || len(problems) > 0 {
				t.Fatalf("invalid supervision baseline at merge base: %v %v", err, problems)
			}
			for _, added := range supervisionBaselineGrowth(listed, before) {
				t.Error(guardDiagnostic(t.Name(), "RULE supervision-baseline added permission "+added, supervisionSites.fix))
			}
		}
	}
	t.Logf("supervision baseline: %d exact references (production and tests)", len(found))
}
