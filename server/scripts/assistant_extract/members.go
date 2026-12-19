package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// encodings are the reflection-based encoders that read a struct's exported fields, by the struct tag key that keeps
// a field out of them. A field -export-members exports was unexported, so none of them ever saw it, and it gets
// `key:"-"` for each one that may see it now: encoding/json always, as values reach it through any-typed helpers and
// other packages the tool cannot follow; the others where the package hands them a value that holds the struct, or
// where the struct already carries their key. gob has no such key: a field of a struct that reaches it stays as it is.
var encodings = []struct {
	key   string
	paths []string
}{
	{"json", nil},
	{"xml", []string{"encoding/xml"}},
	{"yaml", []string{"gopkg.in/yaml.v2", "gopkg.in/yaml.v3", "go.yaml.in/yaml/v3"}},
	{"toml", []string{"github.com/BurntSushi/toml", "github.com/pelletier/go-toml", "github.com/pelletier/go-toml/v2"}},
	{"", []string{"encoding/gob"}},
}

// dynamicNames are the method names fmt, errors, log/slog, database/sql and the encoders look for at run time: a
// method exported under one of them would change what they do with its type.
var dynamicNames = func() map[string]bool {
	m := map[string]bool{}
	for _, n := range strings.Fields(`String GoString Format Error Unwrap Is As Timeout Temporary LogValue Scan Value
		MarshalJSON UnmarshalJSON MarshalText UnmarshalText MarshalXML UnmarshalXML MarshalYAML UnmarshalYAML
		MarshalTOML UnmarshalTOML MarshalBinary UnmarshalBinary GobEncode GobDecode`) {
		m[n] = true
	}
	return m
}()

// origin is the declared field or method an instantiated generic type's one stands for.
func origin(obj types.Object) types.Object {
	switch o := obj.(type) {
	case *types.Func:
		return o.Origin()
	case *types.Var:
		return o.Origin()
	}
	return obj
}

// setMember: obj is an unexported field or method of a type the set declares (not one of Service's).
func (pl *plan) setMember(obj types.Object) bool {
	if obj == nil || obj.Exported() || pl.packageLevel(obj) || !pl.declaredInSet(obj) {
		return false
	}
	switch o := obj.(type) {
	case *types.Var:
		return o.IsField() && pl.fields[o.Name()] != o
	case *types.Func:
		recv := recvNamed(o)
		return recv != nil && pl.declaredInSet(recv.Obj())
	}
	return false
}

// recvNamed is the named type a method is declared on.
func recvNamed(fn *types.Func) *types.Named {
	if fn.Signature().Recv() == nil {
		return nil
	}
	t := fn.Signature().Recv().Type()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	n, _ := types.Unalias(t).(*types.Named)
	return n
}

// embeddedSetType is the set's package-level type an embedded field is named after.
func (pl *plan) embeddedSetType(obj types.Object) types.Object {
	v, ok := obj.(*types.Var)
	if !ok || !v.Embedded() {
		return nil
	}
	t := v.Type()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	var tn types.Object
	switch t := t.(type) {
	case *types.Named:
		tn = t.Obj()
	case *types.Alias:
		tn = t.Obj()
	}
	if pl.packageLevel(tn) && pl.declaredInSet(tn) {
		return tn
	}
	return nil
}

// renamed is the new name of a field or method the move exports: one -export-members names, or a field that embeds a
// set type the move exports, whose name is the type's.
func (pl *plan) renamed(obj types.Object) (string, bool) {
	obj = origin(obj)
	if n, ok := pl.members[obj]; ok {
		return n, true
	}
	if tn := pl.embeddedSetType(obj); tn != nil {
		n, ok := pl.exported[tn]
		return n, ok
	}
	return "", false
}

