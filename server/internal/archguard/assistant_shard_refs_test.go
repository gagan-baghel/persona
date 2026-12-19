package archguard

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

// A shard build of the assistant root package compiles its source files, its untagged test files and the test files
// of one cluster (assistant_shard_test.go). A test file that names a helper only another cluster's test files declare
// still compiles in the default build, which CI runs, and fails to compile in every shard without that cluster: the
// shards broke within hours of the tags landing (#22704). Compiling the fourteen shards in CI would cost about 30 s
// and 10 GiB each, so TestAssistantShardRefs reads the references from the source, with go/parser and no type
// checking. A test file references
//
//   - every identifier go/parser leaves unresolved in it: the parser resolves the file's own top-level declarations
//     and every local scope (parameters, results, receivers, type parameters, := and var in function bodies, range
//     and type-switch variables), and never the name after a selector's dot or a composite literal's key;
//   - an identifier key of a composite literal that the parser did not resolve either: always when the literal's type
//     is spelled out as a map or array type (map[K]V{k: v}), and otherwise (a named or generic map type, an inner
//     literal whose type is left out) when the name is unexported and no struct of the package has a field of that
//     name, since only then can it not be a struct field's key;
//   - the unexported name after a selector's dot (x.name), read as a field or method: another package's unexported
//     names cannot be selected, so the package itself declares it.
//
// A file untagged, or tagged for cluster X, may not reference a package-level name (function, type, variable,
// constant) or an unexported field or method that only test files of clusters other than X declare. A name a source
// file or an untagged test file also declares is compiled by every shard. An unexported field or method counts as
// declared in every file that declares a field or method of that name, on whatever type, and a key that may be a
// field's is not read: these two shortcuts can make the check miss a use, never report one that compiles.

const (
	assistantShardRefsDoc  = `see docs/operations/testing.md "Shard tags for the assistant root package's tests"`
	assistantShardRefsGood = "server/internal/assistant/testkit_todo_test.go"
)

func TestAssistantShardRefs(t *testing.T) {
	if _, err := os.Stat(filepath.Join(serverDir, "..", filepath.FromSlash(assistantShardRefsGood))); err != nil {
		t.Errorf("assistant-shard-refs's GOOD path %s does not exist: point it at another testkit file", assistantShardRefsGood)
	}
	names, err := filepath.Glob(filepath.Join("..", "assistant", "*.go"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no files in internal/assistant: %v", err)
	}
	files := map[string]string{}
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(n)] = string(b)
	}
	for _, p := range assistantShardRefProblems(files) {
		t.Error(p)
	}
}

// shardRefFile is what one file of the root package declares and, for a test file, references.
type shardRefFile struct {
	name    string
	pkg     string // its package clause: names resolve only within one package (assistant, or assistant_test)
	cluster string // a tagged test file's shard cluster; "" for an untagged test file and a source file
	test    bool
	decls   []string      // package-level functions, types, variables and constants
	members []string      // unexported names of struct fields, interface methods and methods, each once
	fields  []string      // the struct fields among members; an embedded field is named for its type
	uses    []shardRefUse // a test file's references, each name and kind once, at its first line
}

// shardRefKind is what a test file's identifier names.
type shardRefKind int

const (
	shardRefName   shardRefKind = iota // a package-level name: unresolved, or the key of a map or array literal
	shardRefKey                        // a package-level name, unless a struct field of that name may be what it keys
	shardRefMember                     // a field or method: the unexported name after a selector's dot
)

type shardRefUse struct {
	name string
	kind shardRefKind
	line int
}

