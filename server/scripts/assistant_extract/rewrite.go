package main

import (
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type edit struct {
	start, end int
	text       string
}

// fileEdit gathers one file's edits and the imports they need.
type fileEdit struct {
	name    string
	edits   []edit
	imports map[string]bool
	handled map[*ast.Ident]bool
}

func newFileEdit(name string) *fileEdit {
	return &fileEdit{name: name, imports: map[string]bool{}, handled: map[*ast.Ident]bool{}}
}

func (pl *plan) replace(fe *fileEdit, from, to token.Pos, text string) {
	fe.edits = append(fe.edits, edit{pl.p.offset(from), pl.p.offset(to), text})
}

// rewrite moves the set into the new package and points the rest of the package at it.
func (pl *plan) rewrite() error {
	out := map[string][]byte{}
	for _, n := range pl.set {
		b, err := pl.apply(pl.rewriteSet(n))
		if err != nil {
			return err
		}
		out[n] = b
	}
	var changed []string
	rest := map[string][]byte{}
	for _, n := range pl.rest {
		fe := pl.rewriteRest(n)
		if len(fe.edits) == 0 {
			continue
		}
		b, err := pl.apply(fe)
		if err != nil {
			return err
		}
		rest[n] = b
		changed = append(changed, n)
	}
	if err := os.MkdirAll(pl.o.to, 0o755); err != nil {
		return err
	}
	git := exec.Command("git", "rev-parse", "--is-inside-work-tree")
	git.Dir = pl.p.dir
	useGit := git.Run() == nil
	for _, n := range pl.set {
		dst := filepath.Join(pl.o.to, n)
		if err := move(filepath.Join(pl.o.dir, n), dst, useGit); err != nil {
			return err
		}
		if err := os.WriteFile(dst, out[n], 0o644); err != nil {
			return err
		}
	}
	for _, e := range pl.embeds {
		src, dst := filepath.Join(pl.o.dir, e.path), filepath.Join(pl.o.to, e.path)
		if err := move(src, dst, useGit); err != nil {
			return err
		}
		pl.todo[fmt.Sprintf("%s: moved to %s with %s (//go:embed): update what names its old path outside the package",
			src, dst, strings.Join(e.by, ", "))] = true
	}
	for _, n := range changed {
		if err := os.WriteFile(filepath.Join(pl.o.dir, n), rest[n], 0o644); err != nil {
			return err
		}
	}
	if err := pl.moveOther(useGit); err != nil {
		return err
	}
	comp, wire := pl.hostFiles()
	for file, body := range map[string]string{
		filepath.Join(pl.o.to, "host.go"):              comp,
		filepath.Join(pl.o.dir, pl.o.field+"_wire.go"): wire,
	} {
		if _, err := os.Stat(file); err == nil {
			pl.todo[file+": exists, left as it was; `host` prints what it would hold"] = true
			continue
		}
		if b, err := format.Source([]byte(body)); err == nil {
			body = string(b)
		}
		if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
			return err
		}
	}
	pl.todo[fmt.Sprintf("%s: construct the component in New: s.%s = %s.New(%s)", pl.o.dir, pl.o.field, pl.toName, pl.adapterLit("s"))] = true
	return nil
}

// moveOther moves the set's files that this platform leaves out (kb_lock_windows.go on Linux): they were never
// type-checked, so only their package clause is rewritten and each is a TODO to finish where it builds.
func (pl *plan) moveOther(useGit bool) error {
	for _, n := range pl.p.other {
		if !pl.inSetFile(n) {
			continue
		}
		src, dst := filepath.Join(pl.o.dir, n), filepath.Join(pl.o.to, n)
		b, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, n, b, parser.PackageClauseOnly)
		if err != nil {
			return err
		}
		at, end := fset.Position(f.Name.Pos()).Offset, fset.Position(f.Name.End()).Offset
		b = append(append(append([]byte(nil), b[:at]...), pl.toName...), b[end:]...)
		if err := move(src, dst, useGit); err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return err
		}
		pl.todo[n+": left out on this platform: moved with its package clause rewritten only; build it where it builds"] = true
	}
	return nil
}

