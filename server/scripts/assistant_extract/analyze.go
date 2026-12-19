package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// use counts the references to one object, and from which files.
type use struct {
	obj   types.Object
	n     int
	files map[string]bool
	first token.Pos
}

func (u *use) add(p *pkg, pos token.Pos) {
	u.n++
	u.files[p.fileOf(pos)] = true
	if !u.first.IsValid() || pos < u.first {
		u.first = pos
	}
}

func (u *use) fileList() string {
	fs := make([]string, 0, len(u.files))
	for f := range u.files {
		fs = append(fs, f)
	}
	sort.Strings(fs)
	if len(fs) > 4 {
		return fmt.Sprintf("%s and %d more", strings.Join(fs[:4], ", "), len(fs)-4)
	}
	return strings.Join(fs, ", ")
}

// forward is a root object that only forwards to another package's: var oneLine = textfmt.OneLine,
// type Hello = assistantwire.Hello, const DeviceAll = assistantwire.DeviceAll.
type forward struct{ path, name, sel string }

// plan is the move worked out from the type-checked package.
type plan struct {
	p              *pkg
	o              options
	m              mapping
	toPath, toName string
	inSet          map[string]bool
	set, rest      []string
	svc            *types.Named
	fields         map[string]*types.Var
	state          map[string]bool
	// What the set takes from outside it.
	hostMethods, hostFields map[string]*use
	rootObjs, implicitTypes map[types.Object]*use
	// What the rest of the package takes from the set.
	exports        map[types.Object]*use
	restState      map[string]*use
	restMembers    map[types.Object]*use // fields and methods of set types; exported with -export-members
	memberSites    map[types.Object][]token.Pos
	members        map[types.Object]string // the fields and methods -export-members exports, by their new names
	tags           map[*ast.Field][]string // the tag keys an exported field's declaration gets `key:"-"` for
	embeds         []embedMove             // the files and directories the set's //go:embed lines name
	restFiles      map[string]int
	forwarders     map[types.Object]forward
	exported       map[types.Object]string
	todo           map[string]bool
	setLines       [2]int // source, test
	setCount       [2]int
	keepRecvName   map[*ast.FuncDecl]bool
	recvOf         map[types.Object]*ast.FuncDecl
	needsBase      bool
	baseIface      string
	baseImportPath string
}

func (pl *plan) todof(pos token.Pos, format string, args ...any) {
	pl.todo[pl.p.where(pos)+": "+fmt.Sprintf(format, args...)] = true
}

func (pl *plan) inSetFile(name string) bool {
	return matchesList(pl.o.set, name) && !matchesList(pl.o.stay, name)
}

// matchesList: name is one of list's file names, or starts with one of its prefixes (those end in "_").
func matchesList(list []string, name string) bool {
	for _, s := range list {
		if name == s || (strings.HasSuffix(s, "_") && strings.HasPrefix(name, s)) {
			return true
		}
	}
	return false
}

// declaredInSet: obj is declared in one of the set's files.
func (pl *plan) declaredInSet(obj types.Object) bool {
	return obj != nil && obj.Pkg() == pl.p.types && obj.Pos().IsValid() && pl.inSet[pl.p.fileOf(obj.Pos())]
}

func (pl *plan) packageLevel(obj types.Object) bool {
	return obj != nil && obj.Pkg() == pl.p.types && obj.Parent() == pl.p.types.Scope()
}

// promotedServiceMember is a Service method or field sel reaches through a type that embeds the Service (a test
// harness's *Service field): h.kbEnd() of a struct h embedding *Service.
func (pl *plan) promotedServiceMember(sel *types.Selection) bool {
	if sel == nil || len(sel.Index()) < 2 {
		return false
	}
	switch sel.Kind() {
	case types.MethodVal:
		return pl.isServiceMethod(sel.Obj())
	case types.FieldVal:
		return pl.fields[sel.Obj().Name()] == sel.Obj()
	}
	return false
}