// assistantShardRefProblems checks the root package's files, by base name: no test file references a name that only
// test files of clusters other than its own declare. A file that does not parse is skipped: the default build fails
// on it.
func assistantShardRefProblems(files map[string]string) []string {
	names := slices.Sorted(maps.Keys(files))
	fset := token.NewFileSet()
	read := make([]*shardRefFile, len(names))
	next := make(chan int)
	var wg sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		wg.Go(func() {
			for i := range next {
				read[i] = readShardRefFile(fset, names[i], files[names[i]])
			}
		})
	}
	for i := range names {
		next <- i
	}
	close(next)
	wg.Wait()

	type ref struct {
		pkg, name string
		member    bool
	}
	declaredIn := map[ref][]*shardRefFile{}
	field := map[ref]bool{} // the package has an unexported struct field of that name
	for _, f := range read {
		if f == nil {
			continue
		}
		for _, n := range f.decls {
			declaredIn[ref{f.pkg, n, false}] = append(declaredIn[ref{f.pkg, n, false}], f)
		}
		for _, n := range f.members {
			declaredIn[ref{f.pkg, n, true}] = append(declaredIn[ref{f.pkg, n, true}], f)
		}
		for _, n := range f.fields {
			field[ref{f.pkg, n, true}] = true
		}
	}
	type problem struct {
		use      shardRefUse // of kind shardRefName or shardRefMember
		in       []*shardRefFile
		clusters []string // in's clusters, each once
	}
	var out []string
	for _, f := range read {
		if f == nil || !f.test {
			continue
		}
		var ps []problem
		at := map[ref]int{} // a problem's index in ps
		for _, u := range f.uses {
			if u.kind == shardRefKey {
				if token.IsExported(u.name) || field[ref{f.pkg, u.name, true}] {
					continue // it may key a struct field, of another package's struct if exported
				}
				u.kind = shardRefName
			}
			r := ref{f.pkg, u.name, u.kind == shardRefMember}
			if i, ok := at[r]; ok {
				ps[i].use.line = min(ps[i].use.line, u.line)
				continue
			}
			in := declaredIn[r]
			if len(in) == 0 || slices.ContainsFunc(in, func(d *shardRefFile) bool {
				return d.cluster == "" || d.cluster == f.cluster
			}) {
				continue
			}
			p := problem{use: u, in: in}
			for _, d := range in {
				if !slices.Contains(p.clusters, d.cluster) {
					p.clusters = append(p.clusters, d.cluster)
				}
			}
			at[r] = len(ps)
			ps = append(ps, p)
		}
		// Tagging the file for a cluster fixes its every problem only when each name is declared in that cluster.
		var every []string
		for i, p := range ps {
			if i == 0 {
				every = p.clusters
				continue
			}
			every = slices.DeleteFunc(slices.Clone(every), func(c string) bool { return !slices.Contains(p.clusters, c) })
		}
		retag := ""
		if f.cluster == "" && len(every) == 1 && !strings.HasPrefix(f.name, "testkit_") {
			retag = every[0]
		}
		slices.SortFunc(ps, func(a, b problem) int {
			return cmp.Or(a.use.line-b.use.line, strings.Compare(a.use.name, b.use.name), int(a.use.kind-b.use.kind))
		})
		for _, p := range ps {
			out = append(out, shardRefMessage(f, p.use, p.in, p.clusters, retag))
		}
	}
	return out
}

// readShardRefFile parses one file: with go/parser's object resolution for a test file, whose references are read.
func readShardRefFile(fset *token.FileSet, name, src string) *shardRefFile {
	test := strings.HasSuffix(name, "_test.go")
	mode := parser.SkipObjectResolution
	if test {
		mode = 0
	}
	af, err := parser.ParseFile(fset, name, src, mode)
	if err != nil {
		return nil
	}
	f := &shardRefFile{name: name, pkg: af.Name.Name, test: test}
	if test {
		f.cluster = assistantShardClusterOf(src)
	}
	for _, d := range af.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil && d.Name.Name != "init" {
				f.decls = append(f.decls, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, sp := range d.Specs {
				switch sp := sp.(type) {
				case *ast.TypeSpec:
					f.decls = append(f.decls, sp.Name.Name)
				case *ast.ValueSpec:
					for _, n := range sp.Names {
						if n.Name != "_" {
							f.decls = append(f.decls, n.Name)
						}
					}
				}
			}
		}
	}
	members, fields := map[string]bool{}, map[string]bool{}
	member := func(name string, isField bool) {
		if name != "" && name != "_" && !token.IsExported(name) {
			members[name] = true
			fields[name] = fields[name] || isField
		}
	}
	at := map[shardRefUse]int{} // a use without its line: its index in f.uses
	use := func(id *ast.Ident, kind shardRefKind) {
		u, line := shardRefUse{name: id.Name, kind: kind}, fset.Position(id.Pos()).Line
		if i, ok := at[u]; ok {
			f.uses[i].line = min(f.uses[i].line, line)
			return
		}
		at[u] = len(f.uses)
		u.line = line
		f.uses = append(f.uses, u)
	}
	ast.Inspect(af, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.BlockStmt:
			return test // a type declared in a source function's body is not a test's to select from
		case *ast.FuncDecl:
			if n.Recv != nil {
				member(n.Name.Name, false)
			}
		case *ast.StructType:
			for _, field := range n.Fields.List {
				if len(field.Names) == 0 {
					member(receiverTypeName(field.Type), true) // an embedded field is named for its type
				}
				for _, id := range field.Names {
					member(id.Name, true)
				}
			}
		case *ast.InterfaceType:
			for _, m := range n.Methods.List {
				for _, id := range m.Names {
					member(id.Name, false)
				}
			}
		case *ast.SelectorExpr:
			if test && !n.Sel.IsExported() {
				use(n.Sel, shardRefMember)
			}
		case *ast.CompositeLit:
			if !test {
				break
			}
			kind := shardRefKey
			switch n.Type.(type) {
			case *ast.MapType, *ast.ArrayType:
				kind = shardRefName
			}
			for _, e := range n.Elts {
				if kv, ok := e.(*ast.KeyValueExpr); ok {
					if id, ok := kv.Key.(*ast.Ident); ok && id.Obj == nil {
						use(id, kind)
					}
				}
			}
		}
		return true
	})
	if test {
		for _, id := range af.Unresolved {
			use(id, shardRefName)
		}
	}
	f.members = slices.Sorted(maps.Keys(members))
	for _, n := range f.members {
		if fields[n] {
			f.fields = append(f.fields, n)
		}
	}
	return f
}

