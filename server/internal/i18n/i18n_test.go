package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestNoticeSourceTitles(t *testing.T) {
	for _, tc := range []struct {
		lang        Lang
		task, inbox string
	}{
		{En, "Task Review notes", "Inbox update"},
		{ZhHans, "任务「Review notes」", "收件箱更新"},
		{Ja, "タスク「Review notes」", "受信トレイの更新"},
	} {
		if got := T(tc.lang, "assistant-conversations.task_notice_source", Args{"title": "Review notes"}); got != tc.task {
			t.Errorf("%s task notice title = %q, want %q", tc.lang, got, tc.task)
		}
		if got := T(tc.lang, "assistant-conversations.inbox_notice_source"); got != tc.inbox {
			t.Errorf("%s Inbox notice title = %q, want %q", tc.lang, got, tc.inbox)
		}
	}
}

func TestResolve(t *testing.T) {
	for tag, want := range map[string]Lang{
		"zh": ZhHans, "zh-CN": ZhHans, "zh-Hans": ZhHans, "zh-Hant": ZhHans, "zh_TW": ZhHans, "ZH-hk": ZhHans,
		"ja": Ja, "ja-JP": Ja,
		"en": En, "en-GB": En, "fr": En, "ko-KR": En,
		"": "",
	} {
		if got := Resolve(tag); got != want {
			t.Errorf("Resolve(%q) = %q, want %q", tag, got, want)
		}
	}
}

// Match is Resolve without its fallback: a tag no catalog matches is "", like an empty one.
func TestMatch(t *testing.T) {
	for tag, want := range map[string]Lang{
		"zh-CN": ZhHans, "zh_TW": ZhHans, " ja-JP ": Ja, "EN-us": En, "en": En,
		"ko-KR": "", "fr": "", "yue-CN": "", "-": "", "": "",
	} {
		if got := Match(tag); got != want {
			t.Errorf("Match(%q) = %q, want %q", tag, got, want)
		}
	}
}

