package main

import (
	"fmt"
	"go/types"
	"io"
	"sort"
	"strconv"
	"strings"
)

// imports collects the import paths a generated file needs, by the name it refers to them with.
type imports map[string]string

func (im imports) block() string {
	if len(im) == 0 {
		return ""
	}
	paths := make([]string, 0, len(im))
	for _, p := range im {
		paths = append(paths, p)
	}
	isStdPath := func(p string) bool { return !strings.Contains(strings.Split(p, "/")[0], ".") }
	sort.Slice(paths, func(i, j int) bool {
		if a, b := isStdPath(paths[i]), isStdPath(paths[j]); a != b {
			return a
		}
		return paths[i] < paths[j]
	})
	var b strings.Builder
	b.WriteString("import (\n")
	std := true // the standard library first, then a blank line and the rest, as goimports groups them
	for _, p := range paths {
		if !isStdPath(p) && std {
			std = false
			if b.Len() > len("import (\n") {
				b.WriteString("\n")
			}
		}
		fmt.Fprintf(&b, "\t%q\n", p)
	}
	b.WriteString(")\n")
	return b.String()
}

// typeStr prints t as code in the new package (inNew) or in the root package. A root type outside the set cannot be
// named from the new package: it prints as assistant.T and lands in rootTypes.
func (pl *plan) typeStr(t types.Type, inNew bool, im imports, rootTypes map[string]bool) string {
	rec := func(t types.Type) string { return pl.typeStr(t, inNew, im, rootTypes) }
	switch t := t.(type) {
	case *types.Alias:
		obj := t.Obj()
		if obj.Pkg() == nil {
			return obj.Name()
		}
		if obj.Pkg() == pl.p.types {
			if f, ok := pl.forwarders[obj]; ok && (inNew || pl.declaredInSet(obj)) {
				im[f.name] = f.path
				return f.name + "." + f.sel
			}
			if inNew || pl.declaredInSet(obj) {
				return rec(t.Rhs())
			}
			return obj.Name()
		}
		im[obj.Pkg().Name()] = obj.Pkg().Path()
		return obj.Pkg().Name() + "." + obj.Name()
	case *types.Named:
		obj := t.Obj()
		name := obj.Name()
		var args string
		if ta := t.TypeArgs(); ta != nil && ta.Len() > 0 {
			var as []string
			for i := 0; i < ta.Len(); i++ {
				as = append(as, rec(ta.At(i)))
			}
			args = "[" + strings.Join(as, ", ") + "]"
		}
		switch {
		case obj.Pkg() == nil:
			return name + args
		case obj.Pkg() == pl.p.types && pl.declaredInSet(obj):
			if e, ok := pl.exported[obj]; ok {
				name = e
			}
			if inNew {
				return name + args
			}
			im[pl.toName] = pl.toPath
			return pl.toName + "." + name + args
		case obj.Pkg() == pl.p.types:
			if inNew {
				rootTypes[name] = true
				return pl.p.types.Name() + "." + name + args
			}
			return name + args
		}
		im[obj.Pkg().Name()] = obj.Pkg().Path()
		return obj.Pkg().Name() + "." + name + args
	case *types.Pointer:
		return "*" + rec(t.Elem())
	case *types.Slice:
		return "[]" + rec(t.Elem())
	case *types.Array:
		return fmt.Sprintf("[%d]%s", t.Len(), rec(t.Elem()))
	case *types.Map:
		return "map[" + rec(t.Key()) + "]" + rec(t.Elem())
	case *types.Chan:
		switch t.Dir() {
		case types.SendOnly:
			return "chan<- " + rec(t.Elem())
		case types.RecvOnly:
			return "<-chan " + rec(t.Elem())
		}
		return "chan " + rec(t.Elem())
	case *types.Signature:
		params, results, _ := pl.sigParts(t, inNew, im, rootTypes, false)
		return "func(" + params + ")" + results
	case *types.Struct:
		if t.NumFields() == 0 {
			return "struct{}"
		}
		fields := make([]string, t.NumFields())
		for i := 0; i < t.NumFields(); i++ {
			f := t.Field(i)
			s := rec(f.Type())
			if !f.Embedded() {
				s = f.Name() + " " + s
			}
			if tag := t.Tag(i); tag != "" {
				s += " " + strconv.Quote(tag)
			}
			fields[i] = s
		}
		return "struct{ " + strings.Join(fields, "; ") + " }"
	case *types.Interface:
		if t.NumEmbeddeds() == 0 && t.NumExplicitMethods() == 0 {
			return "interface{}"
		}
		elems := make([]string, 0, t.NumEmbeddeds()+t.NumExplicitMethods())
		for i := 0; i < t.NumEmbeddeds(); i++ {
			elems = append(elems, rec(t.EmbeddedType(i)))
		}
		for i := 0; i < t.NumExplicitMethods(); i++ {
			m := t.ExplicitMethod(i)
			params, results, _ := pl.sigParts(m.Type().(*types.Signature), inNew, im, rootTypes, false)
			elems = append(elems, m.Name()+"("+params+")"+results)
		}
		return "interface{ " + strings.Join(elems, "; ") + " }"
	case *types.Union:
		terms := make([]string, t.Len())
		for i := 0; i < t.Len(); i++ {
			term := t.Term(i)
			s := rec(term.Type())
			if term.Tilde() {
				s = "~" + s
			}
			terms[i] = s
		}
		return strings.Join(terms, " | ")
	case *types.Basic, *types.TypeParam:
		return t.String()
	}
	return types.TypeString(t, func(p *types.Package) string {
		if p == pl.p.types {
			return ""
		}
		im[p.Name()] = p.Path()
		return p.Name()
	})
}