// serviceMember is the Service method or field sel selects directly (not through an embedded field).
func (pl *plan) serviceMember(sel *types.Selection) bool {
	if sel == nil || (sel.Kind() != types.MethodVal && sel.Kind() != types.FieldVal) || len(sel.Index()) != 1 {
		return false
	}
	t := sel.Recv()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj() == pl.svc.Obj()
}

func capitalize(s string) string {
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(r)) + s[n:]
}

// exportName is the exported name of a set object (or a Host method): the map's, else the name without -trim,
// capitalized.
func (pl *plan) exportName(name string) string {
	if e, ok := pl.m.export[name]; ok {
		return e
	}
	if t := pl.o.trim; t != "" && strings.HasPrefix(name, t) && len(name) > len(t) {
		if r, _ := utf8.DecodeRuneInString(name[len(t):]); unicode.IsUpper(r) {
			return name[len(t):]
		}
	}
	return capitalize(name)
}

// hostName is the Host method a Service member outside the set becomes.
func (pl *plan) hostName(name string) (string, bool) {
	if b, ok := pl.m.base[name]; ok {
		return b, true
	}
	if h, ok := pl.m.host[name]; ok {
		return h, false
	}
	return capitalize(name), false
}

func analyze(p *pkg, o options, m mapping, toPath string) (*plan, error) {
	pl := &plan{p: p, o: o, m: m, toPath: toPath, toName: path.Base(toPath), inSet: map[string]bool{},
		fields: map[string]*types.Var{}, state: map[string]bool{}, hostMethods: map[string]*use{}, hostFields: map[string]*use{},
		rootObjs: map[types.Object]*use{}, implicitTypes: map[types.Object]*use{}, exports: map[types.Object]*use{},
		restState: map[string]*use{}, restMembers: map[types.Object]*use{}, memberSites: map[types.Object][]token.Pos{},
		members: map[types.Object]string{}, tags: map[*ast.Field][]string{}, restFiles: map[string]int{},
		forwarders: map[types.Object]forward{}, exported: map[types.Object]string{}, todo: map[string]bool{},
		keepRecvName: map[*ast.FuncDecl]bool{}, recvOf: map[types.Object]*ast.FuncDecl{}}
	if o.base != "" {
		i := strings.LastIndex(o.base, ".")
		if i < 0 {
			return nil, fmt.Errorf("-base %q: want path.Name", o.base)
		}
		pl.baseImportPath = o.base[:i]
		pl.baseIface = path.Base(o.base[:i]) + "." + o.base[i+1:]
	}
	for _, n := range p.names {
		if pl.inSetFile(n) {
			pl.inSet[n] = true
			pl.set = append(pl.set, n)
			k := 0
			if strings.HasSuffix(n, "_test.go") {
				k = 1
			}
			pl.setCount[k]++
			pl.setLines[k] += p.fset.File(p.files[n].Pos()).LineCount()
		} else {
			pl.rest = append(pl.rest, n)
		}
	}
	if len(pl.set) == 0 {
		return nil, fmt.Errorf("no file of %s matches -set %s", p.path, strings.Join(o.set, ","))
	}
	obj, _ := p.types.Scope().Lookup("Service").(*types.TypeName)
	if obj == nil {
		return nil, fmt.Errorf("%s has no type Service", p.path)
	}
	pl.svc = obj.Type().(*types.Named)
	st := pl.svc.Underlying().(*types.Struct)
	for i := 0; i < st.NumFields(); i++ {
		pl.fields[st.Field(i).Name()] = st.Field(i)
	}
	pl.findForwarders()
	pl.findReceivers()

	// Which fields the set and the rest use decides the default state.
	setUses, restUses := map[string]bool{}, map[string]bool{}
	for _, n := range p.names {
		ast.Inspect(p.files[n], func(x ast.Node) bool {
			if se, ok := x.(*ast.SelectorExpr); ok {
				if sel := p.info.Selections[se]; pl.serviceMember(sel) && sel.Kind() == types.FieldVal {
					if pl.inSet[n] {
						setUses[sel.Obj().Name()] = true
					} else {
						restUses[sel.Obj().Name()] = true
					}
				}
			}
			return true
		})
	}
	if len(o.state) > 0 {
		for _, s := range o.state {
			if pl.fields[s] == nil {
				return nil, fmt.Errorf("-state %s: Service has no such field", s)
			}
			pl.state[s] = true
		}
	} else {
		for f := range setUses {
			if !restUses[f] {
				pl.state[f] = true
			}
		}
	}

	for _, n := range pl.set {
		pl.scanSet(n)
	}
	for _, n := range pl.rest {
		pl.scanRest(n)
	}
	pl.nameExports()
	if o.exportMembers {
		pl.nameMembers()
	}
	for _, obj := range sortedObjs(pl.restMembers) {
		if _, ok := pl.members[obj]; !ok {
			for _, pos := range pl.memberSites[obj] {
				pl.todof(pos, "%s of a set type stays unexported: export it or add a component method", obj.Name())
			}
		}
	}
	if err := pl.findEmbeds(); err != nil {
		return nil, err
	}
	return pl, nil
}

