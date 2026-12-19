package kbdoc

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"reflect"
	"strings"
	"testing"
)

// TestNoExportedInterfaces keeps kbdoc a pure DTO package. An exported
// interface would mint a public contract id the two-domain guard would force
// two production domains to back; this package deliberately has none.
func TestNoExportedInterfaces(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(info os.FileInfo) bool {
		return strings.HasSuffix(info.Name(), ".go") && !strings.HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.TYPE {
					continue
				}
				for _, spec := range gen.Specs {
					ts := spec.(*ast.TypeSpec)
					if _, ok := ts.Type.(*ast.InterfaceType); ok && ts.Name.IsExported() {
						t.Errorf("exported interface %s is not allowed in the DTO package", ts.Name.Name)
					}
				}
			}
		}
	}
}

// TestNoHostPathField walks every DTO struct and its nested structs to prove
// no field or JSON key can carry a host path.
func TestNoHostPathField(t *testing.T) {
	roots := []any{
		AssetRef{}, AssetPut{}, AssetChunk{}, DocPart{}, Commit{}, BookPatch{},
		CommitReceipt{}, Snapshot{}, ListQuery{}, ListPage{},
	}
	seen := map[reflect.Type]bool{}
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		if !v.IsValid() {
			return
		}
		for v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return
			}
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return
		}
		typ := v.Type()
		if seen[typ] {
			return
		}
		seen[typ] = true
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			name := path + "." + f.Name
			if strings.EqualFold(f.Name, "Path") {
				t.Errorf("%s is a host-path field", name)
			}
			tag := f.Tag.Get("json")
			key, _, _ := strings.Cut(tag, ",")
			if strings.EqualFold(key, "path") || strings.HasSuffix(strings.ToLower(key), "_path") {
				t.Errorf("%s carries a path JSON key %q", name, key)
			}
			walk(v.Field(i), name)
		}
	}
	for _, r := range roots {
		walk(reflect.ValueOf(r), reflect.TypeOf(r).Name())
	}
}
