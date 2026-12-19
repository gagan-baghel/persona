package archguard

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The assistant root ratchet over planted trees: a tree that gains a file or a field fails, one that loses passes with
// the hint to lower the baseline, an allowance row admits exactly its file, the printed-only counts never fail, and
// with a merge base the lists only go down.

// plantedRoot is a small root package: two source files (one only built with a tag, counted all the same), one test
// file, a Service of three fields (one embedded) and two methods.
func plantedRoot() map[string][]byte {
	return map[string][]byte{
		"service.go": []byte("package assistant\n\nimport \"sync\"\n\ntype Service struct {\n\tsync.Mutex\n" +
			"\ta, b int\n}\n\nfunc (s *Service) Run() {}\n"),
		"extra_linux.go":  []byte("//go:build linux\n\npackage assistant\n\nfunc (Service) Name() string { return \"\" }\n"),
		"service_test.go": []byte("package assistant\n"),
	}
}

const plantedBaseline = "# header\nsrc_files 2\ntest_files 1\nservice_fields 3\nservice_methods 2  # printed\n" +
	"src_lines 15\ntest_lines 1\n"

func plantedTree(t *testing.T, files map[string][]byte) assistantRootTree {
	t.Helper()
	tree, err := measureAssistantRoot(files)
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func plantedLists(t *testing.T, baseline, pending string) assistantRootLists {
	t.Helper()
	lists, problems := parseAssistantRootLists(baseline, pending)
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	return lists
}

// with is files plus the named ones (a Go file with only its package clause, unless text is given).
func with(files map[string][]byte, add map[string]string) map[string][]byte {
	out := map[string][]byte{}
	for k, v := range files {
		out[k] = v
	}
	for k, v := range add {
		if v == "" {
			v = "package assistant\n"
		}
		out[k] = []byte(v)
	}
	return out
}

// plantedSrcLines and plantedTestLines are the failures a test that plants a source or test file gets along with the
// one it is about: the lines are hard too (#22547), and a planted file's lines are above the merge base's.
const (
	plantedSrcLines  = "RULE assistant-root-src-lines internal/assistant has "
	plantedTestLines = "RULE assistant-root-test-lines internal/assistant has "
)

func failuresWith(t *testing.T, v assistantRootVerdict, want ...string) {
	t.Helper()
	if len(v.failures) != len(want) {
		t.Fatalf("%d failures, want %d:\n%s", len(v.failures), len(want), strings.Join(v.failures, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(v.failures[i], w) {
			t.Errorf("failure %d:\n got %s\nwant …%s…", i, v.failures[i], w)
		}
	}
}

func TestAssistantRootCountsThePlantedTree(t *testing.T) {
	tree := plantedTree(t, plantedRoot())
	want := map[string]int{"src_files": 2, "test_files": 1, "service_fields": 3, "service_methods": 2,
		"src_lines": 15, "test_lines": 1}
	for k, n := range want {
		if tree.counts[k] != n {
			t.Errorf("%s = %d, want %d", k, tree.counts[k], n)
		}
	}
	if got := tree.names["service_fields"]; !slices.Equal(got, []string{"Mutex", "a", "b"}) {
		t.Errorf("fields %q", got)
	}
	v := judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, ""), nil)
	failuresWith(t, v)
	if len(v.notices) != 0 {
		t.Errorf("notices on a tree at its baseline: %q", v.notices)
	}
}

func TestAssistantRootFailsOnANewFile(t *testing.T) {
	lists := plantedLists(t, plantedBaseline, "")
	grown := plantedTree(t, with(plantedRoot(), map[string]string{"new.go": "", "new_test.go": ""}))
	failuresWith(t, judgeAssistantRoot(grown, lists, nil),
		"RULE assistant-root-files internal/assistant has 3 source files, above its limit 2: baseline 2 + 0 "+
			"allowances in the tree (with CI_BASE_SHA",
		"RULE assistant-root-test-files internal/assistant has 2 test files, above its limit 1",
		plantedSrcLines+"16 source lines, above its limit 15", plantedTestLines+"2 test lines, above its limit 1")
	// With a merge base the message names the new files.
	base := &assistantRootBase{tree: plantedTree(t, plantedRoot())}
	v := judgeAssistantRoot(grown, lists, base)
	failuresWith(t, v, "RULE assistant-root-files internal/assistant gained new.go (3 source files, limit 2: "+
		"baseline 2 + 0 allowances in the tree; 2 at the merge base). WHY ",
		"RULE assistant-root-test-files internal/assistant gained new_test.go",
		plantedSrcLines+"16 source lines", plantedTestLines+"2 test lines")
	for _, f := range v.failures {
		if !strings.Contains(f, ". WHY ") || !strings.Contains(f, ". FIX ") || !strings.Contains(f, ". GOOD ") ||
			!strings.HasSuffix(f, assistantRootDoc) {
			t.Errorf("message without RULE/WHY/FIX/GOOD/citation: %s", f)
		}
	}
}

func TestAssistantRootFailsOnANewServiceField(t *testing.T) {
	files := plantedRoot()
	files["service.go"] = []byte(strings.Replace(string(files["service.go"]), "\ta, b int\n", "\ta, b int\n\tc string\n", 1))
	v := judgeAssistantRoot(plantedTree(t, files), plantedLists(t, plantedBaseline, ""),
		&assistantRootBase{tree: plantedTree(t, plantedRoot())})
	failuresWith(t, v, "RULE assistant-root-fields internal/assistant gained c (4 Service fields, limit 3",
		plantedSrcLines+"16 source lines")
}

// A file in, another out, is no rise: the counts are what hold, and a rename is neutral.
func TestAssistantRootTakesASwap(t *testing.T) {
	files := with(plantedRoot(), map[string]string{"renamed.go": "package assistant\n\nfunc (s *Service) Run() {}\n"})
	delete(files, "extra_linux.go")
	v := judgeAssistantRoot(plantedTree(t, files), plantedLists(t, plantedBaseline, ""),
		&assistantRootBase{tree: plantedTree(t, plantedRoot())})
	failuresWith(t, v)
}

func TestAssistantRootPassesALossWithTheHint(t *testing.T) {
	files := plantedRoot()
	delete(files, "extra_linux.go")
	v := judgeAssistantRoot(plantedTree(t, files), plantedLists(t, plantedBaseline, ""),
		&assistantRootBase{tree: plantedTree(t, plantedRoot())})
	failuresWith(t, v)
	want := "src_files is 1 (0 allowances in the tree), under its baseline 2: " + assistantRootLower + " lowers it"
	if !slices.Contains(v.notices, want) {
		t.Errorf("no lowering hint %q in %q", want, v.notices)
	}
}

func TestAssistantRootAllowanceAdmitsExactlyItsFile(t *testing.T) {
	pending := "cutoff 4600\nsrc_files 4512 allowed.go\nservice_fields issue-9 owned  # reserved\n"
	lists := plantedLists(t, plantedBaseline, pending)
	base := &assistantRootBase{tree: plantedTree(t, plantedRoot()), lists: &lists}
	// Its own file passes, and the tree says the row can fold.
	v := judgeAssistantRoot(plantedTree(t, with(plantedRoot(), map[string]string{"allowed.go": ""})), lists, base)
	// An allowance row names a file, not lines: the file's own line is still above the merge base's count.
	failuresWith(t, v, plantedSrcLines+"16 source lines")
	if !slices.ContainsFunc(v.notices, func(n string) bool { return strings.Contains(n, "allowance src_files allowed.go is in the tree") }) {
		t.Errorf("no fold notice in %q", v.notices)
	}
	// Another file does not, whether or not the row's own landed too.
	failuresWith(t, judgeAssistantRoot(plantedTree(t, with(plantedRoot(), map[string]string{"other.go": ""})), lists, base),
		"internal/assistant gained other.go (3 source files, limit 2: baseline 2 + 0 allowances in the tree",
		plantedSrcLines+"16 source lines")
	failuresWith(t, judgeAssistantRoot(plantedTree(t, with(plantedRoot(),
		map[string]string{"allowed.go": "", "other.go": ""})), lists, base),
		"internal/assistant gained other.go (4 source files, limit 3: baseline 2 + 1 allowances in the tree",
		plantedSrcLines+"17 source lines")
	// Without a base the limit holds the same.
	failuresWith(t, judgeAssistantRoot(plantedTree(t, with(plantedRoot(), map[string]string{"other.go": ""})), lists, nil),
		"internal/assistant has 3 source files, above its limit 2", plantedSrcLines+"16 source lines")
	// A field row admits its field.
	files := plantedRoot()
	files["service.go"] = []byte(strings.Replace(string(files["service.go"]), "\ta, b int\n", "\ta, b int\n\towned bool\n", 1))
	failuresWith(t, judgeAssistantRoot(plantedTree(t, files), lists, base), plantedSrcLines+"16 source lines")
}

// The method count is printed only; the line counts fail, as they have since the platform base and the knowledge
// component landed (#22547).
func TestAssistantRootPrintsMethodsAndHoldsLines(t *testing.T) {
	files := plantedRoot()
	files["service.go"] = append(files["service.go"], []byte("\nfunc (s *Service) More() {}\n\n// more\n")...)
	v := judgeAssistantRoot(plantedTree(t, files), plantedLists(t, plantedBaseline, ""),
		&assistantRootBase{tree: plantedTree(t, plantedRoot())})
	failuresWith(t, v, plantedSrcLines+"19 source lines, above its limit 15")
	if !slices.ContainsFunc(v.notices, func(n string) bool { return strings.HasPrefix(n, "RULE assistant-root-methods ") }) {
		t.Errorf("no notice for assistant-root-methods in %q", v.notices)
	}
	if slices.ContainsFunc(v.notices, func(n string) bool { return strings.HasPrefix(n, "RULE assistant-root-src-lines ") }) {
		t.Errorf("the source lines are a notice, not a failure: %q", v.notices)
	}
	if !strings.Contains(strings.Join(v.summary, ", "), "src_lines 19 (baseline 15; 15 at the merge base)") {
		t.Errorf("summary %q", v.summary)
	}
}

func TestAssistantRootListsOnlyGoDown(t *testing.T) {
	pending := "cutoff 4600\nsrc_files 4512 allowed.go\ntest_files 4513 allowed_test.go\n"
	baseLists := plantedLists(t, plantedBaseline, pending)
	baseTree := plantedTree(t, plantedRoot())
	base := &assistantRootBase{tree: baseTree, lists: &baseLists}
	landed := plantedTree(t, with(plantedRoot(), map[string]string{"allowed.go": ""}))
	judge := func(tree assistantRootTree, baseline, pending string) assistantRootVerdict {
		return judgeAssistantRoot(tree, plantedLists(t, baseline, pending), base)
	}
	raised := strings.Replace(plantedBaseline, "src_files 2", "src_files 3", 1)
	// Dropping a row passes, and so does a fold: the row of a name in the tree off, one more in the baseline.
	failuresWith(t, judge(baseTree, plantedBaseline, "cutoff 4600\nsrc_files 4512 allowed.go\n"))
	foldBase := &assistantRootBase{tree: landed, lists: &baseLists} // on main, after allowed.go's PR merged
	failuresWith(t, judgeAssistantRoot(landed, plantedLists(t, raised, "cutoff 4600\ntest_files 4513 allowed_test.go\n"), foldBase),
		plantedSrcLines+"16 source lines")
	// A raise, or a "fold" of a row whose file has not landed (a named room turned into an unnamed one), does not.
	failuresWith(t, judge(baseTree, raised, pending),
		"RULE assistant-root-files testdata/assistant_root.txt raises src_files from 2 to 3, but only 0 allowances "+
			"that landed came off")
	failuresWith(t, judge(baseTree, raised, "cutoff 4600\ntest_files 4513 allowed_test.go\n"),
		"raises src_files from 2 to 3, but only 0 allowances that landed came off")
	// That "fold" would have let an unnamed file in with no merge base to name it.
	cheat := plantedLists(t, raised, "cutoff 4600\ntest_files 4513 allowed_test.go\n")
	failuresWith(t, judgeAssistantRoot(plantedTree(t, with(plantedRoot(), map[string]string{"cheat.go": ""})), cheat, nil),
		plantedSrcLines+"16 source lines")
	// A new row for a later PR or an issue, or a moved cutoff, does not pass.
	failuresWith(t, judge(baseTree, plantedBaseline, pending+"src_files 4601 later.go\n"),
		`adds the allowance "src_files 4601 later.go", which the merge base lacks: only a PR opened before the `+
			"ratchet landed (numbered at most the cutoff 4600) may get a row, on request in #7891")
	failuresWith(t, judge(baseTree, plantedBaseline, "cutoff 4600\nsrc_files 4601 swapped.go\ntest_files 4513 allowed_test.go\n"),
		`adds the allowance "src_files 4601 swapped.go"`)
	failuresWith(t, judge(baseTree, plantedBaseline, pending+"src_files issue-9 reserved.go\n"),
		`adds the allowance "src_files issue-9 reserved.go"`)
	failuresWith(t, judge(baseTree, plantedBaseline, strings.Replace(pending, "cutoff 4600", "cutoff 4700", 1)+
		"src_files 4650 later.go\n"), "moves its cutoff from 4600 to 4700")
	// A non-hard named count is not a case; a hard unnamed one turned hard may take the merge base's count, no more.
	bare := plantedLists(t, plantedBaseline, "")
	longer := plantedRoot()
	longer["service.go"] = append(longer["service.go"], "// x\n// y\n// z\n"...)
	grownBase := &assistantRootBase{tree: plantedTree(t, longer), lists: &bare}
	more := func(n string) assistantRootLists {
		return plantedLists(t, strings.Replace(plantedBaseline, "src_lines 15", "src_lines "+n, 1), "")
	}
	hardLines := func(v func() assistantRootVerdict) assistantRootVerdict {
		i := slices.IndexFunc(assistantRootKeys, func(k assistantRootKey) bool { return k.key == "src_lines" })
		was := assistantRootKeys[i].mode
		assistantRootKeys[i].mode = hardLimit
		defer func() { assistantRootKeys[i].mode = was }()
		return v()
	}
	failuresWith(t, hardLines(func() assistantRootVerdict { return judgeAssistantRoot(grownBase.tree, more("18"), grownBase) }))
	failuresWith(t, hardLines(func() assistantRootVerdict { return judgeAssistantRoot(grownBase.tree, more("19"), grownBase) }),
		"raises src_lines to 19, above the 18 the merge base allows")
}

// A PR opened before the ratchet landed (numbered at most the cutoff) may be granted a row afterwards: its change adds
// the row and its file together, and the file passes.
func TestAssistantRootGrantsARowToAnEarlierPR(t *testing.T) {
	pending := "cutoff 4600\nsrc_files 4512 allowed.go\n"
	baseLists := plantedLists(t, plantedBaseline, pending)
	base := &assistantRootBase{tree: plantedTree(t, plantedRoot()), lists: &baseLists}
	tree := plantedTree(t, with(plantedRoot(), map[string]string{"granted.go": ""}))
	v := judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, pending+"src_files 4590 granted.go\n"), base)
	failuresWith(t, v, plantedSrcLines+"16 source lines")
	if !slices.ContainsFunc(v.notices, func(n string) bool { return strings.HasPrefix(n, "new allowance src_files 4590 granted.go") }) {
		t.Errorf("no grant notice in %q", v.notices)
	}
	// Not for a name the merge base already has: that row would be room for an unnamed file.
	failuresWith(t, judgeAssistantRoot(base.tree, plantedLists(t, plantedBaseline, pending+"src_files 4590 service.go\n"), base),
		`adds the allowance "src_files 4590 service.go" for a name the merge base already has`)
	// Without a cutoff (the lists before it), no grant.
	noCutoff := plantedLists(t, plantedBaseline, "src_files 4512 allowed.go\n")
	failuresWith(t, judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, "src_files 4512 allowed.go\nsrc_files 4590 granted.go\n"),
		&assistantRootBase{tree: base.tree, lists: &noCutoff}), plantedSrcLines+"16 source lines",
		"numbered at most the cutoff 0")
}