// findForwarders finds the root objects that only stand for another package's.
func (pl *plan) findForwarders() {
	p := pl.p
	pkgOf := func(e ast.Expr) (forward, bool) {
		se, ok := e.(*ast.SelectorExpr)
		if !ok {
			return forward{}, false
		}
		id, ok := se.X.(*ast.Ident)
		if !ok {
			return forward{}, false
		}
		pn, ok := p.info.Uses[id].(*types.PkgName)
		if !ok {
			return forward{}, false
		}
		return forward{path: pn.Imported().Path(), name: pn.Imported().Name(), sel: se.Sel.Name}, true
	}
	for _, n := range p.names {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		for _, d := range p.files[n].Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range gd.Specs {
				switch s := s.(type) {
				case *ast.TypeSpec:
					if s.Assign.IsValid() && s.TypeParams == nil {
						if f, ok := pkgOf(s.Type); ok {
							pl.forwarders[p.info.Defs[s.Name]] = f
						}
					}
				case *ast.ValueSpec:
					if len(s.Names) != len(s.Values) || s.Type != nil {
						continue
					}
					for i, name := range s.Names {
						if f, ok := pkgOf(s.Values[i]); ok {
							pl.forwarders[p.info.Defs[name]] = f
						}
					}
				}
			}
		}
	}
}

// findReceivers records the set's methods on Service and whether their receiver can be renamed c: not when the
// signature or body already uses the name c.
func (pl *plan) findReceivers() {
	for _, n := range pl.set {
		for _, d := range pl.p.files[n].Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 {
				continue
			}
			fn, _ := pl.p.info.Defs[fd.Name].(*types.Func)
			if fn == nil || !pl.isServiceRecv(fn) {
				continue
			}
			if names := fd.Recv.List[0].Names; len(names) == 1 && names[0].Name != "_" {
				if r := pl.p.info.Defs[names[0]]; r != nil {
					pl.recvOf[r] = fd
				}
			}
			usesC := func(root ast.Node) {
				ast.Inspect(root, func(x ast.Node) bool {
					if id, ok := x.(*ast.Ident); ok && id.Name == "c" {
						pl.keepRecvName[fd] = true
						return false
					}
					return true
				})
			}
			if fd.Type != nil {
				usesC(fd.Type)
			}
			if fd.Body != nil && !pl.keepRecvName[fd] {
				usesC(fd.Body)
			}
		}
	}
}

func (pl *plan) isServiceRecv(fn *types.Func) bool {
	n := recvNamed(fn)
	return n != nil && n.Obj() == pl.svc.Obj()
}

// isServiceMethod: obj is a method of Service.
func (pl *plan) isServiceMethod(obj types.Object) bool {
	fn, ok := obj.(*types.Func)
	return ok && pl.isServiceRecv(fn)
}

