package archguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// The assistant root package's tests carry opt-in shard tags while the package is being split (#22546, #22704,
// docs/operations/testing.md "Shard tags for the assistant root package's tests"): a test file of one of these
// clusters starts with `//go:build !assistant_shard || assistant_<cluster>`, so a default build compiles every
// file and `-tags assistant_shard,assistant_<cluster>` compiles the untagged files and that cluster's tests only.
// Helpers that tests outside a cluster also use live in testkit_*_test.go files, which every shard compiles: they
// carry no shard tag and hold no Test, Benchmark, Fuzz or Example function. Drop a cluster here only together with
// its tags.
var assistantShardClusters = []string{
	"todo", "fleet", "inbox", "task", "supervise", "conversation", // #22546
	"models", "schedule", "channels_ext", "approvals_asks", "cards_views", "repo_pr", "launcher", "tools_prompts", // #22704
}

var (
	shardTagRE      = regexp.MustCompile(`\bassistant_[A-Za-z0-9_]+\b`)
	shardClauseRE   = regexp.MustCompile(`^!assistant_shard \|\| assistant_([a-z_]+)$`)
	shardCombinedRE = regexp.MustCompile(`^.+ && \(!assistant_shard \|\| assistant_([a-z_]+)\)$`)
	testFuncNameRE  = regexp.MustCompile(`^(Test|Benchmark|Fuzz|Example)([A-Z0-9_]|$)`)
)

func TestAssistantShardTags(t *testing.T) {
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
	for _, p := range assistantShardProblems(files) {
		t.Error(p)
	}
}

// assistantShardProblems checks the root package's files, by base name: shard tags only on test files, only the
// known clusters, only in the `!assistant_shard || assistant_<cluster>` clause (alone or after another
// constraint), testkit files untagged and free of test functions, and no exported method in a tagged file on a
// type that file's cluster does not declare.
func assistantShardProblems(files map[string]string) []string {
	var out []string
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	fset := token.NewFileSet()
	clusterOf := map[string]string{}      // tagged test file -> its shard cluster
	parsed := map[string]*ast.File{}      // every file that parses
	typeClusters := map[string][]string{} // type name -> cluster of each file declaring it ("" untagged or source)
	for _, name := range names {
		src := files[name]
		isTest := strings.HasSuffix(name, "_test.go")
		build := ""
		for _, l := range strings.Split(src, "\n") {
			if strings.HasPrefix(l, "package ") {
				break
			}
			if strings.HasPrefix(l, "//go:build ") {
				build = strings.TrimPrefix(l, "//go:build ")
			}
		}
		if tags := shardTagRE.FindAllString(build, -1); len(tags) > 0 {
			cluster := ""
			if m := shardClauseRE.FindStringSubmatch(build); m != nil {
				cluster = m[1]
			} else if m := shardCombinedRE.FindStringSubmatch(build); m != nil {
				cluster = m[1]
			}
			switch {
			case !isTest:
				out = append(out, "internal/assistant/"+name+": shard tags are for test files only")
			case cluster == "" || len(tags) != 2:
				out = append(out, "internal/assistant/"+name+": the shard constraint must be `!assistant_shard || assistant_<cluster>`, "+
					"alone or as `<constraint> && (!assistant_shard || assistant_<cluster>)`, not "+build)
			case !slices.Contains(assistantShardClusters, cluster):
				out = append(out, "internal/assistant/"+name+": unknown shard cluster "+cluster+" (known: "+
					strings.Join(assistantShardClusters, ", ")+")")
			default:
				clusterOf[name] = cluster
			}
			if strings.HasPrefix(name, "testkit_") {
				out = append(out, "internal/assistant/"+name+": a testkit file carries no shard tag; every shard compiles it")
			}
		}
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			if isTest && strings.HasPrefix(name, "testkit_") {
				out = append(out, "internal/assistant/"+name+": "+err.Error())
			}
			continue
		}
		parsed[name] = f
		for _, d := range f.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.TYPE {
				for _, sp := range g.Specs {
					tn := sp.(*ast.TypeSpec).Name.Name
					typeClusters[tn] = append(typeClusters[tn], clusterOf[name])
				}
			}
		}
		if !isTest || !strings.HasPrefix(name, "testkit_") {
			continue
		}
		for _, d := range f.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && testFuncNameRE.MatchString(fd.Name.Name) {
				out = append(out, "internal/assistant/"+name+": "+fd.Name.Name+" in a testkit file; testkit files hold helpers only, "+
					"put the test in a test file of its cluster")
			}
		}
	}
	// An exported method changes its type's method set, which the code reads at run time: persistedPlacementAudit
	// type-asserts the store to placementAuditStore. Declared in a tagged file on a type every shard compiles
	// (memStore in fake_test.go, a source type, another cluster's type), it is missing from the other shards, which
	// then compile and take another branch.
	for _, name := range names {
		cluster, f := clusterOf[name], parsed[name]
		if cluster == "" || f == nil {
			continue
		}
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || !fd.Name.IsExported() {
				continue
			}
			recv := receiverTypeName(fd.Recv.List[0].Type)
			if recv == "" || slices.Contains(typeClusters[recv], cluster) {
				continue
			}
			out = append(out, "internal/assistant/"+name+": exported method "+recv+"."+fd.Name.Name+" on a type no "+cluster+
				" test file declares: other shards compile "+recv+" without it and a run-time type assertion takes another "+
				"branch there; move the method to a testkit file")
		}
	}
	return out
}

