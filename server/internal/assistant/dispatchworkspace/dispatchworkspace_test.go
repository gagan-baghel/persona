package dispatchworkspace_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/dispatchworkspace"
	"github.com/nwverse/persona/server/internal/domainkit/domaintest"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

const testSpace = "example-space"
const testRoot = "/home/me/.persona/tracks/example-space"

type answer struct {
	mode   string
	space  dispatchworkspace.Slug
	target dispatchworkspace.Subpath
}

type answerScan struct{ answer }

func (v *answerScan) VisitProject() { v.mode = "project" }
func (v *answerScan) VisitSpace(space dispatchworkspace.Slug, target dispatchworkspace.Subpath) {
	v.mode, v.space, v.target = "space", space, target
}
func (v *answerScan) VisitScratch() { v.mode = "scratch" }

func resolve(t *testing.T, caller, root, cwd, workspace, foreign string, main bool) (answer, string) {
	t.Helper()
	var callerOpt opt.Option[dispatchworkspace.Space] = opt.None[dispatchworkspace.Space]()
	if caller != "" {
		slug := domaintest.Ok(t, dispatchworkspace.ParseSlug(caller))
		dir := domaintest.Ok(t, dispatchworkspace.ParseDirectory(root))
		callerOpt = opt.Some(dispatchworkspace.NewSpace(slug, dir))
	}
	path := domaintest.Ok(t, dispatchworkspace.ParsePath(cwd))
	var other dispatchworkspace.Slug
	if foreign != "" {
		other = domaintest.Ok(t, dispatchworkspace.ParseSlug(foreign))
	}
	protection := dispatchworkspace.ProtectionOrdinary()
	if main {
		protection = dispatchworkspace.ProtectionMainAssistant()
	}
	selection := domaintest.Ok(t, dispatchworkspace.ParseSelection(workspace))
	got, f := outcome.Unpack(dispatchworkspace.Resolve(callerOpt, dispatchworkspace.NewCwd(path, other, protection), selection))
	if f != nil {
		return answer{}, domaintest.Describe(f)
	}
	scan := answerScan{}
	got.Accept(&scan)
	return scan.answer, ""
}

func TestWorkspaceTruthTable(t *testing.T) {
	tests := []struct {
		name       string
		caller     string
		root       string
		cwd        string
		workspace  string
		foreign    string
		main       bool
		wantMode   string
		wantSpace  string
		wantTarget string
		failure    string
	}{
		{name: "space omits cwd and workspace", caller: testSpace, root: testRoot,
			wantMode: "space", wantSpace: testSpace, wantTarget: "outputs"},
		{name: "explicit space defaults to outputs", caller: testSpace, root: testRoot, workspace: "space",
			wantMode: "space", wantSpace: testSpace, wantTarget: "outputs"},
		{name: "none needs cwd in a space", caller: testSpace, root: testRoot, workspace: "none",
			failure: "invalid dispatchworkspace.none_requires_cwd cwd"},
		{name: "none needs cwd outside a space", workspace: "none",
			failure: "invalid dispatchworkspace.none_requires_cwd cwd"},
		{name: "none rejects blank cwd", caller: testSpace, root: testRoot, cwd: "  ", workspace: " none ",
			failure: "invalid dispatchworkspace.none_requires_cwd cwd"},
		{name: "none keeps external project in a space", caller: testSpace, root: testRoot, cwd: "/repo",
			workspace: "none", wantMode: "project"},
		{name: "none keeps external project outside a space", cwd: "/repo", workspace: "none", wantMode: "project"},
		{name: "none keeps work in place", caller: testSpace, root: testRoot, cwd: testRoot + "/work",
			workspace: "none", foreign: testSpace, wantMode: "project"},
		{name: "scratch in a space stays scratch", caller: testSpace, root: testRoot, workspace: "scratch", wantMode: "scratch"},
		{name: "scratch refuses space root", caller: testSpace, root: testRoot, cwd: testRoot, workspace: "scratch",
			failure: "invalid dispatchworkspace.scratch_with_cwd cwd"},
		{name: "space root rejected", caller: testSpace, root: testRoot, cwd: testRoot,
			workspace: "none", failure: "invalid dispatchworkspace.subpath.control cwd"},
		{name: "explicit work stays in place", caller: testSpace, root: testRoot, cwd: testRoot + "/work",
			wantMode: "project"},
		{name: "another space is refused", caller: testSpace, root: testRoot,
			cwd: "/home/me/.persona/tracks/other-space", foreign: "other-space",
			failure: "invalid dispatchworkspace.cwd.cross_space cwd"},
		{name: "main assistant is refused", caller: testSpace, root: testRoot,
			cwd: "/home/me/.persona/assistant", main: true,
			failure: "invalid dispatchworkspace.cwd.main_assistant cwd"},
		{name: "main conversation still needs cwd",
			failure: "invalid dispatchworkspace.cwd.required cwd"},
		{name: "external project is unchanged", cwd: "/code/app", workspace: "existing", wantMode: "project"},
		{name: "scratch without cwd", workspace: "scratch", wantMode: "scratch"},
		{name: "scratch with cwd is refused", cwd: "/code/app", workspace: "scratch",
			failure: "invalid dispatchworkspace.scratch_with_cwd cwd"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, failure := resolve(t, tc.caller, tc.root, tc.cwd, tc.workspace, tc.foreign, tc.main)
			if failure != tc.failure {
				t.Fatalf("failure = %q, want %q", failure, tc.failure)
			}
			if failure != "" {
				return
			}
			if got.mode != tc.wantMode {
				t.Errorf("mode = %q, want %q", got.mode, tc.wantMode)
			}
			var wantSpace dispatchworkspace.Slug
			if tc.wantSpace != "" {
				wantSpace = domaintest.Ok(t, dispatchworkspace.ParseSlug(tc.wantSpace))
			}
			if got.space != wantSpace {
				t.Errorf("space = %+v, want %+v", got.space, wantSpace)
			}
			var wantTarget dispatchworkspace.Subpath
			if tc.wantTarget != "" {
				wantTarget = domaintest.Ok(t, dispatchworkspace.ParseSubpath(tc.wantTarget))
			}
			if got.target != wantTarget {
				t.Errorf("target = %+v, want %+v", got.target, wantTarget)
			}
		})
	}
}