func TestAcceptLanguage(t *testing.T) {
	for h, want := range map[string]Lang{
		"ja":                         Ja,
		"en-US,en;q=0.9,zh-CN;q=0.8": En,
		"zh-TW,zh;q=0.9":             ZhHans,
		"":                           "",
		"*":                          "",
		" ja-JP ; q=1, en":           Ja,
	} {
		if got := FromAcceptLanguage(h); got != want {
			t.Errorf("FromAcceptLanguage(%q) = %q, want %q", h, got, want)
		}
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Language", "en")
	if FromRequest(r) != En {
		t.Fatal("request header not read")
	}
}

func TestT(t *testing.T) {
	if got := T(En, "push.done_body"); got != "Done" {
		t.Fatalf("en = %q", got)
	}
	if got := T("", "push.done_body"); got != "已完成" {
		t.Fatalf("unknown language should be the default, got %q", got)
	}
	if got := T(En, "push.agent_asks", Args{"agent": "Codex"}); got != "Codex has a question" {
		t.Fatalf("placeholder: %q", got)
	}
	if got := T(Ja, "no.such_key"); got != "no.such_key" {
		t.Fatalf("missing key: %q", got)
	}
}

// The three languages have the same namespaces, keys (plural suffixes aside) and placeholders.
func TestCatalogsAgree(t *testing.T) {
	plural := regexp.MustCompile(`_(zero|one|two|few|many|other)$`)
	ph := regexp.MustCompile(`\{(\w+)\}`)
	shape := func(l Lang) map[string][]string {
		out := map[string][]string{}
		for k, v := range catalogs()[l] {
			base := plural.ReplaceAllString(k, "")
			for _, m := range ph.FindAllStringSubmatch(v, -1) {
				if !slices.Contains(out[base], m[1]) {
					out[base] = append(out[base], m[1])
				}
			}
			if _, ok := out[base]; !ok {
				out[base] = []string{}
			}
			if strings.TrimSpace(v) == "" {
				t.Errorf("%s %s is empty", l, k)
			}
		}
		for k := range out {
			slices.Sort(out[k])
		}
		return out
	}
	src := shape(ZhHans)
	for _, l := range Langs[1:] {
		got := shape(l)
		for k, ps := range src {
			g, ok := got[k]
			if !ok {
				t.Errorf("%s: missing %s", l, k)
				continue
			}
			if !slices.Equal(g, ps) {
				t.Errorf("%s %s placeholders %v, zh-Hans has %v", l, k, g, ps)
			}
		}
		for k := range got {
			if _, ok := src[k]; !ok {
				t.Errorf("%s: %s is not in zh-Hans", l, k)
			}
		}
	}
	names := func(l Lang) []string {
		var out []string
		entries, _ := fs.ReadDir(files, "locales/"+string(l))
		for _, e := range entries {
			if e.Name() == "_meta.json" || !strings.HasSuffix(e.Name(), ".json") {
				continue // Language metadata is not a message namespace.
			}
			out = append(out, e.Name())
		}
		return out
	}
	for _, l := range Langs[1:] {
		if !slices.Equal(names(l), names(ZhHans)) {
			t.Errorf("%s namespaces %v, zh-Hans has %v", l, names(l), names(ZhHans))
		}
	}
	for k, v := range catalogs()[ZhHans] {
		if strings.Contains(v, "Persona") {
			for _, l := range Langs[1:] {
				if s, ok := catalogs()[l][k]; ok && !strings.Contains(s, "Persona") {
					t.Errorf("%s %s drops Persona: %q", l, k, s)
				}
			}
		}
	}
}

func TestLinkPeerCatalogIsExhaustivelyPinned(t *testing.T) {
	var got []string
	for key := range catalogs()[ZhHans] {
		if strings.HasPrefix(key, "link-peer.") {
			got = append(got, key)
		}
	}
	slices.Sort(got)
	want := []string{
		"link-peer.bad_code",
		"link-peer.code_required",
		"link-peer.machine_required",
		"link-peer.pair_json_required",
		"link-peer.pair_save_failed",
		"link-peer.rate_limited",
		"link-peer.token_invalid",
		"link-peer.websocket_required",
		"link-peer.wrong_credential",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("link-peer keys = %v, want exactly %v; pin every new peer text in internal/link", got, want)
	}
}

// Server code's literal keys exist and get every placeholder: a missing key reads as the key itself and a missing
// argument as "{name}" (the web has the same guard in web/src/i18n/catalog.test.ts). Keys and Args built at run
// time are not checked.
func TestCallSitesUseKnownKeys(t *testing.T) {
	cat := catalogs()[ZhHans]
	ph := regexp.MustCompile(`\{(\w+)\}`)
	plurals := []string{"zero", "one", "two", "few", "many", "other"}
	root := filepath.Join("..", "..")
	calls := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		pkg := importName(f)
		if pkg == "" {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if id, ok := sel.X.(*ast.Ident); !ok || id.Name != pkg {
				return true
			}
			at := map[string]int{"T": 1, "Err": 0, "ErrEnglish": 0}
			i, ok := at[sel.Sel.Name]
			if !ok || len(call.Args) <= i {
				return true
			}
			key, ok := stringLit(call.Args[i])
			if !ok {
				return true
			}
			calls++
			pos := fset.Position(call.Pos())
			// Exact first: a key like "pick_one" is a key, not a plural form.
			var forms []string
			_, exact := cat[key]
			if exact {
				forms = append(forms, key)
			}
			plural := false
			for _, s := range plurals {
				if _, ok := cat[key+"_"+s]; ok {
					forms = append(forms, key+"_"+s)
					plural = true
				}
			}
			if len(forms) == 0 {
				t.Errorf("%s: %s.%s key %q is not in the catalogs", pos, pkg, sel.Sel.Name, key)
				return true
			}
			if len(call.Args) <= i+1 {
				// No Args fills nothing, which some texts mean ({id} in a route); a plural-only key needs a count.
				if !exact {
					t.Errorf("%s: %s.%s(%q) has only plural forms but no count", pos, pkg, sel.Sel.Name, key)
				}
				return true
			}
			args, ok := argsLit(call.Args[i+1], pkg)
			if !ok {
				return true
			}
			var need []string
			for _, k := range forms {
				for _, m := range ph.FindAllStringSubmatch(cat[k], -1) {
					if !slices.Contains(need, m[1]) {
						need = append(need, m[1])
					}
				}
			}
			if plural && !exact && !slices.Contains(need, "count") {
				need = append(need, "count")
			}
			for _, name := range need {
				if !args[name] {
					t.Errorf("%s: %s.%s(%q) does not pass {%s}", pos, pkg, sel.Sel.Name, key, name)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls < 100 {
		t.Fatalf("found only %d calls with a literal key under %s; is the walk looking in the right place?", calls, root)
	}
}

type scannedFile struct {
	f   *ast.File
	pkg string // name this file uses for package i18n; "" when it does not import it
}

// Every catalog key is reached from server code, so a rewrite that drops a key's last caller also drops the key
// (TestCallSitesUseKnownKeys is the other direction). A key counts as used when a string literal is the key or its
// plural base, when it starts with the literal left side of a concatenation (string constants resolved, ns+"x"+n)
// or of a Sprintf format, when a wrapper like workT(l, "x") passes a literal to i18n.T(l, "prefix."+name), or when
// one of this package's catalog template filters (makeCatalogTemplates) names its prefix.
func TestEveryKeyIsUsed(t *testing.T) {
	root := filepath.Join("..", "..")
	dirs := map[string][]scannedFile{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(token.NewFileSet(), p, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		dirs[filepath.Dir(p)] = append(dirs[filepath.Dir(p)], scannedFile{f, importName(f)})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	exact, prefixes := scanUsedKeys(dirs)
	plural := regexp.MustCompile(`_(zero|one|two|few|many|other)$`)
	starts := slices.Collect(maps.Keys(prefixes))
	var unused []string
	for key := range catalogs()[ZhHans] {
		if exact[key] || exact[plural.ReplaceAllString(key, "")] {
			continue
		}
		if !slices.ContainsFunc(starts, func(p string) bool { return strings.HasPrefix(key, p) }) {
			unused = append(unused, key)
		}
	}
	slices.Sort(unused)
	for _, key := range unused {
		t.Errorf("%s is in the catalogs but no server code uses it; remove it from every language", key)
	}
	if len(exact) < 1000 {
		t.Fatalf("found only %d string literals under %s; is the walk looking in the right place?", len(exact), root)
	}
}

type constBindKind uint8

const (
	bindNonConst constBindKind = iota
	bindConst
	bindParam
	bindFunc
)

type constBinding struct {
	kind     constBindKind
	val      string
	paramIdx int
}

type constScope struct {
	parent   *constScope
	bindings map[string]constBinding
}

func newConstScope(parent *constScope) *constScope {
	return &constScope{parent: parent, bindings: map[string]constBinding{}}
}

func (s *constScope) set(name string, b constBinding) {
	if name == "" || name == "_" {
		return
	}
	s.bindings[name] = b
}

func (s *constScope) lookup(name string) (constBinding, bool) {
	for cur := s; cur != nil; cur = cur.parent {
		if b, ok := cur.bindings[name]; ok {
			return b, true
		}
	}
	return constBinding{}, false
}

// evalScoped returns e's constant string prefix in sc; whole reports that all of e is constant.
func evalScoped(e ast.Expr, sc *constScope) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		return stringLit(e)
	case *ast.Ident:
		if b, ok := sc.lookup(e.Name); ok && b.kind == bindConst {
			return b.val, true
		}
		return "", false
	case *ast.ParenExpr:
		return evalScoped(e.X, sc)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		x, whole := evalScoped(e.X, sc)
		if !whole {
			return x, false
		}
		y, whole := evalScoped(e.Y, sc)
		return x + y, whole
	}
	return "", false
}

func bindFieldList(sc *constScope, fl *ast.FieldList, kind constBindKind) {
	if fl == nil {
		return
	}
	idx := 0
	for _, field := range fl.List {
		if len(field.Names) == 0 {
			idx++
			continue
		}
		for _, name := range field.Names {
			sc.set(name.Name, constBinding{kind: kind, paramIdx: idx})
			idx++
		}
	}
}

// walkScoped walks n while maintaining Go lexical scopes for constants and shadowing bindings.
func walkScoped(n ast.Node, sc *constScope, visit func(ast.Node, *constScope)) {
	if n == nil {
		return
	}
	ast.Inspect(n, func(cur ast.Node) bool {
		if cur == nil {
			return false
		}
		switch node := cur.(type) {
		case *ast.FuncDecl:
			fnScope := newConstScope(sc)
			bindFieldList(fnScope, node.Recv, bindNonConst)
			bindFieldList(fnScope, node.Type.TypeParams, bindNonConst)
			bindFieldList(fnScope, node.Type.Params, bindParam)
			bindFieldList(fnScope, node.Type.Results, bindNonConst)
			visit(node, fnScope)
			if node.Body != nil {
				walkStmts(node.Body.List, fnScope, visit)
			}
			return false
		case *ast.FuncLit:
			litScope := newConstScope(sc)
			bindFieldList(litScope, node.Type.Params, bindNonConst)
			bindFieldList(litScope, node.Type.Results, bindNonConst)
			visit(node, litScope)
			if node.Body != nil {
				walkStmts(node.Body.List, litScope, visit)
			}
			return false
		case *ast.BlockStmt:
			blkScope := newConstScope(sc)
			walkStmts(node.List, blkScope, visit)
			return false
		case *ast.IfStmt:
			ifScope := newConstScope(sc)
			walkScoped(node.Init, ifScope, visit)
			walkScoped(node.Cond, ifScope, visit)
			walkScoped(node.Body, ifScope, visit)
			walkScoped(node.Else, ifScope, visit)
			return false
		case *ast.ForStmt:
			forScope := newConstScope(sc)
			walkScoped(node.Init, forScope, visit)
			walkScoped(node.Cond, forScope, visit)
			walkScoped(node.Post, forScope, visit)
			walkScoped(node.Body, forScope, visit)
			return false
		case *ast.RangeStmt:
			rangeScope := newConstScope(sc)
			walkScoped(node.X, rangeScope, visit)
			if node.Tok == token.DEFINE {
				if id, ok := node.Key.(*ast.Ident); ok {
					rangeScope.set(id.Name, constBinding{kind: bindNonConst})
				}
				if id, ok := node.Value.(*ast.Ident); ok {
					rangeScope.set(id.Name, constBinding{kind: bindNonConst})
				}
			} else {
				walkScoped(node.Key, rangeScope, visit)
				walkScoped(node.Value, rangeScope, visit)
			}
			walkScoped(node.Body, rangeScope, visit)
			return false
		case *ast.SwitchStmt:
			swScope := newConstScope(sc)
			walkScoped(node.Init, swScope, visit)
			walkScoped(node.Tag, swScope, visit)
			if node.Body != nil {
				for _, stmt := range node.Body.List {
					if cc, ok := stmt.(*ast.CaseClause); ok {
						for _, expr := range cc.List {
							walkScoped(expr, swScope, visit)
						}
						walkStmts(cc.Body, newConstScope(swScope), visit)
					}
				}
			}
			return false
		case *ast.TypeSwitchStmt:
			tsScope := newConstScope(sc)
			walkScoped(node.Init, tsScope, visit)
			walkScoped(node.Assign, tsScope, visit)
			if node.Body != nil {
				for _, stmt := range node.Body.List {
					if cc, ok := stmt.(*ast.CaseClause); ok {
						walkStmts(cc.Body, newConstScope(tsScope), visit)
					}
				}
			}
			return false
		case *ast.SelectStmt:
			if node.Body != nil {
				for _, stmt := range node.Body.List {
					if cc, ok := stmt.(*ast.CommClause); ok {
						ccScope := newConstScope(sc)
						walkScoped(cc.Comm, ccScope, visit)
						walkStmts(cc.Body, ccScope, visit)
					}
				}
			}
			return false
		case *ast.DeclStmt:
			if gd, ok := node.Decl.(*ast.GenDecl); ok {
				switch gd.Tok {
				case token.CONST:
					var lastVals []ast.Expr
					for _, spec := range gd.Specs {
						vs := spec.(*ast.ValueSpec)
						vals := vs.Values
						if len(vals) > 0 {
							lastVals = vals
						} else {
							vals = lastVals
						}
						for _, v := range vs.Values {
							walkScoped(v, sc, visit)
						}
						next := make([]constBinding, len(vs.Names))
						for i := range vs.Names {
							if i < len(vals) {
								if s, whole := evalScoped(vals[i], sc); whole {
									next[i] = constBinding{kind: bindConst, val: s}
									continue
								}
							}
							next[i] = constBinding{kind: bindNonConst}
						}
						for i, name := range vs.Names {
							sc.set(name.Name, next[i])
						}
					}
				case token.VAR:
					for _, spec := range gd.Specs {
						vs := spec.(*ast.ValueSpec)
						for _, v := range vs.Values {
							walkScoped(v, sc, visit)
						}
						for _, name := range vs.Names {
							sc.set(name.Name, constBinding{kind: bindNonConst})
						}
					}
				case token.TYPE:
					for _, spec := range gd.Specs {
						ts := spec.(*ast.TypeSpec)
						sc.set(ts.Name.Name, constBinding{kind: bindNonConst})
					}
				}
			}
			return false
		case *ast.AssignStmt:
			for _, rhs := range node.Rhs {
				walkScoped(rhs, sc, visit)
			}
			if node.Tok == token.DEFINE {
				for _, lhs := range node.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						sc.set(id.Name, constBinding{kind: bindNonConst})
					} else {
						walkScoped(lhs, sc, visit)
					}
				}
			} else {
				for _, lhs := range node.Lhs {
					walkScoped(lhs, sc, visit)
				}
			}
			return false
		}
		visit(cur, sc)
		return true
	})
}

func walkStmts(stmts []ast.Stmt, sc *constScope, visit func(ast.Node, *constScope)) {
	for _, stmt := range stmts {
		walkScoped(stmt, sc, visit)
	}
}

func buildPackageScopes(files []scannedFile) []*constScope {
	type pkgConstSpec struct {
		fileIdx int
		name    string
		expr    ast.Expr
	}
	var specs []pkgConstSpec
	for fi, fl := range files {
		for _, decl := range fl.f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			var lastVals []ast.Expr
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				vals := vs.Values
				if len(vals) > 0 {
					lastVals = vals
				} else {
					vals = lastVals
				}
				for i, name := range vs.Names {
					if name.Name == "_" {
						continue
					}
					var expr ast.Expr
					if i < len(vals) {
						expr = vals[i]
					}
					specs = append(specs, pkgConstSpec{fileIdx: fi, name: name.Name, expr: expr})
				}
			}
		}
	}

	pkgScope := newConstScope(nil)
	resolved := map[string]string{}
	ambiguous := map[string]bool{}
	for range len(specs) + 1 {
		progress := false
		for _, sp := range specs {
			if ambiguous[sp.name] || sp.expr == nil {
				continue
			}
			s, whole := evalScoped(sp.expr, pkgScope)
			if !whole {
				continue
			}
			if prev, seen := resolved[sp.name]; seen {
				if prev != s {
					ambiguous[sp.name] = true
					pkgScope.set(sp.name, constBinding{kind: bindNonConst})
					progress = true
				}
				continue
			}
			resolved[sp.name] = s
			pkgScope.set(sp.name, constBinding{kind: bindConst, val: s})
			progress = true
		}
		if !progress {
			break
		}
	}

	// Each file gets a thin child scope so file-local top-level vars/funcs/types or build-tag-specific
	// constants do not collide with package constants declared in another file.
	fileScopes := make([]*constScope, len(files))
	for fi, fl := range files {
		fs := newConstScope(pkgScope)
		var fileConsts []pkgConstSpec
		for _, decl := range fl.f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Recv == nil {
					fs.set(d.Name.Name, constBinding{kind: bindFunc})
				}
			case *ast.GenDecl:
				switch d.Tok {
				case token.VAR:
					for _, spec := range d.Specs {
						for _, name := range spec.(*ast.ValueSpec).Names {
							fs.set(name.Name, constBinding{kind: bindNonConst})
						}
					}
				case token.TYPE:
					for _, spec := range d.Specs {
						fs.set(spec.(*ast.TypeSpec).Name.Name, constBinding{kind: bindNonConst})
					}
				case token.CONST:
					var lastVals []ast.Expr
					for _, spec := range d.Specs {
						vs := spec.(*ast.ValueSpec)
						vals := vs.Values
						if len(vals) > 0 {
							lastVals = vals
						} else {
							vals = lastVals
						}
						for i, name := range vs.Names {
							if name.Name == "_" {
								continue
							}
							var expr ast.Expr
							if i < len(vals) {
								expr = vals[i]
							}
							fileConsts = append(fileConsts, pkgConstSpec{fileIdx: fi, name: name.Name, expr: expr})
						}
					}
				}
			}
		}
		// Resolve this file's own top-level constants in fs (handles build-tag-specific values and
		// non-string constants that would otherwise inherit a string const from another build-tagged file).
		fileResolved := map[string]bool{}
		for range len(fileConsts) + 1 {
			progress := false
			for _, sp := range fileConsts {
				if fileResolved[sp.name] || sp.expr == nil {
					continue
				}
				if s, whole := evalScoped(sp.expr, fs); whole {
					fs.set(sp.name, constBinding{kind: bindConst, val: s})
					fileResolved[sp.name] = true
					progress = true
				}
			}
			if !progress {
				break
			}
		}
		for _, sp := range fileConsts {
			if !fileResolved[sp.name] {
				fs.set(sp.name, constBinding{kind: bindNonConst})
			}
		}
		fileScopes[fi] = fs
	}
	return fileScopes
}

