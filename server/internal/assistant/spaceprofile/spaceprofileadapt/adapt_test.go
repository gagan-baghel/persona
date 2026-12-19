package spaceprofileadapt_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/spaceprofile"
	"github.com/nwverse/persona/server/internal/assistant/spaceprofile/spaceprofileadapt"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func TestLegacySupervisorValidation(t *testing.T) {
	if spaceprofileadapt.CheckSupervisorJSON(`null`) == nil || spaceprofileadapt.CheckSupervisorJSON(`""`) != nil ||
		spaceprofileadapt.CheckSupervisorJSON(`"x"`) != nil ||
		spaceprofileadapt.CheckSupervisorJSON(`["x"]`) == nil ||
		spaceprofileadapt.CheckSupervisorJSON(`"a b"`) == nil ||
		spaceprofileadapt.CheckSupervisorJSON(`"`+strings.Repeat("x", 201)+`"`) == nil {
		t.Fatal("CheckSupervisorJSON: an id or \"\" is fine, anything else is not")
	}
}

func TestCatalogJudgeWorkdir(t *testing.T) {
	var cat spaceprofileadapt.Catalog
	cat.AddStateDir(".persona")
	cat.SetDataDir("/state")
	cat.Add(spaceprofileadapt.Record{Slug: "qa-notes", DirName: "tracks/qa-notes"})
	cat.Add(spaceprofileadapt.Record{Slug: "qa-custom", DirName: "tracks/qa-custom", WorkDirRoot: "runners"})

	cat.AddStateDir(".legacy-state")
	for _, state := range []string{".legacy-state", ".persona"} {
		path := "/home/me/" + state + "/tracks/qa-custom/runners/job"
		owner, v := cat.JudgeWorkdirForCaller(path, "qa-custom")
		if !v.Allows() || owner.Slug != "qa-custom" || cat.OwnerSpaceSlug(path).Slug != owner.Slug {
			t.Errorf("custom root rejected: %s", path)
		}
	}
	if v := cat.JudgeWorkdir(""); !v.Allows() {
		t.Fatalf("empty cwd should be allowed, got %v", v)
	}
	if v := cat.JudgeWorkdir("/home/me/.persona/tracks/qa-notes"); v != spaceprofile.WorkdirVerdictRejectSpaceRoot() {
		t.Fatalf("space root = %v, want RejectSpaceRoot", v)
	}
	if v := cat.JudgeWorkdir("/home/me/.persona/tracks/qa-notes/work/x"); !v.Allows() {
		t.Fatalf("space work/x = %v, want Allow", v)
	}
	if v := cat.JudgeWorkdir("/home/me/.persona/tracks/qa-notes/scratch"); v != spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir() {
		t.Fatalf("space scratch = %v, want RejectOutsideSpaceWorkdir", v)
	}
	if v := cat.JudgeWorkdir("/home/me/.persona/tracks/qa-custom/runners/job"); !v.Allows() {
		t.Fatalf("custom workdir root = %v, want Allow", v)
	}
	if v := cat.JudgeWorkdir("/home/me/.persona/tracks/qa-custom/work/job"); !v.Rejected() {
		t.Fatalf("default work under custom workdir_root = %v, want Rejected", v)
	}
	if v := cat.JudgeWorkdir("/state/assistant"); v != spaceprofile.WorkdirVerdictRejectAssistant() {
		t.Fatalf("custom dataDir assistant = %v, want RejectAssistant", v)
	}
}

