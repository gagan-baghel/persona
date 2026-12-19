package archguard

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

// TestSubpackageSizeCapOnlyShrinks is the anti-"new fat root" guard (#34788). The direct
// child ceiling (subpackage_ceilings_test.go) stops flat micro-package sprawl; this guard
// stops an extracted subpackage from silently growing into a second multi-thousand-line
// root package. Every *single* production package (one directory, counting only the
// non-test *.go files directly in it, never its nested subpackages) under
// internal/assistant, internal/hub, internal/node and internal/agentexec is held to a
// high-ROI default cap. The root packages themselves are excluded: the assistant/node
// roots are already held by TestAssistantRootOnlyShrinks and TestRootPackageSizeOnlyShrinks,
// and internal/agentexec's root is far below the cap.
//
// The cap sits just above the measured P98 of the 528 non-root packages on origin/main
// (about 20 files / 5,420 lines; P95 was about 12 files / 3,000 lines), so healthy
// bounded contexts keep comfortable room while a runaway "second root" is hard-blocked.
// The small set of packages already over the cap is grandfathered in
// testdata/subpackage_size.txt with its measured counts as a frozen ceiling: a row may
// only shrink, a package may not grow above the merge base, and once it is within the
// default cap its row must be removed (it drops off the baseline). No new package may be
// added to the grandfather list.
//
// internal/agentexec joined the guard later (#33387 W9-0): its two already-over-cap
// packages (cursor and termhost/orcahost) are registered once under the per-root
// adoption rule below. That takeover is self-closing: it applies only while the merge-base
// baseline has no row under the adopted root, so after it lands every further agentexec
// row is refused exactly like the older roots'.
const (
	subpackageSizeBaseline = "subpackage_size.txt"
	// subpackageMaxFiles is the default production-file cap for one package directory.
	subpackageMaxFiles = 25
	// subpackageMaxLines is the default production-line cap for one package directory.
	subpackageMaxLines = 6000
	// subpackageSizeUpdate tightens existing baseline rows to measured counts
	// (never raising or adding them); a missing baseline is bootstrapped once.
	subpackageSizeUpdate = "SUBPACKAGE_SIZE_UPDATE"
)

var subpackageSizeRoots = []string{"internal/assistant", "internal/hub", "internal/node", "internal/agentexec"}

// subpackageSizeAdoptedRoots lists roots the single-package cap was extended to after
// the grandfather list first landed. A root here may register its already-over-cap
// packages once, in the change that adds the root, provided the merge-base baseline has
// no row under that root yet (subpackageSizeAdoptionAllowed). The exception closes by
// itself once the adoption merges: the next merge base carries those rows, so a later
// new row under the root is refused by the ordinary no-new-grandfather rule. Roots that
// were guarded from the start (assistant/hub/node) are never listed, so their absolute
// "no new row, no raise" checks are unchanged even when a root currently has no row
// (internal/hub has none today).
var subpackageSizeAdoptedRoots = []string{"internal/agentexec"}

// subpackageSizeRootOf returns the guarded root a package path sits under.
func subpackageSizeRootOf(pkg string) (string, bool) {
	for _, root := range subpackageSizeRoots {
		if pkg == root || strings.HasPrefix(pkg, root+"/") {
			return root, true
		}
	}
	return "", false
}

// subpackageSizeAdoptionAllowed reports whether a row absent at the merge base is the
// one-time takeover registration of a newly adopted root. It requires the root to be
// explicitly adopted and the base baseline to contain no row under that root at all.
func subpackageSizeAdoptionAllowed(row subpackageSizeRow, baseRows map[string]subpackageSizeRow) bool {
	root, ok := subpackageSizeRootOf(row.pkg)
	if !ok || !slices.Contains(subpackageSizeAdoptedRoots, root) {
		return false
	}
	for basePkg := range baseRows {
		if baseRoot, ok := subpackageSizeRootOf(basePkg); ok && baseRoot == root {
			return false
		}
	}
	return true
}

// subpackageSize is one single package directory's direct production size.
type subpackageSize struct {
	pkg   string
	files int
	lines int
}

// subpackageSizeRow is one grandfathered package's frozen ceiling.
type subpackageSizeRow struct {
	pkg   string
	files int
	lines int
}

// validSubpackagePkg keeps baseline rows inside the three guarded trees and off the root
// packages themselves.
func validSubpackagePkg(pkg string) bool {
	for _, root := range subpackageSizeRoots {
		if pkg == root {
			return false
		}
		if strings.HasPrefix(pkg, root+"/") && len(strings.TrimPrefix(pkg, root+"/")) > 0 {
			return true
		}
	}
	return false
}

