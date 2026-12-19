package main

import (
	"fmt"
	"go/ast"
	"go/types"
	"io"
	"sort"
	"strings"
)

// recordCount is what the move does to archguard's app-exported-record count (docs/server/architecture.md "Domain
// model"): the set's struct types the new package exports with an exported field. Carried were counted in the root
// already; added were not, because the move exports the type or, with -export-members, its first exported field.
// TestDomainLayers holds the root and the new package together to the root's count at the merge base and carries
// the added ones too, net of the records the move unexports; what it does not carry is a record written new in the
// new package, which the report cannot see before the move.
type recordCount struct{ carried, added []string }

// records works the count out from the plan, before anything is rewritten: production files of the set only, alias
// declarations left out, as the domain rules count them.
func (pl *plan) records() recordCount {
	var rc recordCount
	for _, n := range pl.set {
		if strings.HasSuffix(n, "_test.go") {
			continue
		}
		for _, d := range pl.p.files[n].Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, s := range g.Specs {
				ts, ok := s.(*ast.TypeSpec)
				if !ok || ts.Assign != 0 {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				obj := pl.p.info.Defs[ts.Name]
				if obj == nil {
					continue
				}
				name, before := ts.Name.Name, ts.Name.IsExported() && pl.exportedField(st, false)
				if e, ok := pl.exported[obj]; ok {
					name = e
				}
				if !ast.IsExported(name) || !pl.exportedField(st, true) {
					continue
				}
				if before {
					rc.carried = append(rc.carried, name)
				} else {
					rc.added = append(rc.added, name)
				}
			}
		}
	}
	sort.Strings(rc.carried)
	sort.Strings(rc.added)
	return rc
}

// exportedField says whether a struct has an exported field, an embedded one included: as it is, or (after) once
// the move has exported the set's types and, with -export-members, their members.
func (pl *plan) exportedField(st *ast.StructType, after bool) bool {
	for _, f := range st.Fields.List {
		if len(f.Names) == 0 {
			t := f.Type
			if s, ok := t.(*ast.StarExpr); ok {
				t = s.X
			}
			var id *ast.Ident
			switch x := t.(type) {
			case *ast.Ident:
				id = x
			case *ast.SelectorExpr:
				id = x.Sel
			case *ast.IndexExpr:
				if i, ok := x.X.(*ast.Ident); ok {
					id = i
				}
			}
			if id == nil {
				continue
			}
			if id.IsExported() {
				return true
			}
			if after {
				if _, ok := pl.exported[pl.p.info.Uses[id]]; ok {
					return true
				}
			}
			continue
		}
		for _, n := range f.Names {
			if n.IsExported() {
				return true
			}
			if v, ok := pl.p.info.Defs[n].(*types.Var); ok && after {
				if _, ok := pl.members[v]; ok {
					return true
				}
			}
		}
	}
	return false
}

// recordReport prints the count's section of the report.
func (pl *plan) recordReport(w io.Writer) {
	rc := pl.records()
	fmt.Fprintf(w, "\n## Domain count: app-exported-record (%d in %s, %d of them exported by the move)\n\n",
		len(rc.carried)+len(rc.added), pl.toName, len(rc.added))
	fmt.Fprintf(w, "carried from the root (%d): %s\n", len(rc.carried), strings.Join(rc.carried, ", "))
	fmt.Fprintf(w, "exported by the move, the type or a field (%d): %s\n", len(rc.added), strings.Join(rc.added, ", "))
	fmt.Fprintf(w, "\nTestDomainLayers holds the root and %s together to the root's count at the merge base, and carries a record "+
		"the move exports from a struct type the root declared uncounted, net of the records the move unexports "+
		"(python3 scripts/test/name_freezes.py moves writes the lines). A record written new in %s is not carried: keep "+
		"its fields to the package, or remove a record in the same change.\n", pl.toName, pl.toName)
}