func TestCheckWorkdirRootAndResolveListScope(t *testing.T) {
	if err := spaceprofileadapt.CheckWorkdirRoot(""); err != nil {
		t.Fatalf("empty workdir_root: %v", err)
	}
	if err := spaceprofileadapt.CheckWorkdirRoot("work"); err != nil {
		t.Fatalf("work: %v", err)
	}
	if err := spaceprofileadapt.CheckWorkdirRoot("../escape"); err == nil {
		t.Fatal("escape path should be rejected")
	}

	scope, f := outcome.Unpack(spaceprofileadapt.ResolveListScope("qa-notes", "", false, ""))
	if f != nil {
		t.Fatalf("default scope: %v", f)
	}
	qaNotes, _ := outcome.Unpack(spaceprofileadapt.SlugOf("qa-notes"))
	if !scope.Includes(qaNotes) || scope.Includes(spaceprofile.SlugMain()) {
		t.Fatal("default scope should include only qa-notes")
	}

	allScope, f := outcome.Unpack(spaceprofileadapt.ResolveListScope("qa-notes", "all", false, ""))
	if f != nil || !allScope.IsAll() || !allScope.Includes(spaceprofile.SlugMain()) {
		t.Fatalf("scope=all failed: %v", f)
	}

	def := spaceprofileadapt.DefaultScope("qa-notes")
	if !def.Includes(qaNotes) || def.Includes(spaceprofile.SlugMain()) {
		t.Fatal("DefaultScope should include only qa-notes")
	}
	if defBad := spaceprofileadapt.DefaultScope("bad/slug"); !defBad.IsMainOnly() {
		t.Fatal("DefaultScope on invalid slug should fall back to main")
	}

	for _, tc := range []struct {
		raw      string
		wantMain bool
		wantNote bool
		wantErr  bool
	}{
		{`{}`, false, true, false},
		{`{"scope":"space","space":"qa-notes"}`, false, true, false},
		{`{"scope":"main"}`, true, false, false},
		{`{"space":""}`, true, false, false},
		{`{"scope":"all"}`, true, true, false},
		{`{"scope":"bogus"}`, false, false, true},
	} {
		sc, sf := outcome.Unpack(spaceprofileadapt.ResolveListScopeJSON("qa-notes", tc.raw))
		if (sf != nil) != tc.wantErr {
			t.Fatalf("%s: fail=%v wantErr=%v", tc.raw, sf, tc.wantErr)
		}
		if sf == nil && (sc.Includes(spaceprofile.SlugMain()) != tc.wantMain || sc.Includes(qaNotes) != tc.wantNote) {
			t.Fatalf("%s: main=%v notes=%v", tc.raw, sc.Includes(spaceprofile.SlugMain()), sc.Includes(qaNotes))
		}
	}
}

func TestSpaceWorkdirRootGuard(t *testing.T) {
	var cat spaceprofileadapt.Catalog
	cat.AddStateDir(".persona")
	cat.SetDataDir("/state")
	for _, root := range []string{"/home/me/.persona/tracks/qa-notes", "/state/tracks/qa-notes", "/home/me/.persona/health"} {
		for suffix, allowed := range map[string]bool{"": false, "/scratch": false, "/notes": false, "/work": true, "/work/sub": true} {
			if cat.JudgeWorkdir(root+suffix).Allows() != allowed {
				t.Errorf("%s: want allowed=%v", root+suffix, allowed)
			}
		}
	}
}

func TestCatalogPreservesStateAlias(t *testing.T) {
	home := t.TempDir()
	state, alias := filepath.Join(home, compat.StateDir), filepath.Join(home, ".persona")
	if err := os.MkdirAll(filepath.Join(state, "tracks", "space-a", "work"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(state, alias); err != nil {
		t.Fatal(err)
	}
	var cat spaceprofileadapt.Catalog
	cat.SetDataDir(filepath.ToSlash(state))
	cat.AddStateDir(".persona")
	cat.AddStateDir(compat.StateDir)
	cat.Add(spaceprofileadapt.Record{Slug: "space-a", DirName: "tracks/space-a"})
	for _, root := range []string{state, alias} {
		cwd := filepath.ToSlash(filepath.Join(root, "tracks", "space-a", "work"))
		if owner, v := cat.JudgeWorkdirForCaller(cwd, "space-a"); owner.Slug != "space-a" || !v.Allows() {
			t.Errorf("rejected %s: %+v, %v", cwd, owner, v)
		}
		if _, v := cat.JudgeWorkdirForCaller(cwd, ""); !v.Rejected() {
			t.Errorf("main accepted %s", cwd)
		}
		if _, v := cat.JudgeWorkdirForCaller(cwd+"/.claude", "space-a"); !v.Rejected() {
			t.Errorf("accepted control directory under %s", cwd)
		}
		if owner, v := cat.JudgeWorkdirForCaller(filepath.ToSlash(filepath.Join(root, "tracks", "space-ab", "work")), "space-a"); owner.Slug != "space-ab" || !v.Rejected() {
			t.Errorf("prefix collision under %s", root)
		}
	}
}
