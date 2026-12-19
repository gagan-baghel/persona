package assistant

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// wireConstants maps each string constant of internal/assistantwire to its value, by name.
func wireConstants(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, f := range parseDir(t, "../assistantwire") {
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok || g.Tok != token.CONST {
				continue
			}
			for _, s := range g.Specs {
				v := s.(*ast.ValueSpec)
				for i, name := range v.Names {
					if i < len(v.Values) {
						if lit, ok := v.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING {
							out[name.Name], _ = strconv.Unquote(lit.Value)
						}
					}
				}
			}
		}
	}
	return out
}

func parseDir(t *testing.T, dir string) []*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, e.Name()), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	return files
}

// methodsNamed returns the device methods (by value) the named functions in dir refer to by constant.
func methodsNamed(t *testing.T, dir string, consts map[string]string, funcs ...string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	found := map[string]bool{}
	for _, f := range parseDir(t, dir) {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || !slices.Contains(funcs, fn.Name.Name) {
				continue
			}
			found[fn.Name.Name] = true
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				var name string
				switch x := n.(type) {
				case *ast.SelectorExpr:
					name = x.Sel.Name
				case *ast.Ident:
					name = x.Name
				}
				if v, ok := consts[name]; ok && assistantwire.HubDeviceMethods[v] {
					out[v] = true
				}
				return true
			})
		}
	}
	for _, fn := range funcs {
		if !found[fn] {
			t.Fatalf("%s: no func %s (renamed? update this test)", dir, fn)
		}
	}
	return out
}

// TestHubDeviceMethodsAreAnswered: a method in assistantwire.HubDeviceMethods never exists on a node, so the hub
// (deviceCallFrom, channelsDeviceCall) or the manager that holds the fleet (localFleetDeviceCall) must answer it; the
// lists the apps read are answered by both, since either may hold the fleet (docs/lessons/agents.md, #12918).
func TestHubDeviceMethodsAreAnswered(t *testing.T) {
	consts := wireConstants(t)
	hub := methodsNamed(t, "../hub", consts, "deviceCallFrom", "channelsDeviceCall")
	manager := methodsNamed(t, ".", consts, "localFleetDeviceCall")
	var missing []string
	for m := range assistantwire.HubDeviceMethods {
		if !hub[m] && !manager[m] {
			missing = append(missing, m)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("HubDeviceMethods %v are answered by neither hub.deviceCallFrom nor localFleetDeviceCall", missing)
	}
	for _, m := range []string{DeviceInteractionsList, DeviceSessionsList, DeviceSessionGet} {
		if !hub[m] || !manager[m] {
			t.Errorf("%s must be answered by both hub.deviceCallFrom (%v) and localFleetDeviceCall (%v)", m, hub[m], manager[m])
		}
	}
}