// sigParts prints a signature's parameters (named p0, p1... where unnamed when named), its results, and the
// arguments that pass the parameters on.
func (pl *plan) sigParts(sig *types.Signature, inNew bool, im imports, rootTypes map[string]bool, named bool) (params, results, args string) {
	var ps, as []string
	for i := 0; i < sig.Params().Len(); i++ {
		v := sig.Params().At(i)
		ts := pl.typeStr(v.Type(), inNew, im, rootTypes)
		if sig.Variadic() && i == sig.Params().Len()-1 {
			ts = "..." + strings.TrimPrefix(ts, "[]")
		}
		n := v.Name()
		if n == "" || n == "_" {
			n = fmt.Sprintf("p%d", i)
		}
		a := n
		if sig.Variadic() && i == sig.Params().Len()-1 {
			a += "..."
		}
		as = append(as, a)
		if named {
			ps = append(ps, n+" "+ts)
		} else {
			ps = append(ps, ts)
		}
	}
	var rs []string
	for i := 0; i < sig.Results().Len(); i++ {
		rs = append(rs, pl.typeStr(sig.Results().At(i).Type(), inNew, im, rootTypes))
	}
	switch len(rs) {
	case 0:
	case 1:
		results = " " + rs[0]
	default:
		results = " (" + strings.Join(rs, ", ") + ")"
	}
	return strings.Join(ps, ", "), results, strings.Join(as, ", ")
}

// hostEntry is one Host method: what it stands for and its signature.
type hostEntry struct {
	member, name, kind string
	base               bool
	sig                *types.Signature // nil for a plain field read
	typ                types.Type
	u                  *use
}