// receiverTypeName is T for a receiver of type T, *T, T[P] or *T[P].
func receiverTypeName(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.StarExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		case *ast.Ident:
			return x.Name
		default:
			return ""
		}
	}
}

func TestAssistantShardTagsPlanted(t *testing.T) {
	const tagged = "//go:build !assistant_shard || assistant_todo\n\npackage assistant\n"
	files := map[string]string{
		"todos_test.go":            tagged + "\nfunc TestTodo(t *testing.T) {}\n",
		"eval_live_test.go":        "//go:build eval && (!assistant_shard || assistant_inbox)\n\npackage assistant\n",
		"untagged_test.go":         "package assistant\n",
		"testkit_ok_test.go":       "package assistant\n\nfunc newThing() {}\n\nfunc (x thing) TestLike() {}\n",
		"service.go":               "//go:build !assistant_shard || assistant_todo\n\npackage assistant\n",
		"weather_test.go":          "//go:build !assistant_shard || assistant_weather\n\npackage assistant\n",
		"backwards_test.go":        "//go:build assistant_todo || !assistant_shard\n\npackage assistant\n",
		"two_test.go":              "//go:build !assistant_shard || assistant_todo || assistant_fleet\n\npackage assistant\n",
		"testkit_tagged_test.go":   tagged,
		"testkit_withtest_test.go": "package assistant\n\nfunc TestHidden(t *testing.T) {}\n\nfunc BenchmarkHidden(b *testing.B) {}\n",
		"fake_test.go":             "package assistant\n\ntype memStore struct{}\n",
		"cards_ok_test.go":         "//go:build !assistant_shard || assistant_cards_views\n\npackage assistant\n\ntype cardEnv struct{}\n\nfunc (e *cardEnv) Open() {}\n",
		"todo_store_test.go": tagged + "\ntype todoEnv[T any] struct{}\n\nfunc (e *todoEnv[T]) Seed() {}\n\n" +
			"func (m *memStore) helper() {}\n\nfunc (m *memStore) PlacementAudit() {}\n",
		"cards_routes_test.go": "//go:build unix && (!assistant_shard || assistant_cards_views)\n\npackage assistant\n\n" +
			"func (e *todoEnv[T]) Ring() {}\n\nfunc (s *Service) Answer() {}\n",
	}
	got := assistantShardProblems(files)
	want := []string{
		"backwards_test.go: the shard constraint must be",
		"cards_routes_test.go: exported method Service.Answer on a type no cards_views test file declares",
		"cards_routes_test.go: exported method todoEnv.Ring on a type no cards_views test file declares",
		"todo_store_test.go: exported method memStore.PlacementAudit on a type no todo test file declares",
		"service.go: shard tags are for test files only",
		"testkit_tagged_test.go: a testkit file carries no shard tag",
		"testkit_withtest_test.go: TestHidden in a testkit file",
		"testkit_withtest_test.go: BenchmarkHidden in a testkit file",
		"two_test.go: the shard constraint must be",
		"weather_test.go: unknown shard cluster weather",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for _, w := range want {
		if !slices.ContainsFunc(got, func(g string) bool { return strings.HasPrefix(g, "internal/assistant/"+w) }) {
			t.Errorf("missing problem %q in:\n%s", w, strings.Join(got, "\n"))
		}
	}
}