// structsOf maps each named field of a struct type the set declares to the struct and to its declaration.
func (pl *plan) structsOf() (map[*types.Var]*types.Struct, map[*types.Var]*ast.Field) {
	structs, decls := map[*types.Var]*types.Struct{}, map[*types.Var]*ast.Field{}
	for _, n := range pl.set {
		ast.Inspect(pl.p.files[n], func(x ast.Node) bool {
			st, ok := x.(*ast.StructType)
			if !ok {
				return true
			}
			s, _ := pl.p.info.TypeOf(st).(*types.Struct)
			for _, fl := range st.Fields.List {
				for _, id := range fl.Names {
					if v, ok := pl.p.info.Defs[id].(*types.Var); ok && s != nil {
						structs[v], decls[v] = s, fl
					}
				}
			}
			return true
		})
	}
	return structs, decls
}

// owners are the named types declared as each of the structs, sorted by position; a struct no type is declared as
// owns itself.
func (pl *plan) owners(structs map[*types.Var]*types.Struct) map[*types.Struct][]types.Type {
	want := map[*types.Struct]bool{}
	for _, s := range structs {
		want[s] = true
	}
	var named []*types.TypeName
	for _, obj := range pl.p.info.Defs {
		if tn, ok := obj.(*types.TypeName); ok && !tn.IsAlias() {
			if s, ok := tn.Type().Underlying().(*types.Struct); ok && want[s] {
				named = append(named, tn)
			}
		}
	}
	sort.Slice(named, func(i, j int) bool { return named[i].Pos() < named[j].Pos() })
	out := map[*types.Struct][]types.Type{}
	for _, tn := range named {
		s := tn.Type().Underlying().(*types.Struct)
		out[s] = append(out[s], tn.Type())
	}
	for s := range want {
		if len(out[s]) == 0 {
			out[s] = []types.Type{s}
		}
	}
	return out
}

// encoded is, for each struct, the keys of the encodings (encodings) other than json that may see it: those the
// struct's own tags carry, and those whose package the package hands a value that holds it.
func (pl *plan) encoded(decls map[*types.Var]*ast.Field, structs map[*types.Var]*types.Struct) map[*types.Struct]map[string]bool {
	out := map[*types.Struct]map[string]bool{}
	mark := func(s *types.Struct, key string) {
		if out[s] == nil {
			out[s] = map[string]bool{}
		}
		out[s][key] = true
	}
	byPath := map[string]string{}
	for _, e := range encodings {
		for _, p := range e.paths {
			byPath[p] = e.key
		}
		for v, fl := range decls {
			if _, ok := tagOf(fl).Lookup(e.key); ok && e.key != "" && e.key != "json" {
				mark(structs[v], e.key)
			}
		}
	}
	for _, n := range pl.p.names {
		ast.Inspect(pl.p.files[n], func(x ast.Node) bool {
			call, ok := x.(*ast.CallExpr)
			if !ok {
				return true
			}
			var id *ast.Ident
			switch f := ast.Unparen(call.Fun).(type) {
			case *ast.Ident:
				id = f
			case *ast.SelectorExpr:
				id = f.Sel
			}
			fn, _ := pl.p.info.Uses[id].(*types.Func)
			if fn == nil || fn.Pkg() == nil {
				return true
			}
			if key, ok := byPath[fn.Pkg().Path()]; ok {
				for _, a := range call.Args {
					pl.structsIn(pl.p.info.TypeOf(a), map[types.Type]bool{}, func(s *types.Struct) { mark(s, key) })
				}
			}
			return true
		})
	}
	return out
}

// structsIn calls f with each struct type a value of type t holds: through pointers, slices, arrays, maps, fields and
// the package's own named types.
func (pl *plan) structsIn(t types.Type, seen map[types.Type]bool, f func(*types.Struct)) {
	if t == nil || seen[t] {
		return
	}
	seen[t] = true
	rec := func(t types.Type) { pl.structsIn(t, seen, f) }
	switch t := t.(type) {
	case *types.Alias:
		rec(types.Unalias(t))
	case *types.Named:
		if t.Obj().Pkg() == pl.p.types {
			rec(t.Origin().Underlying())
		}
		for i := 0; i < t.TypeArgs().Len(); i++ {
			rec(t.TypeArgs().At(i))
		}
	case *types.Pointer:
		rec(t.Elem())
	case *types.Slice:
		rec(t.Elem())
	case *types.Array:
		rec(t.Elem())
	case *types.Map:
		rec(t.Key())
		rec(t.Elem())
	case *types.Struct:
		f(t)
		for i := 0; i < t.NumFields(); i++ {
			rec(t.Field(i).Type())
		}
	}
}

