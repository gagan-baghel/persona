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

// The node root package's cursoracp and t3codebridge test clusters carry opt-in shard tags while the package is being
// split (W10-1e0, Refs #33387), mirroring the assistant shards (#22546, #22704) and docs/operations/testing.md
// "Shard tags for the node root package's tests": a test file of one cluster starts with
// `//go:build !node_shard || node_<cluster>`, so a default build compiles every file and
// `-tags node_shard,node_<cluster>` compiles the untagged files and that cluster's tests only. Helpers that tests
// outside a cluster also use live in testkit_node_shard_test.go, which every shard compiles: it carries no shard tag
// and holds no Test, Benchmark, Fuzz or Example function. Drop a cluster here only together with its tags.
var nodeShardClusters = []string{
	"cursoracp", "t3codebridge", // W10-1e0 pilot
}

var (
	nodeShardTagRE      = regexp.MustCompile(`\bnode_[A-Za-z0-9_]+\b`)
	nodeShardClauseRE   = regexp.MustCompile(`^!node_shard \|\| node_([a-z0-9_]+)$`)
	nodeShardCombinedRE = regexp.MustCompile(`^.+ && \(!node_shard \|\| node_([a-z0-9_]+)\)$`)
)

func TestNodeShardTags(t *testing.T) {
	names, err := filepath.Glob(filepath.Join("..", "node", "*.go"))
	if err != nil || len(names) == 0 {
		t.Fatalf("no files in internal/node: %v", err)
	}
	files := map[string]string{}
	for _, n := range names {
		b, err := os.ReadFile(n)
		if err != nil {
			t.Fatal(err)
		}
		files[filepath.Base(n)] = string(b)
	}
	for _, p := range nodeShardProblems(files) {
		t.Error(p)
	}
}

// nodeShardProblems checks the root package's files, by base name: shard tags only on test files, only the known
// clusters, only in the `!node_shard || node_<cluster>` clause (alone or after another constraint), the shared
// testkit file untagged and free of test functions, and no exported method in a tagged file on a type that file's
// cluster does not declare.
func nodeShardProblems(files map[string]string) []string {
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
		if tags := nodeShardTagRE.FindAllString(build, -1); len(tags) > 0 {
			cluster := ""
			if m := nodeShardClauseRE.FindStringSubmatch(build); m != nil {
				cluster = m[1]
			} else if m := nodeShardCombinedRE.FindStringSubmatch(build); m != nil {
				cluster = m[1]
			}
			switch {
			case !isTest:
				out = append(out, "internal/node/"+name+": shard tags are for test files only")
			case cluster == "" || len(tags) != 2:
				out = append(out, "internal/node/"+name+": the shard constraint must be `!node_shard || node_<cluster>`, "+
					"alone or as `<constraint> && (!node_shard || node_<cluster>)`, not "+build)
			case !slices.Contains(nodeShardClusters, cluster):
				out = append(out, "internal/node/"+name+": unknown shard cluster "+cluster+" (known: "+
					strings.Join(nodeShardClusters, ", ")+")")
			default:
				clusterOf[name] = cluster
			}
			if strings.HasPrefix(name, "testkit_") {
				out = append(out, "internal/node/"+name+": a node testkit file carries no shard tag; every shard compiles it")
			}
		}
		f, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
		if err != nil {
			if isTest && strings.HasPrefix(name, "testkit_") {
				out = append(out, "internal/node/"+name+": "+err.Error())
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
				out = append(out, "internal/node/"+name+": "+fd.Name.Name+" in a testkit file; testkit files hold helpers only, "+
					"put the test in a test file of its cluster")
			}
		}
	}
	// An exported method changes its type's method set, which the code reads at run time. Declared in a tagged file on
	// a type every shard compiles (a source type, an untagged file's type, another cluster's type), it is missing from
	// the other shards, which then compile and take another branch.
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
			out = append(out, "internal/node/"+name+": exported method "+recv+"."+fd.Name.Name+" on a type no "+cluster+
				" test file declares: other shards compile "+recv+" without it and a run-time type assertion takes another "+
				"branch there; move the method to testkit_node_shard_test.go")
		}
	}
	return out
}

func TestNodeShardTagsPlanted(t *testing.T) {
	const cursor = "//go:build !node_shard || node_cursoracp\n\npackage node\n"
	const t3 = "//go:build !node_shard || node_t3codebridge\n\npackage node\n"
	files := map[string]string{
		"cursoracp_test.go":          cursor + "\nfunc TestCursor(t *testing.T) {}\n",
		"image_test.go":              "//go:build eval && (!node_shard || node_t3codebridge)\n\npackage node\n",
		"untagged_test.go":           "package node\n",
		"testkit_helpers_test.go":    "package node\n\nfunc newThing() {}\n\nfunc (x thing) TestLike() {}\n",
		"service.go":                 "//go:build !node_shard || node_cursoracp\n\npackage node\n",
		"weather_test.go":            "//go:build !node_shard || node_weather\n\npackage node\n",
		"backwards_test.go":          "//go:build node_cursoracp || !node_shard\n\npackage node\n",
		"two_test.go":                "//go:build !node_shard || node_cursoracp || node_t3codebridge\n\npackage node\n",
		"testkit_node_shard_test.go": cursor,
		"testkit_withtest_test.go":   "package node\n\nfunc TestHidden(t *testing.T) {}\n\nfunc BenchmarkHidden(b *testing.B) {}\n",
		"fake_test.go":               "package node\n\ntype memStore struct{}\n",
		"cursor_env_test.go":         cursor + "\ntype cursorEnv struct{}\n\nfunc (e *cursorEnv) Open() {}\n",
		"t3_store_test.go": t3 + "\ntype crossEnv[T any] struct{}\n\nfunc (e *crossEnv[T]) Seed() {}\n\n" +
			"func (m *memStore) helper() {}\n\nfunc (m *memStore) PlacementAudit() {}\n",
		"cursor_routes_test.go": "//go:build unix && (!node_shard || node_cursoracp)\n\npackage node\n\n" +
			"func (e *crossEnv[T]) Ring() {}\n\nfunc (s *Service) Answer() {}\n",
	}
	got := nodeShardProblems(files)
	want := []string{
		"backwards_test.go: the shard constraint must be",
		"cursor_routes_test.go: exported method Service.Answer on a type no cursoracp test file declares",
		"cursor_routes_test.go: exported method crossEnv.Ring on a type no cursoracp test file declares",
		"service.go: shard tags are for test files only",
		"testkit_node_shard_test.go: a node testkit file carries no shard tag",
		"testkit_withtest_test.go: TestHidden in a testkit file",
		"testkit_withtest_test.go: BenchmarkHidden in a testkit file",
		"t3_store_test.go: exported method memStore.PlacementAudit on a type no t3codebridge test file declares",
		"two_test.go: the shard constraint must be",
		"weather_test.go: unknown shard cluster weather",
	}
	if len(got) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%s", len(got), len(want), strings.Join(got, "\n"))
	}
	for _, w := range want {
		if !slices.ContainsFunc(got, func(g string) bool { return strings.HasPrefix(g, "internal/node/"+w) }) {
			t.Errorf("missing problem %q in:\n%s", w, strings.Join(got, "\n"))
		}
	}
}