// move moves a file or directory, with git mv in a git checkout.
func move(src, dst string, useGit bool) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if !useGit {
		return os.Rename(src, dst)
	}
	if b, err := exec.Command("git", "mv", src, dst).CombinedOutput(); err != nil {
		return fmt.Errorf("git mv %s %s: %v: %s", src, dst, err, b)
	}
	return nil
}

// renameDoc renames a declaration's doc comment's first word where it is the declared name.
func (pl *plan) renameDoc(fe *fileEdit, doc *ast.CommentGroup, from, to string) {
	if doc == nil || len(doc.List) == 0 {
		return
	}
	c := doc.List[0]
	if rest, ok := strings.CutPrefix(c.Text, "// "+from); ok && (rest == "" || strings.IndexAny(rest[:1], " ,:.") == 0) {
		at := c.Pos() + token.Pos(len("// "))
		pl.replace(fe, at, at+token.Pos(len(from)), to)
	}
}

// rewriteSet plans one set file's edits.
func (pl *plan) rewriteSet(name string) *fileEdit {
	p, f := pl.p, pl.p.files[name]
	fe := newFileEdit(name)
	pl.replace(fe, f.Name.Pos(), f.Name.End(), pl.toName)
	recvName := func(fd *ast.FuncDecl) string {
		if pl.keepRecvName[fd] {
			return fd.Recv.List[0].Names[0].Name
		}
		return "c"
	}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || len(fd.Recv.List) != 1 {
			continue
		}
		if fn, _ := p.info.Defs[fd.Name].(*types.Func); fn == nil || !pl.isServiceRecv(fn) {
			continue
		}
		field := fd.Recv.List[0]
		if len(field.Names) == 1 && field.Names[0].Name != "_" && !pl.keepRecvName[fd] {
			pl.replace(fe, field.Names[0].Pos(), field.Names[0].End(), "c")
			fe.handled[field.Names[0]] = true
		}
		typ := "Component"
		if _, ok := field.Type.(*ast.StarExpr); ok {
			typ = "*Component"
		}
		pl.replace(fe, field.Type.Pos(), field.Type.End(), typ)
		ast.Inspect(field.Type, func(x ast.Node) bool {
			if id, ok := x.(*ast.Ident); ok {
				fe.handled[id] = true
			}
			return true
		})
	}
	ast.Inspect(f, func(x ast.Node) bool {
		se, ok := x.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		sel := p.info.Selections[se]
		if !pl.serviceMember(sel) {
			return true
		}
		member := sel.Obj()
		id, _ := se.X.(*ast.Ident)
		fd, viaRecv := pl.receiver(id)
		if !viaRecv {
			// A Service reached through another expression (a field that holds it, a parameter): that expression
			// holds the *Component now (the ident pass renames the type), so only the selector changes.
			if (sel.Kind() == types.MethodVal && pl.declaredInSet(member)) || pl.state[member.Name()] {
				return true
			}
			n, _ := pl.hostName(member.Name())
			text := "host." + n
			if _, isFunc := member.Type().Underlying().(*types.Signature); sel.Kind() == types.FieldVal && !isFunc {
				text += "()"
			}
			pl.replace(fe, se.Sel.Pos(), se.Sel.End(), text)
			fe.handled[se.Sel] = true
			return true
		}
		r := recvName(fd)
		var text string
		switch {
		case sel.Kind() == types.MethodVal && pl.declaredInSet(member):
			return true // a method of the component now: the ident pass renames it
		case sel.Kind() == types.MethodVal:
			n, _ := pl.hostName(member.Name())
			text = r + ".host." + n
		case pl.state[member.Name()]:
			return true
		default:
			n, _ := pl.hostName(member.Name())
			text = r + ".host." + n
			if _, isFunc := member.Type().Underlying().(*types.Signature); !isFunc {
				text += "()"
			}
		}
		pl.replace(fe, se.Pos(), se.End(), text)
		fe.handled[id], fe.handled[se.Sel] = true, true
		return false
	})
	docs := declDocs(f)
	ast.Inspect(f, func(x ast.Node) bool {
		id, ok := x.(*ast.Ident)
		if !ok || fe.handled[id] || id == f.Name {
			return true
		}
		if fd, ok := pl.receiver(id); ok {
			if r := recvName(fd); r != id.Name {
				pl.replace(fe, id.Pos(), id.End(), r)
			}
			return true
		}
		obj := p.info.Uses[id]
		if obj == nil {
			obj = p.info.Defs[id]
		}
		if obj == nil {
			return true
		}
		if e, ok := pl.exported[obj]; ok {
			pl.replace(fe, id.Pos(), id.End(), e)
			pl.renameDoc(fe, docs[id], id.Name, e)
			return true
		}
		if n, ok := pl.renamed(obj); ok {
			pl.replace(fe, id.Pos(), id.End(), n)
			pl.renameDoc(fe, docs[id], id.Name, n)
			return true
		}
		if obj == pl.svc.Obj() && p.info.Uses[id] != nil {
			pl.replace(fe, id.Pos(), id.End(), "Component") // a *Service held or handed on is the component now
			return true
		}
		if !pl.packageLevel(obj) || pl.declaredInSet(obj) || obj == pl.svc.Obj() || p.info.Uses[id] == nil {
			return true
		}
		if im, ok := pl.m.ident[obj.Name()]; ok {
			pl.replace(fe, id.Pos(), id.End(), im.expr)
			if im.path != "" {
				fe.imports[im.path] = true
			}
		} else if fw, ok := pl.forwarders[obj]; ok {
			pl.replace(fe, id.Pos(), id.End(), fw.name+"."+fw.sel)
			fe.imports[fw.path] = true
		} else {
			pl.todof(id.Pos(), "root %s %s has no mapping", kindOf(obj), obj.Name())
		}
		return true
	})
	for fl, keys := range pl.tags {
		switch {
		case p.fileOf(fl.Pos()) != name:
		case fl.Tag != nil:
			pl.replace(fe, fl.Tag.Pos(), fl.Tag.End(), tagEdit(fl, keys))
		default:
			pl.replace(fe, fl.Type.End(), fl.Type.End(), " "+tagEdit(fl, keys))
		}
	}
	return fe
}