// scanSubpackageSizes measures every single production package under the three roots. A
// package counts only the non-test .go files directly in its own directory; nested
// subpackages are measured as their own packages. testdata and dot/underscore directories
// are skipped at every depth.
func scanSubpackageSizes(t *testing.T, tree fs.FS) []subpackageSize {
	t.Helper()
	counts := map[string]*subpackageSize{}
	for _, root := range subpackageSizeRoots {
		err := fs.WalkDir(tree, root, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if name != root && (entry.Name() == "testdata" ||
					strings.HasPrefix(entry.Name(), ".") || strings.HasPrefix(entry.Name(), "_")) {
					return fs.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			dir := path.Dir(name)
			if slices.Contains(subpackageSizeRoots, dir) {
				return nil // the root packages are guarded separately
			}
			src, err := fs.ReadFile(tree, name)
			if err != nil {
				return err
			}
			c := counts[dir]
			if c == nil {
				c = &subpackageSize{pkg: dir}
				counts[dir] = c
			}
			c.files++
			c.lines += countGoSourceLines(src)
			return nil
		})
		if errors.Is(err, fs.ErrNotExist) {
			continue // a planted tree may only contain some roots
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	out := make([]subpackageSize, 0, len(counts))
	for _, c := range counts {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b subpackageSize) int { return strings.Compare(a.pkg, b.pkg) })
	return out
}

// parseSubpackageSize reads "<package> <src_files> <src_lines>" rows. Comments and blank
// lines are ignored (listLine strips inline comments too). Rows must be sorted by package.
func parseSubpackageSize(text string) ([]subpackageSizeRow, []string) {
	var rows []subpackageSizeRow
	var problems []string
	seen := map[string]bool{}
	var prev string
	for _, line := range listLines(text) {
		fields := strings.Fields(line)
		if len(fields) != 3 {
			problems = append(problems, fmt.Sprintf("testdata/%s: %q is not \"<package> <src_files> <src_lines>\"",
				subpackageSizeBaseline, line))
			continue
		}
		pkg := fields[0]
		files, errFiles := strconv.Atoi(fields[1])
		lines, errLines := strconv.Atoi(fields[2])
		if errFiles != nil || errLines != nil || files <= 0 || lines <= 0 {
			problems = append(problems, fmt.Sprintf("testdata/%s: %q needs positive integer counts",
				subpackageSizeBaseline, line))
			continue
		}
		if !validSubpackagePkg(pkg) {
			problems = append(problems, fmt.Sprintf("testdata/%s: %q must be a non-root package under %s",
				subpackageSizeBaseline, pkg, strings.Join(subpackageSizeRoots, ", ")))
			continue
		}
		if seen[pkg] {
			problems = append(problems, fmt.Sprintf("testdata/%s lists %s twice", subpackageSizeBaseline, pkg))
			continue
		}
		if prev != "" && pkg < prev {
			problems = append(problems, fmt.Sprintf("testdata/%s rows must be sorted: %s follows %s",
				subpackageSizeBaseline, pkg, prev))
		}
		seen[pkg] = true
		prev = pkg
		rows = append(rows, subpackageSizeRow{pkg: pkg, files: files, lines: lines})
	}
	return rows, problems
}

// subpackageSizeFindings is the pure decision core. measured is the current tree, rows the
// frozen baseline, baseRows the baseline at the merge base (nil when the file is new at the
// base), baseSizes the merge-base measurements for grandfathered packages and haveBase
// whether a merge base is known.
func subpackageSizeFindings(measured []subpackageSize, rows []subpackageSizeRow,
	baseRows map[string]subpackageSizeRow, baseSizes map[string]subpackageSize, haveBase bool) []string {
	var findings []string
	byPkg := map[string]subpackageSize{}
	for _, m := range measured {
		byPkg[m.pkg] = m
	}
	rowByPkg := map[string]subpackageSizeRow{}
	for _, r := range rows {
		rowByPkg[r.pkg] = r
	}
	for _, m := range measured {
		row, grandfathered := rowByPkg[m.pkg]
		if !grandfathered {
			if m.files > subpackageMaxFiles || m.lines > subpackageMaxLines {
				findings = append(findings, fmt.Sprintf(
					"RULE subpackage-size %s is a new subpackage with %d production files / %d lines, above the cap %d files / %d lines: "+
						"split it into cohesive bounded-context packages or converge it into an existing component; a new package may not be grandfathered (#34788)",
					m.pkg, m.files, m.lines, subpackageMaxFiles, subpackageMaxLines))
			}
			continue
		}
		if m.files > row.files || m.lines > row.lines {
			findings = append(findings, fmt.Sprintf(
				"RULE subpackage-size %s is %d files / %d lines, above its frozen baseline %d files / %d lines: "+
					"grandfathered packages only shrink; split or move code out instead of growing the package (#34788)",
				m.pkg, m.files, m.lines, row.files, row.lines))
		}
		if haveBase {
			if base, ok := baseSizes[m.pkg]; ok && (m.files > base.files || m.lines > base.lines) {
				findings = append(findings, fmt.Sprintf(
					"RULE subpackage-size %s grew to %d files / %d lines, above its %d files / %d lines at the merge base: "+
						"the net size of a grandfathered package must not grow relative to main (#34788)",
					m.pkg, m.files, m.lines, base.files, base.lines))
			}
		}
		if m.files <= subpackageMaxFiles && m.lines <= subpackageMaxLines {
			findings = append(findings, fmt.Sprintf(
				"RULE subpackage-size %s is now within the default cap (%d files / %d lines): remove its row from testdata/%s "+
					"(run SUBPACKAGE_SIZE_UPDATE=1) so it drops off the grandfather list (#34788)",
				m.pkg, m.files, m.lines, subpackageSizeBaseline))
		}
	}
	for _, row := range rows {
		if _, ok := byPkg[row.pkg]; !ok {
			findings = append(findings, fmt.Sprintf(
				"RULE subpackage-size testdata/%s still lists %s, which has no production package: remove the row",
				subpackageSizeBaseline, row.pkg))
		}
		if baseRows != nil {
			baseRow, existed := baseRows[row.pkg]
			if !existed {
				if subpackageSizeAdoptionAllowed(row, baseRows) {
					// One-time takeover of a root the cap is newly extended to: its
					// already-over-cap packages are registered at their measured size.
					// The allowance is closed for every later merge base.
					continue
				}
				findings = append(findings, fmt.Sprintf(
					"RULE subpackage-size %s is a new grandfather row: the baseline is the one-time list of packages already "+
						"over the cap; no new package may be added to it, so split or shrink the package instead (#34788)",
					row.pkg))
			} else if row.files > baseRow.files || row.lines > baseRow.lines {
				// The row is a frozen allowance. Raising it even while the measured
				// package is unchanged pre-builds headroom ("reservoir") that the
				// merge-base growth gate cannot see, so reject any ceiling increase
				// against the baseline at the merge base. Rows only shrink.
				findings = append(findings, fmt.Sprintf(
					"RULE subpackage-size %s raises its frozen allowance from %d files / %d lines at the merge base to %d files / %d lines: "+
						"grandfather rows only shrink; a higher ceiling must not be pre-provisioned, so keep or lower the row and split the package (#34788)",
					row.pkg, baseRow.files, baseRow.lines, row.files, row.lines))
			}
		}
	}
	slices.Sort(findings)
	return findings
}

// packageSizeAtBase measures one package directory's direct production size at the merge
// base from git blobs, using the same direct-file predicate as scanSubpackageSizes.
func packageSizeAtBase(t *testing.T, mergeBase, pkg string) (files, lines int) {
	t.Helper()
	out := domainGit(t, "ls-tree", "-r", "--name-only", "-z", mergeBase, "--", pkg)
	var repoPaths []string
	for _, p := range strings.Split(out, "\x00") {
		if p == "" {
			continue
		}
		rel, ok := strings.CutPrefix(p, pkg+"/")
		if !ok || strings.Contains(rel, "/") {
			continue // direct file only; nested packages are measured separately
		}
		if strings.HasSuffix(rel, ".go") && !strings.HasSuffix(rel, "_test.go") {
			repoPaths = append(repoPaths, "server/"+p)
		}
	}
	blobs := gitBlobs(t, mergeBase, repoPaths)
	for _, repoPath := range repoPaths {
		files++
		lines += countGoSourceLines([]byte(blobs[repoPath]))
	}
	return files, lines
}

// subpackageSizeBaselineHeader is the English header written above the rows.
func subpackageSizeBaselineHeader() string {
	return "# Single-package size cap grandfather list for internal/{assistant,hub,node,agentexec} (#34788, #33387 W9-0).\n" +
		"# Each row is \"<package> <production_go_files> <production_go_lines>\" and is the frozen\n" +
		"# ceiling for a package already over the default cap (25 files / 6000 lines) when the guard\n" +
		"# landed, or when its root was first brought under the cap. Rows only shrink; a package that\n" +
		"# reaches the cap drops off this list. Update mode tightens existing rows to measured counts,\n" +
		"# never raises them and never adds a package; a genuinely new over-cap package must be split\n" +
		"# or converged, not grandfathered. The agentexec rows are the one-time first takeover of that\n" +
		"# root; no further agentexec row may be added. Tighten with:\n" +
		"# SUBPACKAGE_SIZE_UPDATE=1 go test -count=1 -run '^TestSubpackageSizeCapOnlyShrinks$' ./internal/archguard/\n"
}

// overCapSubpackageRows selects the packages currently over the default cap.
// The scanner returns them sorted; this is used only to bootstrap a baseline
// file that does not exist yet.
func overCapSubpackageRows(measured []subpackageSize) []subpackageSizeRow {
	var rows []subpackageSizeRow
	for _, m := range measured {
		if m.files > subpackageMaxFiles || m.lines > subpackageMaxLines {
			rows = append(rows, subpackageSizeRow{pkg: m.pkg, files: m.files, lines: m.lines})
		}
	}
	return rows
}

// lowerSubpackageSizeRows tightens the existing frozen rows to the measured
// counts without ever raising them: each metric becomes the smaller of its
// recorded ceiling and the measurement. Rows whose package disappeared or has
// reached the default cap are dropped. The package set is fixed — a measured
// package without an existing row is never added, so update mode cannot create
// a new grandfather entry. The input rows are sorted and filtering preserves
// that order. This mirrors lowerInternalTempSizeBaseline's never-raise rule.
func lowerSubpackageSizeRows(rows []subpackageSizeRow, measured []subpackageSize) []subpackageSizeRow {
	byPkg := make(map[string]subpackageSize, len(measured))
	for _, m := range measured {
		byPkg[m.pkg] = m
	}
	lowered := make([]subpackageSizeRow, 0, len(rows))
	for _, r := range rows {
		m, ok := byPkg[r.pkg]
		if !ok {
			continue // the package no longer exists: remove its row
		}
		if m.files <= subpackageMaxFiles && m.lines <= subpackageMaxLines {
			continue // it reached the cap: it drops off the grandfather list
		}
		files, lines := r.files, r.lines
		if m.files < files {
			files = m.files
		}
		if m.lines < lines {
			lines = m.lines
		}
		lowered = append(lowered, subpackageSizeRow{pkg: r.pkg, files: files, lines: lines})
	}
	return lowered
}

// writeSubpackageSizeBaseline renders the header and the given rows and writes
// the baseline. The caller chooses the row set: overCapSubpackageRows for a
// one-time bootstrap or lowerSubpackageSizeRows for an update.
func writeSubpackageSizeBaseline(t *testing.T, rows []subpackageSizeRow) {
	t.Helper()
	var b strings.Builder
	b.WriteString(subpackageSizeBaselineHeader())
	for _, r := range rows {
		fmt.Fprintf(&b, "%s %d %d\n", r.pkg, r.files, r.lines)
	}
	if err := os.WriteFile(filepath.Join("testdata", subpackageSizeBaseline), []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSubpackageSizeCapOnlyShrinks(t *testing.T) {
	mergeBase := domainMergeBase(t)
	baselinePath := filepath.Join("testdata", subpackageSizeBaseline)
	raw, err := os.ReadFile(baselinePath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	update := os.Getenv(subpackageSizeUpdate) != ""
	if errors.Is(err, fs.ErrNotExist) && !update {
		t.Fatalf("testdata/%s is missing; generate it with %s=1", subpackageSizeBaseline, subpackageSizeUpdate)
	}
	rows, problems := parseSubpackageSize(string(raw))
	if len(problems) > 0 {
		t.Fatal(strings.Join(problems, "; "))
	}

	measured := scanSubpackageSizes(t, os.DirFS(serverDir))
	t.Logf("measured %d non-root single packages under %s", len(measured), strings.Join(subpackageSizeRoots, ", "))
	if update {
		if errors.Is(err, fs.ErrNotExist) {
			// One-time bootstrap: freeze the packages currently over the cap.
			writeSubpackageSizeBaseline(t, overCapSubpackageRows(measured))
		} else {
			// Maintenance: tighten the existing rows to measured counts, never
			// raising one and never adding a package.
			writeSubpackageSizeBaseline(t, lowerSubpackageSizeRows(rows, measured))
		}
		rows, problems = parseSubpackageSize(func() string {
			text, readErr := os.ReadFile(baselinePath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			return string(text)
		}())
		if len(problems) > 0 {
			t.Fatal(strings.Join(problems, "; "))
		}
		t.Logf("tightened testdata/%s to %d grandfather rows", subpackageSizeBaseline, len(rows))
	}

	var baseRows map[string]subpackageSizeRow
	if baseText, ok := testdataAtBase(t, mergeBase, subpackageSizeBaseline); ok {
		baseParsed, baseProblems := parseSubpackageSize(baseText)
		if len(baseProblems) > 0 {
			t.Fatalf("testdata/%s at the merge base does not read: %s",
				subpackageSizeBaseline, strings.Join(baseProblems, "; "))
		}
		baseRows = map[string]subpackageSizeRow{}
		for _, r := range baseParsed {
			baseRows[r.pkg] = r
		}
	}
	var baseSizes map[string]subpackageSize
	if mergeBase != "" {
		baseSizes = map[string]subpackageSize{}
		for _, r := range rows {
			files, lines := packageSizeAtBase(t, mergeBase, r.pkg)
			baseSizes[r.pkg] = subpackageSize{pkg: r.pkg, files: files, lines: lines}
			t.Logf("%s at merge base: %d files / %d lines", r.pkg, files, lines)
		}
	}

	findings := subpackageSizeFindings(measured, rows, baseRows, baseSizes, mergeBase != "")
	for _, finding := range findings {
		t.Error(guardDiagnostic(t.Name(), finding,
			"Split the package into cohesive bounded-context packages or move code into existing components; "+
				"for a grandfathered package only shrink it and tighten/remove its row with SUBPACKAGE_SIZE_UPDATE=1"))
	}
}

func TestSubpackageSizePlanted(t *testing.T) {
	// Scanner semantics: direct files count once per package; nested packages are their
	// own; tests and testdata are excluded; the root package is excluded.
	tree := fstest.MapFS{
		"internal/assistant/big/a.go":          {Data: []byte("package big\n\nfunc A() {}\n")}, // 3 lines
		"internal/assistant/big/b.go":          {Data: []byte("package big\n")},                // 1 line
		"internal/assistant/big/b_test.go":     {Data: []byte("package big\n")},
		"internal/assistant/big/testdata/x.go": {Data: []byte("package testdata\n")},
		"internal/assistant/big/nested/c.go":   {Data: []byte("package nested\n")},
		"internal/assistant/root.go":           {Data: []byte("package assistant\n")},
		"internal/hub/small/h.go":              {Data: []byte("package small\n")},
		// internal/agentexec is guarded too (#33387 W9-0): its root package is excluded,
		// while a direct child and that child's nested package are counted independently.
		"internal/agentexec/root.go":                         {Data: []byte("package agentexec\n")},
		"internal/agentexec/cursor/a.go":                     {Data: []byte("package cursor\n")},
		"internal/agentexec/cursor/b.go":                     {Data: []byte("package cursor\n")},
		"internal/agentexec/cursor/nested/c.go":              {Data: []byte("package nested\n")},
		"internal/agentexec/termhost/orcahost/h.go":          {Data: []byte("package orcahost\n")},
		"internal/agentexec/termhost/orcahost/testdata/x.go": {Data: []byte("package testdata\n")},
	}
	sizes := scanSubpackageSizes(t, tree)
	byPkg := map[string]subpackageSize{}
	for _, s := range sizes {
		byPkg[s.pkg] = s
	}
	big := byPkg["internal/assistant/big"]
	if big.files != 2 || big.lines != 4 {
		t.Errorf("big package counted %d files/%d lines, want 2/4 (direct prod only)", big.files, big.lines)
	}
	if nested := byPkg["internal/assistant/big/nested"]; nested.files != 1 || nested.lines != 1 {
		t.Errorf("nested package counted %+v, want 1/1", nested)
	}
	if _, ok := byPkg["internal/assistant"]; ok {
		t.Error("the assistant root package must be excluded from the subpackage size scan")
	}
	if _, ok := byPkg["internal/assistant/big/testdata"]; ok {
		t.Error("testdata must not be scanned as a package")
	}
	// The agentexec root is excluded like the other roots; its children and nested
	// packages are each measured on their own directory.
	if ag := byPkg["internal/agentexec/cursor"]; ag.files != 2 || ag.lines != 2 {
		t.Errorf("agentexec/cursor counted %d files/%d lines, want 2/2 (direct prod only)", ag.files, ag.lines)
	}
	if nested := byPkg["internal/agentexec/cursor/nested"]; nested.files != 1 || nested.lines != 1 {
		t.Errorf("agentexec/cursor/nested counted %+v, want 1/1", nested)
	}
	if _, ok := byPkg["internal/agentexec"]; ok {
		t.Error("the agentexec root package must be excluded from the subpackage size scan")
	}
	if _, ok := byPkg["internal/agentexec/termhost/orcahost/testdata"]; ok {
		t.Error("agentexec testdata must not be scanned as a package")
	}

	// Parser validation.
	if rows, problems := parseSubpackageSize("internal/assistant/launch 9 6494\n"); len(problems) != 0 || len(rows) != 1 {
		t.Fatalf("valid row failed: rows=%v problems=%v", rows, problems)
	}
	if rows, problems := parseSubpackageSize("internal/agentexec/cursor 26 7846\n"); len(problems) != 0 || len(rows) != 1 {
		t.Fatalf("valid agentexec row failed: rows=%v problems=%v", rows, problems)
	}
	for _, bad := range []string{
		"internal/assistant/launch 9",                                        // missing lines
		"internal/assistant/launch x 10",                                     // non-integer files
		"internal/assistant/launch 0 10",                                     // non-positive
		"internal/assistant 10 100",                                          // root package
		"internal/agentexec 10 100",                                          // agentexec root package
		"internal/other/x 10 100",                                            // outside the guarded roots
		"internal/assistant/launch 9 6494\ninternal/assistant/launch 8 6000", // duplicate
		"internal/hub/z 1 1\ninternal/assistant/a 1 1",                       // unsorted
	} {
		if _, problems := parseSubpackageSize(bad); len(problems) == 0 {
			t.Errorf("expected parse problem for %q", bad)
		}
	}

	over := func(pkg string, files, lines int) subpackageSize {
		return subpackageSize{pkg: pkg, files: files, lines: lines}
	}
	row := func(pkg string, files, lines int) subpackageSizeRow {
		return subpackageSizeRow{pkg: pkg, files: files, lines: lines}
	}

	// A brand-new package over either cap is blocked.
	newFat := []subpackageSize{over("internal/assistant/newfat", subpackageMaxFiles+1, 100)}
	if f := subpackageSizeFindings(newFat, nil, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "above the cap 25 files / 6000 lines") {
		t.Fatalf("new over-file package must be blocked, got %q", f)
	}
	newFatLines := []subpackageSize{over("internal/hub/newfat", 5, subpackageMaxLines+1)}
	if f := subpackageSizeFindings(newFatLines, nil, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "above the cap") {
		t.Fatalf("new over-line package must be blocked, got %q", f)
	}
	// A package within both caps passes without a row.
	if f := subpackageSizeFindings([]subpackageSize{over("internal/node/tidy", 10, 2000)}, nil, nil, nil, false); len(f) != 0 {
		t.Fatalf("within-cap package must pass, got %q", f)
	}

	// A grandfathered package that shrinks but remains over the default cap stays quiet.
	grand := []subpackageSize{over("internal/assistant/old", 26, 7000)}
	rows := []subpackageSizeRow{row("internal/assistant/old", 30, 8000)}
	if f := subpackageSizeFindings(grand, rows, nil, nil, false); len(f) != 0 {
		t.Fatalf("shrunk-but-still-over-cap grandfathered package must pass, got %q", f)
	}
	grown := []subpackageSize{over("internal/assistant/old", 31, 4000)}
	if f := subpackageSizeFindings(grown, rows, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "above its frozen baseline 30 files / 8000 lines") {
		t.Fatalf("growing past the row must fail, got %q", f)
	}

	// Growth above the merge-base measurement fails even when still under the row.
	baseSizes := map[string]subpackageSize{"internal/assistant/old": over("internal/assistant/old", 26, 7000)}
	grewBase := []subpackageSize{over("internal/assistant/old", 27, 7000)}
	if f := subpackageSizeFindings(grewBase, rows, nil, baseSizes, true); len(f) != 1 ||
		!strings.Contains(f[0], "above its 26 files / 7000 lines at the merge base") {
		t.Fatalf("growth above merge base must fail, got %q", f)
	}
	if f := subpackageSizeFindings(grand, rows, nil, baseSizes, true); len(f) != 0 {
		t.Fatalf("unchanged-from-base grandfathered package must pass, got %q", f)
	}

	// A grandfathered package that reaches the default cap must drop its row.
	withinCap := []subpackageSize{over("internal/assistant/old", 25, 6000)}
	if f := subpackageSizeFindings(withinCap, rows, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "now within the default cap") {
		t.Fatalf("within-cap grandfather row must be flagged for removal, got %q", f)
	}

	// A row absent at the merge base is a forbidden new grandfather entry.
	baseRows := map[string]subpackageSizeRow{"internal/assistant/existing": row("internal/assistant/existing", 26, 6001)}
	newRow := []subpackageSizeRow{row("internal/assistant/newgrand", 26, 6001)}
	measured := []subpackageSize{over("internal/assistant/newgrand", 26, 6001)}
	if f := subpackageSizeFindings(measured, newRow, baseRows, nil, true); !slices.ContainsFunc(f, func(s string) bool {
		return strings.Contains(s, "new grandfather row")
	}) {
		t.Fatalf("new grandfather row must be refused, got %q", f)
	}
	// At bootstrap the baseline is absent at the base (baseRows == nil), so the one-time
	// list is allowed.
	if f := subpackageSizeFindings(measured, newRow, nil, nil, true); len(f) != 0 {
		t.Fatalf("bootstrap baseline should be allowed, got %q", f)
	}

	// A row whose package disappeared must be removed.
	if f := subpackageSizeFindings(nil, rows, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "still lists internal/assistant/old") {
		t.Fatalf("missing package row must be flagged, got %q", f)
	}

	// --- internal/agentexec: one-time root adoption, cap and no-rebound (#33387 W9-0) ---
	// A brand-new agentexec package over either cap is blocked even without a row.
	agNewFiles := []subpackageSize{over("internal/agentexec/foo", subpackageMaxFiles+1, 100)}
	if f := subpackageSizeFindings(agNewFiles, nil, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "above the cap 25 files / 6000 lines") {
		t.Fatalf("new over-file agentexec package must be blocked, got %q", f)
	}
	agNewLines := []subpackageSize{over("internal/agentexec/foo", 5, subpackageMaxLines+1)}
	if f := subpackageSizeFindings(agNewLines, nil, nil, nil, false); len(f) != 1 ||
		!strings.Contains(f[0], "above the cap") {
		t.Fatalf("new over-line agentexec package must be blocked, got %q", f)
	}

	// The two packages already over the cap are the one-time takeover rows, registered
	// at their measured counts. With an empty agentexec baseline at the merge base the
	// adoption is allowed and the measured packages pass.
	agRows := []subpackageSizeRow{
		row("internal/agentexec/cursor", 26, 7846),
		row("internal/agentexec/termhost/orcahost", 26, 6840),
	}
	agMeasured := []subpackageSize{
		over("internal/agentexec/cursor", 26, 7846),
		over("internal/agentexec/termhost/orcahost", 26, 6840),
	}
	if f := subpackageSizeFindings(agMeasured, agRows, map[string]subpackageSizeRow{}, nil, true); len(f) != 0 {
		t.Fatalf("one-time agentexec takeover rows must pass with no agentexec base row, got %q", f)
	}

	// Adoption is self-closing: once the base already carries an agentexec row, a further
	// new agentexec package is a forbidden new grandfather entry.
	closedBase := map[string]subpackageSizeRow{
		"internal/agentexec/cursor": row("internal/agentexec/cursor", 26, 7846),
	}
	thirdRow := []subpackageSizeRow{row("internal/agentexec/newfat", 26, 7000)}
	thirdMeasured := []subpackageSize{over("internal/agentexec/newfat", 26, 7000)}
	if f := subpackageSizeFindings(thirdMeasured, thirdRow, closedBase, nil, true); !slices.ContainsFunc(f, func(s string) bool { return strings.Contains(s, "new grandfather row") }) {
		t.Fatalf("a further agentexec row after adoption must be refused, got %q", f)
	}

	// The adopted packages still cannot rebound: growth above the frozen row and above
	// the merge-base measurement is blocked on both gates.
	agGrown := []subpackageSize{over("internal/agentexec/cursor", 27, 7846)}
	agBaseSizes := map[string]subpackageSize{
		"internal/agentexec/cursor": over("internal/agentexec/cursor", 26, 7846),
	}
	agFindings := subpackageSizeFindings(agGrown, agRows[:1], closedBase, agBaseSizes, true)
	agJoined := strings.Join(agFindings, "\n")
	if !strings.Contains(agJoined, "above its frozen baseline 26 files / 7846 lines") ||
		!strings.Contains(agJoined, "above its 26 files / 7846 lines at the merge base") {
		t.Fatalf("agentexec cursor rebound must trip the frozen-row and merge-base gates, got %q", agFindings)
	}

	// Existing roots keep the absolute rule: a new hub row is refused even though hub
	// has no grandfather row at the base today (it is not an adopted root).
	hubRow := []subpackageSizeRow{row("internal/hub/newfat", 26, 7000)}
	hubMeasured := []subpackageSize{over("internal/hub/newfat", 26, 7000)}
	if f := subpackageSizeFindings(hubMeasured, hubRow, map[string]subpackageSizeRow{}, nil, true); !slices.ContainsFunc(f, func(s string) bool { return strings.Contains(s, "new grandfather row") }) {
		t.Fatalf("a new hub row must still be refused (hub is not adopted), got %q", f)
	}
}

// TestSubpackageSizeLowerUpdatePlanted proves update mode is a lower-only
// maintenance operation: it never raises an existing row, never adds a package,
// and drops rows for packages that shrank under the cap or disappeared. This is
// the shrink-only invariant the grandfather list rests on.
func TestSubpackageSizeLowerUpdatePlanted(t *testing.T) {
	existing := []subpackageSizeRow{
		{pkg: "internal/assistant/grew", files: 30, lines: 8000},
		{pkg: "internal/assistant/shrank", files: 30, lines: 8000},
		{pkg: "internal/assistant/within", files: 26, lines: 7000},
		{pkg: "internal/assistant/gone", files: 26, lines: 7000},
	}
	measured := []subpackageSize{
		// Grew past its row: the row must stay at the frozen counts, not rise.
		{pkg: "internal/assistant/grew", files: 31, lines: 8100},
		// Shrunk but still over the file cap: both counts tighten to measured.
		{pkg: "internal/assistant/shrank", files: 27, lines: 7000},
		// Reached the cap exactly: its row must be dropped.
		{pkg: "internal/assistant/within", files: subpackageMaxFiles, lines: subpackageMaxLines},
		// A new over-cap package absent from the rows: must never be added.
		{pkg: "internal/assistant/newfat", files: 26, lines: 7000},
		// "gone" is simply absent from measured.
	}
	lowered := lowerSubpackageSizeRows(existing, measured)
	want := []subpackageSizeRow{
		{pkg: "internal/assistant/grew", files: 30, lines: 8000},
		{pkg: "internal/assistant/shrank", files: 27, lines: 7000},
	}
	if !slices.Equal(lowered, want) {
		t.Fatalf("lowered rows = %+v, want %+v (growth not raised; within/gone dropped; newfat absent)", lowered, want)
	}

	// A tightened row still cannot legitimize growth: the decision core keeps
	// flagging a measurement above the frozen row even after update rewrites it.
	findings := subpackageSizeFindings(measured[:2], lowered, nil, nil, false)
	if len(findings) != 1 || !strings.Contains(findings[0], "above its frozen baseline 30 files / 8000 lines") {
		t.Fatalf("growth must still be reported after a lower-only update, got %q", findings)
	}

	// Bootstrap selection contains only over-cap measured packages and is sorted.
	bootstrap := overCapSubpackageRows([]subpackageSize{
		{pkg: "internal/node/tidy", files: 10, lines: 2000},
		{pkg: "internal/hub/fat", files: 26, lines: 100},
	})
	if len(bootstrap) != 1 || bootstrap[0].pkg != "internal/hub/fat" {
		t.Fatalf("bootstrap rows = %+v, want only internal/hub/fat", bootstrap)
	}
}

// TestSubpackageSizeBaselineRaisePlanted proves the shrink-only rule on the
// baseline itself: an existing row may never be raised above its merge-base
// value, even when the measured package has not grown (the quota-reservoir
// case). Raising files or lines is rejected; lowering or holding is allowed.
func TestSubpackageSizeBaselineRaisePlanted(t *testing.T) {
	const pkg = "internal/assistant/old"
	baseRows := map[string]subpackageSizeRow{
		pkg: {pkg: pkg, files: 30, lines: 8000},
	}
	// Measured stays below the base allowance and over the default cap, so the
	// only possible finding is the row-raise check.
	measured := []subpackageSize{{pkg: pkg, files: 26, lines: 7000}}
	hasRaise := func(findings []string) bool {
		return slices.ContainsFunc(findings, func(s string) bool {
			return strings.Contains(s, "raises its frozen allowance")
		})
	}

	cases := []struct {
		name      string
		row       subpackageSizeRow
		wantRaise bool
	}{
		{"raise files", subpackageSizeRow{pkg: pkg, files: 31, lines: 8000}, true},
		{"raise lines", subpackageSizeRow{pkg: pkg, files: 30, lines: 8001}, true},
		{"raise both", subpackageSizeRow{pkg: pkg, files: 32, lines: 8100}, true},
		{"hold equal", subpackageSizeRow{pkg: pkg, files: 30, lines: 8000}, false},
		{"lower both", subpackageSizeRow{pkg: pkg, files: 29, lines: 7900}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			findings := subpackageSizeFindings(measured, []subpackageSizeRow{tc.row}, baseRows, nil, true)
			if got := hasRaise(findings); got != tc.wantRaise {
				t.Fatalf("row %+v raise-finding=%v, want %v; findings=%q", tc.row, got, tc.wantRaise, findings)
			}
			if !tc.wantRaise && len(findings) != 0 {
				t.Fatalf("lowered/equal row must pass cleanly, got %q", findings)
			}
		})
	}
}
