package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// tempNameAllowed are the fixed names under os.TempDir() that are still there, as "<file under server/> <name>". The
// list only shrinks: os.TempDir() is the shared /tmp on Linux, so another local user can create the name first
// (docs/lessons/server.md, "A fixed name in the temp folder is shared on Linux"). Move each to privateCacheDir or
// os.MkdirTemp / os.CreateTemp and drop its entry.
var tempNameAllowed = map[string]bool{
	"internal/extmgr/extension_build.go persona-extension-check":      true,
	"internal/extmgr/extension_build.go persona-extension-test-":      true,
	"internal/modules/screen-share/vncbench/scene.go vncbench-photos": true,
	"internal/node/filemake.go persona-zips":                          true,
	"internal/node/transfer_pack.go persona-transfers":                true,
	"internal/node/usagewindows_agy.go persona-agy-*":                 true, // a read: the folders agy's own runs make
}

// No new production code joins a fixed name onto os.TempDir().
func TestNoFixedNamesUnderTempDir(t *testing.T) {
	used := map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(serverDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(fset, p, src, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		rel := serverPath(p)
		for _, n := range fixedTempNames(f) {
			key := rel + " " + n.name
			if tempNameAllowed[key] {
				used[key] = true
				continue
			}
			t.Errorf("%s: fixed name %q under os.TempDir(), which is the shared /tmp on Linux: use privateCacheDir "+
				"(internal/node/cachedir.go) or os.MkdirTemp / os.CreateTemp (docs/lessons/server.md, \"A fixed name in "+
				"the temp folder is shared on Linux\")", pos(fset, n.node), n.name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key := range tempNameAllowed {
		if !used[key] {
			t.Errorf("tempNameAllowed lists %q, which is no longer there: drop the entry", key)
		}
	}
}

type tempName struct {
	name string
	node ast.Node
}

// fixedTempNames finds filepath.Join(os.TempDir(), "<name>"…) and path.Join likewise, with the name a string literal
// or a concatenation starting with one ("persona-x-"+id), under any import name of os and path/filepath.
func fixedTempNames(f *ast.File) []tempName {
	names := map[string]string{} // local import name -> path
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		local := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			local = imp.Name.Name
		}
		names[local] = p
	}
	isCall := func(e ast.Expr, pkgs []string, fn string) (*ast.CallExpr, bool) {
		c, ok := e.(*ast.CallExpr)
		if !ok {
			return nil, false
		}
		sel, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != fn {
			return nil, false
		}
		id, ok := sel.X.(*ast.Ident)
		return c, ok && slices.Contains(pkgs, names[id.Name])
	}
	var out []tempName
	ast.Inspect(f, func(n ast.Node) bool {
		e, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		c, ok := isCall(e, []string{"path/filepath", "path"}, "Join")
		if !ok || len(c.Args) < 2 {
			return true
		}
		if _, ok := isCall(c.Args[0], []string{"os"}, "TempDir"); !ok {
			return true
		}
		first := c.Args[1]
		for {
			b, ok := first.(*ast.BinaryExpr)
			if !ok || b.Op != token.ADD {
				break
			}
			first = b.X
		}
		if lit, ok := first.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			s, _ := strconv.Unquote(lit.Value)
			out = append(out, tempName{s, c})
		}
		return true
	})
	return out
}

func TestFixedTempNames(t *testing.T) {
	for _, c := range []struct {
		src  string
		want []string
	}{
		{`import ("os"; "path/filepath"); var _ = filepath.Join(os.TempDir(), "x")`, []string{"x"}},
		{`import ("os"; fp "path/filepath"); var id = ""; var _ = fp.Join(os.TempDir(), "p-"+id, "f")`, []string{"p-"}},
		{`import ("os"; "path/filepath"); var d = ""; var _ = filepath.Join(os.TempDir(), d)`, nil},
		{`import ("os"; "path/filepath"); var _ = filepath.Join(os.Getenv("HOME"), "x")`, nil},
		{`import ("os"; "path/filepath"); func _() { d, _ := os.MkdirTemp("", "x"); _ = filepath.Join(d, "y") }`, nil},
	} {
		f, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x; "+c.src, 0)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, n := range fixedTempNames(f) {
			got = append(got, n.name)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v, want %v", c.src, got, c.want)
		}
	}
}