// rewriteRest plans the edits of a file outside the set.
func (pl *plan) rewriteRest(name string) *fileEdit {
	p, f := pl.p, pl.p.files[name]
	fe := newFileEdit(name)
	ast.Inspect(f, func(x ast.Node) bool {
		switch x := x.(type) {
		case *ast.SelectorExpr:
			sel := p.info.Selections[x]
			if (pl.serviceMember(sel) || pl.promotedServiceMember(sel)) && sel.Kind() == types.MethodVal && pl.declaredInSet(sel.Obj()) {
				e, ok := pl.exported[sel.Obj()]
				if !ok && sel.Obj().Exported() {
					e, ok = sel.Obj().Name(), true // a method already exported: called through the component all the same
				}
				if ok {
					pl.replace(fe, x.Sel.Pos(), x.Sel.End(), pl.o.field+"."+e)
					fe.handled[x.Sel] = true
				}
			}
		case *ast.Ident:
			if fe.handled[x] {
				return true
			}
			obj := p.info.Uses[x]
			if n, ok := pl.renamed(obj); ok {
				pl.replace(fe, x.Pos(), x.End(), n)
				return true
			}
			if !pl.packageLevel(obj) || !pl.declaredInSet(obj) || strings.HasSuffix(p.fileOf(obj.Pos()), "_test.go") {
				return true
			}
			n := obj.Name()
			if e, ok := pl.exported[obj]; ok {
				n = e
			} else if !obj.Exported() {
				return true
			}
			pl.replace(fe, x.Pos(), x.End(), pl.toName+"."+n)
			fe.imports[pl.toPath] = true
		}
		return true
	})
	if p.fileOf(pl.svc.Obj().Pos()) == name {
		pl.replaceStateFields(fe)
	}
	return fe
}

