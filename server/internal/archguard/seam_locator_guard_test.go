package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The kernel/seam assembly takes every dependency through a constructor and a narrow, typed port the domain module
// declares itself. It must never grow a runtime service locator: a GetService/Resolve/LookupService-style interface
// or method that finds an arbitrary service by name string or any key would turn the explicit constructor graph back
// into a hidden lookup table and make dependencies untestable. The root's registry entry (seam_ports.go) is held to
// the same rule. There is no baseline: the rule is zero from the day it lands.
//
// The matcher names the locator shape, not every Get/Resolve word: a bare typed getter (RunTool, JobStore, Full) is
// the allowed narrow-port style, while a locator verb with an optional Service/Services/Provider dependency noun
// and an optional ByName/ByKey qualifier is what this bans.
var seamLocatorName = regexp.MustCompile(
	`^(?:Get|Lookup|Find|Resolve|Obtain|Fetch|Require)(?:Service|Svc|Services|Provider|Dependency|Component)?(?:By(?:Name|Key|Type|ID|Id))?$`)

type seamLocatorSite struct {
	file string
	line int
	name string
	kind string
}

// seamLocatorSites returns the locator-shaped declarations in one source file: package functions, methods and
// interface methods. Comments and string literals are not declarations, so they cannot evade or trip the guard.
func seamLocatorSites(path string, src []byte) ([]seamLocatorSite, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		return nil, err
	}
	var sites []seamLocatorSite
	add := func(pos token.Pos, name, kind string) {
		sites = append(sites, seamLocatorSite{file: path, line: fset.Position(pos).Line, name: name, kind: kind})
	}
	for _, decl := range f.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Name == nil || !seamLocatorName.MatchString(d.Name.Name) {
				continue
			}
			kind := "func"
			if d.Recv != nil {
				kind = "method"
			}
			add(d.Name.Pos(), d.Name.Name, kind)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				it, ok := ts.Type.(*ast.InterfaceType)
				if !ok || it.Methods == nil {
					continue
				}
				for _, m := range it.Methods.List {
					if len(m.Names) == 0 {
						continue // an embedded interface is not a declaration of this surface
					}
					for _, n := range m.Names {
						if seamLocatorName.MatchString(n.Name) {
							add(n.Pos(), n.Name, "interface method")
						}
					}
				}
			}
		}
	}
	return sites, nil
}

// seamLocatorFiles are the production files the locator rule covers: the whole kernel/seam package and the root
// Service's registry entry that builds the seam Registry.
func seamLocatorFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	seamDir := filepath.Join("..", "assistant", "kernel", "seam")
	entries, err := filepath.Glob(filepath.Join(seamDir, "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range entries {
		if !strings.HasSuffix(f, "_test.go") {
			files = append(files, f)
		}
	}
	files = append(files, filepath.Join("..", "assistant", "seam_ports.go"))
	return files
}

func TestSeamHasNoRuntimeServiceLocator(t *testing.T) {
	var problems []string
	for _, path := range seamLocatorFiles(t) {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sites, err := seamLocatorSites(path, src)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		for _, s := range sites {
			problems = append(problems, s.file+":"+strconv.Itoa(s.line)+" "+s.kind+" "+s.name)
		}
	}
	if len(problems) > 0 {
		t.Errorf("kernel/seam and its registry entry declare a runtime service locator:\n  %s\n"+
			"WHY dependencies are injected explicitly through constructors and narrow typed Host/port interfaces; "+
			"a name/any lookup hides the graph and defeats the seam's defect and typing rules.\n"+
			"FIX pass the service through its domain module's constructor, or declare the one narrow typed port it "+
			"needs in the component's Host. Never add a GetService/Resolve/LookupService-style lookup.",
			strings.Join(problems, "\n  "))
	}
}