// assistantShardClusterOf is the cluster a test file's shard clause names, alone or after `<constraint> &&`, or ""
// for a file without one. TestAssistantShardTags, not this, refuses an unknown cluster or a clause with extra tags:
// the cluster such a file names is still the only shard that compiles it.
func assistantShardClusterOf(src string) string {
	build := ""
	for rest := src; rest != ""; {
		var l string
		l, rest, _ = strings.Cut(rest, "\n")
		if strings.HasPrefix(l, "package ") {
			break
		}
		if strings.HasPrefix(l, "//go:build ") {
			build = strings.TrimPrefix(l, "//go:build ")
		}
	}
	if m := shardClauseRE.FindStringSubmatch(build); m != nil {
		return m[1]
	}
	if m := shardCombinedRE.FindStringSubmatch(build); m != nil {
		return m[1]
	}
	return ""
}

// shardRefMessage reports one problem of f. retag is the cluster that every problem of f is declared in, when f is
// untagged and may be that cluster's test, else "".
func shardRefMessage(f *shardRefFile, u shardRefUse, in []*shardRefFile, clusters []string, retag string) string {
	where := make([]string, len(in))
	for i, d := range in {
		where[i] = d.name
	}
	what, decl := u.name, u.name
	if u.kind == shardRefMember {
		what, decl = "."+u.name+", a field or method", "the field or method "+u.name
	}
	broken := "every shard but " + strings.Join(clusters, ", ")
	if f.cluster != "" {
		broken = "the " + f.cluster + " shard"
	}
	fix := "move " + decl + " into testkit_" + clusters[0] + "_test.go, which every shard compiles"
	if retag != "" {
		fix += ", or tag " + f.name + " `//go:build !assistant_shard || assistant_" + retag + "` if it is a " + retag +
			" test"
	}
	return fmt.Sprintf("RULE assistant-shard-refs internal/assistant/%s:%d uses %s, declared only in %s test files (%s). "+
		"WHY a shard build compiles the source files, the untagged test files and its own cluster's test files, so %s "+
		"fails to compile %s. FIX %s. GOOD %s. %s", f.name, u.line, what, strings.Join(clusters, ", "),
		strings.Join(where, ", "), broken, f.name, fix, assistantShardRefsGood, assistantShardRefsDoc)
}