// replaceStateFields drops the state fields from Service's declaration and adds the component's field in the place
// of the first.
func (pl *plan) replaceStateFields(fe *fileEdit) {
	p := pl.p
	if len(pl.state) == 0 {
		return
	}
	src := p.src[fe.name]
	added := false
	for _, fl := range pl.stateFieldDecls() {
		all, some := true, false
		for _, id := range fl.Names {
			if pl.state[id.Name] {
				some = true
			} else {
				all = false
			}
		}
		if !some {
			continue
		}
		if !all {
			pl.todof(fl.Pos(), "a declaration names state and other fields together: split it")
			continue
		}
		from := fl.Pos()
		if fl.Doc != nil {
			from = fl.Doc.Pos()
		}
		start := p.offset(from)
		for start > 0 && (src[start-1] == ' ' || src[start-1] == '\t') {
			start--
		}
		end := p.offset(fl.End())
		for end < len(src) && src[end] != '\n' {
			end++
		}
		if end < len(src) {
			end++
		}
		text := ""
		if !added {
			text = fmt.Sprintf("\t%s *%s.Component // the %s component (%s)\n", pl.o.field, pl.toName, pl.toName, strings.Join(sortedKeys(pl.state), ", "))
			fe.imports[pl.toPath] = true
			added = true
		}
		fe.edits = append(fe.edits, edit{start, end, text})
	}
}

