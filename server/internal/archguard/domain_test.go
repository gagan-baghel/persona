package archguard

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/archguard/domainrules"
)

// serverModule is the server's module path, the root the domain rules read packages under.
const serverModule = "github.com/nwverse/persona/server"

// domainBaselineUpdate lowers testdata/domain_layers/baseline.txt to the counts now, never raising or adding a line
// (scripts/ci/lower_baselines.py runs it).
const domainBaselineUpdate = "DOMAIN_LAYERS_UPDATE"

// domainBaselineMoves carries the lists' lines along the packages a change moved since the merge base with
// CI_BASE_SHA (python3 scripts/test/name_freezes.py moves runs it): domainrules.Carried.
const domainBaselineMoves = "DOMAIN_LAYERS_MOVES"

// TestDomainLayers holds the whole server to the domain rules (docs/server/architecture.md "Domain model"): every
// package declares its layer or is frozen by name in testdata/domain_layers/undeclared.txt, each declaration is
// checked, the declared domain packages follow their layer's rules and carry the rules_test.go hook, and the code
// that predates the rules stays within testdata/domain_layers' shrink-only counts and frozen imports. With a base
// (CI_BASE_SHA, which check-fast's diff mode sets to its merge base), a count may not rise above its count at the
// merge base either, code that moved carries its counts (the records a move exported, less those it unexported,
// included), and the lists take no line the merge base's lack that no move carried. It prints the packages it checked
// per layer and the files it parsed in full, which is its budget, and fails when it inspected nothing.
func TestDomainLayers(t *testing.T) {
	listDir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	lists, err := domainrules.ReadLists(listDir)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := domainrules.Load(serverDir, serverModule)
	if err != nil {
		t.Fatal(err)
	}
	findings, counts, st := domainRun(t, pkgs, lists)
	t.Log(st.Summary())
	if !st.Inspected() {
		t.Fatalf("the domain rules inspected nothing under %s: %s", serverDir, st.Summary())
	}
	mergeBase := domainMergeBase(t)
	var moves []domainrules.Move
	var base *domainrules.Base
	if mergeBase != "" {
		moves = domainMoves(t, mergeBase)
		base = domainBase(t, lists, mergeBase, moves)
	}
	if os.Getenv(domainBaselineMoves) != "" {
		if mergeBase == "" {
			t.Fatalf("%s carries the lists along the moves since a merge base: set CI_BASE_SHA too", domainBaselineMoves)
		}
		carry := base
		if carry == nil { // a merge base without the lists: the moves alone, and nothing they exported
			carry = &domainrules.Base{Moves: moves}
		}
		lists = carryDomainLists(t, lists, findings, counts, pkgs, carry)
	}
	if os.Getenv(domainBaselineUpdate) != "" {
		lists = lowerDomainBaseline(t, lists, domainrules.Measured(findings, counts))
	}
	v := domainrules.Judge(findings, counts, pkgs, lists, base, "")
	for _, n := range v.Notices {
		t.Log("notice: " + n)
	}
	for _, f := range v.Failures {
		t.Error(guardDiagnostic(t.Name(), f, "Restore the layer boundary and remove new allowances"))
	}
}

// domainRun is every rule and count over pkgs.
func domainRun(t *testing.T, pkgs []*domainrules.Pkg, lists domainrules.Lists) ([]domainrules.Finding,
	[]domainrules.Count, domainrules.Stats) {
	t.Helper()
	idx := domainrules.NewIndex(serverModule, pkgs, lists.Contracts).WithBareIDs(lists.BareIDs)
	findings, st, err := domainrules.Run(pkgs, idx, "")
	if err != nil {
		t.Fatal(err)
	}
	counts, err := domainrules.Ratchets(pkgs, idx)
	if err != nil {
		t.Fatal(err)
	}
	st.Counted = domainrules.Parsed(pkgs) - st.Parsed
	return findings, counts, st
}

