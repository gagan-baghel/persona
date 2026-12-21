package spaceprofile_test

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/spaceprofile"
	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

func mustSlug(t *testing.T, raw string) spaceprofile.Slug {
	t.Helper()
	v, f := outcome.Unpack(spaceprofile.ParseSlug(raw))
	if f != nil {
		t.Fatalf("ParseSlug(%q): %v", raw, f)
	}
	return v
}

func mustRoot(t *testing.T, raw string) spaceprofile.WorkdirRoot {
	t.Helper()
	v, f := outcome.Unpack(spaceprofile.ParseWorkdirRoot(raw))
	if f != nil {
		t.Fatalf("ParseWorkdirRoot(%q): %v", raw, f)
	}
	return v
}

func mustRel(t *testing.T, raw string) spaceprofile.RelDir {
	t.Helper()
	v, f := outcome.Unpack(spaceprofile.ParseRelDir(raw))
	if f != nil {
		t.Fatalf("ParseRelDir(%q): %v", raw, f)
	}
	return v
}

func mustPath(t *testing.T, raw string) spaceprofile.DirPath {
	t.Helper()
	v, f := outcome.Unpack(spaceprofile.ParseDirPath(raw))
	if f != nil {
		t.Fatalf("ParseDirPath(%q): %v", raw, f)
	}
	return v
}

func mustStateDir(t *testing.T, raw string) spaceprofile.StateDirName {
	t.Helper()
	v, f := outcome.Unpack(spaceprofile.ParseStateDirName(raw))
	if f != nil {
		t.Fatalf("ParseStateDirName(%q): %v", raw, f)
	}
	return v
}

func mustSupervisorID(t *testing.T, raw string) spaceprofile.SupervisorID {
	t.Helper()
	v, f := outcome.Unpack(spaceprofile.ParseSupervisorID(raw))
	if f != nil {
		t.Fatalf("ParseSupervisorID(%q): %v", raw, f)
	}
	return v
}

func TestParseValues(t *testing.T) {
	if !mustSlug(t, "").IsMain() {
		t.Fatal("empty slug should be main")
	}
	if mustSlug(t, "qa-notes").IsMain() {
		t.Fatal("qa-notes should not be main")
	}
	for _, bad := range []string{"a/b", `a\b`, " qa-notes", "qa notes", "qa\nnotes"} {
		if _, f := outcome.Unpack(spaceprofile.ParseSlug(bad)); f == nil {
			t.Errorf("ParseSlug(%q) succeeded, want invalid", bad)
		}
	}

	if !mustRoot(t, "").IsDefault() {
		t.Fatal("empty workdir_root should default to work")
	}
	if mustRoot(t, "agents/sub").IsDefault() {
		t.Fatal("custom workdir_root should not report default")
	}
	for _, bad := range []string{".", "..", "../work", "work/../other", "/abs/work", `work\sub`, "work/", " work", "work\x00"} {
		if _, f := outcome.Unpack(spaceprofile.ParseWorkdirRoot(bad)); f == nil {
			t.Errorf("ParseWorkdirRoot(%q) succeeded, want invalid", bad)
		}
	}
}

func TestLegacySupervisorID(t *testing.T) {
	if !mustSupervisorID(t, "").IsNone() {
		t.Fatal("empty supervisor id should be none")
	}
	lead := mustSupervisorID(t, "conv-lead")
	if lead.IsNone() || !lead.IsSame(mustSupervisorID(t, "conv-lead")) {
		t.Fatal("valid supervisor id should not be none")
	}
	for _, bad := range []string{"a b", "a\tb", "a\nb", strings.Repeat("x", 201)} {
		if _, f := outcome.Unpack(spaceprofile.ParseSupervisorID(bad)); f == nil {
			t.Errorf("ParseSupervisorID(%q) succeeded, want invalid", bad)
		}
	}
}

