package archguard

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var rootSizeKeys = []string{"src_files", "test_files", "src_lines", "test_lines"}

func rootSizeProblems(counts, limits, baseCounts, baseLimits map[string]int) []string {
	var problems []string
	for _, key := range rootSizeKeys {
		limit := limits[key]
		if baseLimits != nil && limit > baseLimits[key] {
			problems = append(problems, fmt.Sprintf("%s baseline rose from %d to %d", key, baseLimits[key], limit))
		}
		if baseCounts != nil {
			limit = min(limit, baseCounts[key])
		}
		if counts[key] > limit {
			problems = append(problems, fmt.Sprintf("%s is %d, above its limit %d", key, counts[key], limit))
		}
	}
	return problems
}

func TestRootPackageSizeOnlyShrinks(t *testing.T) {
	mergeBase := domainMergeBase(t)
	for _, pkg := range []string{"hub", "node"} {
		t.Run(pkg, func(t *testing.T) {
			name := pkg + "_root.txt"
			parse := func(text string) map[string]int {
				t.Helper()
				limits, problems := parseRootBaseline(name, text, rootSizeKeys)
				if len(problems) != 0 {
					t.Fatal(strings.Join(problems, "; "))
				}
				return limits
			}
			text := readTestdata(t, name)
			limits := parse(text)
			files := readRootGoFiles(t, filepath.Join(serverDir, "internal", pkg))
			counts, _ := countRootFiles(files)
			if counts["src_files"] == 0 {
				t.Fatalf("no Go source files in internal/%s", pkg)
			}
			t.Logf("internal/%s: %v", pkg, counts)
			var baseCounts, baseLimits map[string]int
			if mergeBase != "" {
				baseCounts, _ = countRootFiles(rootFilesAt(t, mergeBase, "internal/"+pkg, files))
				if before, ok := testdataAtBase(t, mergeBase, name); ok {
					baseLimits = parse(before)
				}
			}
			if os.Getenv("ROOT_SIZE_UPDATE") != "" {
				if lowered := lowerRootCounts(text, counts); lowered != text {
					if err := os.WriteFile(filepath.Join("testdata", name), []byte(lowered), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, problem := range rootSizeProblems(counts, limits, baseCounts, baseLimits) {
				t.Error(guardDiagnostic(t.Name(), fmt.Sprintf("RULE %s-root internal/%s %s", pkg, pkg, problem),
					"Move code and tests to the owning component under internal/"+pkg+" or to a module"))
			}
		})
	}
}

func TestPlantedRootSizeGrowth(t *testing.T) {
	counts, _ := countRootFiles(plantedRoot())
	for _, key := range rootSizeKeys {
		higher := maps.Clone(counts)
		higher[key]++
		for _, problems := range [][]string{
			rootSizeProblems(higher, counts, nil, nil),
			rootSizeProblems(higher, higher, counts, higher),
			rootSizeProblems(counts, higher, counts, counts),
		} {
			if len(problems) != 1 || !strings.HasPrefix(problems[0], key+" ") {
				t.Errorf("expected only %s to fail, got %q", key, problems)
			}
		}
	}
}