// apply applies a file's edits and imports and formats the result.
func (pl *plan) apply(fe *fileEdit) ([]byte, error) {
	f := pl.p.files[fe.name]
	have := map[string]bool{}
	for _, is := range f.Imports {
		path, _ := strconv.Unquote(is.Path.Value)
		if is.Name == nil {
			have[path] = true
			continue
		}
		if pn, ok := pl.p.info.Defs[is.Name].(*types.PkgName); ok && pn.Name() == pn.Imported().Name() {
			have[path] = true
		}
	}
	var paths []string
	for path := range fe.imports {
		if !have[path] && path != pl.p.path {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)
	if len(paths) > 0 {
		var block *ast.GenDecl
		for _, d := range f.Decls {
			if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT {
				block = gd
				break
			}
		}
		stdlib := func(path string) bool { return !strings.Contains(strings.Split(path, "/")[0], ".") }
		group := func(last string) string {
			var b strings.Builder
			for i, path := range paths {
				if i == 0 && last != "" && stdlib(last) && !stdlib(path) {
					b.WriteString("\n")
				}
				fmt.Fprintf(&b, "\t%q\n", path)
			}
			return b.String()
		}
		switch {
		case block != nil && block.Lparen.IsValid() && len(block.Specs) == 0:
			at := pl.p.offset(block.Rparen)
			fe.edits = append(fe.edits, edit{at, at, "\n" + group("")})
		case block != nil && block.Lparen.IsValid():
			lastSpec := block.Specs[len(block.Specs)-1].(*ast.ImportSpec)
			last, _ := strconv.Unquote(lastSpec.Path.Value)
			at := pl.p.offset(block.Rparen)
			fe.edits = append(fe.edits, edit{at, at, group(last)})
		case block != nil:
			spec := block.Specs[0].(*ast.ImportSpec)
			last, _ := strconv.Unquote(spec.Path.Value)
			text := "import (\n\t" + pl.p.text(spec.Pos(), spec.End()) + "\n" + group(last) + ")"
			fe.edits = append(fe.edits, edit{pl.p.offset(block.Pos()), pl.p.offset(block.End()), text})
		default:
			at := pl.p.offset(f.Name.End())
			fe.edits = append(fe.edits, edit{at, at, "\n\nimport (\n" + group("") + ")"})
		}
	}
	sort.SliceStable(fe.edits, func(i, j int) bool { return fe.edits[i].start < fe.edits[j].start })
	src := pl.p.src[fe.name]
	var out []byte
	last := 0
	for _, e := range fe.edits {
		if e.start < last {
			pl.todo[fmt.Sprintf("%s: overlapping edit at byte %d left out", fe.name, e.start)] = true
			continue
		}
		out = append(out, src[last:e.start]...)
		out = append(out, e.text...)
		last = e.end
	}
	out = append(out, src[last:]...)
	out = pl.dropUnusedImports(fe.name, out)
	formatted, err := format.Source(out)
	if err != nil {
		pl.todo[fmt.Sprintf("%s: gofmt failed after the rewrite: %v", fe.name, err)] = true
		return out, nil
	}
	return formatted, nil
}

// dropUnusedImports removes the file's original imports the rewritten source no longer names. It reads the names
// type-checking gave them, so an import whose package name differs from its path's last element is judged right.
func (pl *plan) dropUnusedImports(name string, out []byte) []byte {
	type importKey struct{ path, alias string }
	names := map[importKey]string{} // (path, explicit alias or "") -> name in this file
	for _, is := range pl.p.files[name].Imports {
		path, _ := strconv.Unquote(is.Path.Value)
		alias := ""
		var pn types.Object
		if is.Name != nil {
			alias = is.Name.Name
			if alias == "_" || alias == "." {
				continue
			}
			pn = pl.p.info.Defs[is.Name]
		} else {
			pn = pl.p.info.Implicits[is]
		}
		if pn != nil && pn.Name() != "_" && pn.Name() != "." {
			names[importKey{path: path, alias: alias}] = pn.Name()
		}
	}
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, out, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return out
	}
	used := map[string]bool{}
	ast.Inspect(f, func(x ast.Node) bool {
		if se, ok := x.(*ast.SelectorExpr); ok {
			if id, ok := se.X.(*ast.Ident); ok {
				used[id.Name] = true
			}
		}
		return true
	})
	var cut [][2]int
	whole := map[*ast.ImportSpec]*ast.GenDecl{} // a spec that is its declaration's only one, without parentheses
	for _, d := range f.Decls {
		if gd, ok := d.(*ast.GenDecl); ok && gd.Tok == token.IMPORT && !gd.Lparen.IsValid() && len(gd.Specs) == 1 {
			whole[gd.Specs[0].(*ast.ImportSpec)] = gd
		}
	}
	for _, is := range f.Imports {
		path, _ := strconv.Unquote(is.Path.Value)
		alias := ""
		if is.Name != nil {
			alias = is.Name.Name
			if alias == "_" || alias == "." {
				continue
			}
		}
		if n, ok := names[importKey{path: path, alias: alias}]; ok && !used[n] {
			var from, to token.Pos = is.Pos(), is.End()
			if gd := whole[is]; gd != nil {
				from, to = gd.Pos(), gd.End()
			}
			start, end := fset.Position(from).Offset, fset.Position(to).Offset
			for start > 0 && (out[start-1] == ' ' || out[start-1] == '\t') {
				start--
			}
			if end < len(out) && out[end] == '\n' {
				end++
			}
			cut = append(cut, [2]int{start, end})
		}
	}
	for i := len(cut) - 1; i >= 0; i-- {
		out = append(out[:cut[i][0]:cut[i][0]], out[cut[i][1]:]...)
	}
	return out
}

// declDocs maps each declared name, a struct field's too, to the doc comment that starts with it, where one does.
func declDocs(f *ast.File) map[*ast.Ident]*ast.CommentGroup {
	out := map[*ast.Ident]*ast.CommentGroup{}
	ast.Inspect(f, func(x ast.Node) bool {
		if st, ok := x.(*ast.StructType); ok {
			for _, fl := range st.Fields.List {
				for _, id := range fl.Names {
					out[id] = fl.Doc
				}
			}
		}
		return true
	})
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			out[d.Name] = d.Doc
		case *ast.GenDecl:
			for _, s := range d.Specs {
				doc := d.Doc
				if len(d.Specs) > 1 {
					doc = nil
				}
				switch s := s.(type) {
				case *ast.TypeSpec:
					if s.Doc != nil {
						doc = s.Doc
					}
					out[s.Name] = doc
				case *ast.ValueSpec:
					if s.Doc != nil {
						doc = s.Doc
					}
					for _, id := range s.Names {
						out[id] = doc
					}
				}
			}
		}
	}
	return out
}