func TestListScopeDefaultsAndExplicitOverrides(t *testing.T) {
	qaNotes := mustSlug(t, "qa-notes")
	qaOther := mustSlug(t, "qa-other")
	mainSlug := spaceprofile.SlugMain()

	def := spaceprofile.DefaultListScope(qaNotes)
	if !def.Includes(qaNotes) || def.Includes(mainSlug) || def.Includes(qaOther) || def.IsAll() {
		t.Fatalf("default space scope should include only own space")
	}

	reqOwn, f := outcome.Unpack(spaceprofile.ParseScopeRequest("", false, ""))
	if f != nil {
		t.Fatal(f)
	}
	ownScope := spaceprofile.ResolveListScope(qaNotes, reqOwn)
	if !ownScope.Includes(qaNotes) || ownScope.Includes(mainSlug) || ownScope.Includes(qaOther) {
		t.Fatal("empty scope request should stay in caller's own space")
	}

	reqMain, f := outcome.Unpack(spaceprofile.ParseScopeRequest("main", false, ""))
	if f != nil {
		t.Fatal(f)
	}
	mainScope := spaceprofile.ResolveListScope(qaNotes, reqMain)
	if !mainScope.Includes(mainSlug) || mainScope.Includes(qaNotes) || !mainScope.IsMainOnly() {
		t.Fatal("explicit main scope should select main space only")
	}

	reqExplicit, f := outcome.Unpack(spaceprofile.ParseScopeRequest("", true, "qa-other"))
	if f != nil {
		t.Fatal(f)
	}
	explicitScope := spaceprofile.ResolveListScope(qaNotes, reqExplicit)
	if !explicitScope.Includes(qaOther) || explicitScope.Includes(qaNotes) || explicitScope.Includes(mainSlug) {
		t.Fatal("explicit space scope should select named space only")
	}

	reqExplicitMain, f := outcome.Unpack(spaceprofile.ParseScopeRequest("all", true, ""))
	if f != nil {
		t.Fatal(f)
	}
	explicitMainScope := spaceprofile.ResolveListScope(qaNotes, reqExplicitMain)
	if !explicitMainScope.Includes(mainSlug) || explicitMainScope.Includes(qaNotes) {
		t.Fatal("explicit empty space should select main space")
	}

	reqAll, f := outcome.Unpack(spaceprofile.ParseScopeRequest("all", false, ""))
	if f != nil {
		t.Fatal(f)
	}
	allScope := spaceprofile.ResolveListScope(qaNotes, reqAll)
	if !allScope.IsAll() || !allScope.Includes(mainSlug) || !allScope.Includes(qaNotes) || !allScope.Includes(qaOther) {
		t.Fatal("scope=all should include all spaces")
	}

	if _, f := outcome.Unpack(spaceprofile.ParseScopeRequest("invalid-scope", false, "")); f == nil {
		t.Fatal("invalid scope should fail")
	}
}