func TestAssistantShardRefsPlanted(t *testing.T) {
	const todo, fleet = "//go:build !assistant_shard || assistant_todo\n\npackage assistant\n",
		"//go:build !assistant_shard || assistant_fleet\n\npackage assistant\n"
	files := map[string]string{
		"service.go": "package assistant\n\ntype Service struct{ store int }\n\nfunc (s *Service) reload() {}\n\n" +
			"func sourceHelper() {}\n",
		"fake_test.go": "package assistant\n\ntype memStore struct{}\n\nfunc newMemStore() *memStore { return nil }\n",
		"todo_store_test.go": todo + `
type todoEnv struct{ seeded bool }

var todoFixture, todoOrder = 1, 2

const (
	todoKind  = "todo"
	todoLabel = "label"
	todoLimit = 3
)

func newTodoEnv() *todoEnv { return &todoEnv{seeded: true} }

func (s *Service) seedTodos() {}

func (e *todoEnv) close() {}

func (e *todoEnv) reload() {}
`,
		// a name an untagged file declares too, where the build constraints keep the two apart
		"home_unix_test.go":  "//go:build unix\n\npackage assistant\n\nfunc tempHome() string { return \"\" }\n",
		"home_other_test.go": "//go:build !unix && (!assistant_shard || assistant_todo)\n\npackage assistant\n\nfunc tempHome() string { return \"\" }\n",
		"inbox_route_test.go": `package assistant

func TestInboxRoute(t *testing.T) {
	env := newTodoEnv()
	var held *todoEnv = env
	n := todoFixture
	kinds := map[string]int{todoKind: n}
	s := &Service{store: len(kinds)}
	s.seedTodos()
	s.reload()
	held.Seed()
	_ = tempHome() + sourceHelper()
	_ = newMemStore()
}
`,
		// every local that shadows a todo helper, a selector and a struct literal key named like one, and a field
		// named like a todo method
		"inbox_shadow_test.go": `package assistant

type shadowOpts struct {
	todoKind    string
	newTodoEnv  func()
	close       func()
}

func shadowResults(todoFixture int) (newTodoEnv string) { return "" }

func (todoEnv *Service) shadowRecv() { _ = todoEnv }

func shadowTypeParam[todoEnv any](v todoEnv) {}

func TestInboxShadow(t *testing.T) {
	todoKind := "local"
	var todoFixture = 2
	for newTodoEnv := range 3 { _ = newTodoEnv }
	o := shadowOpts{todoKind: todoKind + string(rune(todoFixture))}
	o.newTodoEnv()
	o.close()
	func(todoEnv int) { _ = todoEnv }(1)
}
`,
		// keys of literals whose map type is not spelled out, a key that may be a field's, and a name's first line
		// when a map key on a later line names it too
		"inbox_keys_test.go": `package assistant

type labels map[string]int

func TestInboxKeys(t *testing.T) {
	order := todoOrder
	_ = labels{todoLabel: order}
	_ = map[int]int{todoOrder: 1}
	_ = map[string]map[int]bool{"a": {todoLimit: true}}
	_ = []shadowOpts{{todoKind: "a"}}
}
`,
		// an untagged file using helpers of two clusters: tagging it for either one leaves the other's use broken
		"tool_golden_test.go":   "package assistant\n\nfunc TestToolGolden(t *testing.T) { _ = newTodoEnv(); _ = fleetHelper() }\n",
		"testkit_inbox_test.go": "package assistant\n\nfunc inboxSeed() int { return todoFixture }\n",
		"fleet_run_test.go": fleet + `
func TestFleetRun(t *testing.T) {
	_ = newTodoEnv()
	_ = fleetHelper() + tempHome()
	_ = newMemStore()
}
`,
		"fleet_helpers_test.go": fleet + "\nfunc fleetHelper() string { return \"\" }\n",
		"todo_unix_test.go": "//go:build unix && (!assistant_shard || assistant_todo)\n\npackage assistant\n\n" +
			"func TestTodoUnix(t *testing.T) { newTodoEnv().close(); _ = todoKind }\n",
	}
	const inTodo, inFleet = "declared only in todo test files (todo_store_test.go)",
		"declared only in fleet test files (fleet_helpers_test.go)"
	want := []struct {
		at, cluster, broken string // broken: the shards the message says fail to compile the file
		retag               bool
	}{
		{"inbox_route_test.go:4 uses newTodoEnv, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_route_test.go:5 uses todoEnv, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_route_test.go:6 uses todoFixture, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_route_test.go:7 uses todoKind, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_route_test.go:9 uses .seedTodos, a field or method, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_keys_test.go:6 uses todoOrder, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_keys_test.go:7 uses todoLabel, " + inTodo, "todo", "every shard but todo", true},
		{"inbox_keys_test.go:9 uses todoLimit, " + inTodo, "todo", "every shard but todo", true},
		{"tool_golden_test.go:3 uses fleetHelper, " + inFleet, "fleet", "every shard but fleet", false},
		{"tool_golden_test.go:3 uses newTodoEnv, " + inTodo, "todo", "every shard but todo", false},
		{"testkit_inbox_test.go:3 uses todoFixture, " + inTodo, "todo", "every shard but todo", false},
		{"fleet_run_test.go:6 uses newTodoEnv, " + inTodo, "todo", "the fleet shard", false},
	}
	got := assistantShardRefProblems(files)
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for _, w := range want {
		i := slices.IndexFunc(got, func(g string) bool {
			return strings.HasPrefix(g, "RULE assistant-shard-refs internal/assistant/"+w.at+". WHY ")
		})
		if i < 0 {
			t.Errorf("missing problem %q in:\n%s", w.at, strings.Join(got, "\n"))
			continue
		}
		g, file := got[i], w.at[:strings.Index(w.at, ":")]
		if !strings.Contains(g, " so "+w.broken+" fails to compile "+file+". FIX move ") ||
			!strings.Contains(g, " into testkit_"+w.cluster+"_test.go, which every shard compiles") ||
			strings.Contains(g, ", or tag ") != w.retag ||
			w.retag && !strings.Contains(g, ", or tag "+file+" `//go:build !assistant_shard || assistant_"+w.cluster+
				"` if it is a "+w.cluster+" test. ") ||
			!strings.HasSuffix(g, ". GOOD "+assistantShardRefsGood+". "+assistantShardRefsDoc) {
			t.Errorf("message without its WHY, FIX, GOOD and doc: %s", g)
		}
	}
}