// receiver is the set method's receiver id refers to, if it does.
func (pl *plan) receiver(id *ast.Ident) (*ast.FuncDecl, bool) {
	fd, ok := pl.recvOf[pl.p.info.Uses[id]]
	return fd, ok
}

func newUse(obj types.Object) *use { return &use{obj: obj, files: map[string]bool{}} }

func count[K comparable](m map[K]*use, k K, obj types.Object, p *pkg, pos token.Pos) {
	u := m[k]
	if u == nil {
		u = newUse(obj)
		m[k] = u
	}
	u.add(p, pos)
}

// scanSet records what one of the set's files takes from outside the set.
func (pl *plan) scanSet(name string) {
	p := pl.p
	ast.Inspect(p.files[name], func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.FuncDecl:
			if fn, _ := p.info.Defs[x.Name].(*types.Func); fn != nil {
				if n := recvNamed(fn); n != nil && n.Obj() != pl.svc.Obj() && !pl.declaredInSet(n.Obj()) {
					pl.todof(x.Pos(), "%s is a method of the root's %s: move it to the root or make it a function", x.Name.Name, n.Obj().Name())
				}
			}
		case *ast.SelectorExpr:
			sel := p.info.Selections[x]
			if sel == nil {
				return true
			}
			if pl.serviceMember(sel) {
				member := sel.Obj()
				switch {
				case sel.Kind() == types.MethodVal && !pl.declaredInSet(member):
					count(pl.hostMethods, member.Name(), member, p, x.Pos())
				case sel.Kind() == types.FieldVal && !pl.state[member.Name()]:
					count(pl.hostFields, member.Name(), member, p, x.Pos())
				}
				return true
			}
			// A root type outside the set reached through a value: its fields and methods.
			t := sel.Recv()
			if ptr, ok := t.(*types.Pointer); ok {
				t = ptr.Elem()
			}
			if n, ok := types.Unalias(t).(*types.Named); ok && n.Obj().Pkg() == p.types && !pl.declaredInSet(n.Obj()) && n.Obj() != pl.svc.Obj() {
				count(pl.implicitTypes, types.Object(n.Obj()), n.Obj(), p, x.Pos())
			}
		case *ast.Ident:
			obj := p.info.Uses[x]
			if !pl.packageLevel(obj) || pl.declaredInSet(obj) {
				return true
			}
			if obj == pl.svc.Obj() {
				return true // a *Service held or handed on in the set becomes a *Component (rewrite)
			}
			count(pl.rootObjs, obj, obj, p, x.Pos())
		}
		return true
	})
}

// scanRest records what one file outside the set takes from the set.
func (pl *plan) scanRest(name string) {
	p := pl.p
	skip := map[ast.Node]bool{}
	for _, fl := range pl.stateFieldDecls() {
		skip[fl] = true // goes with the state: not a use
	}
	ast.Inspect(p.files[name], func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.Field:
			return !skip[x]
		case *ast.FuncDecl:
			if fn, _ := p.info.Defs[x.Name].(*types.Func); fn != nil {
				if n := recvNamed(fn); n != nil && pl.declaredInSet(n.Obj()) {
					pl.todof(x.Pos(), "%s is a method of the set's %s: move it with the set or make it a function", x.Name.Name, n.Obj().Name())
				}
			}
		case *ast.SelectorExpr:
			sel := p.info.Selections[x]
			if sel == nil {
				return true
			}
			member := sel.Obj()
			if pl.serviceMember(sel) || pl.promotedServiceMember(sel) {
				switch {
				case sel.Kind() == types.FieldVal && pl.state[member.Name()]:
					count(pl.restState, member.Name(), member, p, x.Pos())
					pl.restFiles[name]++
					pl.todof(x.Pos(), "Service.%s is the component's state now: call a method of the component", member.Name())
				case sel.Kind() == types.MethodVal && pl.declaredInSet(member):
					count(pl.exports, member, member, p, x.Pos())
					pl.restFiles[name]++
				}
				return true
			}
		case *ast.Ident:
			obj := p.info.Uses[x]
			if member := origin(obj); pl.setMember(member) {
				// A field or method of a set type, selected or a composite literal's key. A field embedding a set
				// type is named after it: with -export-members the type is exported, and the field with it.
				if tn := pl.embeddedSetType(member); tn != nil && pl.o.exportMembers {
					count(pl.exports, tn, tn, p, x.Pos())
				} else {
					count(pl.restMembers, member, member, p, x.Pos())
					pl.memberSites[member] = append(pl.memberSites[member], x.Pos())
				}
				pl.restFiles[name]++
			} else if pl.packageLevel(obj) && pl.declaredInSet(obj) {
				count(pl.exports, obj, obj, p, x.Pos())
				pl.restFiles[name]++
				if strings.HasSuffix(p.fileOf(obj.Pos()), "_test.go") {
					pl.todof(x.Pos(), "%s is a test helper of the set: a test of another package cannot use it", obj.Name())
				}
			}
		}
		return true
	})
}