func TestJudgeAgentWorkdir(t *testing.T) {
	stateDirs := []spaceprofile.StateDirName{mustStateDir(t, ".persona"), mustStateDir(t, ".legacy-state")}
	profiles := []spaceprofile.Profile{
		spaceprofile.NewProfile(mustSlug(t, "qa-notes"), mustRel(t, "tracks/qa-notes"), spaceprofile.WorkdirRootDefault()),
		spaceprofile.NewProfile(mustSlug(t, "qa-custom"), mustRel(t, "tracks/qa-custom"), mustRoot(t, "agents/sandbox")),
		spaceprofile.NewProfile(mustSlug(t, "qa-reloc"), mustRel(t, "custom-spaces/reloc"), spaceprofile.WorkdirRootDefault()),
	}
	layout := spaceprofile.NewHostLayout(opt.Some(mustPath(t, "/state")), stateDirs, profiles)

	cases := []struct {
		name string
		cwd  string
		want spaceprofile.WorkdirVerdict
	}{
		{"external project", "/code/app", spaceprofile.WorkdirVerdictAllow()},
		{"assistant root", "/home/me/.persona/assistant", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"assistant legacy state", "/home/me/.legacy-state/assistant", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"assistant manager dir", "/home/me/.persona/assistant-m-0a1b", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"mixed case state", "/home/me/.PERSONA/AssISTant/child", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"mixed custom root", "/STATE/Assistant-M-AB/new/child", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"nested assistant", "/state/assistant/tmp/a", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"manager child", "/state/assistant-m-ab/work/a", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"sibling", "/state/assistant-tools/tmp", spaceprofile.WorkdirVerdictAllow()},
		{"assistant dot", "/home/me/.persona/assistant/.", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"assistant custom data dir", "/state/assistant", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"assistant custom data dir manager", "/state/assistant-m-abc", spaceprofile.WorkdirVerdictRejectAssistant()},
		{"health root", "/home/me/.persona/health", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"health work root", "/home/me/.persona/health/work", spaceprofile.WorkdirVerdictAllow()},
		{"health work child", "/home/me/.persona/health/work/task-1", spaceprofile.WorkdirVerdictAllow()},
		{"health outside work", "/home/me/.persona/health/reports", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"space root", "/home/me/.persona/tracks/qa-notes", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"space work root", "/home/me/.persona/tracks/qa-notes/work", spaceprofile.WorkdirVerdictAllow()},
		{"space work child", "/home/me/.persona/tracks/qa-notes/work/subagent-1", spaceprofile.WorkdirVerdictAllow()},
		{"space outside work", "/home/me/.persona/tracks/qa-notes/scratch", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"space traversal escape out of work", "/home/me/.persona/tracks/qa-notes/work/../scratch", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"space traversal back to root", "/home/me/.persona/tracks/qa-notes/work/..", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"space custom data dir root", "/state/tracks/qa-notes", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"space custom data dir work", "/state/tracks/qa-notes/work/x", spaceprofile.WorkdirVerdictAllow()},
		{"unregistered track root", "/home/me/.persona/tracks/qa-other", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"unregistered track work", "/home/me/.persona/tracks/qa-other/work/x", spaceprofile.WorkdirVerdictAllow()},
		{"unregistered track scratch", "/home/me/.persona/tracks/qa-other/scratch", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"custom workdir_root allowed", "/home/me/.persona/tracks/qa-custom/agents/sandbox/x", spaceprofile.WorkdirVerdictAllow()},
		{"custom workdir_root rejects default work", "/home/me/.persona/tracks/qa-custom/work/x", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"custom workdir_root rejects parent", "/home/me/.persona/tracks/qa-custom/agents", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"relocated dir root", "/home/me/.persona/custom-spaces/reloc", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"relocated dir work", "/home/me/.persona/custom-spaces/reloc/work/job", spaceprofile.WorkdirVerdictAllow()},
		{"relocated dir outside work", "/home/me/.persona/custom-spaces/reloc/notes", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		{"non-state tracks folder", "/home/me/projects/tracks/qa-notes", spaceprofile.WorkdirVerdictAllow()},
		{"windows normalized space root", "C:/Users/me/.persona/tracks/qa-notes", spaceprofile.WorkdirVerdictRejectSpaceRoot()},
		{"windows normalized space work", "C:/Users/me/.persona/tracks/qa-notes/work/x", spaceprofile.WorkdirVerdictAllow()},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := spaceprofile.JudgeAgentWorkdir(mustPath(t, tc.cwd), layout)
			if got != tc.want {
				t.Fatalf("JudgeAgentWorkdir(%q) = %v, want %v", tc.cwd, got, tc.want)
			}
			if got.Allows() == got.Rejected() {
				t.Fatalf("Allows() and Rejected() must be complements")
			}
		})
	}
}

func wantDefect(t *testing.T, name string, fn func()) {
	t.Helper()
	var caught string
	func() {
		defer defect.Catch(func(d defect.Defect) { caught = d.Error() })
		fn()
	}()
	if caught == "" {
		t.Errorf("%s: expected a defect", name)
	}
}

