package archguard

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// TestAssistantHubFlatPackagesOnlyShrink extends TestNodeFlatMicroPackagesOnlyShrink
// (split_clusters_test.go) to the two other long-growing control-plane roots:
// internal/assistant and internal/hub. Like the node guard it counts *direct child
// production packages* with the exact admission definition scanInternalPackages uses
// (a child directory counts only when it directly contains a non-test *.go file;
// test-only children and nested integration packages do not), and holds each subtree
// to two gates:
//
//   - a static ceiling measured on origin/main at introduction, which may only fall;
//   - a merge-base net-zero gate (len(got) <= baseCount) so a PR cannot add a net new
//     flat child relative to main even if it also edits the ceiling.
//
// Adding a coarse domain package is allowed only when it lands together with the merge
// or replacement of at least as many fragmented children, so the direct-child count does
// not rise. A brand-new single-purpose flat micro-package is refused; converge it into
// an existing bounded context instead (tracking issue #34788).
const (
	// assistantChildPackageCeiling is the admission direct-child count of
	// internal/assistant on origin/main when this guard landed (344). The raw directory
	// count is a little higher because grouping dirs such as todo/ and matter/ nest
	// packages without holding a root .go file, and those are not packages themselves.
	assistantChildPackageCeiling = 344
	// hubChildPackageCeiling is the admission direct-child count of internal/hub on
	// origin/main when this guard landed (31). Six of the 36 hub directories are not
	// admission packages: testdata/, the grouping dirs personas/, storeguard/,
	// webdist/ and the test-only swarmhttptest/ (all their Go files are nested or tests).
	hubChildPackageCeiling = 31
)

// convergenceChildRoots are the subtrees Guard 1 protects beyond internal/node, which
// already has its own ceiling and merge-base test.
var convergenceChildRoots = []struct {
	root    string
	ceiling int
}{
	{"internal/assistant", assistantChildPackageCeiling},
	{"internal/hub", hubChildPackageCeiling},
}

// directChildCountAtBase counts the admitted direct-child packages of root at the merge
// base from git's tree. It reads only path names (no blob contents) and applies the same
// direct-file admission predicate as scanDirectChildPackages: a child counts when a
// non-test *.go file sits directly in it, so a nested integration/ or subpackage does not
// admit the child by itself.
func directChildCountAtBase(t *testing.T, mergeBase, root string) int {
	t.Helper()
	out := domainGit(t, "ls-tree", "-r", "--name-only", "-z", mergeBase, "--", root)
	seen := map[string]bool{}
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		rel, ok := strings.CutPrefix(p, root+"/")
		if !ok {
			continue
		}
		parts := strings.SplitN(rel, "/", 3)
		if len(parts) != 2 {
			// <child>/<file> is a direct file; <child>/<dir>/<file> is nested and does
			// not by itself make <child> an admitted package.
			continue
		}
		child, file := parts[0], parts[1]
		if child == "testdata" || strings.HasPrefix(child, ".") || strings.HasPrefix(child, "_") {
			continue
		}
		if strings.HasSuffix(file, ".go") && !strings.HasSuffix(file, "_test.go") {
			seen[child] = true
		}
	}
	return len(seen)
}

// childCeilingFindings is the pure decision core for one subtree. ceiling is the static
// cap and baseCount is the merge-base count; hasBase reports whether a merge base is
// known (without CI_BASE_SHA the static ceiling is the guard, as for the node test).
func childCeilingFindings(root string, got, ceiling, baseCount int, hasBase bool) []string {
	var findings []string
	if got > ceiling {
		findings = append(findings, fmt.Sprintf(
			"RULE child-package-ceiling %s has %d direct child production packages, above the ceiling %d: stop adding "+
				"flat micro-packages; converge the new single-purpose package into an existing bounded context or land a "+
				"coarse domain package together with the merge of the fragmented children it replaces (#34788)",
			root, got, ceiling))
	}
	if hasBase && got > baseCount {
		findings = append(findings, fmt.Sprintf(
			"RULE child-package-net-zero %s has %d direct child packages, more than the %d at the merge base: a coarse "+
				"domain package may be added only with the merge/replacement of at least as many flat children, so the net "+
				"count does not grow even if the ceiling is edited (#34788)",
			root, got, baseCount))
	}
	return findings
}