func (pl *plan) hostEntries() []hostEntry {
	var out []hostEntry
	for _, n := range sortedKeys(pl.hostMethods) {
		u := pl.hostMethods[n]
		name, base := pl.hostName(n)
		out = append(out, hostEntry{member: n, name: name, kind: "method", base: base, sig: u.obj.Type().(*types.Signature), u: u})
	}
	for _, n := range sortedKeys(pl.hostFields) {
		u := pl.hostFields[n]
		name, base := pl.hostName(n)
		e := hostEntry{member: n, name: name, kind: "field", base: base, typ: u.obj.Type(), u: u}
		if sig, ok := u.obj.Type().Underlying().(*types.Signature); ok {
			e.sig = sig
		}
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out
}

func (pl *plan) report(w io.Writer) {
	p := pl.p
	fmt.Fprintf(w, "# assistant_extract report\n\npackage %s, set %s -> %s\n", p.path, strings.Join(pl.o.set, ","), pl.toPath)
	fmt.Fprintf(w, "set: %d source files (%d lines), %d test files (%d lines); rest: %d files\n",
		pl.setCount[0], pl.setLines[0], pl.setCount[1], pl.setLines[1], len(pl.rest))
	fmt.Fprintf(w, "state (Service fields that become the component's): %s\n", strings.Join(sortedKeys(pl.state), ", "))
	var other []string
	for _, n := range p.other {
		if pl.inSetFile(n) {
			other = append(other, n)
		}
	}
	if len(other) > 0 {
		fmt.Fprintf(w, "left out on this platform (moved, package clause only): %s\n", strings.Join(other, ", "))
	}
	for _, e := range pl.embeds {
		fmt.Fprintf(w, "embedded, moves with %s: %s\n", strings.Join(e.by, ", "), e.path)
	}

	im, roots := imports{}, map[string]bool{}
	fmt.Fprintf(w, "\n## Service members the set uses from outside it (%d methods, %d fields)\n\n", len(pl.hostMethods), len(pl.hostFields))
	for _, e := range pl.hostEntries() {
		via := "Host." + e.name
		if e.base {
			via = "Base." + e.name
		}
		sig := pl.typeStr(e.typ, true, im, roots)
		if e.sig != nil {
			params, results, _ := pl.sigParts(e.sig, true, im, roots, true)
			sig = "func(" + params + ")" + results
		}
		fmt.Fprintf(w, "- %s %s -> %s %s: %d uses in %s\n", e.kind, e.member, via, sig, e.u.n, e.u.fileList())
	}

	fmt.Fprintf(w, "\n## Root objects the set uses (%d)\n\n", len(pl.rootObjs))
	for _, obj := range sortedObjs(pl.rootObjs) {
		u := pl.rootObjs[obj]
		how := "TODO: move it down, or reach it through Host"
		if im, ok := pl.m.ident[obj.Name()]; ok {
			how = "map: " + im.expr
		} else if f, ok := pl.forwarders[obj]; ok {
			how = "forwarder: " + f.name + "." + f.sel
		} else if strings.HasSuffix(p.fileOf(obj.Pos()), "_test.go") {
			how = "TODO: test helper; the component's tests need their own"
		}
		fmt.Fprintf(w, "- %s %s (%s): %d uses in %s; %s\n", kindOf(obj), obj.Name(), p.fileOf(obj.Pos()), u.n, u.fileList(), how)
	}

	fmt.Fprintf(w, "\n## Root types the set reaches through values (%d)\n\n", len(pl.implicitTypes))
	for _, obj := range sortedObjs(pl.implicitTypes) {
		u := pl.implicitTypes[obj]
		fmt.Fprintf(w, "- %s (%s): %d field or method uses in %s\n", obj.Name(), p.fileOf(obj.Pos()), u.n, u.fileList())
	}

	fmt.Fprintf(w, "\n## Export surface: what the rest of the package uses from the set (%d)\n\n", len(pl.exports))
	for _, obj := range sortedObjs(pl.exports) {
		u := pl.exports[obj]
		name := pl.exported[obj]
		if obj.Exported() {
			name = obj.Name()
		}
		to := pl.toName + "." + name
		if pl.isServiceMethod(obj) {
			to = "s." + pl.o.field + "." + name
		}
		if name == "" {
			to = "TODO (name taken)"
		}
		kind := kindOf(obj)
		if pl.isServiceMethod(obj) {
			kind = "Service method"
		}
		fmt.Fprintf(w, "- %s %s (%s) -> %s: %d uses in %s\n", kind, obj.Name(), p.fileOf(obj.Pos()), to, u.n, u.fileList())
	}
	if len(pl.restState) > 0 {
		fmt.Fprintf(w, "\nstate the rest still reads:\n\n")
		for _, n := range sortedKeys(pl.restState) {
			fmt.Fprintf(w, "- Service.%s: %d uses in %s\n", n, pl.restState[n].n, pl.restState[n].fileList())
		}
	}
	if len(pl.restMembers) > 0 {
		fmt.Fprintf(w, "\nunexported members of set types the rest uses:\n\n")
		for _, obj := range sortedObjs(pl.restMembers) {
			u := pl.restMembers[obj]
			kind, to := "field", "stays unexported"
			if _, ok := obj.(*types.Func); ok {
				kind = "method"
			}
			if n, ok := pl.members[obj]; ok {
				to = "-> " + n
			}
			fmt.Fprintf(w, "- %s %s (%s) %s: %d uses in %s\n", kind, obj.Name(), p.fileOf(obj.Pos()), to, u.n, u.fileList())
		}
	}

	fmt.Fprintf(w, "\n## Files outside the set that reference it (%d)\n\n", len(pl.restFiles))
	for _, f := range sortedKeys(pl.restFiles) {
		fmt.Fprintf(w, "- %s: %d\n", f, pl.restFiles[f])
	}
	if len(roots) > 0 {
		fmt.Fprintf(w, "\nroot types in Host signatures (move them down or narrow the method): %s\n", strings.Join(sortedKeys(roots), ", "))
	}
	pl.recordReport(w)
	pl.todos(w)
}

func (pl *plan) todos(w io.Writer) {
	fmt.Fprintf(w, "\n## TODO (%d)\n\n", len(pl.todo))
	for _, t := range sortedKeys(pl.todo) {
		fmt.Fprintf(w, "- %s\n", t)
	}
}

// host prints the generated files: the component's host.go and the root's adapter.
func (pl *plan) host(w io.Writer) {
	comp, wire := pl.hostFiles()
	fmt.Fprintf(w, "// ---- %s/host.go ----\n%s\n// ---- %s/%s_wire.go ----\n%s", pl.o.to, comp, pl.o.dir, pl.o.field, wire)
}

// hostFiles writes the component's Host, Component and New, and the root adapter.
func (pl *plan) hostFiles() (comp, wire string) {
	im, roots := imports{}, map[string]bool{}
	var hb strings.Builder
	if pl.embedsBase() {
		im[pl.baseIface[:strings.Index(pl.baseIface, ".")]] = pl.baseImportPath
		fmt.Fprintf(&hb, "\t%s\n\n", pl.baseIface)
	}
	for _, e := range pl.hostEntries() {
		if e.base {
			continue
		}
		fmt.Fprintf(&hb, "\t// %s is Service.%s (%d uses).\n", e.name, e.member, e.u.n)
		if e.sig != nil {
			params, results, _ := pl.sigParts(e.sig, true, im, roots, true)
			fmt.Fprintf(&hb, "\t%s(%s)%s\n", e.name, params, results)
		} else {
			fmt.Fprintf(&hb, "\t%s() %s\n", e.name, pl.typeStr(e.typ, true, im, roots))
		}
	}
	var sb strings.Builder
	fields := pl.stateFields()
	for _, f := range fields {
		fmt.Fprintf(&sb, "\t%s %s\n", f.Name(), pl.typeStr(f.Type(), true, im, roots))
	}
	var c strings.Builder
	fmt.Fprintf(&c, "package %s\n\n%s\n", pl.toName, im.block())
	if len(roots) > 0 {
		fmt.Fprintf(&c, "// TODO: root types to move down or narrow: %s\n\n", strings.Join(sortedKeys(roots), ", "))
	}
	fmt.Fprintf(&c, "// Host is what the component needs from the rest of the assistant.\ntype Host interface {\n%s}\n\n", hb.String())
	fmt.Fprintf(&c, "// Component holds the state that was Service's.\ntype Component struct {\n\thost Host\n%s}\n\n", sb.String())
	fmt.Fprintf(&c, "// New is the component on h.\nfunc New(h Host) *Component { return &Component{host: h} }\n")

	rim := imports{pl.toName: pl.toPath}
	var wb strings.Builder
	adapter := pl.toName + "Host"
	// The adapter holds the Service in a field s, and as the base interface Host embeds: embedding *Service would
	// make the compiler write the adapter a wrapper for each of the Service's methods, thousands in the root (#23973).
	held := "{ s *Service }"
	if pl.embedsBase() {
		rim[pl.baseIface[:strings.Index(pl.baseIface, ".")]] = pl.baseImportPath
		held = fmt.Sprintf(" {\n\t%s\n\ts *Service\n}", pl.baseIface)
	}
	fmt.Fprintf(&wb, "// %s is the %s component's Host: the Service it forwards to, held in a field so that the compiler\n"+
		"// writes the adapter no wrapper for each of the Service's methods.\ntype %s struct%s\n\n", adapter, pl.toName, adapter, held)
	fmt.Fprintf(&wb, "var _ %s.Host = %s{}\n", pl.toName, adapter)
	for _, e := range pl.hostEntries() {
		if e.base {
			continue
		}
		if e.sig == nil {
			fmt.Fprintf(&wb, "\nfunc (h %s) %s() %s { return h.s.%s }\n", adapter, e.name, pl.typeStr(e.typ, false, rim, roots), e.member)
			continue
		}
		params, results, args := pl.sigParts(e.sig, false, rim, roots, true)
		ret := "return "
		if results == "" {
			ret = ""
		}
		fmt.Fprintf(&wb, "\nfunc (h %s) %s(%s)%s { %sh.s.%s(%s) }\n", adapter, e.name, params, results, ret, e.member, args)
	}
	wire = fmt.Sprintf("package %s\n\n%s\n%s", pl.p.types.Name(), rim.block(), wb.String())
	return c.String(), wire
}

// embedsBase: Host embeds the base interface (-base), which the adapter holds the Service as.
func (pl *plan) embedsBase() bool { return pl.baseIface != "" && pl.usesBase() }

// adapterLit is the root adapter built on the Service s.
func (pl *plan) adapterLit(s string) string {
	if pl.embedsBase() {
		return fmt.Sprintf("%sHost{%s, %s}", pl.toName, s, s)
	}
	return fmt.Sprintf("%sHost{%s}", pl.toName, s)
}

func (pl *plan) usesBase() bool {
	for _, e := range pl.hostEntries() {
		if e.base {
			return true
		}
	}
	return false
}

func (pl *plan) stateFields() []*types.Var {
	var out []*types.Var
	for _, n := range sortedKeys(pl.state) {
		out = append(out, pl.fields[n])
	}
	return out
}