// domainListPaths are the three lists' files, under testdata.
var domainListPaths = []string{filepath.Join("testdata", "domain_layers", "undeclared.txt"),
	filepath.Join("testdata", "domain_layers", "legacy_edges.txt"), filepath.Join("testdata", "domain_layers", "baseline.txt")}

// lowerDomainBaseline writes the baseline lowered to m, the tree now, and returns the lists with it.
func lowerDomainBaseline(t *testing.T, lists domainrules.Lists, m domainrules.Measure) domainrules.Lists {
	t.Helper()
	path := domainListPaths[2]
	old, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lowered := lists.Baseline.Lowered(string(old), m)
	if lowered == string(old) {
		return lists
	}
	if err := os.WriteFile(path, []byte(lowered), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("lowered %s to the counts now", path)
	lists, err = domainrules.ReadLists("testdata")
	if err != nil {
		t.Fatal(err)
	}
	return lists
}

// carryDomainLists writes the lists with the lines of the packages base's moves moved carried along
// (domainrules.Carried), and returns the lists as they read then.
func carryDomainLists(t *testing.T, lists domainrules.Lists, findings []domainrules.Finding, counts []domainrules.Count,
	pkgs []*domainrules.Pkg, base *domainrules.Base) domainrules.Lists {
	t.Helper()
	var old [3]string
	for i, path := range domainListPaths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		old[i] = string(b)
	}
	got, err := domainrules.Carried(domainrules.ListTexts{Undeclared: old[0], Edges: old[1], Baseline: old[2]}, lists,
		findings, counts, pkgs, base)
	if err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{got.Undeclared, got.Edges, got.Baseline} {
		if text == old[i] {
			continue
		}
		if err := os.WriteFile(domainListPaths[i], []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("carried %s along %d moved files", domainListPaths[i], len(base.Moves))
	}
	listDir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	lists, err = domainrules.ReadLists(listDir)
	if err != nil {
		t.Fatal(err)
	}
	return lists
}

// domainGit is git's output for args, run in the server's directory; a failure names CI_BASE_SHA, the base it was
// given, since only that makes git run here.
func domainGit(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", serverDir}, args...)...).Output()
	if err != nil {
		msg := ""
		if ee, ok := err.(*exec.ExitError); ok {
			msg = string(ee.Stderr)
		}
		t.Fatalf("git %s: %v %s (CI_BASE_SHA=%s must name a commit with a merge base here)",
			strings.Join(args, " "), err, msg, os.Getenv("CI_BASE_SHA"))
	}
	return string(out)
}

// domainMergeBase is the merge base of HEAD with CI_BASE_SHA, "" when CI_BASE_SHA is unset. A base that does not
// resolve is an error, never "no base".
func domainMergeBase(t *testing.T) string {
	t.Helper()
	base := os.Getenv("CI_BASE_SHA")
	if base == "" {
		return ""
	}
	return strings.TrimSpace(domainGit(t, "merge-base", "HEAD", base))
}

// domainMoves is the .go files under server/ git finds renamed between mergeBase and the tree as it is (committed,
// staged or not; a file not yet added is no rename), as package moves.
func domainMoves(t *testing.T, mergeBase string) []domainrules.Move {
	t.Helper()
	return domainrules.Moves(domainRenames(domainGit(t, "diff", "--name-status", "--find-renames", "-l0", "-z", mergeBase,
		"--", ".")))
}

// domainRenames is the renames under server/ in git diff --name-status -z output, [old, new] under server/: with -z
// git writes every path as it is, where it would quote one with a byte outside ASCII, so the moves read here are the
// ones scripts/ci/changed_ratchets.py reads.
func domainRenames(out string) [][2]string {
	var renames [][2]string
	fields := strings.Split(out, "\x00")
	for at := 0; at < len(fields) && fields[at] != ""; {
		status := fields[at]
		if status[0] != 'R' && status[0] != 'C' {
			at += 2
			continue
		}
		if at+2 < len(fields) && status[0] == 'R' {
			from, ok1 := strings.CutPrefix(fields[at+1], "server/")
			to, ok2 := strings.CutPrefix(fields[at+2], "server/")
			if ok1 && ok2 {
				renames = append(renames, [2]string{from, to})
			}
		}
		at += 3
	}
	return renames
}

// domainBase is what TestDomainLayers holds the tree to at mergeBase besides the lists: its counts, read from the tree
// as it is with every .go file under server/ the change touched since then (committed or not, untracked included) put
// back as it was there; its lists; the moves; and the struct types the moved files declared there. It is nil when the
// merge base has no lists yet: the change that adds them is held to its own.
func domainBase(t *testing.T, lists domainrules.Lists, mergeBase string, moves []domainrules.Move) *domainrules.Base {
	t.Helper()
	var texts [3]string
	for i, path := range domainListPaths {
		text, err := exec.Command("git", "-C", serverDir, "show",
			mergeBase+":server/internal/archguard/"+filepath.ToSlash(path)).Output()
		if err != nil {
			return nil
		}
		texts[i] = string(text)
	}
	changed, gone := map[string]string{}, map[string]bool{}
	touched := domainPaths(domainGit(t, "diff", "--name-only", "--no-renames", "-z", mergeBase, "--", "."))
	untracked := domainPaths(domainGit(t, "ls-files", "--others", "--exclude-standard", "--full-name", "-z", "--", "."))
	var tracked []string
	for _, path := range append(touched, untracked...) {
		rel, ok := strings.CutPrefix(path, "server/")
		if !ok || !strings.HasSuffix(rel, ".go") {
			continue
		}
		if slices.Contains(untracked, path) {
			gone[rel] = true
		} else {
			tracked = append(tracked, path)
		}
	}
	blobs := gitBlobs(t, mergeBase, tracked)
	for _, path := range tracked {
		rel := strings.TrimPrefix(path, "server/")
		if text, ok := blobs[path]; ok {
			changed[rel] = text
		} else {
			gone[rel] = true // the change added it
		}
	}
	pkgs, err := domainrules.LoadOver(serverDir, serverModule, changed, gone)
	if err != nil {
		t.Fatal(err)
	}
	findings, counts, _ := domainRun(t, pkgs, lists)
	structs, err := domainrules.MovedStructs(pkgs, moves)
	if err != nil {
		t.Fatal(err)
	}
	return &domainrules.Base{
		Measure: domainrules.Measured(findings, counts),
		Lists:   domainrules.ParseLists("", texts[0], texts[1], texts[2]),
		Moves:   moves,
		Structs: structs,
	}
}

// domainPaths is the paths in git's -z output of names: with -z git writes every path as it is, where it would quote
// one with a tab, quote or byte outside ASCII, and no space splits one, so no .go file the change touched is missed.
func domainPaths(out string) []string {
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

// gitBlobs is the text of each path (from the repository's root) at revision, read in one git cat-file --batch, so a
// change of many files costs one process; a path the revision does not have has no entry. A path with a newline, which
// the batch cannot ask for, fails the test.
func gitBlobs(t *testing.T, revision string, paths []string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if len(paths) == 0 {
		return out
	}
	var in strings.Builder
	for _, p := range paths {
		if strings.Contains(p, "\n") {
			t.Fatalf("git cat-file --batch at %s cannot read %q, a path with a newline: rename it", revision, p)
		}
		in.WriteString(revision + ":" + p + "\n")
	}
	cmd := exec.Command("git", "-C", serverDir, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(in.String())
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("git cat-file --batch at %s: %v", revision, err)
	}
	for _, p := range paths {
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			t.Fatalf("git cat-file --batch at %s: no answer for %s", revision, p)
		}
		header := string(data[:nl])
		data = data[nl+1:]
		if strings.HasSuffix(header, " missing") {
			continue
		}
		fields := strings.Fields(header)
		size, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil || len(fields) != 3 || fields[1] != "blob" || size+1 > len(data) {
			t.Fatalf("git cat-file --batch at %s: %q for %s", revision, header, p)
		}
		out[p] = string(data[:size])
		data = data[size+1:]
	}
	return out
}

// domainLayerNames is for scripts/test/name_freezes.py, which needs what the domain rules read at other commits (an
// open PR's head, its merge base) read exactly as TestDomainLayers reads it. Given a directory, TestDomainLayerNames
// reads each directory under it as a tree of the server's files and writes the undeclared package directories it
// finds there to <dir>/<name>.names, one per line; the tree's counts, with the types behind the ones an allowance can
// name, to <dir>/<name>.counts (domainrules.Measure's Lines); and the findings no count holds (an import a frozen list
// may hold, or a rule that fails at once) to <dir>/<name>.others, "<rule>\t<frozen name or message>". With
// -domain-layer-self it writes the server's own counts to <dir>/self.counts too. It checks nothing; without the flag
// it is skipped.
var (
	domainLayerNames = flag.String("domain-layer-names", "",
		"write the undeclared packages and the counts of each tree under this directory (scripts/test/name_freezes.py)")
	domainLayerSelf = flag.Bool("domain-layer-self", false, "with -domain-layer-names, also write the server's own counts")
)

func TestDomainLayerNames(t *testing.T) {
	dir := *domainLayerNames
	if dir == "" {
		t.Skip("only with -domain-layer-names (scripts/test/name_freezes.py)")
	}
	listDir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	lists, err := domainrules.ReadLists(listDir)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, lines []string) {
		t.Helper()
		text := strings.Join(lines, "\n")
		if text != "" {
			text += "\n"
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	measure := func(pkgs []*domainrules.Pkg) (lines, others []string, err error) {
		idx := domainrules.NewIndex(serverModule, pkgs, lists.Contracts).WithBareIDs(lists.BareIDs)
		findings, _, err := domainrules.Run(pkgs, idx, "")
		if err != nil {
			return nil, nil, err
		}
		counts, err := domainrules.Ratchets(pkgs, idx)
		if err != nil {
			return nil, nil, err
		}
		for _, f := range findings {
			switch {
			case f.Rule == "layer-declared" && f.Edge != "": // the undeclared packages' freeze
			case f.Edge != "":
				others = append(others, f.Rule+"\t"+f.Edge)
			case domainrules.Strict(f.Rule):
				others = append(others, f.Rule+"\t"+f.Msg)
			}
		}
		slices.Sort(others)
		return domainrules.Measured(findings, counts).Lines(), others, nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pkgs, err := domainrules.Load(filepath.Join(dir, e.Name()), serverModule)
		if err != nil {
			t.Logf("%s: %v", e.Name(), err)
			continue
		}
		write(e.Name()+".names", domainrules.Undeclared(pkgs))
		if lines, others, err := measure(pkgs); err != nil {
			t.Logf("%s: %v", e.Name(), err)
		} else {
			write(e.Name()+".counts", lines)
			write(e.Name()+".others", others)
		}
	}
	if *domainLayerSelf {
		pkgs, err := domainrules.Load(serverDir, serverModule)
		if err != nil {
			t.Fatal(err)
		}
		lines, _, err := measure(pkgs)
		if err != nil {
			t.Fatal(err)
		}
		write("self.counts", lines)
	}
}

// domainCarry is for scripts/ci/changed_ratchets.py, which holds a merge's domain baseline with this trusted copy of
// the rules, never the change's own (scripts/hooks/merge-pr.sh runs it from its clone). Given a directory,
// TestDomainCarry reads base/ and merged/ under it, each a tree of the server's files as Load reads them (the .go files
// of the packages a change moved files between, at the base and as the merge leaves them) with its
// internal/archguard/testdata/domain_layers/baseline.txt, and renames (git's renames since the merge base,
// "<old>\t<new>" per line, paths under server/). It writes carry.txt, a JSON object per line for each group of
// packages the moves connect (domainrules.GroupCarry): {"packages": [...], "rise": n, "exported": [...], "paid":
// [...], "unexported": [...], "count": n, "held": n, "new": [...]}, every list present. The group's
// app-exported-record lines may rise by rise over the base's, and its count in the merged tree may not pass held, as
// TestDomainLayers holds them. It checks nothing, and fails when a tree's baseline has problems (Judge fails those on
// their own); without the flag it is skipped.
var domainCarry = flag.String("domain-carry", "",
	"write what the moves described in this directory carry in the record counts (scripts/ci/changed_ratchets.py)")

func TestDomainCarry(t *testing.T) {
	if *domainCarry == "" {
		t.Skip("only with -domain-carry (scripts/ci/changed_ratchets.py)")
	}
	listDir, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	lists, err := domainrules.ReadLists(listDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeDomainCarry(*domainCarry, lists); err != nil {
		t.Fatal(err)
	}
}

// writeDomainCarry is TestDomainCarry on dir; lists are the trusted lists, whose contracts decide which packages
// count records. A tree is measured by its counts alone: the record names and counts the carry reads come from them.
// The index takes the bare IDs as domainRun's does, though only the rules (Run), not the counts, read them.
func writeDomainCarry(dir string, lists domainrules.Lists) error {
	text, err := os.ReadFile(filepath.Join(dir, "renames"))
	if err != nil {
		return err
	}
	var renames [][2]string
	for _, line := range strings.Split(string(text), "\n") {
		if from, to, ok := strings.Cut(line, "\t"); ok {
			renames = append(renames, [2]string{from, to})
		}
	}
	moves := domainrules.Moves(renames)
	read := func(side string) ([]*domainrules.Pkg, domainrules.Measure, domainrules.Lists, error) {
		root := filepath.Join(dir, side)
		baseline, err := os.ReadFile(filepath.Join(root, "internal", "archguard", domainListPaths[2]))
		if err != nil {
			return nil, domainrules.Measure{}, domainrules.Lists{}, err
		}
		pkgs, err := domainrules.Load(root, serverModule)
		if err != nil {
			return nil, domainrules.Measure{}, domainrules.Lists{}, err
		}
		idx := domainrules.NewIndex(serverModule, pkgs, lists.Contracts).WithBareIDs(lists.BareIDs)
		counts, err := domainrules.Ratchets(pkgs, idx)
		return pkgs, domainrules.Measured(nil, counts), domainrules.ParseLists("", "", "", string(baseline)), err
	}
	thenPkgs, then, thenLists, err := read("base")
	if err != nil {
		return err
	}
	nowPkgs, now, nowLists, err := read("merged")
	if err != nil {
		return err
	}
	structs, err := domainrules.MovedStructs(thenPkgs, moves)
	if err != nil {
		return err
	}
	base := &domainrules.Base{Measure: then, Lists: thenLists, Moves: moves, Structs: structs}
	carries, err := base.Carries(now, nowPkgs, nowLists)
	if err != nil {
		return err
	}
	list := func(l []string) []string { return append([]string{}, l...) } // [] where nil would be null
	var out bytes.Buffer
	for _, c := range carries {
		line, err := json.Marshal(struct {
			Packages   []string `json:"packages"`
			Rise       int      `json:"rise"`
			Exported   []string `json:"exported"`
			Paid       []string `json:"paid"`
			Unexported []string `json:"unexported"`
			Count      int      `json:"count"`
			Held       int      `json:"held"`
			New        []string `json:"new"`
		}{list(c.Packages), c.Rise, list(c.Exported), list(c.Paid), list(c.Unexported), c.Count, c.Held, list(c.New)})
		if err != nil {
			return err
		}
		out.Write(append(line, '\n'))
	}
	return os.WriteFile(filepath.Join(dir, "carry.txt"), out.Bytes(), 0o644)
}