func tagOf(fl *ast.Field) reflect.StructTag {
	if fl == nil || fl.Tag == nil {
		return ""
	}
	s, _ := strconv.Unquote(fl.Tag.Value)
	return reflect.StructTag(s)
}

// interfaces are the package's interface types with methods, named and literal.
func (pl *plan) interfaces() []*types.Interface {
	var out []*types.Interface
	for e, tv := range pl.p.info.Types {
		if _, ok := e.(*ast.InterfaceType); ok {
			if it, ok := tv.Type.(*types.Interface); ok && it.NumMethods() > 0 && it.IsMethodSet() {
				out = append(out, it)
			}
		}
	}
	return out
}

// memberKey is how a map's export line names a member: Type.member.
func memberKey(owner types.Type, name string) string {
	if n, ok := owner.(*types.Named); ok {
		return n.Obj().Name() + "." + name
	}
	return ""
}

// nameMembers exports, with -export-members, the fields and methods of the set's types the rest of the package uses
// (pl.members, with the tags each field's declaration gets in pl.tags). A member whose new name would change what a
// selector, an interface or an encoder makes of the program stays unexported, with a TODO saying why.
func (pl *plan) nameMembers() {
	if len(pl.restMembers) == 0 {
		return
	}
	structs, decls := pl.structsOf()
	owners := pl.owners(structs)
	enc := pl.encoded(decls, structs)
	var ifaces []*types.Interface
	want, keys := map[types.Object]string{}, map[types.Object][]string{}
	for _, obj := range sortedObjs(pl.restMembers) {
		var owner []types.Type
		switch o := obj.(type) {
		case *types.Func:
			owner = []types.Type{recvNamed(o)} // setMember: a type the set declares
			if ifaces == nil {
				ifaces = pl.interfaces()
			}
		case *types.Var:
			owner = owners[structs[o]]
		}
		name := capitalize(obj.Name())
		if len(owner) > 0 {
			if e, ok := pl.m.export[memberKey(owner[0], obj.Name())]; ok {
				name = e
			}
		}
		k, why := pl.cannotExport(obj, name, owner, ifaces, decls, enc[structs[asVar(obj)]])
		if why != "" {
			pl.todof(obj.Pos(), "%s cannot be exported as %s: %s", obj.Name(), name, why)
			continue
		}
		want[obj], keys[obj] = name, k
	}
	clash := pl.selectorClashes(want)
	for _, obj := range sortedObjs(pl.restMembers) {
		name, ok := want[obj]
		if !ok {
			continue
		}
		if pos, bad := clash[obj]; bad {
			pl.todof(obj.Pos(), "%s cannot be exported as %s: the selector at %s would mean something else", obj.Name(), name, pl.p.where(pos))
			continue
		}
		pl.members[obj] = name
		if fl := decls[asVar(obj)]; fl != nil && len(keys[obj]) > 0 {
			pl.tags[fl] = keys[obj] // the same for every name the declaration holds: one struct, one tag
		}
	}
}

func asVar(obj types.Object) *types.Var { v, _ := obj.(*types.Var); return v }