func TestSpaceSubpathSafety(t *testing.T) {
	for _, cwd := range []string{
		testRoot + "/.space/history",
		testRoot + "/.claude/settings.json",
		testRoot + "/CLAUDE.md",
		testRoot + "/AGENTS.md",
		testRoot + "/SPACE.md",
		testRoot + "/.SPACE/history",
		testRoot + "/.CLAUDE/settings.json",
		testRoot + "/.agents/skills/demo",
		testRoot + "/claude.md",
		testRoot + "/AGENTS.MD",
		testRoot + "/trips/../private",
	} {
		t.Run(cwd, func(t *testing.T) {
			for _, mode := range []string{"", "space", "none"} {
				if _, failure := resolve(t, testSpace, testRoot, cwd, mode, "", false); failure == "" {
					t.Errorf("workspace %q accepted unsafe cwd %q", mode, cwd)
				}
			}
		})
	}
}

func TestWindowsSpacePaths(t *testing.T) {
	root := `C:\Users\me\.persona\tracks\example-space`
	got, failure := resolve(t, testSpace, root, root+`\work`, "", "", false)
	if failure != "" || got.mode != "project" {
		t.Fatalf("got %+v failure %q", got, failure)
	}
}

func TestUNCWindowsSpacePaths(t *testing.T) {
	root := `\\Server\Share\.persona\tracks\example-space`
	got, failure := resolve(t, testSpace, root, root+`\work`, "", "", false)
	if failure != "" || got.mode != "project" {
		t.Fatalf("UNC path: got %+v failure %q", got, failure)
	}
}

func TestParseSelectionRefusesUnknownMode(t *testing.T) {
	got := domaintest.Fails(t, dispatchworkspace.ParseSelection("suddenly"))
	if want := "invalid dispatchworkspace.selection.unknown workspace"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSubpathAllowsEmptyAndRefusesAbsolute(t *testing.T) {
	got := domaintest.Ok(t, dispatchworkspace.ParseSubpath(""))
	var zero dispatchworkspace.Subpath
	if got != zero {
		t.Errorf("empty subpath = %+v, want the zero value", got)
	}
	domaintest.Fails(t, dispatchworkspace.ParseSubpath("/tmp/out"))
}