// A row the owner granted in an issue comment passes after the cutoff, for an issue, or for a name that landed before
// the rows caught it (a repair); a malformed grant link is a list problem.
func TestAssistantRootTakesAGrantedRow(t *testing.T) {
	const grant = "grant-7891-123"
	pending := "cutoff 4600\nsrc_files 4512 allowed.go\n"
	baseLists := plantedLists(t, plantedBaseline, pending)
	base := &assistantRootBase{tree: plantedTree(t, plantedRoot()), lists: &baseLists}
	tree := plantedTree(t, with(plantedRoot(), map[string]string{"later.go": ""}))
	v := judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, pending+"src_files 4700 later.go "+grant+"\n"), base)
	failuresWith(t, v, plantedSrcLines+"16 source lines")
	if !slices.ContainsFunc(v.notices, func(n string) bool {
		return strings.Contains(n, "granted at https://github.com/nwverse/persona/issues/7891#issuecomment-123")
	}) {
		t.Errorf("no grant notice in %q", v.notices)
	}
	failuresWith(t, judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, pending+"src_files issue-9 later.go "+grant+"\n"), base),
		plantedSrcLines+"16 source lines")
	// A repair: the merge base already has the file, and the granted row brings main back under its limit.
	landed := &assistantRootBase{tree: tree, lists: &baseLists}
	failuresWith(t, judgeAssistantRoot(tree, baseLists, landed), "has 3 source files, above its limit 2",
		plantedSrcLines+"16 source lines")
	failuresWith(t, judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, pending+"src_files 4700 later.go "+grant+"\n"), landed),
		plantedSrcLines+"16 source lines")
	// Without the grant it stays refused; a link elsewhere is not a grant.
	failuresWith(t, judgeAssistantRoot(tree, plantedLists(t, plantedBaseline, pending+"src_files 4700 later.go\n"), base),
		plantedSrcLines+"16 source lines", `adds the allowance "src_files 4700 later.go"`)
	_, problems := parseAssistantRootLists(plantedBaseline, pending+"src_files 4700 later.go grant-x\n")
	if len(problems) != 1 || !strings.Contains(problems[0], "optionally a grant") {
		t.Errorf("problems %q", problems)
	}
}