func scanUsedKeys(dirs map[string][]scannedFile) (exact, prefixes map[string]bool) {
	exact, prefixes = map[string]bool{}, map[string]bool{}
	addPrefix := func(s string) {
		if strings.Contains(s, ".") { // a namespace at least, so a short literal cannot cover a whole catalog
			prefixes[s] = true
		}
	}
	for _, files := range dirs {
		fileScopes := buildPackageScopes(files)
		// Wrappers: func f(..., name string, ...) whose body calls i18n.T(l, "prefix."+name, ...).
		type wrapper struct {
			prefix string
			arg    int
		}
		wrappers := map[string]wrapper{}
		for fi, fl := range files {
			if fl.pkg == "" {
				continue
			}
			for _, decl := range fl.f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv != nil || fn.Body == nil {
					continue
				}
				walkScoped(fn, fileScopes[fi], func(n ast.Node, sc *constScope) {
					call, ok := n.(*ast.CallExpr)
					if !ok || len(call.Args) < 2 {
						return
					}
					if sel, ok := call.Fun.(*ast.SelectorExpr); !ok || sel.Sel.Name != "T" || !isIdent(sel.X, fl.pkg) {
						return
					}
					bin, ok := call.Args[1].(*ast.BinaryExpr)
					if !ok || bin.Op != token.ADD {
						return
					}
					id, ok := bin.Y.(*ast.Ident)
					if !ok {
						return
					}
					if b, ok := sc.lookup(id.Name); ok && b.kind == bindParam {
						if p, whole := evalScoped(bin.X, sc); whole {
							wrappers[fn.Name.Name] = wrapper{p, b.paramIdx}
						}
					}
				})
			}
		}
		for fi, fl := range files {
			for _, decl := range fl.f.Decls {
				walkScoped(decl, fileScopes[fi], func(n ast.Node, sc *constScope) {
					switch n := n.(type) {
					case *ast.BasicLit:
						if s, ok := stringLit(n); ok {
							exact[s] = true
						}
					case *ast.BinaryExpr:
						if s, whole := evalScoped(n, sc); whole {
							exact[s] = true
						} else {
							addPrefix(s)
						}
					case *ast.CallExpr:
						switch fun := n.Fun.(type) {
						case *ast.Ident:
							if w, ok := wrappers[fun.Name]; ok && w.arg < len(n.Args) {
								// Only treat fun as the package wrapper when not shadowed by a local or non-func binding.
								if b, bound := sc.lookup(fun.Name); !bound || b.kind == bindFunc {
									if s, whole := evalScoped(n.Args[w.arg], sc); whole {
										exact[w.prefix+s] = true
									}
								}
							}
							// The catalog template filters of this package translate every key they accept.
							if fun.Name == "makeCatalogTemplates" && fl.f.Name.Name == "i18n" {
								ast.Inspect(n, func(m ast.Node) bool {
									if lit, ok := m.(*ast.BasicLit); ok {
										if s, ok := stringLit(lit); ok {
											addPrefix(s)
										}
									}
									return true
								})
							}
						case *ast.SelectorExpr:
							if isIdent(fun.X, "fmt") && fun.Sel.Name == "Sprintf" && len(n.Args) > 0 {
								if s, _ := evalScoped(n.Args[0], sc); strings.Contains(s, "%") {
									addPrefix(s[:strings.Index(s, "%")])
								}
							}
						}
					}
				})
			}
		}
	}
	return exact, prefixes
}

