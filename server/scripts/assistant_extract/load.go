package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// pkg is the type-checked package: its files by base name, sorted, and what go/types resolved.
type pkg struct {
	dir, path string
	fset      *token.FileSet
	names     []string
	other     []string // files this platform and these tags leave out (IgnoredGoFiles): never type-checked
	files     map[string]*ast.File
	src       map[string][]byte
	types     *types.Package
	info      *types.Info
}

type listed struct {
	Dir, ImportPath, Name, Export string
	GoFiles, TestGoFiles          []string
	IgnoredGoFiles                []string
	Imports, TestImports          []string
}

func goList(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", append([]string{"list"}, args...)...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	return out, nil
}

func tagArgs(tags string) []string {
	if tags == "" {
		return nil
	}
	return []string{"-tags", tags}
}

// importPathOf is the import path of the package at dir, which need not exist yet: the path of its parent plus its
// base name.
func importPathOf(dir, tags string) (string, error) {
	parent := filepath.Dir(dir)
	out, err := goList(".", append(tagArgs(tags), "-f", "{{.ImportPath}}", "./"+filepath.ToSlash(parent))...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)) + "/" + filepath.Base(dir), nil
}

// newPackagePath is the import path of the new package at dir (-to), whose parent need not hold a Go package either
// (internal/assistant/todo above todo/categories): the path of its nearest ancestor that does, plus the rest of dir.
func newPackagePath(dir, tags string) (string, error) {
	path, err := importPathOf(dir, tags)
	if err == nil {
		return path, nil
	}
	parent := filepath.Dir(dir)
	if parent == "." || parent == dir {
		return "", err
	}
	up, upErr := newPackagePath(parent, tags)
	if upErr != nil {
		return "", err
	}
	return up + "/" + filepath.Base(dir), nil
}

// load type-checks the package at dir for this platform (its _test.go files of the same package too, with tests),
// importing its dependencies from the export data go list builds, so the root package itself is never compiled.
func load(dir, tags string, tests bool) (*pkg, error) {
	out, err := goList(".", append(tagArgs(tags), "-json", "./"+filepath.ToSlash(dir))...)
	if err != nil {
		return nil, err
	}
	var l listed
	if err := json.Unmarshal(out, &l); err != nil {
		return nil, err
	}
	names := append([]string(nil), l.GoFiles...)
	imports := append([]string(nil), l.Imports...)
	if tests {
		names = append(names, l.TestGoFiles...)
		imports = append(imports, l.TestImports...)
	}
	sort.Strings(names)
	exports := map[string]string{}
	if len(imports) > 0 {
		args := append(tagArgs(tags), "-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}")
		out, err := goList(".", append(args, dedupe(imports)...)...)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(out), "\n") {
			if path, file, ok := strings.Cut(line, "\t"); ok && file != "" {
				exports[path] = file
			}
		}
	}
	p := &pkg{dir: l.Dir, path: l.ImportPath, fset: token.NewFileSet(), names: names, files: map[string]*ast.File{}, src: map[string][]byte{}}
	for _, n := range l.IgnoredGoFiles {
		if tests || !strings.HasSuffix(n, "_test.go") {
			p.other = append(p.other, n)
		}
	}
	sort.Strings(p.other)
	var files []*ast.File
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(l.Dir, n))
		if err != nil {
			return nil, err
		}
		f, err := parser.ParseFile(p.fset, n, b, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		p.files[n], p.src[n] = f, b
		files = append(files, f)
	}
	imp := importer.ForCompiler(p.fset, "gc", func(path string) (io.ReadCloser, error) {
		file, ok := exports[path]
		if !ok {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})
	p.info = &types.Info{
		Uses:       map[*ast.Ident]types.Object{},
		Defs:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
		Types:      map[ast.Expr]types.TypeAndValue{},
		Implicits:  map[ast.Node]types.Object{},
	}
	var errs []string
	conf := types.Config{Importer: imp, Error: func(err error) {
		if len(errs) < 10 {
			errs = append(errs, err.Error())
		}
	}}
	p.types, _ = conf.Check(l.ImportPath, p.fset, files, p.info)
	if len(errs) > 0 {
		return nil, fmt.Errorf("type-checking %s:\n  %s", l.ImportPath, strings.Join(errs, "\n  "))
	}
	return p, nil
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] && x != "C" && x != "unsafe" {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

// fileOf is the base name of the file pos is in.
func (p *pkg) fileOf(pos token.Pos) string { return p.fset.Position(pos).Filename }

// where is pos as file:line.
func (p *pkg) where(pos token.Pos) string {
	ps := p.fset.Position(pos)
	return fmt.Sprintf("%s:%d", ps.Filename, ps.Line)
}

// offset is pos's byte offset in its file.
func (p *pkg) offset(pos token.Pos) int { return p.fset.Position(pos).Offset }

// text is the source between two positions.
func (p *pkg) text(from, to token.Pos) string {
	return string(p.src[p.fileOf(from)][p.offset(from):p.offset(to)])
}