// cannotExport says why obj cannot be exported as name, or which tag keys its field declaration needs.
func (pl *plan) cannotExport(obj types.Object, name string, owner []types.Type, ifaces []*types.Interface,
	decls map[*types.Var]*ast.Field, enc map[string]bool) ([]string, string) {
	if !token.IsExported(name) {
		return nil, "the name is not exported"
	}
	if strings.HasSuffix(pl.p.fileOf(obj.Pos()), "_test.go") {
		return nil, "a test file declares it, and a test of another package cannot use it"
	}
	if v, ok := obj.(*types.Var); ok && v.Embedded() {
		return nil, "an embedded field, which is named after its type"
	}
	if len(owner) == 0 {
		return nil, "the tool does not know the type that declares it"
	}
	if _, ok := obj.(*types.Func); ok && types.IsInterface(owner[0]) {
		return nil, "an interface's method: what implements it would have to be renamed with it"
	}
	for _, t := range owner {
		if found, _, _ := types.LookupFieldOrMethod(t, true, pl.p.types, name); found != nil {
			return nil, fmt.Sprintf("%s has a %s already", types.TypeString(t, types.RelativeTo(pl.p.types)), name)
		}
	}
	if o, ok := obj.(*types.Func); ok {
		if dynamicNames[name] {
			return nil, "fmt, errors or an encoder looks for a method of that name at run time"
		}
		recv := owner[0]
		for _, it := range ifaces {
			if wouldImplement(recv, it, o, name) {
				return nil, "the type would implement an interface of the package it does not now"
			}
			if m, _, _ := types.LookupFieldOrMethod(it, false, pl.p.types, o.Name()); m != nil &&
				(types.Implements(recv, it) || types.Implements(types.NewPointer(recv), it)) {
				return nil, "it implements an interface of the package"
			}
		}
		return nil, ""
	}
	var keys []string
	fl := decls[asVar(obj)]
	tag := tagOf(fl)
	for _, e := range encodings {
		if e.key != "json" && !enc[e.key] {
			continue
		}
		if e.key == "" {
			return nil, "its struct reaches encoding/gob, which encodes every exported field"
		}
		if v, ok := tag.Lookup(e.key); ok {
			if v != "-" {
				return nil, fmt.Sprintf("it has a %s tag, which nothing read while it was unexported", e.key)
			}
			continue
		}
		keys = append(keys, e.key)
	}
	if len(keys) > 0 && fl != nil {
		for _, id := range fl.Names {
			if id.IsExported() {
				return nil, "its declaration shares a tag with an exported field: split the declaration"
			}
		}
	}
	return keys, ""
}

// wouldImplement: recv (or a pointer to it) would implement it with m named name, and it names name.
func wouldImplement(recv types.Type, it *types.Interface, m *types.Func, name string) bool {
	named := false
	for i := 0; i < it.NumMethods(); i++ {
		im := it.Method(i)
		if im.Name() == name {
			named = true
			if !types.Identical(im.Type(), m.Type()) {
				return false
			}
			continue
		}
		obj, _, _ := types.LookupFieldOrMethod(types.NewPointer(recv), false, im.Pkg(), im.Name())
		if f, ok := obj.(*types.Func); !ok || !types.Identical(f.Type(), im.Type()) {
			return false
		}
	}
	return named
}

// selectorClashes finds, for each member to export, a selector whose meaning the new name would change: one that
// selects the member where the new name means something already, or one that selects something else by the new name
// where the member would be as shallow or shallower.
func (pl *plan) selectorClashes(want map[types.Object]string) map[types.Object]token.Pos {
	byName := map[string][]types.Object{}
	for obj, n := range want {
		byName[n] = append(byName[n], obj)
	}
	out := map[types.Object]token.Pos{}
	mark := func(obj types.Object, pos token.Pos) {
		if p, ok := out[obj]; !ok || pos < p {
			out[obj] = pos
		}
	}
	for se, sel := range pl.p.info.Selections {
		if n, ok := want[origin(sel.Obj())]; ok {
			if found, _, _ := types.LookupFieldOrMethod(sel.Recv(), true, pl.p.types, n); found != nil {
				mark(origin(sel.Obj()), se.Sel.Pos())
			}
		}
		for _, c := range byName[sel.Obj().Name()] {
			found, index, _ := types.LookupFieldOrMethod(sel.Recv(), true, pl.p.types, c.Name())
			if found != nil && origin(found) == c && len(index) <= len(sel.Index()) {
				mark(c, se.Sel.Pos())
			}
		}
	}
	return out
}

// tagEdit is a field declaration's tag with `key:"-"` added for each key.
func tagEdit(fl *ast.Field, keys []string) string {
	s := string(tagOf(fl))
	for _, k := range keys {
		s = strings.TrimSpace(s + " " + k + `:"-"`)
	}
	if strings.Contains(s, "`") {
		return strconv.Quote(s)
	}
	return "`" + s + "`"
}