func scanSyntheticPackages(t *testing.T, pkgs map[string]map[string]string) (exact, prefixes map[string]bool) {
	t.Helper()
	dirs := map[string][]scannedFile{}
	for dir, files := range pkgs {
		for name, src := range files {
			f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatalf("parse %s/%s: %v", dir, name, err)
			}
			dirs[dir] = append(dirs[dir], scannedFile{f, importName(f)})
		}
	}
	return scanUsedKeys(dirs)
}

func TestScanUsedKeysScope(t *testing.T) {
	t.Run("unrelated_function_local_const_does_not_leak_to_other_function", func(t *testing.T) {
		exact, prefixes := scanSyntheticPackages(t, map[string]map[string]string{
			"assistant": {
				"modules.go": `package assistant
func keepSavedPoolsOn() string {
	const id = "execution-pools"
	return id
}
`,
				"setup_suggest.go": `package assistant
import "github.com/nwverse/persona/server/internal/i18n"
func setupWord(l i18n.Lang, id string) string {
	return i18n.T(l, "assistant-setup_suggest."+id)
}
`,
			},
		})
		if !prefixes["assistant-setup_suggest."] {
			t.Errorf("expected prefix %q, got prefixes=%v exact=%v", "assistant-setup_suggest.", prefixes, exact)
		}
		if exact["assistant-setup_suggest.execution-pools"] {
			t.Errorf("unrelated local const leaked into exact key %q", "assistant-setup_suggest.execution-pools")
		}
	})

	t.Run("parameter_receiver_result_and_locals_shadow_package_const", func(t *testing.T) {
		exact, prefixes := scanSyntheticPackages(t, map[string]map[string]string{
			"demo": {
				"a.go": `package demo
import "github.com/nwverse/persona/server/internal/i18n"
const key = "real"
type recvStr string
func (key recvStr) byReceiver(l i18n.Lang) string {
	return i18n.T(l, "recv."+string(key))
}
func (key recvStr) byReceiverConcat(l i18n.Lang) string {
	return i18n.T(l, "recvcat."+key)
}
func byParam(l i18n.Lang, key string) string {
	return i18n.T(l, "param."+key)
}
func byResult(l i18n.Lang) (key string) {
	return i18n.T(l, "result."+key)
}
func byShortDecl(l i18n.Lang, v string) string {
	key := v
	return i18n.T(l, "short."+key)
}
func byVarDecl(l i18n.Lang, v string) string {
	var key = v
	return i18n.T(l, "var."+key)
}
func byRange(l i18n.Lang, items []string) {
	for _, key := range items {
		_ = i18n.T(l, "range."+key)
	}
}
func byTypeSwitch(l i18n.Lang, x any) {
	switch key := x.(type) {
	case string:
		_ = i18n.T(l, "typesw."+key)
	}
}
func bySelect(l i18n.Lang, ch <-chan string) {
	select {
	case key := <-ch:
		_ = i18n.T(l, "select."+key)
	}
}
func byClosure(l i18n.Lang) {
	fn := func(key string) string { return i18n.T(l, "closure."+key) }
	_ = fn("x")
}
`,
			},
		})
		for _, ns := range []string{"recv.", "recvcat.", "param.", "result.", "short.", "var.", "range.", "typesw.", "select.", "closure."} {
			if !prefixes[ns] {
				t.Errorf("expected prefix %q when %q is shadowed", ns, "key")
			}
			if exact[ns+"real"] {
				t.Errorf("shadowed identifier falsely resolved to package const as exact key %q", ns+"real")
			}
		}
	})

	t.Run("function_local_const_applies_only_in_own_function", func(t *testing.T) {
		exact, prefixes := scanSyntheticPackages(t, map[string]map[string]string{
			"demo": {
				"a.go": `package demo
import "github.com/nwverse/persona/server/internal/i18n"
func ownA(l i18n.Lang) string {
	const sub = "first"
	return i18n.T(l, "ownA."+sub)
}
func ownB(l i18n.Lang) string {
	const sub = "second"
	return i18n.T(l, "ownB."+sub)
}
func other(l i18n.Lang, sub string) string {
	return i18n.T(l, "other."+sub)
}
`,
			},
		})
		for _, want := range []string{"ownA.first", "ownB.second"} {
			if !exact[want] {
				t.Errorf("expected own local const to resolve to exact key %q", want)
			}
		}
		if !prefixes["other."] {
			t.Errorf("expected prefix %q in other function", "other.")
		}
		for _, leaked := range []string{"other.first", "other.second", "ownA.second", "ownB.first"} {
			if exact[leaked] {
				t.Errorf("local const leaked across functions as %q", leaked)
			}
		}
	})

	t.Run("block_scope_and_rhs_before_lhs", func(t *testing.T) {
		exact, prefixes := scanSyntheticPackages(t, map[string]map[string]string{
			"demo": {
				"a.go": `package demo
import "github.com/nwverse/persona/server/internal/i18n"
const tag = "pkg"
func blocks(l i18n.Lang, dyn string) {
	_ = i18n.T(l, "before."+tag)
	if tag := dyn; tag != "" {
		_ = i18n.T(l, "inif."+tag)
	}
	_ = i18n.T(l, "afterif."+tag)
	tag := "rhs." + tag
	_ = i18n.T(l, "afterdef."+tag)
}
`,
			},
		})
		for _, want := range []string{"before.pkg", "afterif.pkg", "rhs.pkg"} {
			if !exact[want] {
				t.Errorf("expected exact key %q, got exact=%v", want, exact)
			}
		}
		for _, ns := range []string{"inif.", "afterdef."} {
			if !prefixes[ns] {
				t.Errorf("expected prefix %q", ns)
			}
			if exact[ns+"pkg"] {
				t.Errorf("block-shadowed const leaked as %q", ns+"pkg")
			}
		}
	})

	t.Run("package_const_used_across_files", func(t *testing.T) {
		exact, _ := scanSyntheticPackages(t, map[string]map[string]string{
			"demo": {
				"consts.go": `package demo
const sharedPrefix = "cross."
const sharedKey = sharedPrefix + "exact"
`,
				"use.go": `package demo
import "github.com/nwverse/persona/server/internal/i18n"
func use(l i18n.Lang) {
	_ = i18n.T(l, sharedPrefix+"from_other")
	_ = i18n.T(l, sharedKey)
}
`,
			},
		})
		for _, want := range []string{"cross.from_other", "cross.exact"} {
			if !exact[want] {
				t.Errorf("expected cross-file package const to resolve %q, got exact=%v", want, exact)
			}
		}
	})

	t.Run("wrapper_and_sprintf_respect_scope", func(t *testing.T) {
		exact, prefixes := scanSyntheticPackages(t, map[string]map[string]string{
			"demo": {
				"a.go": `package demo
import (
	"fmt"
	"github.com/nwverse/persona/server/internal/i18n"
)
const suffix = "pkg"
func wrap(l i18n.Lang, name string) string {
	return i18n.T(l, "wrap."+name)
}
func callShadowed(l i18n.Lang, suffix string) {
	_ = wrap(l, suffix)
	_ = fmt.Sprintf("fmt."+suffix+"%s", "x")
}
func callLocalConst(l i18n.Lang) {
	const local = "ok"
	_ = wrap(l, local)
}
func callShadowedWrapper(l i18n.Lang) {
	wrap := func(_ i18n.Lang, s string) string { return s }
	_ = wrap(l, "shadowed_fn")
}
`,
				"b.go": `package demo
import "github.com/nwverse/persona/server/internal/i18n"
func callCrossFile(l i18n.Lang) {
	_ = wrap(l, "from_other_file")
}
`,
			},
		})
		if exact["wrap.pkg"] {
			t.Errorf("shadowed arg in wrapper call falsely resolved to %q", "wrap.pkg")
		}
		if exact["wrap.shadowed_fn"] {
			t.Errorf("locally shadowed wrapper falsely resolved to %q", "wrap.shadowed_fn")
		}
		for _, want := range []string{"wrap.ok", "wrap.from_other_file"} {
			if !exact[want] {
				t.Errorf("wrapper call did not resolve to %q", want)
			}
		}
		if !prefixes["fmt."] {
			t.Errorf("expected prefix %q from shadowed Sprintf format", "fmt.")
		}
		if prefixes["fmt.pkg"] {
			t.Errorf("shadowed identifier in Sprintf format falsely resolved to prefix %q", "fmt.pkg")
		}
	})
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

// importName is the name f uses for this package, "" when f does not import it.
func importName(f *ast.File) string {
	for _, imp := range f.Imports {
		p, _ := strconv.Unquote(imp.Path.Value)
		if !strings.HasSuffix(p, "/internal/i18n") {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return "i18n"
	}
	return ""
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(lit.Value)
	return s, err == nil
}

// argsLit is the names an <pkg>.Args{...} literal sets; false when e is something else or a name is not a literal.
func argsLit(e ast.Expr, pkg string) (map[string]bool, bool) {
	lit, ok := e.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	sel, ok := lit.Type.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Args" {
		return nil, false
	}
	if id, ok := sel.X.(*ast.Ident); !ok || id.Name != pkg {
		return nil, false
	}
	out := map[string]bool{}
	for _, el := range lit.Elts {
		kv, ok := el.(*ast.KeyValueExpr)
		if !ok {
			return nil, false
		}
		name, ok := stringLit(kv.Key)
		if !ok {
			return nil, false
		}
		out[name] = true
	}
	return out, true
}

// Every directory under locales is a language (docs/protocol/i18n.md "Adding a language"): it has a _meta.json with its own name and
// the language subtags it is picked for, no subtag is claimed twice, and the source and fallback languages exist.
func TestLanguagesAreTheDirectories(t *testing.T) {
	entries, err := fs.ReadDir(files, "locales")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []Lang
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, Lang(e.Name()))
		}
	}
	got := slices.Clone(Langs)
	slices.Sort(got)
	slices.Sort(dirs)
	if !slices.Equal(got, dirs) {
		t.Fatalf("Langs %v, directories %v", got, dirs)
	}
	if Langs[0] != Default || Langs[1] != Fallback {
		t.Errorf("Langs %v should start with %s, %s", Langs, Default, Fallback)
	}
	claimed := map[string]Lang{}
	for _, l := range Langs {
		m := metas[l]
		if strings.TrimSpace(m.Name) == "" || len(m.Matches) == 0 {
			t.Errorf("%s/_meta.json needs a name and matches: %+v", l, m)
		}
		own, _, _ := strings.Cut(strings.ToLower(string(l)), "-")
		if !slices.Contains(m.Matches, own) {
			t.Errorf("%s/_meta.json matches %v, not its own subtag %q", l, m.Matches, own)
		}
		for _, sub := range m.Matches {
			if prev, ok := claimed[sub]; ok {
				t.Errorf("%q is matched by both %s and %s", sub, prev, l)
			}
			claimed[sub] = l
		}
	}
	if Ja.Name() != "日本語" || En.Name() != "English" || Lang("xx").Name() != ZhHans.Name() {
		t.Errorf("names: %q %q %q", Ja.Name(), En.Name(), Lang("xx").Name())
	}
}

func TestPluralForms(t *testing.T) {
	for _, c := range []struct {
		l    Lang
		n    int64
		want string
	}{{En, 1, "one"}, {En, 2, "other"}, {En, 0, "other"}, {Ja, 1, "other"}, {ZhHans, 1, "other"}, {"fr", 0, "one"}, {"ru", 3, "few"}} {
		if got := pluralForm(c.l, c.n); got != c.want {
			t.Errorf("pluralForm(%s, %d) = %s, want %s", c.l, c.n, got, c.want)
		}
	}
}
