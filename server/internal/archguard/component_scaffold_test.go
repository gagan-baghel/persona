package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// componentDir is scripts/gen/new_component.py's golden: what the component scaffold writes with every flag, in a tree
// laid out like this repository, with the report it printed beside it (report.txt).
// scripts/test/test_new_component.py writes it again byte for byte, then builds the component it describes, vets it,
// runs its own test and type-checks the root's half, so a change to the scaffold is a diff here and a build there.
const componentDir = "testdata/component"

// componentGolden is the name the golden's component has.
const componentGolden = "sample"

// componentGoldenUpdate is how the golden is written again.
const componentGoldenUpdate = "COMPONENT_GOLDEN_UPDATE=1 python3 -B -m unittest -q test_new_component " +
	"(from scripts/test)"

// TestComponentScaffoldGoldenPasses holds the component the scaffold writes to the domain rules
// (docs/server/architecture.md "Domain model"): its package gives no finding and no count, so a component started
// with the scaffold passes the rules from its first line, with its layer declared and the declaration checked.
func TestComponentScaffoldGoldenPasses(t *testing.T) {
	files := map[string]string{}
	pkg := filepath.Join(componentDir, "server", "internal", "assistant", componentGolden)
	err := filepath.WalkDir(pkg, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		text, err := os.ReadFile(path)
		files["internal/assistant/"+componentGolden+"/"+filepath.Base(path)] = string(text)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("%s holds no Go files: write the golden with %s", pkg, componentGoldenUpdate)
	}
	got, findings, _ := domainCase(t, files, nil)
	for _, f := range findings {
		t.Errorf("%s:%d: %s", f.Pos.Filename, f.Pos.Line, f.Msg)
	}
	if len(got) > len(findings) {
		t.Errorf("the golden adds to the application counts: %q", got)
	}
}

// TestComponentScaffoldGoldenWiresTheRootsHalf reads the golden's file for the root package: the adapter takes
// platform.Base and holds the Service in a field, as #23973 settled, since an embedded *Service makes the compiler
// write the adapter a wrapper for each of the Service's thousands of methods (about 13,700 symbols); the Host
// assertion names the component's Host; and the accessor is the Service method that hands the component out.
func TestComponentScaffoldGoldenWiresTheRootsHalf(t *testing.T) {
	path := filepath.Join(componentDir, "server", "internal", "assistant", componentGolden+"_wire.go")
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatalf("%v (write the golden with %s)", err, componentGoldenUpdate)
	}
	if f.Name.Name != "assistant" {
		t.Errorf("%s is package %s, want the root package", path, f.Name.Name)
	}
	var adapter *ast.StructType
	assertion, accessor := "", ""
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.GenDecl:
			for _, s := range d.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					if s.Name.Name == componentGolden+"Host" {
						adapter, _ = s.Type.(*ast.StructType)
					}
				case *ast.ValueSpec:
					if len(s.Names) == 1 && s.Names[0].Name == "_" && s.Type != nil {
						assertion = types.ExprString(s.Type)
					}
				}
			}
		case *ast.FuncDecl:
			if d.Recv != nil && len(d.Recv.List) == 1 && d.Name.Name == componentGolden &&
				types.ExprString(d.Recv.List[0].Type) == "*Service" && d.Type.Results != nil &&
				len(d.Type.Results.List) == 1 {
				accessor = types.ExprString(d.Type.Results.List[0].Type)
			}
		}
	}
	if adapter == nil {
		t.Fatalf("%s declares no %sHost (write the golden with %s)", path, componentGolden, componentGoldenUpdate)
	}
	var fields []string
	for _, field := range adapter.Fields.List {
		name := ""
		if len(field.Names) == 1 {
			name = field.Names[0].Name + " "
		}
		fields = append(fields, name+types.ExprString(field.Type))
	}
	if want := []string{"platform.Base", "s *Service"}; !slices.Equal(fields, want) {
		t.Errorf("the golden's %sHost holds %q, want %q: the adapter takes the platform's base and holds the Service "+
			"in a field, never embedding it (#23973)", componentGolden, fields, want)
	}
	if want := componentGolden + ".Host"; assertion != want {
		t.Errorf("the golden asserts %q, want %q: the adapter is checked against the component's Host where it is "+
			"declared", assertion, want)
	}
	if want := "*" + componentGolden + ".Component"; accessor != want {
		t.Errorf("the golden's accessor gives %q, want (s *Service) %s() %s", accessor, componentGolden, want)
	}
}