func TestZeroDefects(t *testing.T) {
	var zeroRoot spaceprofile.WorkdirRoot
	wantDefect(t, "zero WorkdirRoot", func() { _ = zeroRoot.IsDefault() })
	var zeroScope spaceprofile.ListScope
	wantDefect(t, "zero ListScope", func() { _ = zeroScope.IsAll() })
	var zeroVerdict spaceprofile.WorkdirVerdict
	wantDefect(t, "zero WorkdirVerdict", func() { _ = zeroVerdict.Allows() })
	var zeroDir spaceprofile.DirPath
	var zeroLayout spaceprofile.HostLayout
	wantDefect(t, "zero DirPath", func() { _ = spaceprofile.JudgeAgentWorkdir(zeroDir, zeroLayout) })
	var zeroProf spaceprofile.Profile
	wantDefect(t, "zero Profile", func() { zeroProf.Accept(nil) })
}

type workdirScan struct {
	owner   spaceprofile.Slug
	verdict spaceprofile.WorkdirVerdict
}

func (s *workdirScan) VisitWorkdir(owner spaceprofile.Slug, v spaceprofile.WorkdirVerdict) {
	s.owner, s.verdict = owner, v
}

func TestJudgeAgentWorkdirForCaller(t *testing.T) {
	caller := mustSlug(t, "example-space")
	layout := spaceprofile.NewHostLayout(opt.None[spaceprofile.DirPath](), []spaceprofile.StateDirName{mustStateDir(t, ".persona"), mustStateDir(t, ".legacy-state")}, nil)
	for _, state := range []string{".persona", ".legacy-state"} {
		for path, want := range map[string]spaceprofile.WorkdirVerdict{
			"tracks/example-space":          spaceprofile.WorkdirVerdictRejectSpaceRoot(),
			"tracks/example-space/notes":    spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir(),
			"tracks/example-space/work/new": spaceprofile.WorkdirVerdictAllow(),
			"tracks/other-space/work":       spaceprofile.WorkdirVerdictRejectCrossSpace(),
			"assistant":                     spaceprofile.WorkdirVerdictRejectAssistant(),
			"repository":                    spaceprofile.WorkdirVerdictAllow(),
		} {
			var got workdirScan
			spaceprofile.JudgeAgentWorkdirForCaller(mustPath(t, "/home/me/"+state+"/"+path), caller, layout).Accept(&got)
			owner, v := got.owner, got.verdict
			if v != want || owner.IsSame(caller) != (path == "tracks/example-space" || path == "tracks/example-space/notes" || path == "tracks/example-space/work/new") {
				t.Errorf("%s: owner %v verdict %v", path, owner, v)
			}
		}
	}
}

func TestWorkdirRequiresMatchingSpace(t *testing.T) {
	caller := mustSlug(t, "space-a")
	layout := spaceprofile.NewHostLayout(opt.None[spaceprofile.DirPath](), []spaceprofile.StateDirName{mustStateDir(t, ".persona"), mustStateDir(t, ".legacy-state")}, []spaceprofile.Profile{
		spaceprofile.NewProfile(caller, mustRel(t, "tracks/space-a"), spaceprofile.WorkdirRootDefault()),
	})
	for _, state := range []string{".persona", ".legacy-state"} {
		for _, tc := range []struct {
			caller      spaceprofile.Slug
			slug, child string
			want        spaceprofile.WorkdirVerdict
		}{
			{spaceprofile.SlugMain(), "space-a", "work", spaceprofile.WorkdirVerdictRejectCrossSpace()},
			{caller, "space-ab", "work", spaceprofile.WorkdirVerdictRejectCrossSpace()},
			{caller, "space-a", "work/new", spaceprofile.WorkdirVerdictAllow()},
			{caller, "space-a", "work/.claude/new", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
			{caller, "space-a", "work/.space", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
			{caller, "space-a", "work/CLAUDE.md", spaceprofile.WorkdirVerdictRejectOutsideSpaceWorkdir()},
		} {
			path := "/home/me/" + state + "/tracks/" + tc.slug + "/" + tc.child
			var got workdirScan
			spaceprofile.JudgeAgentWorkdirForCaller(mustPath(t, path), tc.caller, layout).Accept(&got)
			if got.verdict != tc.want || !got.owner.IsSame(mustSlug(t, tc.slug)) {
				t.Errorf("%s: got %+v, want owner %s and %v", path, got, tc.slug, tc.want)
			}
		}
	}
}