// nameExports names what the rest uses (and Service methods of the set it calls), and reports a clash. Service
// methods become Component methods, so they clash only with each other: a method may share a package-level name.
func (pl *plan) nameExports() {
	taken, methods := map[string]types.Object{}, map[string]types.Object{}
	for _, n := range pl.set {
		for _, d := range pl.p.files[n].Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if obj := pl.p.info.Defs[d.Name]; obj != nil && d.Recv == nil {
					taken[d.Name.Name] = obj
				} else if obj != nil && pl.isServiceMethod(obj) {
					methods[d.Name.Name] = obj
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.TypeSpec:
						taken[s.Name.Name] = pl.p.info.Defs[s.Name]
					case *ast.ValueSpec:
						for _, id := range s.Names {
							taken[id.Name] = pl.p.info.Defs[id]
						}
					}
				}
			}
		}
	}
	for _, f := range []string{"Component", "Host", "New"} {
		if taken[f] == nil {
			taken[f] = types.Universe.Lookup("nil") // reserved for the skeleton
		}
	}
	for _, obj := range sortedObjs(pl.exports) {
		if obj.Exported() {
			continue
		}
		name, names := pl.exportName(obj.Name()), taken
		if pl.isServiceMethod(obj) {
			names = methods
		}
		if other := names[name]; other != nil && other != obj {
			pl.todof(obj.Pos(), "%s cannot be exported as %s: the name is taken (an export line in -map picks another)", obj.Name(), name)
			continue
		}
		names[name] = obj
		pl.exported[obj] = name
	}
}

func sortedObjs(m map[types.Object]*use) []types.Object {
	out := make([]types.Object, 0, len(m))
	for o := range m {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name() != out[j].Name() {
			return out[i].Name() < out[j].Name()
		}
		return out[i].Pos() < out[j].Pos()
	})
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func kindOf(obj types.Object) string {
	switch obj.(type) {
	case *types.TypeName:
		return "type"
	case *types.Func:
		return "func"
	case *types.Const:
		return "const"
	case *types.Var:
		return "var"
	}
	return "object"
}

// serviceStruct is Service's declaration.
func (pl *plan) serviceStruct() *ast.StructType {
	p := pl.p
	var st *ast.StructType
	ast.Inspect(p.files[p.fileOf(pl.svc.Obj().Pos())], func(x ast.Node) bool {
		if ts, ok := x.(*ast.TypeSpec); ok && p.info.Defs[ts.Name] == pl.svc.Obj() {
			st, _ = ts.Type.(*ast.StructType)
			return false
		}
		return true
	})
	return st
}

// stateFieldDecls are the field declarations of Service that name state fields.
func (pl *plan) stateFieldDecls() []*ast.Field {
	st := pl.serviceStruct()
	if st == nil {
		return nil
	}
	var out []*ast.Field
	for _, fl := range st.Fields.List {
		for _, id := range fl.Names {
			if pl.state[id.Name] {
				out = append(out, fl)
				break
			}
		}
	}
	return out
}
