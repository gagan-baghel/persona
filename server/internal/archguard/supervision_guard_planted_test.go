package archguard

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestSupervisionPlantedReferences(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"config read", "_ = cfg.Leaders", 1},
		{"settings read", "_ = s.settings(ctx).Leaders", 1},
		{"renamed config", "alias := cfg; _ = alias.Leaders", 1},
		{"nested config", "_ = state.cfg.Leaders", 1},
		{"method value", "f := s.sideSupervisor; _ = f", 1},
		{"live method value", "_ = (*Service).liveSideSupervisor", 1},
		{"direct side", "_ = sideSupervisor(ctx, id)", 1},
		{"side call", "if s.sideSupervisor(ctx, id) {}", 1},
		{"live side call", "if s.liveSideSupervisor(ctx, id) {}", 1},
		{"fixture assignment", "cfg.Leaders = []string{\"lead-dir-1\"}", 1},
		{"duplicate access", "_ = cfg.Leaders; _ = cfg.Leaders", 2},
		{"closure", "_ = func() { _ = cfg.Leaders }", 1},
		{"comments and strings", "// cfg.Leaders s.sideSupervisor(ctx, id)\n_ = \"settings(ctx).Leaders liveSideSupervisor\"", 0},
		{"unified primitives", "_ = s.supervisionRoleOf(ctx, id); _ = s.activeSupervisor(ctx, id); _ = s.spaceSupervisorOf(ctx, space); _ = s.supervisionChainAbove(ctx, id); _ = s.canGovern(ctx, id, target); _ = registry.ActiveSupervisors(ctx)", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			refs, err := supervisionReferences("internal/assistant/planted.go", []byte("package p\nfunc f() {\n"+tc.body+"\n}"))
			if err != nil {
				t.Fatal(err)
			}
			if len(refs) != tc.want {
				t.Fatalf("references = %v, want %d", refs, tc.want)
			}
			problems := supervisionSites.judge(refs, map[string]string{})
			if len(problems) != tc.want {
				t.Fatalf("unlisted references must fail: %v", problems)
			}
		})
	}
	for _, src := range []string{
		"package p\nvar cached = cfg.Leaders",
		"package p\nfunc (*Service) sideSupervisor() {}",
		"package p\nfunc (*Service) liveSideSupervisor() {}",
	} {
		refs, err := supervisionReferences("internal/assistant/planted.go", []byte(src))
		if err != nil || len(refs) != 1 {
			t.Fatalf("package-level/declaration bypass: %v %v", refs, err)
		}
	}
}

func TestSupervisionExactBaseline(t *testing.T) {
	path := "internal/assistant/planted.go"
	scan := func(body string) []string {
		t.Helper()
		refs, err := supervisionReferences(path, []byte("package p\nfunc f() { "+body+" }"))
		if err != nil {
			t.Fatal(err)
		}
		return refs
	}
	refs := scan("_ = cfg.Leaders")
	listed := map[string]string{refs[0]: "existing compatibility projection"}
	if got := supervisionSites.judge(refs, listed); len(got) != 0 {
		t.Fatalf("existing exact site failed: %v", got)
	}
	if got := scan("\n_ = cfg /* comment */ . Leaders\n"); !slices.Equal(got, refs) {
		t.Fatalf("formatting moved a site: %v != %v", got, refs)
	}
	for _, tc := range []struct {
		name string
		refs []string
		want int
	}{
		{"deleted site", nil, 1},
		{"duplicate in listed function", scan("_ = cfg.Leaders; _ = cfg.Leaders"), 1},
		{"different receiver", scan("_ = other.Leaders"), 2},
		{"new legacy predicate", scan("_ = cfg.Leaders; _ = s.sideSupervisor"), 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := supervisionSites.judge(tc.refs, listed)
			if len(got) != tc.want {
				t.Fatalf("problems = %v, want %d", got, tc.want)
			}
			for _, message := range got {
				if !strings.Contains(message, "RULE supervision-site ") || !strings.Contains(message, ". WHY ") ||
					!strings.Contains(message, ". FIX ") || !strings.Contains(message, ". GOOD "+supervisionSites.good) {
					t.Error(message)
				}
			}
		})
	}
	_, problems, err := supervisionSites.parse(strings.NewReader(refs[0] + " reason\n" + refs[0] + " again\nmissing-reason\n"))
	if err != nil || len(problems) != 2 {
		t.Fatalf("duplicate/missing reason accepted: %v %v", problems, err)
	}
	if added := supervisionBaselineGrowth(listed, listed); len(added) != 0 {
		t.Fatal(added)
	}
	if added := supervisionBaselineGrowth(listed, map[string]string{}); !slices.Equal(added, refs) {
		t.Fatalf("baseline growth accepted: %v", added)
	}
	if added := supervisionBaselineGrowth(map[string]string{}, listed); len(added) != 0 {
		t.Fatalf("baseline shrink rejected: %v", added)
	}
	if _, err := os.Stat(filepath.Join(serverDir, "..", supervisionSites.good)); err != nil {
		t.Fatal("GOOD example must exist:", err)
	}
}

func TestSupervisionWalkIncludesFixtures(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"runtime.go", "fixture_test.go", "nested/runtime.go", "testdata/ignored.go", ".hidden/ignored.go"} {
		file := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("package p\nfunc f() { _ = cfg.Leaders }"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := scanSupervision(root)
	if err != nil || len(refs) != 3 {
		t.Fatalf("walk must scan runtime, nested packages and test fixtures: %v %v", refs, err)
	}
	if err := os.WriteFile(filepath.Join(root, "broken.go"), []byte("package"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := scanSupervision(root); err == nil {
		t.Fatal("invalid Go must fail the scan")
	}
}
