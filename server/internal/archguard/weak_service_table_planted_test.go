package archguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Positive and negative cases for the weak Service side-table guard. The analyzer is run on planted sources and the
// pure judge is fed synthetic file maps, so a new violation is proven to be blocked and the two frozen files are
// proven to keep their exact allowance.
func TestPlantedWeakServiceSites(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		want int
	}{
		{
			name: "weak pointer service",
			src: `package assistant
import "weak"
var bySvc map[weak.Pointer[Service]]*state
`,
			want: 1,
		},
		{
			name: "weak pointer star service",
			src: `package assistant
import "weak"
var bySvc map[weak.Pointer[*Service]]*state
`,
			want: 1,
		},
		{
			name: "weak make",
			src: `package assistant
import "weak"
func f(s *Service) { wp := weak.Make(s); _ = wp }
`,
			want: 1,
		},
		{
			name: "direct service key map",
			src: `package assistant
var globals = map[*Service]*state{}
`,
			want: 1,
		},
		{
			name: "full frozen shape counts four",
			src: `package assistant
import (
	"runtime"
	"weak"
)
var registry = struct{ bySvc map[weak.Pointer[Service]]*state }{
	bySvc: make(map[weak.Pointer[Service]]*state),
}
func (s *Service) state() *state {
	wp := weak.Make(s)
	runtime.AddCleanup(s, func(key weak.Pointer[Service]) { delete(registry.bySvc, key) }, wp)
	return nil
}
`,
			want: 4,
		},
		{
			name: "a subpackage Service is not the root key",
			src: `package healthtell
import "weak"
type Service struct{}
var bySvc map[weak.Pointer[Service]]*state
`,
			want: 1, // it is still a weak Service-keyed table; the file is not frozen, so the judge blocks it
		},
		{
			name: "weak pointer of another type is fine",
			src: `package assistant
import "weak"
var rows map[weak.Pointer[Capture]]*state
`,
			want: 0,
		},
		{
			name: "comment and string are not sites",
			src: `package assistant
// map[weak.Pointer[Service]] and weak.Make are forbidden here.
var s = "weak.Make(Service)"
`,
			want: 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sites, err := weakServiceSites("internal/assistant/planted.go", []byte(tc.src))
			if err != nil {
				t.Fatal(err)
			}
			if len(sites) != tc.want {
				var kinds []string
				for _, s := range sites {
					kinds = append(kinds, s.kind)
				}
				t.Fatalf("sites %v, want %d", kinds, tc.want)
			}
		})
	}
}

// The judge blocks a brand-new file, rejects growth of a frozen file and requires the exact pinned count.
func TestWeakSideTableJudgeBlocksNewAndGrowth(t *testing.T) {
	// exactFrozen is the full scan map with both frozen files at their pinned counts.
	exactFrozen := func() map[string][]weakServiceSite {
		m := map[string][]weakServiceSite{}
		for rel, n := range weakSideTableFrozen {
			m[rel] = make([]weakServiceSite, n)
		}
		return m
	}

	// A new file with one site is refused and named as NEW; the frozen rows stay exact.
	newFile := exactFrozen()
	newFile["internal/assistant/new_domain.go"] = []weakServiceSite{{path: "internal/assistant/new_domain.go", line: 10, kind: "weak.Make"}}
	if problems := weakSideTableProblems(newFile); len(problems) != 1 || !strings.Contains(problems[0], "NEW internal/assistant/new_domain.go") {
		t.Fatalf("new file problems = %v, want one NEW naming it", problems)
	}

	// A frozen file with one more site than pinned is refused as growth.
	grown := exactFrozen()
	grown["internal/assistant/todo_blockers_reconcile.go"] = make([]weakServiceSite, 5)
	if problems := weakSideTableProblems(grown); len(problems) != 1 || !strings.Contains(problems[0], "grew to 5") {
		t.Fatalf("growth problems = %v, want a grew-to-5 diagnostic", problems)
	}

	// A frozen file that shrank below its pin must lower the row.
	shrank := exactFrozen()
	shrank["internal/assistant/todo_blockers_reconcile.go"] = make([]weakServiceSite, 3)
	if problems := weakSideTableProblems(shrank); len(problems) != 1 || !strings.Contains(problems[0], "lower the frozen count") {
		t.Fatalf("shrink problems = %v, want a lower-the-row diagnostic", problems)
	}

	// A frozen row whose scanned file carries no site must be removed; the map holds that file with an empty slice
	// (the real scan records every file).
	removed := exactFrozen()
	removed["internal/assistant/todo_v2_attention_gate.go"] = []weakServiceSite{}
	problems := weakSideTableProblems(removed)
	foundRowRemoval := false
	for _, p := range problems {
		if strings.Contains(p, "todo_v2_attention_gate.go") && strings.Contains(p, "remove its weakSideTableFrozen row") {
			foundRowRemoval = true
		}
	}
	if !foundRowRemoval {
		t.Fatalf("missing-site problems = %v, want a remove-the-row diagnostic", problems)
	}

	// Exactly the two pinned files at their pinned counts pass with no problems.
	if problems := weakSideTableProblems(exactFrozen()); len(problems) != 0 {
		t.Fatalf("exact frozen counts should pass, got %v", problems)
	}
}

// The guard's own pin matches the two real frozen files exactly, proving the baseline is real and the guard passes.
func TestWeakSideTableFrozenMatchesTree(t *testing.T) {
	sitesByFile := map[string][]weakServiceSite{}
	for _, rel := range weakAssistantFiles(t) {
		src, err := os.ReadFile(filepath.Join(serverDir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		sites, err := weakServiceSites(rel, src)
		if err != nil {
			t.Fatal(err)
		}
		if len(sites) > 0 {
			sitesByFile[rel] = sites
		}
	}
	if problems := weakSideTableProblems(sitesByFile); len(problems) != 0 {
		t.Fatalf("the pinned freeze does not match the tree: %v", problems)
	}
	if len(sitesByFile) != 2 {
		var got []string
		for rel := range sitesByFile {
			got = append(got, rel)
		}
		t.Fatalf("expected exactly the two frozen to-do files, got %v", got)
	}
}
