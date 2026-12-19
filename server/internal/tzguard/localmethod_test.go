package tzguard

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const serverModulePrefix = "github.com/nwverse/persona/server/"

// moduleImporter resolves stdlib packages via importer.Default and intra-module packages by parsing
// their declarations (without function bodies) under serverRoot, so cross-package bool-returning
// .Local() methods such as orcart.Terminal.Local() are recognized without whole-file allowlist entries.
type moduleImporter struct {
	root string
	base types.Importer
	pkgs map[string]*types.Package
	busy map[string]bool
}

var (
	sharedImporterMu sync.Mutex
	sharedImporters  = map[string]*moduleImporter{}
)

func newModuleImporter(root string) types.Importer {
	if root == "" {
		return importer.Default()
	}
	sharedImporterMu.Lock()
	defer sharedImporterMu.Unlock()
	if imp, ok := sharedImporters[root]; ok {
		return imp
	}
	imp := &moduleImporter{
		root: root,
		base: importer.Default(),
		pkgs: make(map[string]*types.Package),
		busy: make(map[string]bool),
	}
	sharedImporters[root] = imp
	return imp
}

func (m *moduleImporter) Import(path string) (*types.Package, error) {
	if pkg, ok := m.pkgs[path]; ok {
		return pkg, nil
	}
	if !strings.HasPrefix(path, serverModulePrefix) {
		pkg, err := m.base.Import(path)
		if err == nil && pkg != nil {
			m.pkgs[path] = pkg
		}
		return pkg, err
	}
	if m.busy[path] {
		return nil, fmt.Errorf("import cycle: %s", path)
	}
	m.busy[path] = true
	defer delete(m.busy, path)
	dir := filepath.Join(m.root, filepath.FromSlash(strings.TrimPrefix(path, serverModulePrefix)))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	set := token.NewFileSet()
	var files []*ast.File
	for _, e := range entries {
		if e.IsDir() || !isSource(e.Name()) {
			continue
		}
		if ok, err := build.Default.MatchFile(dir, e.Name()); err != nil || !ok {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(set, e.Name(), src, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range f.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				fn.Body = nil
			}
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no source files in %s", path)
	}
	cfg := types.Config{Importer: m, Error: func(error) {}}
	pkg, err := cfg.Check(path, set, files, nil)
	if pkg == nil {
		return nil, err
	}
	m.pkgs[path] = pkg
	return pkg, nil
}

// maskBooleanLocalCalls excludes calls whose result is known to be bool, such as a rule's network locality check.
// siblings are the other files of source's package: a receiver type declared in one file and called in another is only
// known to be bool when they are checked together. Unknown or incompletely typed calls remain visible to the
// time-zone guard.
func maskBooleanLocalCalls(source []byte, siblings ...[]byte) []byte {
	return maskBooleanLocalCallsWithImporter(source, importer.Default(), siblings...)
}

func maskBooleanLocalCallsWithImporter(source []byte, imp types.Importer, siblings ...[]byte) []byte {
	if !bytes.Contains(source, []byte(".Local()")) {
		return source
	}
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, "source.go", source, 0)
	if err != nil {
		return source
	}
	files := []*ast.File{file}
	for i, sibling := range siblings {
		if other, err := parser.ParseFile(set, fmt.Sprintf("sibling%d.go", i), sibling, parser.SkipObjectResolution); err == nil {
			// Only the siblings' declarations say what a call returns; their function bodies are not checked (a
			// package like internal/node has hundreds of files, and checking them all took seconds per file).
			for _, decl := range other.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok {
					fn.Body = nil
				}
			}
			files = append(files, other)
		}
	}
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	cfg := types.Config{Importer: imp, Error: func(error) {}}
	_, _ = cfg.Check("tzguard/source", set, files, info)
	masked := bytes.Clone(source)
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || len(call.Args) != 0 {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Local" || !types.Identical(info.TypeOf(call), types.Typ[types.Bool]) {
			return true
		}
		start := set.Position(sel.Sel.Pos()).Offset - 1
		if start >= 0 && bytes.HasPrefix(source[start:], []byte(".Local()")) {
			for i := start; i < start+len(".Local()"); i++ {
				masked[i] = ' '
			}
		}
		return true
	})
	return masked
}