// Service's fields are the ones declared in type Service, each build variant's.
func TestAssistantRootCountsServiceOwnFields(t *testing.T) {
	files := map[string][]byte{
		"service.go": []byte("package assistant\n\ntype Service struct {\n\tkb kbState\n\tpages *pageBook\n" +
			"\tlist []item\n\tbyID map[string]item\n\tinline struct{ n int }\n\tprefs settingsBook\n\tbook\n" +
			"\tgen boxed[int]\n}\n"),
		"kb.go": []byte("package assistant\n\ntype kbState struct {\n\tsent, seen int\n\tdisk kbDisk\n}\n\n" +
			"type kbDisk struct{ path string; owner *Service }\n"),
		"pages.go": []byte("package assistant\n\ntype pageBook pageState\n\ntype pageState struct{ open bool; again *pageBook }\n" +
			"\ntype item struct{ id string }\n"),
		"prefs.go": []byte("package assistant\n\ntype settingsBook struct{ cached Settings }\n\n" +
			"type Settings struct{ Theme string; Lang string }\n\ntype book struct{ n int }\n\ntype boxed[T any] struct{ v T }\n"),
		"kb_test.go": []byte("package assistant\n\ntype kbState struct{ fromATest int }\n"),
	}
	tree := plantedTree(t, files)
	want := []string{"book", "byID", "gen", "inline", "kb", "list", "pages", "prefs"}
	if got := tree.names["service_fields"]; !slices.Equal(got, want) {
		t.Errorf("fields\n got %q\nwant %q", got, want)
	}
	if tree.counts["service_fields"] != len(want) {
		t.Errorf("count %d, want %d", tree.counts["service_fields"], len(want))
	}
	// A tree of only the files a PR touched reads the rest of the types from another tree's.
	_, types, err := measureAssistantRootWith(files, nil)
	if err != nil {
		t.Fatal(err)
	}
	// A field added to a struct Service holds is not a Service field; one added to Service is.
	touched := map[string][]byte{"kb.go": []byte("package assistant\n\ntype kbState struct{ sent, seen, added int; disk kbDisk }\n\n" +
		"type kbDisk struct{ path string }\n"), "service.go": []byte(strings.Replace(string(files["service.go"]),
		"\tlist []item\n", "\tlist []item\n\tadded int\n", 1))}
	part, _, err := measureAssistantRootWith(touched, types)
	if err != nil {
		t.Fatal(err)
	}
	if got := part.names["service_fields"]; !slices.Contains(got, "added") || slices.Contains(got, "kb.added") ||
		len(got) != len(want)+1 {
		t.Errorf("overlaid fields %q", got)
	}
}