func TestAssistantHubFlatPackagesOnlyShrink(t *testing.T) {
	mergeBase := domainMergeBase(t)
	tree := os.DirFS(serverDir)
	for _, c := range convergenceChildRoots {
		t.Run(c.root, func(t *testing.T) {
			got := scanDirectChildPackages(t, tree, c.root)
			if len(got) == 0 {
				t.Fatalf("no direct child production packages found under %s", c.root)
			}
			t.Logf("%s has %d direct child production packages (ceiling %d)", c.root, len(got), c.ceiling)
			var baseCount int
			hasBase := false
			if mergeBase != "" {
				baseCount = directChildCountAtBase(t, mergeBase, c.root)
				hasBase = true
				t.Logf("%s has %d direct child packages at merge base %s", c.root, baseCount, mergeBase[:12])
			}
			for _, finding := range childCeilingFindings(c.root, len(got), c.ceiling, baseCount, hasBase) {
				t.Error(guardDiagnostic(t.Name(), finding,
					"Converge the package into a bounded context under the same root, or add a coarse domain package "+
						"together with the flat children it folds; when a convergence lowers the count, lower this ceiling"))
			}
		})
	}
}

// TestChildPackageCeilingPlanted exercises the admission scan and both ratchet gates on
// synthetic trees: a new flat child is refused, while replacing two flat children with
// one coarse domain package passes; test-only and nested integration packages follow the
// scanInternalPackages admission rule.
func TestChildPackageCeilingPlanted(t *testing.T) {
	// Base shape: two admitted flat children plus distractors that must not count.
	baseTree := fstest.MapFS{
		"internal/assistant/alpha/a.go": {Data: []byte("package alpha\n")},
		"internal/assistant/beta/b.go":  {Data: []byte("package beta\n")},
		// A direct child with only tests is not a production package.
		"internal/assistant/onlytest/x_test.go": {Data: []byte("package onlytest\n")},
		// A test-only child whose Go files live under a nested integration/ dir is not
		// admitted (the integration package is two levels below the root).
		"internal/assistant/itg/integration/x_test.go": {Data: []byte("package integration\n")},
		// testdata at the root is skipped.
		"internal/assistant/testdata/f.go": {Data: []byte("package testdata\n")},
		// alpha's own nested integration tests do not remove its direct prod file.
		"internal/assistant/alpha/integration/x_test.go": {Data: []byte("package integration\n")},
	}
	base := scanDirectChildPackages(t, baseTree, "internal/assistant")
	wantBase := []string{"internal/assistant/alpha", "internal/assistant/beta"}
	if !slices.Equal(base, wantBase) {
		t.Fatalf("base scan %q, want %q", base, wantBase)
	}
	const ceiling = 2

	// Adding one new flat child: above the merge-base count and (with a tight ceiling)
	// above the static ceiling.
	added := fstest.MapFS{
		"internal/assistant/alpha/a.go": {Data: []byte("package alpha\n")},
		"internal/assistant/beta/b.go":  {Data: []byte("package beta\n")},
		"internal/assistant/gamma/g.go": {Data: []byte("package gamma\n")},
	}
	addedGot := scanDirectChildPackages(t, added, "internal/assistant")
	if len(addedGot) != 3 {
		t.Fatalf("added scan %q, want 3 children", addedGot)
	}
	findings := childCeilingFindings("internal/assistant", len(addedGot), ceiling, len(base), true)
	joined := strings.Join(findings, "\n")
	for _, want := range []string{"above the ceiling 2", "more than the 2 at the merge base"} {
		if !strings.Contains(joined, want) {
			t.Errorf("adding a flat child: findings %q miss %q", joined, want)
		}
	}
	// A ceiling-only breach is reported even when no merge base is known.
	if f := childCeilingFindings("internal/hub", 32, hubChildPackageCeiling, 0, false); len(f) != 1 ||
		!strings.Contains(f[0], "above the ceiling 31") {
		t.Fatalf("expected one ceiling finding without a base, got %q", f)
	}

	// Replacing alpha+beta with one coarse domain package: net count 1 <= base 2 and the
	// ceiling 2, so both gates pass.
	merged := fstest.MapFS{
		"internal/assistant/domain/d.go": {Data: []byte("package domain\n")},
	}
	mergedGot := scanDirectChildPackages(t, merged, "internal/assistant")
	if len(mergedGot) != 1 {
		t.Fatalf("merged scan %q, want one coarse child", mergedGot)
	}
	if f := childCeilingFindings("internal/assistant", len(mergedGot), ceiling, len(base), true); len(f) != 0 {
		t.Fatalf("replacing two flat children with one coarse domain must pass, got %q", f)
	}

	// A one-for-one replacement keeps the count at the base and passes.
	swap := fstest.MapFS{
		"internal/assistant/alpha/a.go": {Data: []byte("package alpha\n")},
		"internal/assistant/delta/d.go": {Data: []byte("package delta\n")},
	}
	swapGot := scanDirectChildPackages(t, swap, "internal/assistant")
	if f := childCeilingFindings("internal/assistant", len(swapGot), ceiling, len(base), true); len(f) != 0 {
		t.Fatalf("one-for-one replacement must pass, got %q", f)
	}
}