func TestAssistantRootListProblems(t *testing.T) {
	_, problems := parseAssistantRootLists("src_files 2\nsrc_files 3\nbogus 1\ntest_files x\n",
		"src_files 1 a_test.go\ntest_files 1 a.go\nservice_methods 1 Run\nsrc_files pr-1 a.go\nsrc_files 1 a.go\nsrc_files 1 a.go\n"+
			"cutoff 10\ncutoff 11\ncutoff x\nservice_fields 1 kb.sent\nservice_fields 1 kb..sent\n")
	want := []string{"src_files is there twice", `"bogus 1" is not`, `"test_files x" is not`, "no test_files line",
		"no service_fields line", "no service_methods line", "no src_lines line", "no test_lines line",
		`"src_files 1 a_test.go" is not`, `"test_files 1 a.go" is not`, `"service_methods 1 Run" is not`,
		`"src_files pr-1 a.go" is not`, `lists "src_files 1 a.go" twice`, `"cutoff 11" is not the one`,
		`"cutoff x" is not the one`, `"service_fields 1 kb..sent" is not`}
	if len(problems) != len(want) {
		t.Fatalf("%d problems, want %d:\n%s", len(problems), len(want), strings.Join(problems, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(problems[i], w) {
			t.Errorf("problem %d: %s, want …%s…", i, problems[i], w)
		}
	}
}

func TestAssistantRootLowersNeverRaises(t *testing.T) {
	text := "# header\nsrc_files        3\ntest_files       1\nservice_fields   3\nservice_methods  9  # printed\n" +
		"src_lines        99\ntest_lines       0\n"
	lists := plantedLists(t, text, "src_files 4512 allowed.go\n")
	tree := plantedTree(t, with(plantedRoot(), map[string]string{"allowed.go": ""}))
	got := lowerAssistantRoot(text, lists, tree)
	// src_files: 3 in the tree, one an allowance's, so 2; test_lines stays at 0 though the tree has 1.
	want := "# header\nsrc_files        2\ntest_files       1\nservice_fields   3\nservice_methods  2  # printed\n" +
		"src_lines        16\ntest_lines       0\n"
	if got != want {
		t.Errorf("lowered:\n%s\nwant:\n%s", got, want)
	}
}

func TestAssistantRootGoodPathsExist(t *testing.T) {
	for _, k := range assistantRootKeys {
		good, _, _ := strings.Cut(k.good, " (")
		if _, err := os.Stat(filepath.Join(serverDir, "..", filepath.FromSlash(good))); err != nil {
			t.Errorf("%s's GOOD path %s does not exist", k.rule, good)
		}
	}
}

// A line count within its limit but above the merge base's is the change's rise, and the message says so: "above its
// limit" only when the count is.
func TestAssistantRootSaysWhatRoseOverTheMergeBase(t *testing.T) {
	roomy := plantedLists(t, strings.Replace(plantedBaseline, "src_lines 15", "src_lines 30", 1), "")
	files := plantedRoot()
	files["service.go"] = append(files["service.go"], "// x\n"...)
	base := &assistantRootBase{tree: plantedTree(t, plantedRoot())}
	v := judgeAssistantRoot(plantedTree(t, files), roomy, base)
	failuresWith(t, v, "RULE assistant-root-src-lines internal/assistant gained 1 source lines over the merge base's 15 "+
		"(16 now; limit 30: baseline 30 + 0 allowances in the tree). WHY ")
	if strings.Contains(v.failures[0], "above its limit") {
		t.Errorf("a count within its limit said to be above it: %s", v.failures[0])
	}
	// Above the limit it stays "above its limit", the merge base's count beside it.
	failuresWith(t, judgeAssistantRoot(plantedTree(t, files), plantedLists(t, plantedBaseline, ""), base),
		plantedSrcLines+"16 source lines, above its limit 15: baseline 15 + 0 allowances in the tree; 15 at the merge base. WHY ")
	// Without a merge base only the limit is held, and room under it passes.
	failuresWith(t, judgeAssistantRoot(plantedTree(t, files), roomy, nil))
}

// writePlantedSide writes a tree TestAssistantRootMerge reads: the root package's files under internal/assistant and,
// when baseline is not "", the lists under internal/archguard/testdata.
func writePlantedSide(t *testing.T, dir string, files map[string][]byte, baseline, pending string) {
	t.Helper()
	pkg := filepath.Join(dir, filepath.FromSlash(assistantRootPkg))
	testdata := filepath.Join(dir, "internal", "archguard", "testdata")
	for _, d := range []string{pkg, testdata} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(pkg, name), src, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if baseline == "" {
		return
	}
	for name, text := range map[string]string{assistantRootBaseline: baseline, assistantRootPending: pending} {
		if err := os.WriteFile(filepath.Join(testdata, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The merge check (scripts/ci/merge_assistant_root.py) has the base's copy of the ratchet count the merge from
// outside: the two trees in a directory judge as judgeAssistantRoot judges the same trees and lists in memory, the
// judgment TestAssistantRootOnlyShrinks makes with CI_BASE_SHA (reading the merge base's side with assistantRootAt,
// which this does not run), and a merge whose lists are gone or do not read is an error, not a RULE line the check
// could take for the base's own failure. A key this copy does not know is skipped with a notice.
func TestAssistantRootJudgesAMergeFromOutside(t *testing.T) {
	const pending = "cutoff 4600\nsrc_files 4512 allowed.go\n"
	judge := func(merged map[string][]byte, baseline, mergedPending, baseBaseline string) (assistantRootVerdict, error) {
		t.Helper()
		dir := t.TempDir()
		writePlantedSide(t, filepath.Join(dir, "base"), plantedRoot(), baseBaseline, pending)
		writePlantedSide(t, filepath.Join(dir, "merged"), merged, baseline, mergedPending)
		return judgeAssistantRootMerge(dir)
	}
	grown := with(plantedRoot(), map[string]string{"new.go": ""})
	v, err := judge(grown, plantedBaseline, pending, plantedBaseline)
	if err != nil {
		t.Fatal(err)
	}
	baseLists := plantedLists(t, plantedBaseline, pending)
	want := judgeAssistantRoot(plantedTree(t, grown), baseLists,
		&assistantRootBase{tree: plantedTree(t, plantedRoot()), lists: &baseLists})
	if !slices.Equal(v.failures, want.failures) || !slices.Equal(v.summary, want.summary) {
		t.Errorf("from outside:\n%q\nwith CI_BASE_SHA:\n%q", v.failures, want.failures)
	}
	failuresWith(t, v, "internal/assistant gained new.go (3 source files, limit 2", plantedSrcLines+"16 source lines")
	// The row's own file passes as a row; the lists are held to the base's: a raise fails.
	v, err = judge(with(plantedRoot(), map[string]string{"allowed.go": ""}), plantedBaseline, pending, plantedBaseline)
	if err != nil {
		t.Fatal(err)
	}
	failuresWith(t, v, plantedSrcLines+"16 source lines")
	v, err = judge(plantedRoot(), strings.Replace(plantedBaseline, "src_files 2", "src_files 3", 1), pending, plantedBaseline)
	if err != nil {
		t.Fatal(err)
	}
	failuresWith(t, v, "raises src_files from 2 to 3")
	// A base without the lists holds the merge to its own lists and the base's tree.
	v, err = judge(plantedRoot(), plantedBaseline, pending, "")
	if err != nil {
		t.Fatal(err)
	}
	failuresWith(t, v)
	// No lists, or lists that do not read, are errors.
	for _, c := range []struct{ baseline, pending, want string }{
		{"", "", "the merge has no testdata/assistant_root.txt"},
		{plantedBaseline, "", "the merge has no testdata/assistant_root.txt or testdata/assistant_root_pending.txt"},
		{"src_files x\n", pending, "the merge's lists do not read"},
	} {
		if _, err := judge(plantedRoot(), c.baseline, c.pending, plantedBaseline); err == nil ||
			!strings.Contains(err.Error(), c.want) {
			t.Errorf("lists %q / %q: error %v, want …%s…", c.baseline, c.pending, err, c.want)
		}
	}
	if _, err := judge(plantedRoot(), plantedBaseline, pending, "src_files x\n"); err == nil ||
		!strings.Contains(err.Error(), "the lists at the base do not read") {
		t.Errorf("unreadable base lists: error %v", err)
	}
	// A key the change adds, in either list, is the change's own code's to judge: skipped here, with a notice; its known
	// keys are still held, and a known key's line still has to be there.
	v, err = judge(grown, plantedBaseline+"new_key 4  # the change's own\n", pending+"new_key 4601 thing\n",
		plantedBaseline)
	if err != nil {
		t.Fatal(err)
	}
	failuresWith(t, v, "internal/assistant gained new.go (3 source files, limit 2", plantedSrcLines+"16 source lines")
	notices := strings.Join(v.notices, "\n")
	for _, want := range []string{`"new_key 4", a key this copy of the ratchet does not know`,
		`"new_key 4601 thing", a key`} {
		if !strings.Contains(notices, want) {
			t.Errorf("notices %q, want …%s…", v.notices, want)
		}
	}
	if _, err := judge(plantedRoot(), strings.Replace(plantedBaseline, "src_files 2", "source_files 2", 1), pending,
		plantedBaseline); err == nil || !strings.Contains(err.Error(), "has no src_files line") {
		t.Errorf("a renamed key: error %v", err)
	}
}
